package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"html"
	"io"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/andrewheberle/flarefs/client/internal/scenario"
)

// history is github-action-benchmark's data.js: every recorded run of each
// name, oldest first.
type history struct {
	Entries map[string][]entry `json:"entries"`
}

// entry is one recorded run of a name.
type entry struct {
	Commit struct {
		ID      string `json:"id"`
		Message string `json:"message"`
	} `json:"commit"`
	Date    int64   `json:"date"`
	Benches []point `json:"benches"`
}

// platforms are the platforms CI runs the scenario suite on, in the order
// the report gives them.
var platforms = []string{"linux", "windows"}

// rule decides which times changed (#576).
type rule struct {
	// runs is how many of main's latest runs an action's time is judged
	// against, and margin how far outside their range it must be.
	runs   int
	margin float64
	// ratio is how far from main's last time an action with fewer runs
	// must be, either way.
	ratio float64
	// jump and jumps decide which actions are too noisy to judge: those
	// whose time moved by more than jump from one of those runs to the
	// next at least jumps times.
	jump  float64
	jumps int
}

// verdict is what a time did, judged against main's.
type verdict int

const (
	same verdict = iota
	slower
	faster
	// fresh is an action main has no time for.
	fresh
	// tooNoisy is an action too noisy on main to judge.
	tooNoisy
)

// row is one action's time and main's, as the report gives them.
type row struct {
	Platform, Action string
	// Now is the action's fastest measured run, the one that's judged.
	// Median and Slowest are only shown beside it.
	Now, Median, Slowest float64
	// Last is main's latest time, and Lo and Hi the range of main's latest
	// Runs times, Last's among them. They're zero when Runs is.
	Last, Lo, Hi float64
	Runs         int
	Verdict      verdict
}

// judge returns now's row against main's times past, oldest first. An
// action whose time jumped r.jumps times in the last r.runs of them is too
// noisy to judge, whatever now is. Otherwise, with r.runs of them, it
// changed when it's more than r.margin outside their range, and with fewer,
// when it passes r.ratio to the last of them, either way. The noise is
// main's alone: now's own jump from main's last time doesn't count, as a
// change makes one.
func (r rule) judge(now float64, past []float64) row {
	out := row{Now: now, Runs: min(len(past), r.runs)}
	if out.Runs == 0 {
		out.Verdict = fresh
		return out
	}
	recent := past[len(past)-out.Runs:]
	out.Last, out.Lo, out.Hi = recent[len(recent)-1], slices.Min(recent), slices.Max(recent)
	switch {
	case jumps(recent, r.jump) >= r.jumps:
		out.Verdict = tooNoisy
	case out.Runs == r.runs && now > out.Hi*(1+r.margin), out.Runs < r.runs && now > out.Last*r.ratio:
		out.Verdict = slower
	case out.Runs == r.runs && now < out.Lo*(1-r.margin), out.Runs < r.runs && now < out.Last/r.ratio:
		out.Verdict = faster
	}
	return out
}

// jumps counts the times, oldest first, that moved by more than share from
// the one before, up or down. A step to a new level is one jump; a single
// slow run is two.
func jumps(times []float64, share float64) int {
	n := 0
	for i := 1; i < len(times); i++ {
		lo, hi := min(times[i-1], times[i]), max(times[i-1], times[i])
		if lo > 0 && hi/lo > 1+share {
			n++
		}
	}
	return n
}

// ratio is the row's time as a share of main's last.
func (r row) ratio() float64 { return r.Now / r.Last }

// pastTimes returns each action's times on main for platform, oldest
// first: one time a commit, the latest recorded for it, leaving out the
// commit skip, so a run is never judged against itself. It also returns
// the latest commit.
func pastTimes(h *history, platform, skip string) (map[string][]float64, string) {
	type at struct {
		date  int64
		value float64
	}
	byAction := map[string]map[string]at{}
	var last string
	var lastDate int64
	for _, e := range h.Entries[seriesName(platform)] {
		if e.Commit.ID == skip {
			continue
		}
		if last == "" || e.Date >= lastDate {
			last, lastDate = e.Commit.ID, e.Date
		}
		for _, p := range e.Benches {
			commits := byAction[p.Name]
			if commits == nil {
				commits = map[string]at{}
				byAction[p.Name] = commits
			}
			if old, ok := commits[e.Commit.ID]; !ok || e.Date >= old.date {
				commits[e.Commit.ID] = at{e.Date, p.Value}
			}
		}
	}
	times := make(map[string][]float64, len(byAction))
	for action, commits := range byAction {
		ats := make([]at, 0, len(commits))
		for _, a := range commits {
			ats = append(ats, a)
		}
		slices.SortFunc(ats, func(x, y at) int { return int(x.date - y.date) })
		for _, a := range ats {
			times[action] = append(times[action], a.value)
		}
	}
	return times, last
}

