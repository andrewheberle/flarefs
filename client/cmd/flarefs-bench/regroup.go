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
	"slices"
	"strings"

	"github.com/andrewheberle/flarefs/client/internal/scenario"
)

// historyPrefix starts github-action-benchmark's data.js, before its JSON.
const historyPrefix = "window.BENCHMARK_DATA = "

// historyFile is all of data.js, for writing back what isn't changed as it
// was. history is the part that the read-only subcommands need.
type historyFile struct {
	LastUpdate json.RawMessage `json:"lastUpdate"`
	RepoURL    json.RawMessage `json:"repoUrl"`
	Entries    namedRuns       `json:"entries"`
}

// namedRuns are the recorded runs by name, in the file's order, which is
// the order the dashboard shows them in.
type namedRuns struct {
	names []string
	runs  map[string][]*recordedRun
}

// recordedRun is one recorded run of a name.
type recordedRun struct {
	Commit  json.RawMessage   `json:"commit"`
	Date    int64             `json:"date"`
	Tool    string            `json:"tool"`
	Benches []json.RawMessage `json:"benches"`
}

func (n *namedRuns) UnmarshalJSON(b []byte) error {
	if err := json.Unmarshal(b, &n.runs); err != nil {
		return err
	}
	d := json.NewDecoder(bytes.NewReader(b))
	if _, err := d.Token(); err != nil {
		return err
	}
	for d.More() {
		k, err := d.Token()
		if err != nil {
			return err
		}
		if name, ok := k.(string); ok && !slices.Contains(n.names, name) {
			n.names = append(n.names, name)
		}
		var skip json.RawMessage
		if err := d.Decode(&skip); err != nil {
			return err
		}
	}
	return nil
}

func (n namedRuns) MarshalJSON() ([]byte, error) {
	var b bytes.Buffer
	e := json.NewEncoder(&b)
	e.SetEscapeHTML(false)
	b.WriteByte('{')
	for i, name := range n.names {
		if i > 0 {
			b.WriteByte(',')
		}
		if err := e.Encode(name); err != nil {
			return nil, err
		}
		b.WriteByte(':')
		if err := e.Encode(n.runs[name]); err != nil {
			return nil, err
		}
	}
	b.WriteByte('}')
	return b.Bytes(), nil
}

// runRegroup moves each action's recorded times to the set its scenario
// puts it in now, so marking an action noisy, or no longer noisy, keeps
// its history in one line (#472).
func runRegroup(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("flarefs-bench regroup", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() {
		_, _ = fmt.Fprint(stderr, `Usage: flarefs-bench regroup DATA.js

Moves the recorded times of each action in github-action-benchmark's data.js
between scenarios-PLATFORM-steady and scenarios-PLATFORM-noisy, to match
whether its scenario marks it noisy now, and names the actions it moved. An
action no scenario has any more stays where it is. The file is rewritten
only if something moved.

`)
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return errors.New("regroup takes one data.js")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	b, err := os.ReadFile(fs.Arg(0))
	if err != nil {
		return fmt.Errorf("reading the history: %w", err)
	}
	j, ok := bytes.CutPrefix(b, []byte(historyPrefix))
	if !ok {
		return fmt.Errorf("reading the history: it doesn't start with %q", historyPrefix)
	}
	var h historyFile
	if err := json.Unmarshal(j, &h); err != nil {
		return fmt.Errorf("reading the history: %w", err)
	}
	all, err := scenario.All()
	if err != nil {
		return err
	}
	moved, err := regroup(&h.Entries, actionSets(all))
	if err != nil {
		return fmt.Errorf("reading the history: %w", err)
	}
	if len(moved) == 0 {
		return nil
	}
	var out bytes.Buffer
	out.WriteString(historyPrefix)
	e := json.NewEncoder(&out)
	e.SetEscapeHTML(false)
	e.SetIndent("", "  ")
	if err := e.Encode(h); err != nil {
		return fmt.Errorf("writing the history: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := os.WriteFile(fs.Arg(0), bytes.TrimRight(out.Bytes(), "\n"), 0o644); err != nil {
		return fmt.Errorf("writing the history: %w", err)
	}
	for _, m := range moved {
		if _, err := fmt.Fprintln(stdout, m); err != nil {
			return err
		}
	}
	return nil
}

// actionSets returns the set, steady or noisy, of every action, by its
// SCENARIO/ACTION.
func actionSets(all []*scenario.Scenario) map[string]string {
	sets := map[string]string{}
	noisy := noisyActions(all)
	for _, sc := range all {
		for _, a := range sc.ActionNames() {
			name := sc.Name + "/" + a
			sets[name] = "steady"
			if noisy[name] {
				sets[name] = "noisy"
			}
		}
	}
	return sets
}

// regroup moves each time that's in the other set from the one sets gives
// its action, to the run of the same commit there, and returns a line for
// each action moved.
func regroup(n *namedRuns, sets map[string]string) ([]string, error) {
	var moved []string
	for _, platform := range []string{"linux", "windows"} {
		for _, dir := range [][2]string{{"steady", "noisy"}, {"noisy", "steady"}} {
			from, to := "scenarios-"+platform+"-"+dir[0], "scenarios-"+platform+"-"+dir[1]
			counts := map[string]int{}
			var order []string
			// Not nil, which would be written as null: the action that
			// records the next run appends to it.
			left := []*recordedRun{}
			for _, r := range n.runs[from] {
				var stay []json.RawMessage
				for _, b := range r.Benches {
					var p point
					if err := json.Unmarshal(b, &p); err != nil {
						return nil, err
					}
					if sets[p.Name] != dir[1] {
						stay = append(stay, b)
						continue
					}
					if err := n.add(to, r, p.Name, b); err != nil {
						return nil, err
					}
					if counts[p.Name] == 0 {
						order = append(order, p.Name)
					}
					counts[p.Name]++
				}
				if r.Benches = stay; len(stay) > 0 {
					left = append(left, r)
				}
			}
			if len(order) == 0 {
				continue
			}
			n.runs[from] = left
			slices.SortStableFunc(n.runs[to], func(x, y *recordedRun) int { return int(x.Date - y.Date) })
			for _, a := range order {
				moved = append(moved, fmt.Sprintf("%s: %d runs from %s to %s", a, counts[a], from, to))
			}
		}
	}
	return moved, nil
}

// add puts bench b of the action into name's run of r's commit, making the
// run if name has none. A time already there for the action stays.
func (n *namedRuns) add(name string, r *recordedRun, action string, b json.RawMessage) error {
	id, err := commitID(r)
	if err != nil {
		return err
	}
	if n.runs == nil {
		n.runs = map[string][]*recordedRun{}
	}
	if !slices.Contains(n.names, name) {
		n.names = append(n.names, name)
	}
	for _, to := range n.runs[name] {
		other, err := commitID(to)
		if err != nil {
			return err
		}
		if other != id {
			continue
		}
		for _, have := range to.Benches {
			var p point
			if err := json.Unmarshal(have, &p); err != nil {
				return err
			}
			if p.Name == action {
				return nil
			}
		}
		to.Benches = append(to.Benches, b)
		return nil
	}
	n.runs[name] = append(n.runs[name], &recordedRun{Commit: r.Commit, Date: r.Date, Tool: r.Tool, Benches: []json.RawMessage{b}})
	return nil
}

// commitID is the commit r was recorded for.
func commitID(r *recordedRun) (string, error) {
	var c struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(r.Commit, &c); err != nil {
		return "", err
	}
	if strings.TrimSpace(c.ID) == "" {
		return "", errors.New("a run has no commit")
	}
	return c.ID, nil
}
