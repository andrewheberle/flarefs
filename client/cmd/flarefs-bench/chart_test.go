package main

import (
	"bytes"
	"context"
	"encoding/xml"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func dated(commit string, date int64, pts ...point) entry {
	e := run1(commit, pts...)
	e.Date = date
	return e
}

func TestCollect(t *testing.T) {
	h := &history{Entries: map[string][]entry{
		"scenarios-linux": {
			dated("b", 2, ms("list-folder/list", 170)),
			dated("a", 1, ms("list-folder/list", 160), ms("read/read", 4300)),
			// A re-run of b: its latest counts.
			dated("b", 3, ms("list-folder/list", 175), ms("read/read", 4400)),
		},
		// The names bench-data had until #582 aren't read.
		"scenarios-linux-steady": {dated("c", 4, ms("read/read", 9999))},
		"scenarios-linux-noisy":  {dated("c", 4, ms("read/read", 9999))},
		"scenarios-windows":      {dated("a", 1, ms("list-folder/list", 220))},
	}}
	got := collect(h, "linux", []string{"list-folder/list", "read/read", "gone/gone"}, nil)
	want := []line{
		{Action: "list-folder/list", Values: []float64{160, 175}, Dates: []int64{1, 3}},
		{Action: "read/read", Values: []float64{4300, 4400}, Dates: []int64{1, 3}},
		{Action: "gone/gone"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("collect = %+v\nwant %+v", got, want)
	}
}

// merged is a run of the commit that merged pull request pr.
func merged(pr int, date int64, pts ...point) entry {
	e := dated(fmt.Sprintf("commit-%d", pr), date, pts...)
	e.Commit.Message = fmt.Sprintf("test: a change (#%d)\n\nIt follows (#99)", pr)
	return e
}

func TestCollectMarks(t *testing.T) {
	const a, b = "list-folder/list", "read/read"
	proxy, runner := setupChange{PR: 12, Label: "proxy"}, setupChange{PR: 14, Label: "runner"}
	tests := []struct {
		name    string
		runs    []entry
		changes []setupChange
		want    []mark
	}{
		{"a marked run", []entry{merged(11, 1, ms(a, 9)), merged(12, 2, ms(a, 5)), merged(13, 3, ms(a, 5))},
			[]setupChange{proxy}, []mark{{1, proxy, 1}}},
		{"no run of the commit", []entry{merged(11, 1, ms(a, 9)), merged(13, 3, ms(a, 5))},
			[]setupChange{proxy}, nil},
		{"named only in the message's body", []entry{merged(11, 1, ms(a, 9)), merged(13, 3, ms(a, 5))},
			[]setupChange{{PR: 99, Label: "body"}}, nil},
		{"two runs of the commit", []entry{merged(11, 1, ms(a, 9)), merged(12, 2, ms(a, 6)), merged(12, 3, ms(a, 5)), merged(13, 4, ms(a, 5))},
			[]setupChange{proxy}, []mark{{1, proxy, 1}}},
		{"the first run", []entry{merged(12, 1, ms(a, 5)), merged(13, 2, ms(a, 5))},
			[]setupChange{proxy}, []mark{{1, proxy, 0}}},
		{"numbered in date order, without the one that has no run", []entry{merged(11, 1, ms(a, 9)), merged(12, 2, ms(a, 5)), merged(14, 3, ms(a, 4))},
			[]setupChange{runner, {PR: 13, Label: "gone"}, proxy}, []mark{{1, proxy, 1}, {2, runner, 2}}},
		{"the action has no time in the marked run", []entry{merged(11, 1, ms(a, 9)), merged(12, 2, ms(b, 5)), merged(13, 3, ms(a, 5))},
			[]setupChange{proxy}, []mark{{1, proxy, 1}}},
		{"the action has no time since", []entry{merged(11, 1, ms(a, 9)), merged(12, 2, ms(b, 5))},
			[]setupChange{proxy}, []mark{{1, proxy, 1}}},
		{"the commit's re-run has no time for the action", []entry{merged(11, 1, ms(a, 9)), merged(12, 2, ms(a, 5)), merged(13, 3, ms(a, 5)), merged(12, 4, ms(b, 5))},
			[]setupChange{proxy}, []mark{{1, proxy, 1}}},
		{"the first of two marked commits has a later re-run", []entry{merged(11, 1, ms(a, 9)), merged(12, 2, ms(a, 5)), merged(14, 3, ms(a, 4)), merged(12, 4, ms(b, 5))},
			[]setupChange{proxy, runner}, []mark{{1, proxy, 1}, {2, runner, 2}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := &history{Entries: map[string][]entry{"scenarios-linux": tt.runs}}
			if got := collect(h, "linux", []string{a}, tt.changes)[0].Marks; !reflect.DeepEqual(got, tt.want) {
				t.Errorf("marks = %+v, want %+v", got, tt.want)
			}
			if got := collect(h, "windows", []string{a}, tt.changes)[0].Marks; got != nil {
				t.Errorf("marks on the platform with no runs = %+v", got)
			}
		})
	}
}

func TestChart(t *testing.T) {
	all := []line{
		{Action: "list-folder/list", Values: []float64{160, 175}, Dates: []int64{1797300000000, 1797500000000}},
		{Action: "a<b>/c&d", Values: []float64{4300}, Dates: []int64{1797400000000}},
		{Action: "gone/gone"},
	}
	svg := chart("linux", all)
	// It's well-formed XML, so the name was escaped.
	d := xml.NewDecoder(strings.NewReader(svg))
	for {
		if _, err := d.Token(); err != nil {
			if err.Error() != "EOF" {
				t.Fatalf("not well-formed: %v\n%s", err, svg)
			}
			break
		}
	}
	for _, want := range []string{
		"Scenario times on Linux",
		"15 Dec 2026 to 17 Dec 2026",
		"The fastest time of 3 actions in each run",
		">list-folder/list<", ">175 ms<", ">200 ms<", ">2 runs<",
		"a&lt;b&gt;/c&amp;d", ">4.3 s<", ">5.0 s<", ">1 runs<",
		">no times recorded<",
		"prefers-color-scheme:dark",
	} {
		if !strings.Contains(svg, want) {
			t.Errorf("the chart lacks %q", want)
		}
	}
	if !strings.Contains(chart("windows", nil), "Scenario times on Windows") {
		t.Error("no Windows title")
	}
	if c := caption([]line{{Action: "x"}}); c != "Fastest ms per run on main, lower is better" {
		t.Errorf("caption with no times = %q", c)
	}
}

// drawn is what a chart draws for its marks.
type drawn struct {
	height int
	// lines and numbers are each panel's, in the order drawn.
	lines   [][]float64
	numbers [][]number
	// texts are the ones outside the panels.
	texts []string
}

type number struct {
	x    float64
	text string
}

func readChart(t *testing.T, svg string) drawn {
	t.Helper()
	type el struct {
		Class string  `xml:"class,attr"`
		X     float64 `xml:"x,attr"`
		X1    float64 `xml:"x1,attr"`
		X2    float64 `xml:"x2,attr"`
		Text  string  `xml:",chardata"`
	}
	var doc struct {
		Height int  `xml:"height,attr"`
		Texts  []el `xml:"text"`
		Panels []struct {
			Lines []el `xml:"line"`
			Texts []el `xml:"text"`
		} `xml:"g"`
	}
	if err := xml.Unmarshal([]byte(svg), &doc); err != nil {
		t.Fatalf("not well-formed: %v\n%s", err, svg)
	}
	d := drawn{height: doc.Height}
	for _, e := range doc.Texts {
		d.texts = append(d.texts, e.Text)
	}
	for _, p := range doc.Panels {
		var lines []float64
		var numbers []number
		for _, e := range p.Lines {
			if e.Class == "k" {
				if e.X1 != e.X2 {
					t.Errorf("a mark isn't vertical: %+v", e)
				}
				lines = append(lines, e.X1)
			}
		}
		for _, e := range p.Texts {
			if e.Class == "n" {
				numbers = append(numbers, number{e.X, e.Text})
			}
		}
		d.lines, d.numbers = append(d.lines, lines), append(d.numbers, numbers)
	}
	return d
}

// The plot of a panel runs from x 6 to 190.
func TestChartMarks(t *testing.T) {
	proxy := setupChange{PR: 12, Label: "proxy's cost"}
	runner := setupChange{PR: 14, Label: "a <new> runner & \"disk\""}
	times := func(n int, marks ...mark) line {
		l := line{Action: "a/b", Marks: marks}
		for i := range n {
			l.Values, l.Dates = append(l.Values, 100), append(l.Dates, 1797300000000+int64(i))
		}
		return l
	}
	unmarked := readChart(t, chart("linux", []line{times(5)})).height
	if svg := chart("linux", []line{times(5, mark{1, proxy, 2})}); !strings.Contains(svg, ".k{stroke:var(--muted);stroke-width:1;stroke-dasharray:3 3}") {
		t.Errorf("the marks aren't dashed: %s", svg)
	}
	tests := []struct {
		name  string
		lines []line
		want  [][]float64
		texts []string
	}{
		{"between the run before and the marked run, in every panel",
			[]line{times(5, mark{1, proxy, 2}), times(3, mark{1, proxy, 1}), {Action: "gone/gone"}},
			[][]float64{{75}, {52}, nil},
			[]string{"1: test setup changed, not FlareFS: proxy's cost (#12)"}},
		{"on the first run", []line{times(5, mark{1, proxy, 0})}, [][]float64{{6}},
			[]string{"1: test setup changed, not FlareFS: proxy's cost (#12)"}},
		{"on the only run", []line{times(1, mark{1, proxy, 0})}, [][]float64{{6}},
			[]string{"1: test setup changed, not FlareFS: proxy's cost (#12)"}},
		{"after the last run", []line{times(5, mark{1, proxy, 5})}, [][]float64{{190}},
			[]string{"1: test setup changed, not FlareFS: proxy's cost (#12)"}},
		{"two, one with characters to escape", []line{times(5, mark{1, proxy, 1}, mark{2, runner, 4})}, [][]float64{{29, 167}},
			[]string{"1: test setup changed, not FlareFS: proxy's cost (#12)", `2: test setup changed, not FlareFS: a <new> runner & "disk" (#14)`}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d := readChart(t, chart("linux", tt.lines))
			if !reflect.DeepEqual(d.lines, tt.want) {
				t.Errorf("lines at %v, want %v", d.lines, tt.want)
			}
			for i, numbers := range d.numbers {
				if len(numbers) != len(tt.want[i]) {
					t.Fatalf("panel %d numbers its marks %v, want %d numbers", i, numbers, len(tt.want[i]))
				}
				for j, n := range numbers {
					if n.text != fmt.Sprint(j+1) || n.x != tt.want[i][j] {
						t.Errorf("panel %d has number %q at %v, want %d at %v", i, n.text, n.x, j+1, tt.want[i][j])
					}
				}
			}
			// The heading and the caption come first.
			if got := d.texts[2:]; !reflect.DeepEqual(got, tt.texts) {
				t.Errorf("explanations = %q, want %q", got, tt.texts)
			}
			if d.height < unmarked+14*len(tt.texts) {
				t.Errorf("height = %d, too little for %d explanations under %d", d.height, len(tt.texts), unmarked)
			}
		})
	}
}

// TestChartMarksClose checks that the numbers of marks a few pixels apart
// don't overlap, and stay within the plot. A digit is about 6 px wide.
func TestChartMarksClose(t *testing.T) {
	const runs = 1000
	for _, first := range []int{0, 500, runs - 2} {
		t.Run(fmt.Sprint(first), func(t *testing.T) {
			l := line{Action: "a/b", Values: make([]float64, runs), Dates: make([]int64, runs)}
			for i, n := range []int{9, 10} {
				l.Marks = append(l.Marks, mark{n, setupChange{PR: n, Label: "x"}, first + i})
			}
			d := readChart(t, chart("linux", []line{l}))
			if gap := d.lines[0][1] - d.lines[0][0]; gap > 1 {
				t.Fatalf("the marks are %v px apart, so this tests nothing", gap)
			}
			nine, ten := d.numbers[0][0], d.numbers[0][1]
			if nine.text != "9" || ten.text != "10" {
				t.Fatalf("numbers = %v", d.numbers[0])
			}
			if ten.x-nine.x < 3+6+2 {
				t.Errorf("9 at %v and 10 at %v overlap", nine.x, ten.x)
			}
			if nine.x < 6 || ten.x > 190 {
				t.Errorf("9 at %v or 10 at %v is outside the plot", nine.x, ten.x)
			}
		})
	}
}

// TestChartWithoutMarks checks that a chart with none is drawn as it was
// before there were any: that code wrote the file, and only its wording has
// changed since (#880).
func TestChartWithoutMarks(t *testing.T) {
	got := chart("linux", []line{
		{Action: "list-folder/list", Values: []float64{160, 175}, Dates: []int64{1797300000000, 1797500000000}},
		{Action: "read/read", Values: []float64{4300}, Dates: []int64{1797400000000}},
		{Action: "gone/gone"},
		{Action: "save/save", Values: []float64{90, 80, 85}, Dates: []int64{1797300000000, 1797400000000, 1797500000000}},
	})
	want, err := os.ReadFile(filepath.Join("testdata", "chart", "no-marks.svg"))
	if err != nil {
		t.Fatal(err)
	}
	// Git on Windows may check the file out with CRLF line endings.
	if w := strings.ReplaceAll(string(want), "\r\n", "\n"); got != w {
		t.Errorf("chart = %s\nwant %s", got, w)
	}
}

// TestSetupChanges checks the list itself. An explanation is one line of
// 11 px text across a chart 780 px wide, which holds about 120 characters.
func TestSetupChanges(t *testing.T) {
	seen := map[int]bool{}
	for _, c := range setupChanges {
		if c.PR <= 0 || c.Label == "" || seen[c.PR] {
			t.Errorf("%+v needs a label and a pull request of its own", c)
		}
		seen[c.PR] = true
		if e := c.explanation(10); len(e) > 120 {
			t.Errorf("%q is %d characters, too long for the chart", e, len(e))
		}
	}
	if !seen[521] {
		t.Error("the list lacks #521")
	}
}

func TestNiceMax(t *testing.T) {
	for v, want := range map[float64]float64{0: 1, 0.3: 0.5, 5: 5, 55: 100, 163: 200, 220: 500, 4344: 5000, 5100: 10000, 1000: 1000} {
		if got := niceMax(v); got != want {
			t.Errorf("niceMax(%v) = %v, want %v", v, got, want)
		}
	}
}

func TestLabel(t *testing.T) {
	for v, want := range map[float64]string{5: "5 ms", 163.4: "163 ms", 1125: "1.1 s", 10000: "10 s"} {
		if got := label(v); got != want {
			t.Errorf("label(%v) = %q, want %q", v, got, want)
		}
	}
}

func TestRunChart(t *testing.T) {
	dir := t.TempDir()
	data := filepath.Join(dir, "data.js")
	js := `window.BENCHMARK_DATA = {"entries": {"scenarios-linux": [
  {"commit": {"id": "a"}, "date": 1797300000000, "benches": [{"name": "list-folder/list", "unit": "ms", "value": 170, "range": "p90 +3.2", "extra": "9 runs, warm cache"}]},
  {"commit": {"id": "b", "message": "test(client): recalibrate (#521)\n\nWhy."}, "date": 1797400000000, "benches": [{"name": "list-folder/list", "unit": "ms", "value": 164}]}
]}}`
	if err := os.WriteFile(data, []byte(js), 0o644); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(dir, "linux.svg")
	var stdout, stderr bytes.Buffer
	if err := run(t.Context(), []string{"chart", "-platform", "linux", "-actions", "list-folder/list,gone/gone", "-o", out, data}, &stdout, &stderr); err != nil {
		t.Fatalf("chart = %v\n%s", err, stderr.String())
	}
	b, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), ">164 ms<") || !strings.Contains(string(b), ">no times recorded<") {
		t.Errorf("chart = %s", b)
	}
	if want := "1: test setup changed, not FlareFS: proxy's upload cost cut to match new measurements (#521)"; !strings.Contains(string(b), want) {
		t.Errorf("the chart lacks %q: %s", want, b)
	}
	stdout.Reset()
	if err := run(t.Context(), []string{"chart", "-platform", "windows", "-actions", "list-folder/list", data}, &stdout, &stderr); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(stdout.String(), ">no times recorded<") {
		t.Errorf("windows = %s", stdout.String())
	}
}

