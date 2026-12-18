package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
)

// history is github-action-benchmark's data.js: every recorded run of each
// name, oldest first.
type history struct {
	Entries map[string][]entry `json:"entries"`
}

// entry is one recorded run of a name.
type entry struct {
	Commit struct {
		ID string `json:"id"`
	} `json:"commit"`
	Date    int64   `json:"date"`
	Benches []point `json:"benches"`
}

// breach is an action whose time grew past the threshold.
type breach struct {
	Name      string
	Prev, Now float64
	Ratio     float64
}

// runCompare flags the actions of a name's latest run that grew past a
// threshold since the run before it from another commit, as Markdown for a
// job summary. github-action-benchmark computes its alerts only when it
// comments or fails, and CI's comparison does neither (#390).
func runCompare(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("flarefs-bench compare", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() {
		_, _ = fmt.Fprint(stderr, `Usage: flarefs-bench compare -name NAME -threshold PERCENT DATA.js

Reads github-action-benchmark's data.js and writes, as Markdown, the actions
of NAME's latest run whose time is more than PERCENT of the run before it
from another commit. It doesn't fail when there are some.

`)
		fs.PrintDefaults()
	}
	var name, threshold string
	fs.StringVar(&name, "name", "", "the name the runs were recorded under (required)")
	fs.StringVar(&threshold, "threshold", "", "flag a time more than this share of the previous one, such as 120% (required)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if name == "" {
		return errors.New("-name is required")
	}
	limit, err := parsePercent(threshold)
	if err != nil {
		return fmt.Errorf("-threshold: %w", err)
	}
	if fs.NArg() != 1 {
		return errors.New("compare takes one data.js")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	b, err := os.ReadFile(fs.Arg(0))
	if err != nil {
		return fmt.Errorf("reading the history: %w", err)
	}
	h, err := parseHistory(b)
	if err != nil {
		return err
	}
	_, err = io.WriteString(stdout, report(name, threshold, h.Entries[name], limit))
	return err
}

// parsePercent reads a threshold such as 120% as 1.2.
func parsePercent(s string) (float64, error) {
	v, err := strconv.ParseFloat(strings.TrimSuffix(s, "%"), 64)
	if err != nil || !strings.HasSuffix(s, "%") || v <= 100 {
		return 0, fmt.Errorf("%q isn't a percentage over 100%%, such as 120%%", s)
	}
	return v / 100, nil
}

// parseHistory reads data.js, which is JSON after an assignment.
func parseHistory(b []byte) (*history, error) {
	i := bytes.IndexByte(b, '{')
	if i < 0 {
		return nil, errors.New("reading the history: no data in it")
	}
	var h history
	if err := json.Unmarshal(bytes.TrimRight(b[i:], "; \n"), &h); err != nil {
		return nil, fmt.Errorf("reading the history: %w", err)
	}
	return &h, nil
}

// compare returns the latest run, the one it's compared with, and the
// actions that grew past limit, in the latest run's order. The previous
// run is the latest from another commit, as github-action-benchmark
// chooses it; prev is nil when there's none.
func compare(runs []entry, limit float64) (cur, prev *entry, over []breach) {
	if len(runs) == 0 {
		return nil, nil, nil
	}
	cur = &runs[len(runs)-1]
	for i := len(runs) - 2; i >= 0; i-- {
		if runs[i].Commit.ID != cur.Commit.ID {
			prev = &runs[i]
			break
		}
	}
	if prev == nil {
		return cur, nil, nil
	}
	was := map[string]float64{}
	for _, p := range prev.Benches {
		was[p.Name] = p.Value
	}
	for _, p := range cur.Benches {
		v, ok := was[p.Name]
		if !ok || v <= 0 {
			continue
		}
		if r := p.Value / v; r > limit {
			over = append(over, breach{Name: p.Name, Prev: v, Now: p.Value, Ratio: r})
		}
	}
	return cur, prev, over
}

// report is compare's result as Markdown.
func report(name, threshold string, runs []entry, limit float64) string {
	cur, prev, over := compare(runs, limit)
	switch {
	case cur == nil:
		return fmt.Sprintf("**%s:** no runs recorded.\n\n", name)
	case prev == nil:
		return fmt.Sprintf("**%s:** no earlier run from another commit to compare with.\n\n", name)
	case len(over) == 0:
		return fmt.Sprintf("**%s:** no action took more than %s of its time at %s.\n\n", name, threshold, short(prev.Commit.ID))
	}
	var b strings.Builder
	fmt.Fprintf(&b, "**%s:** :warning: %d of %d actions took more than %s of their time at %s.\n\n", name, len(over), len(cur.Benches), threshold, short(prev.Commit.ID))
	b.WriteString("| Action | Before (ms) | Now (ms) | Ratio |\n|-|-|-|-|\n")
	for _, o := range over {
		fmt.Fprintf(&b, "| `%s` | %.1f | %.1f | %.2f |\n", o.Name, o.Prev, o.Now, o.Ratio)
	}
	b.WriteString("\n")
	return b.String()
}

// short is a commit ID as GitHub shows it.
func short(id string) string {
	return id[:min(len(id), 7)]
}