// report is a run's times judged against main's, with what it couldn't
// judge.
type report struct {
	rule rule
	// notes are the platforms with no results or partial ones.
	notes []string
	// rows are every action's, by platform, in the results' order.
	rows []row
	// last is the latest commit of main's that each platform was judged
	// against.
	last map[string]string
	// cpu names the processor each platform's results ran on, if they
	// say (#581). Nothing is judged by it.
	cpu map[string]string
}

// compare judges each platform's results, nil for one with none, against
// main's history, leaving out the commit skip. all are the scenarios, for
// those a partial run left out.
func compare(h *history, results map[string]*scenario.Results, all []*scenario.Scenario, r rule, skip string) *report {
	rep := &report{rule: r, last: map[string]string{}, cpu: map[string]string{}}
	for _, platform := range platforms {
		res := results[platform]
		if res == nil {
			rep.notes = append(rep.notes, fmt.Sprintf("**No %s scenario results:** its scenario job wrote none, so its times aren't compared or recorded in this run.", title(platform)))
			continue
		}
		if gone := missing(res, all); len(gone) > 0 {
			rep.notes = append(rep.notes, fmt.Sprintf("**Partial %s results:** no times for %s, as a scenario that fails leaves none.", title(platform), strings.Join(gone, ", ")))
		}
		rep.cpu[platform] = res.CPU
		past, last := pastTimes(h, platform, skip)
		rep.last[platform] = last
		for _, p := range series(res) {
			row := r.judge(p.Value, past[p.Name])
			row.Platform, row.Action = platform, p.Name
			row.Median, row.Slowest = p.median, p.slowest
			rep.rows = append(rep.rows, row)
		}
	}
	return rep
}

// changed returns the rows with verdict v, the biggest change first.
func (rep *report) changed(v verdict) []row {
	var rows []row
	for _, r := range rep.rows {
		if r.Verdict == v {
			rows = append(rows, r)
		}
	}
	slices.SortStableFunc(rows, func(a, b row) int {
		x, y := a.ratio(), b.ratio()
		if v == faster {
			x, y = y, x
		}
		switch {
		case x > y:
			return -1
		case x < y:
			return 1
		}
		return strings.Compare(a.Platform+a.Action, b.Platform+b.Action)
	})
	return rows
}

// commentMarker starts the pull request comment that gives the changes, so
// a later run finds it to update. client.yml's scenarios-comment job looks
// for the same text.
const commentMarker = "<!-- flarefs-bench compare -->"

// changes is the report's first section: its notes, then the actions that
// changed. It's also the pull request comment, so it says how they're
// judged.
func (rep *report) changes() string {
	var b strings.Builder
	b.WriteString("## Scenario time changes\n\n")
	for _, n := range rep.notes {
		b.WriteString(n + "\n\n")
	}
	fmt.Fprintf(&b, "Each action is judged on its fastest measured run, against its last %d runs on `main`: a change is a time more than %s outside their range. An action with fewer runs is judged against its last: a change is %g times slower or faster. An action whose time moved more than %s from one of those runs to the next %d times or more is too noisy to judge. The median and slowest run aren't judged.\n\n",
		rep.rule.runs, percent(rep.rule.margin), rep.rule.ratio, percent(rep.rule.jump), rep.rule.jumps)
	slow, fast := rep.changed(slower), rep.changed(faster)
	if len(slow)+len(fast) == 0 {
		b.WriteString("No action's time changed.\n\n")
		return b.String()
	}
	for _, s := range []struct {
		heading string
		rows    []row
	}{{"Slower", slow}, {"Faster", fast}} {
		if len(s.rows) == 0 {
			continue
		}
		fmt.Fprintf(&b, "### %s\n\n", s.heading)
		writeTable(&b, s.rows, rep.rule.runs, true)
	}
	return b.String()
}