func TestRunChartRefuses(t *testing.T) {
	data := filepath.Join(t.TempDir(), "data.js")
	if err := os.WriteFile(data, []byte("nothing"), 0o644); err != nil {
		t.Fatal(err)
	}
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	tests := []struct {
		name string
		ctx  context.Context
		args []string
		want string
	}{
		{"no platform", t.Context(), []string{"-actions", "a/b", data}, "-platform must be linux or windows"},
		{"bad platform", t.Context(), []string{"-platform", "darwin", "-actions", "a/b", data}, "-platform must be linux or windows"},
		{"no actions", t.Context(), []string{"-platform", "linux", data}, "-actions needs"},
		{"empty action", t.Context(), []string{"-platform", "linux", "-actions", "a/b,", data}, "-actions needs"},
		{"no file", t.Context(), []string{"-platform", "linux", "-actions", "a/b"}, "one data.js"},
		{"missing file", t.Context(), []string{"-platform", "linux", "-actions", "a/b", filepath.Join(t.TempDir(), "none.js")}, "reading the history"},
		{"no data", t.Context(), []string{"-platform", "linux", "-actions", "a/b", data}, "no data in it"},
		{"cancelled", cancelled, []string{"-platform", "linux", "-actions", "a/b", data}, "context canceled"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			err := run(tt.ctx, append([]string{"chart"}, tt.args...), &stdout, &stderr)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("err = %v, want %q", err, tt.want)
			}
		})
	}
}
