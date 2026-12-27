package main

import (
	"cmp"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"
)

// The chart's layout, in pixels: panels of panelW by panelH, cols to a
// row, under a header of headerH.
const (
	cols    = 3
	panelW  = 260
	panelH  = 132
	headerH = 52
	padL    = 12
	padR    = 64
	plotTop = 40
	plotBot = 18
	// noteH is the height of an explanation of a mark, under the panels.
	noteH = 16
)

// line is one action's times, oldest first.
type line struct {
	Action string
	Values []float64
	Dates  []int64
	Marks  []mark
}

// mark is where a change to the test setup shows on a line.
type mark struct {
	// N is the change's number on the chart, from 1 for the oldest.
	N      int
	Change setupChange
	// At is the first of the line's values from the change on, or how many
	// it has when there are none since.
	At int
}

// runChart writes an SVG of a platform's headline actions over time, from
// github-action-benchmark's data.js, for the README (#470).
func runChart(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("flarefs-bench chart", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() {
		_, _ = fmt.Fprint(stderr, `Usage: flarefs-bench chart -platform linux|windows -actions A,B,... [flags] DATA.js

Writes an SVG of the fastest time of each action, as SCENARIO/ACTION, in every
run recorded for the platform in github-action-benchmark's data.js, one
panel per action. An action with no times recorded gets an empty panel.

`)
		fs.PrintDefaults()
	}
	var platform, actions, out string
	fs.StringVar(&platform, "platform", "", "linux or windows (required)")
	fs.StringVar(&actions, "actions", "", "the actions to chart, as SCENARIO/ACTION separated by commas (required)")
	fs.StringVar(&out, "o", "", "the SVG to write, in place of standard output")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if platform != "linux" && platform != "windows" {
		return errors.New("-platform must be linux or windows")
	}
	want := strings.Split(actions, ",")
	if actions == "" || slices.Contains(want, "") {
		return errors.New("-actions needs one or more SCENARIO/ACTION, separated by commas")
	}
	if fs.NArg() != 1 {
		return errors.New("chart takes one data.js")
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
	svg := chart(platform, collect(h, platform, want, setupChanges))
	if err := ctx.Err(); err != nil {
		return err
	}
	if out == "" {
		_, err = io.WriteString(stdout, svg)
		return err
	}
	if err := os.WriteFile(out, []byte(svg), 0o644); err != nil {
		return fmt.Errorf("writing the chart: %w", err)
	}
	return nil
}

// collect returns each wanted action's times on platform, in date order.
// A run recorded twice for one commit counts once, its latest. Each line
// with times is marked with those of the changes that have a recorded run,
// even where the action has no time in that run.
func collect(h *history, platform string, want []string, changes []setupChange) []line {
	marked := markedRuns(h.Entries[seriesName(platform)], changes)
	all := make([]line, len(want))
	for i, a := range want {
		all[i].Action = a
		type pt struct {
			date int64
			v    float64
		}
		byCommit := map[string]pt{}
		for _, e := range h.Entries[seriesName(platform)] {
			for _, p := range e.Benches {
				if p.Name == a {
					if old, ok := byCommit[e.Commit.ID]; !ok || e.Date >= old.date {
						byCommit[e.Commit.ID] = pt{e.Date, p.Value}
					}
				}
			}
		}
		pts := make([]pt, 0, len(byCommit))
		for _, p := range byCommit {
			pts = append(pts, p)
		}
		slices.SortFunc(pts, func(x, y pt) int { return int(x.date - y.date) })
		for _, p := range pts {
			all[i].Values = append(all[i].Values, p.v)
			all[i].Dates = append(all[i].Dates, p.date)
		}
		if len(pts) == 0 {
			continue
		}
		for n, r := range marked {
			at, _ := slices.BinarySearch(all[i].Dates, r.date)
			all[i].Marks = append(all[i].Marks, mark{N: n + 1, Change: r.change, At: at})
		}
	}
	return all
}

// markedRun is the first recorded run with a change in it.
type markedRun struct {
	change setupChange
	date   int64
}

// markedRuns returns the run of each change that has one in runs, oldest
// first.
func markedRuns(runs []entry, changes []setupChange) []markedRun {
	var marked []markedRun
	for _, c := range changes {
		found := false
		r := markedRun{change: c}
		for _, e := range runs {
			if c.madeBy(e.Commit.Message) && (!found || e.Date < r.date) {
				found, r.date = true, e.Date
			}
		}
		if found {
			marked = append(marked, r)
		}
	}
	slices.SortFunc(marked, func(x, y markedRun) int { return cmp.Compare(x.date, y.date) })
	return marked
}

// chart draws the series as small multiples, each on its own scale from
// zero, as their times differ a hundredfold. Its colours follow the
// viewer's light or dark scheme. Changes to the test setup are marked by
// number in every panel, and explained once under them.
func chart(platform string, all []line) string {
	rows := (len(all) + cols - 1) / cols
	w, ht := cols*panelW, headerH+rows*panelH+8
	notesY := ht
	// Every line with times has the same marks.
	var marks []mark
	for _, s := range all {
		if len(s.Marks) > 0 {
			marks = s.Marks
			ht += len(marks)*noteH + 4
			break
		}
	}
	var b strings.Builder
	fmt.Fprintf(&b, `<svg xmlns="http://www.w3.org/2000/svg" width="%d" height="%d" viewBox="0 0 %d %d" role="img" aria-labelledby="t d">`+"\n", w, ht, w, ht)
	title := map[string]string{"linux": "Linux", "windows": "Windows"}[platform]
	fmt.Fprintf(&b, "<title id=\"t\">FlareFS scenario times on %s</title>\n", title)
	fmt.Fprintf(&b, "<desc id=\"d\">The fastest time of %d actions in each run of the scenario suite on main. Lower is better.</desc>\n", len(all))
	b.WriteString(`<style>
svg{--surface:#ffffff;--text:#191919;--muted:#666666;--grid:#e5e5e5;--line:#257de0}
@media (prefers-color-scheme:dark){svg{--surface:#191919;--text:#efefef;--muted:#9c9c9c;--grid:#383838;--line:#338ced}}
text{font-family:-apple-system,BlinkMacSystemFont,"Segoe UI",Helvetica,Arial,sans-serif;fill:var(--text)}
.m{fill:var(--muted);font-size:11px}.h{font-size:15px;font-weight:600}.a{font-size:12px;font-weight:600}.v{font-size:12px}
.g{stroke:var(--grid);stroke-width:1}.l{fill:none;stroke:var(--line);stroke-width:2;stroke-linejoin:round;stroke-linecap:round}.p{fill:var(--line);stroke:var(--surface);stroke-width:2}
`)
	if len(marks) > 0 {
		b.WriteString(`.k{stroke:var(--muted);stroke-width:1;stroke-dasharray:3 3}.n{fill:var(--muted);font-size:11px;text-anchor:middle}
`)
	}
	b.WriteString(`</style>
<rect width="100%" height="100%" rx="6" fill="var(--surface)"/>
`)
	fmt.Fprintf(&b, "<text class=\"h\" x=\"%d\" y=\"22\">Scenario times on %s</text>\n", padL, title)
	fmt.Fprintf(&b, "<text class=\"m\" x=\"%d\" y=\"40\">%s</text>\n", padL, esc(caption(all)))
	for i, s := range all {
		panel(&b, padL/2+(i%cols)*panelW, headerH+(i/cols)*panelH, s)
	}
	for i, m := range marks {
		fmt.Fprintf(&b, "<text class=\"m\" x=\"%d\" y=\"%d\">%s</text>\n", padL, notesY+i*noteH+8, esc(m.Change.explanation(m.N)))
	}
	b.WriteString("</svg>\n")
	return b.String()
}

// caption says what the panels show, and over which dates.
func caption(all []line) string {
	var first, last int64
	for _, s := range all {
		if len(s.Dates) == 0 {
			continue
		}
		if first == 0 || s.Dates[0] < first {
			first = s.Dates[0]
		}
		last = max(last, s.Dates[len(s.Dates)-1])
	}
	const what = "Fastest ms per run on main, lower is better"
	if first == 0 {
		return what
	}
	day := func(ms int64) string { return time.UnixMilli(ms).UTC().Format("2 Jan 2006") }
	return fmt.Sprintf("%s, %s to %s", what, day(first), day(last))
}

// panel draws one action at x, y.
func panel(b *strings.Builder, x, y int, s line) {
	fmt.Fprintf(b, "<g transform=\"translate(%d %d)\">\n", x, y)
	fmt.Fprintf(b, "<text class=\"a\" x=\"%d\" y=\"16\">%s</text>\n", padL/2, esc(s.Action))
	plotW, plotH := float64(panelW-padL-padR), float64(panelH-plotTop-plotBot)
	x0, y0 := float64(padL/2), float64(plotTop)
	base := y0 + plotH
	fmt.Fprintf(b, "<line class=\"g\" x1=\"%.1f\" y1=\"%.1f\" x2=\"%.1f\" y2=\"%.1f\"/>\n", x0, base, x0+plotW, base)
	if len(s.Values) == 0 {
		fmt.Fprintf(b, "<text class=\"m\" x=\"%.1f\" y=\"%.1f\">no times recorded</text>\n</g>\n", x0, y0+plotH/2)
		return
	}
	top := niceMax(slices.Max(s.Values))
	fmt.Fprintf(b, "<line class=\"g\" x1=\"%.1f\" y1=\"%.1f\" x2=\"%.1f\" y2=\"%.1f\"/>\n", x0, y0, x0+plotW, y0)
	fmt.Fprintf(b, "<text class=\"m\" x=\"%.1f\" y=\"%.1f\">%s</text>\n", x0+plotW+6, y0+4, label(top))
	fmt.Fprintf(b, "<text class=\"m\" x=\"%.1f\" y=\"%.1f\">0</text>\n", x0+plotW+6, base+4)
	px := func(i int) float64 {
		if len(s.Values) == 1 {
			return x0 + plotW
		}
		return x0 + plotW*float64(i)/float64(len(s.Values)-1)
	}
	py := func(v float64) float64 { return base - plotH*v/top }
	// A mark is halfway between the run before it and the marked one, or at
	// the plot's edge when there's no run on one side.
	at := make([]float64, len(s.Marks))
	for i, m := range s.Marks {
		switch m.At {
		case 0:
			at[i] = x0
		case len(s.Values):
			at[i] = x0 + plotW
		default:
			at[i] = (px(m.At-1) + px(m.At)) / 2
		}
		fmt.Fprintf(b, "<line class=\"k\" x1=\"%.1f\" y1=\"%.1f\" x2=\"%.1f\" y2=\"%.1f\"/>\n", at[i], y0, at[i], base)
	}
	for i, x := range spread(s.Marks, at, x0+plotW) {
		fmt.Fprintf(b, "<text class=\"n\" x=\"%.1f\" y=\"%.1f\">%d</text>\n", x, y0-4, s.Marks[i].N)
	}
	var path strings.Builder
	for i, v := range s.Values {
		cmd := "L"
		if i == 0 {
			cmd = "M"
		}
		fmt.Fprintf(&path, "%s%.1f %.1f", cmd, px(i), py(v))
	}
	fmt.Fprintf(b, "<path class=\"l\" d=\"%s\"/>\n", path.String())
	n := len(s.Values) - 1
	fmt.Fprintf(b, "<circle class=\"p\" cx=\"%.1f\" cy=\"%.1f\" r=\"4\"/>\n", px(n), py(s.Values[n]))
	fmt.Fprintf(b, "<text class=\"v\" x=\"%d\" y=\"16\" text-anchor=\"end\">%s</text>\n", panelW-padL, label(s.Values[n]))
	fmt.Fprintf(b, "<text class=\"m\" x=\"%.1f\" y=\"%.1f\">%d runs</text>\n", x0, base+14, len(s.Values))
	b.WriteString("</g>\n")
}

// spread returns where to centre the marks' numbers: over their lines, at,
// or moved apart where they would overlap, and no further right than end.
func spread(marks []mark, at []float64, end float64) []float64 {
	// gap is the least distance between the centres of number i and the
	// one before it, at 7 px a digit and 3 px between them.
	gap := func(i int) float64 {
		return 3 + 3.5*float64(len(strconv.Itoa(marks[i-1].N))+len(strconv.Itoa(marks[i].N)))
	}
	xs := slices.Clone(at)
	for i := 1; i < len(xs); i++ {
		xs[i] = max(xs[i], xs[i-1]+gap(i))
	}
	for i := len(xs) - 1; i >= 0; i-- {
		xs[i] = min(xs[i], end)
		if i < len(xs)-1 {
			xs[i] = min(xs[i], xs[i+1]-gap(i+1))
		}
	}
	return xs
}

// niceMax rounds v up to 1, 2 or 5 times a power of ten, for the top of a
// panel's scale.
func niceMax(v float64) float64 {
	if v <= 0 {
		return 1
	}
	p := 1.0
	for p*10 <= v {
		p *= 10
	}
	for p > v {
		p /= 10
	}
	for _, m := range []float64{1, 2, 5, 10} {
		if m*p >= v {
			return m * p
		}
	}
	return 10 * p
}

// label is a time for a label: whole milliseconds, or seconds from 10 s.
func label(v float64) string {
	if v >= 10000 {
		return fmt.Sprintf("%.0f s", v/1000)
	}
	if v >= 1000 {
		return fmt.Sprintf("%.1f s", v/1000)
	}
	return fmt.Sprintf("%.0f ms", v)
}

// esc escapes text for SVG.
func esc(s string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;").Replace(s)
}