// summary is the whole report, for a job summary: the changes, then every
// action, folded away.
func (rep *report) summary() string {
	var b strings.Builder
	b.WriteString(rep.changes())
	for _, platform := range platforms {
		var rows []row
		for _, r := range rep.rows {
			if r.Platform == platform {
				rows = append(rows, r)
			}
		}
		if len(rows) == 0 {
			continue
		}
		against := "with no runs on `main`"
		if last := rep.last[platform]; last != "" {
			against = "against `main` up to " + short(last)
		}
		if cpu := rep.cpu[platform]; cpu != "" {
			against = "on " + html.EscapeString(cpu) + ", " + against
		}
		fmt.Fprintf(&b, "<details>\n<summary>Every %s action, %s</summary>\n\n", title(platform), against)
		writeTable(&b, rows, rep.rule.runs, false)
		b.WriteString("</details>\n\n")
	}
	return b.String()
}

// comment is the pull request comment: the changes, or "" when there are
// none, as the comment is posted only then.
func (rep *report) comment() string {
	if len(rep.changed(slower))+len(rep.changed(faster)) == 0 {
		return ""
	}
	return commentMarker + "\n" + rep.changes()
}

// writeTable writes rows as a Markdown table, noting a range of fewer than
// runs times. A table of changes from both platforms names each row's; a
// table of one platform's every action marks the ratios of those that
// changed in bold, and of those too noisy to judge as noisy.
func writeTable(b *strings.Builder, rows []row, runs int, changes bool) {
	fmt.Fprintf(b, "| Action | `main` last (ms) | `main` range (ms) | Fastest now (ms) | Median now (ms) | Slowest now (ms) | Ratio |\n|-|-|-|-|-|-|-|\n")
	for _, r := range rows {
		action := "`" + r.Action + "`"
		if changes {
			action += " (" + title(r.Platform) + ")"
		}
		last, span, ratio := "-", "-", "new"
		if r.Runs > 0 {
			last = ms1(r.Last)
			span = ms1(r.Lo) + "-" + ms1(r.Hi)
			if r.Lo == r.Hi {
				span = ms1(r.Lo)
			}
			switch {
			case r.Runs == 1:
				span += " (1 run)"
			case r.Runs < runs:
				span += fmt.Sprintf(" (%d runs)", r.Runs)
			}
			ratio = fmt.Sprintf("%.2f", r.ratio())
			switch r.Verdict {
			case slower, faster:
				if !changes {
					ratio = "**" + ratio + "**"
				}
			case tooNoisy:
				ratio += ", noisy"
			}
		}
		fmt.Fprintf(b, "| %s | %s | %s | %s | %s | %s | %s |\n", action, last, span, ms1(r.Now), ms1(r.Median), ms1(r.Slowest), ratio)
	}
	b.WriteString("\n")
}

func ms1(v float64) string { return strconv.FormatFloat(v, 'f', 1, 64) }

// percent writes a ratio such as 0.05 or 1.2 as a percentage, to at most
// two places, so float rounding doesn't show.
func percent(v float64) string {
	return strconv.FormatFloat(math.Round(v*10000)/100, 'f', -1, 64) + "%"
}

// title is a platform's name as the report writes it.
func title(platform string) string {
	switch platform {
	case "linux":
		return "Linux"
	case "windows":
		return "Windows"
	}
	return platform
}

// runCompare writes the report of a run's times, judged against main's, as
// Markdown for a job summary and, when an action's time changed, for a pull
// request comment (#576). github-action-benchmark compares a run with the
// last only, and computes its alerts only when it comments or fails, which
// CI's comparison doesn't do (#390).
func runCompare(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	flags := flag.NewFlagSet("flarefs-bench compare", flag.ContinueOnError)
	flags.SetOutput(stderr)
	flags.Usage = func() {
		_, _ = fmt.Fprint(stderr, `Usage: flarefs-bench compare [flags] DATA.js RESULTS-DIR

Judges each action's fastest measured run in RESULTS-DIR's
scenarios-linux.json and scenarios-windows.json, either of which may be
missing, against main's times in github-action-benchmark's DATA.js. An action
changed when its time is more than -margin outside the range of its last
-runs times on main, or, with fewer, past -ratio of the last of them either
way. One whose time moved by more than -jump from one of those runs to the
next -jumps times or more is too noisy to judge. The report also shows each
action's median and slowest run. They aren't judged, so a slowdown in only
some of its runs isn't flagged. It's Markdown, and compare never fails for a
change.

`)
		flags.PrintDefaults()
	}
	r := rule{}
	var margin, ratio, jump, skip, summaryPath, commentPath string
	flags.IntVar(&r.runs, "runs", 10, "how many of main's latest runs to judge each action against")
	flags.StringVar(&margin, "margin", "5%", "how far outside their range a time must be to count as a change")
	flags.StringVar(&ratio, "ratio", "120%", "the ratio to main's last time an action with fewer runs must pass, either way")
	flags.StringVar(&jump, "jump", "10%", "how far an action's time must move from one of those runs to the next to count as a jump")
	flags.IntVar(&r.jumps, "jumps", 3, "how many jumps make an action too noisy to judge")
	flags.StringVar(&skip, "commit", "", "the run's commit, left out of main's history so a run isn't judged against itself")
	flags.StringVar(&summaryPath, "summary", "", "write the whole report here, in place of standard output")
	flags.StringVar(&commentPath, "comment", "", "write the pull request comment here, or an empty file when no time changed")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if r.runs < 1 {
		return errors.New("-runs must be at least 1")
	}
	var err error
	if r.margin, err = parseShare(margin); err != nil {
		return fmt.Errorf("-margin: %w", err)
	}
	if r.ratio, err = parsePercent(ratio); err != nil {
		return fmt.Errorf("-ratio: %w", err)
	}
	if r.jump, err = parseShare(jump); err != nil {
		return fmt.Errorf("-jump: %w", err)
	}
	if r.jumps < 1 {
		return errors.New("-jumps must be at least 1")
	}
	if flags.NArg() != 2 {
		return errors.New("compare takes a data.js and a results folder")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	b, err := os.ReadFile(flags.Arg(0))
	if err != nil {
		return fmt.Errorf("reading the history: %w", err)
	}
	h, err := parseHistory(b)
	if err != nil {
		return err
	}
	results, err := readResults(flags.Arg(1))
	if err != nil {
		return err
	}
	all, err := scenario.All()
	if err != nil {
		return err
	}
	rep := compare(h, results, all, r, skip)
	if commentPath != "" {
		if err := os.WriteFile(commentPath, []byte(rep.comment()), 0o644); err != nil {
			return fmt.Errorf("writing the comment: %w", err)
		}
	}
	if summaryPath == "" {
		_, err = io.WriteString(stdout, rep.summary())
		return err
	}
	if err := os.WriteFile(summaryPath, []byte(rep.summary()), 0o644); err != nil {
		return fmt.Errorf("writing the summary: %w", err)
	}
	return nil
}

// readResults reads each platform's results in dir, as the scenario jobs'
// artifacts name them, leaving out a platform with none.
func readResults(dir string) (map[string]*scenario.Results, error) {
	results := map[string]*scenario.Results{}
	for _, platform := range platforms {
		b, err := os.ReadFile(filepath.Join(dir, "scenarios-"+platform+".json"))
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("reading the %s results: %w", platform, err)
		}
		var res scenario.Results
		if err := json.Unmarshal(b, &res); err != nil {
			return nil, fmt.Errorf("reading the %s results: %w", platform, err)
		}
		results[platform] = &res
	}
	return results, nil
}

// parsePercent reads a ratio over 100%, such as 120%, as 1.2.
func parsePercent(s string) (float64, error) {
	v, err := strconv.ParseFloat(strings.TrimSuffix(s, "%"), 64)
	if err != nil || !strings.HasSuffix(s, "%") || v <= 100 {
		return 0, fmt.Errorf("%q isn't a percentage over 100%%, such as 120%%", s)
	}
	return v / 100, nil
}

// parseShare reads a share under 100%, such as 5%, as 0.05.
func parseShare(s string) (float64, error) {
	v, err := strconv.ParseFloat(strings.TrimSuffix(s, "%"), 64)
	if err != nil || !strings.HasSuffix(s, "%") || v < 0 || v >= 100 {
		return 0, fmt.Errorf("%q isn't a percentage from 0%% to under 100%%, such as 5%%", s)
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

// short is a commit ID as GitHub shows it.
func short(id string) string {
	return id[:min(len(id), 7)]
}
