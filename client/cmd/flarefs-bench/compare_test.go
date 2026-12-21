package main

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/andrewheberle/flarefs/client/internal/scenario"
)

var update = flag.Bool("update", false, "write testdata/compare's golden files from the code")

func run1(commit string, pts ...point) entry {
	var e entry
	e.Commit.ID = commit
	e.Benches = pts
	return e
}

func ms(name string, v float64) point { return point{Name: name, Unit: "ms", Value: v} }

// ci is the rule CI judges with.
var ci = rule{runs: 10, margin: 0.05, steady: 1.2, noisy: 2}

func TestJudge(t *testing.T) {
	// main's last 10 times range from 90 to 110 ms, so a change is over
	// 115.5 ms or under 85.5 ms.
	ten := []float64{100, 90, 95, 100, 105, 110, 100, 100, 100, 104}
	// word-open-save-close/open on main up to ac13503, the base of #571,
	// which cut it to 365.6 ms.
	word := []float64{415.8, 430, 436.6, 418.8, 435.5, 432, 432.1, 433.9, 424.5, 433.5}
	tests := []struct {
		name  string
		now   float64
		past  []float64
		noisy bool
		want  row
	}{
		{"inside the range", 100, ten, false, row{Now: 100, Last: 104, Lo: 90, Hi: 110, Runs: 10}},
		{"inside the margin above", 115.4, ten, false, row{Now: 115.4, Last: 104, Lo: 90, Hi: 110, Runs: 10}},
		{"past the margin above", 115.6, ten, false, row{Now: 115.6, Last: 104, Lo: 90, Hi: 110, Runs: 10, Verdict: slower}},
		{"inside the margin below", 85.6, ten, false, row{Now: 85.6, Last: 104, Lo: 90, Hi: 110, Runs: 10}},
		{"past the margin below", 85.4, ten, false, row{Now: 85.4, Last: 104, Lo: 90, Hi: 110, Runs: 10, Verdict: faster}},
		// The 50 ms is the 11th time back, so it's left out of the range.
		{"only the last runs count", 60, append([]float64{50}, ten...), false, row{Now: 60, Last: 104, Lo: 90, Hi: 110, Runs: 10, Verdict: faster}},
		// A noisy action's range is judged the same way.
		{"noisy, past the margin", 116, ten, true, row{Now: 116, Last: 104, Lo: 90, Hi: 110, Runs: 10, Verdict: slower}},
		{"#571's Word open", 365.6, word, false, row{Now: 365.6, Last: 433.5, Lo: 415.8, Hi: 436.6, Runs: 10, Verdict: faster}},
		// With fewer runs, the ratio to the last: 120% either way.
		{"fewer runs, under 120%", 119, []float64{90, 100}, false, row{Now: 119, Last: 100, Lo: 90, Hi: 100, Runs: 2}},
		{"fewer runs, past 120%", 121, []float64{90, 100}, false, row{Now: 121, Last: 100, Lo: 90, Hi: 100, Runs: 2, Verdict: slower}},
		{"fewer runs, over 1/120%", 84, []float64{90, 100}, false, row{Now: 84, Last: 100, Lo: 90, Hi: 100, Runs: 2}},
		{"fewer runs, under 1/120%", 83, []float64{90, 100}, false, row{Now: 83, Last: 100, Lo: 90, Hi: 100, Runs: 2, Verdict: faster}},
		// Or 200% for a noisy action.
		{"fewer runs, noisy, under 200%", 199, []float64{100}, true, row{Now: 199, Last: 100, Lo: 100, Hi: 100, Runs: 1}},
		{"fewer runs, noisy, past 200%", 201, []float64{100}, true, row{Now: 201, Last: 100, Lo: 100, Hi: 100, Runs: 1, Verdict: slower}},
		{"fewer runs, noisy, under 1/200%", 49, []float64{100}, true, row{Now: 49, Last: 100, Lo: 100, Hi: 100, Runs: 1, Verdict: faster}},
		{"new", 100, nil, false, row{Now: 100, Verdict: fresh}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := ci.judge(tt.now, tt.past, tt.noisy); got != tt.want {
				t.Errorf("judge = %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestPastTimes(t *testing.T) {
	h := &history{Entries: map[string][]entry{
		"scenarios-linux-steady": {
			dated("a", 1, ms("x", 100), ms("y", 10)),
			dated("b", 2, ms("x", 110)),
			// Recorded again later: the later time counts, once.
			dated("b", 4, ms("x", 115)),
			dated("pr", 9, ms("x", 999)),
		},
		// An action that changed set keeps its history.
		"scenarios-linux-noisy":    {dated("c", 3, ms("x", 120))},
		"scenarios-windows-steady": {dated("d", 5, ms("x", 500))},
	}}
	got, last := pastTimes(h, "linux", "pr")
	want := map[string][]float64{"x": {100, 120, 115}, "y": {10}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("times = %v, want %v", got, want)
	}
	if last != "b" {
		t.Errorf("last = %q, want b", last)
	}
	if got, last := pastTimes(h, "linux", ""); got["x"][len(got["x"])-1] != 999 || last != "pr" {
		t.Errorf("without a commit left out: %v, last %q", got, last)
	}
}

// testScenarios are the scenarios of the report's fixtures: read/read is
// noisy, and gone runs on Linux only.
var testScenarios = []*scenario.Scenario{
	{Name: "save", Platforms: []string{"linux", "windows"}, Actions: []scenario.Action{{Name: "save"}, {Name: "look"}}},
	{Name: "read", Platforms: []string{"linux", "windows"}, Actions: []scenario.Action{{Name: "read", Noisy: true}}},
	{Name: "gone", Platforms: []string{"linux"}, Actions: []scenario.Action{{Name: "gone"}}},
}

// testHistory is main's 10 runs, a to j, for both platforms. save/save is
// 100 to 110 ms on Linux, and save/look a steady 5 ms (the floor).
// read/read has two runs on Linux and none on Windows.
func testHistory() *history {
	h := &history{Entries: map[string][]entry{}}
	for i, c := range "abcdefghij" {
		commit := strings.Repeat(string(c), 40)
		date := int64(i + 1)
		h.Entries["scenarios-linux-steady"] = append(h.Entries["scenarios-linux-steady"],
			dated(commit, date, ms("save/save", 100+float64(i)+float64(i%2)), ms("save/look", 5)))
		h.Entries["scenarios-windows-steady"] = append(h.Entries["scenarios-windows-steady"],
			dated(commit, date, ms("save/save", 300+float64(i)), ms("save/look", 5)))
		if i >= 8 {
			h.Entries["scenarios-linux-noisy"] = append(h.Entries["scenarios-linux-noisy"], dated(commit, date, ms("read/read", 4000)))
		}
	}
	return h
}

func results(platform string, save, look, read float64, extra ...*scenario.Result) *scenario.Results {
	res := &scenario.Results{Platform: platform, Scenarios: []*scenario.Result{
		{Scenario: "save", Cache: "warm", Runs: 9, Actions: []scenario.ActionResult{{Name: "save", MedianMS: save}, {Name: "look", MedianMS: look}}},
		{Scenario: "read", Cache: "cold", Runs: 3, Actions: []scenario.ActionResult{{Name: "read", MedianMS: read}}},
	}}
	res.Scenarios = append(res.Scenarios, extra...)
	return res
}

func TestCompare(t *testing.T) {
	gone := &scenario.Result{Scenario: "gone", Cache: "warm", Runs: 9, Actions: []scenario.ActionResult{{Name: "gone", MedianMS: 50}}}
	tests := []struct {
		name    string
		results map[string]*scenario.Results
		// want are the rows' platform/action and verdict, in order.
		want  []string
		notes []string
	}{
		{"no change",
			map[string]*scenario.Results{"linux": results("linux", 105, 0.3, 4100, gone), "windows": results("windows", 305, 0.3, 4100)},
			[]string{"linux save/save 0", "linux save/look 0", "linux gone/gone 3", "linux read/read 0", "windows save/save 0", "windows save/look 0", "windows read/read 3"},
			nil},
		{"both ways",
			map[string]*scenario.Results{"linux": results("linux", 120, 60, 1900, gone), "windows": results("windows", 280, 5, 4100)},
			[]string{"linux save/save 1", "linux save/look 1", "linux gone/gone 3", "linux read/read 2", "windows save/save 2", "windows save/look 0", "windows read/read 3"},
			nil},
		{"partial and missing",
			map[string]*scenario.Results{"linux": results("linux", 105, 5, 4000)},
			[]string{"linux save/save 0", "linux save/look 0", "linux read/read 0"},
			[]string{"**Partial Linux results:** no times for gone", "**No Windows scenario results:**"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rep := compare(testHistory(), tt.results, testScenarios, ci, "")
			var got []string
			for _, r := range rep.rows {
				got = append(got, r.Platform+" "+r.Action+" "+string(rune('0'+r.Verdict)))
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("rows = %q, want %q", got, tt.want)
			}
			if len(rep.notes) != len(tt.notes) {
				t.Fatalf("notes = %q, want %d", rep.notes, len(tt.notes))
			}
			for i, n := range tt.notes {
				if !strings.HasPrefix(rep.notes[i], n) {
					t.Errorf("note %d = %q, want it to start %q", i, rep.notes[i], n)
				}
			}
		})
	}
}

// The run being judged is left out of main's history, as when main's
// record job judges a commit that's already recorded.
func TestCompareLeavesOutItsCommit(t *testing.T) {
	h := testHistory()
	j := strings.Repeat("j", 40)
	h.Entries["scenarios-linux-steady"][9] = dated(j, 10, ms("save/save", 200), ms("save/look", 5))
	rep := compare(h, map[string]*scenario.Results{"linux": results("linux", 200, 5, 4000)}, testScenarios, ci, j)
	if r := rep.rows[0]; r.Runs != 9 || r.Last == 200 || r.Verdict != slower {
		t.Errorf("save/save = %+v: want it judged against the 9 runs before j's", r)
	}
	if rep.last["linux"] != strings.Repeat("i", 40) {
		t.Errorf("last = %q, want i's", rep.last["linux"])
	}
}

func TestChangedOrder(t *testing.T) {
	rep := &report{rows: []row{
		{Platform: "linux", Action: "a", Now: 120, Last: 100, Verdict: slower},
		{Platform: "linux", Action: "b", Now: 50, Last: 100, Verdict: faster},
		{Platform: "windows", Action: "c", Now: 300, Last: 100, Verdict: slower},
		{Platform: "linux", Action: "d", Now: 80, Last: 100, Verdict: faster},
		{Platform: "linux", Action: "e", Now: 100, Last: 100},
		{Platform: "windows", Action: "a", Now: 120, Last: 100, Verdict: slower},
	}}
	names := func(rows []row) []string {
		var s []string
		for _, r := range rows {
			s = append(s, r.Platform+"/"+r.Action)
		}
		return s
	}
	// The biggest change first; a tie by platform, then action.
	if got, want := names(rep.changed(slower)), []string{"windows/c", "linux/a", "windows/a"}; !reflect.DeepEqual(got, want) {
		t.Errorf("slower = %q, want %q", got, want)
	}
	if got, want := names(rep.changed(faster)), []string{"linux/b", "linux/d"}; !reflect.DeepEqual(got, want) {
		t.Errorf("faster = %q, want %q", got, want)
	}
}

// TestReportMarkdown checks the summary and the comment against
// testdata/compare. go test -run TestReportMarkdown -update rewrites them.
func TestReportMarkdown(t *testing.T) {
	gone := &scenario.Result{Scenario: "gone", Cache: "warm", Runs: 9, Actions: []scenario.ActionResult{{Name: "gone", MedianMS: 50}}}
	tests := []struct {
		name    string
		results map[string]*scenario.Results
	}{
		{"changes", map[string]*scenario.Results{"linux": results("linux", 120, 60, 1900, gone), "windows": results("windows", 280, 5, 4100)}},
		{"no-change", map[string]*scenario.Results{"linux": results("linux", 105, 0.3, 4100, gone), "windows": results("windows", 305, 0.3, 4100)}},
		{"partial", map[string]*scenario.Results{"linux": results("linux", 200, 5, 4000)}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rep := compare(testHistory(), tt.results, testScenarios, ci, "")
			golden(t, tt.name+"-summary.md", rep.summary())
			golden(t, tt.name+"-comment.md", rep.comment())
		})
	}
}

func golden(t *testing.T, name, got string) {
	t.Helper()
	path := filepath.Join("testdata", "compare", name)
	if *update {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%v: run go test -run TestReportMarkdown -update to write it", err)
	}
	// Git on Windows may check the file out with CRLF line endings.
	if w := strings.ReplaceAll(string(want), "\r\n", "\n"); got != w {
		t.Errorf("%s differs from what the code writes:\n--- got\n%s\n--- want\n%s", path, got, w)
	}
}

// writeResults writes res into a results folder as the scenario jobs'
// artifacts name them.
func writeResults(t *testing.T, all ...*scenario.Results) string {
	t.Helper()
	dir := t.TempDir()
	for _, res := range all {
		b, err := json.Marshal(res)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "scenarios-"+res.Platform+".json"), b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestRunCompare(t *testing.T) {
	js := `window.BENCHMARK_DATA = {
  "lastUpdate": 1,
  "repoUrl": "https://github.com/x/y",
  "entries": {
    "scenarios-linux-steady": [
      {"commit": {"id": "aaaaaaa1"}, "date": 1, "tool": "customSmallerIsBetter", "benches": [{"name": "list-folder/list", "unit": "ms", "value": 164}]}
    ]
  }
}`
	data := writeHistory(t, js)
	list := func(v float64) *scenario.Results {
		return &scenario.Results{Platform: "linux", Scenarios: []*scenario.Result{
			{Scenario: "list-folder", Cache: "warm", Runs: 9, Actions: []scenario.ActionResult{{Name: "list", MedianMS: v}}},
		}}
	}
	out := t.TempDir()
	summary, comment := filepath.Join(out, "summary.md"), filepath.Join(out, "comment.md")
	var stdout, stderr bytes.Buffer
	args := []string{"compare", "-summary", summary, "-comment", comment, data, writeResults(t, list(220))}
	if err := run(t.Context(), args, &stdout, &stderr); err != nil {
		t.Fatalf("compare = %v\n%s", err, stderr.String())
	}
	b, _ := os.ReadFile(summary)
	c, _ := os.ReadFile(comment)
	// One run on main, so it's judged by its ratio: 220/164 is past 120%.
	for _, want := range []string{"### Slower", "| `list-folder/list` (Linux) | 164.0 | 164.0 (1 run) | 220.0 | 1.34 |", "**No Windows scenario results:**", "<details>"} {
		if !strings.Contains(string(b), want) {
			t.Errorf("summary = %s\nwant it to contain %q", b, want)
		}
	}
	if !strings.HasPrefix(string(c), commentMarker+"\n## Scenario time changes") || strings.Contains(string(c), "<details>") {
		t.Errorf("comment = %s", c)
	}

	// No change: the comment file is empty, and the summary goes to
	// standard output.
	if err := run(t.Context(), []string{"compare", "-comment", comment, data, writeResults(t, list(170))}, &stdout, &stderr); err != nil {
		t.Fatal(err)
	}
	if c, _ := os.ReadFile(comment); len(c) != 0 {
		t.Errorf("comment = %q, want it empty", c)
	}
	if !strings.Contains(stdout.String(), "No action's time changed.") {
		t.Errorf("stdout = %s", stdout.String())
	}
}

func TestRunCompareRefuses(t *testing.T) {
	data := writeHistory(t, "window.BENCHMARK_DATA = {")
	good := writeHistory(t, `{"entries": {}}`)
	empty := writeHistory(t, "")
	dir := t.TempDir()
	bad := t.TempDir()
	if err := os.WriteFile(filepath.Join(bad, "scenarios-linux.json"), []byte("{"), 0o644); err != nil {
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
		{"no runs", t.Context(), []string{"-runs", "0", good, dir}, "-runs must be at least 1"},
		{"margin not a percentage", t.Context(), []string{"-margin", "0.05", good, dir}, "-margin"},
		{"margin of 100%", t.Context(), []string{"-margin", "100%", good, dir}, "-margin"},
		{"steady not over 100%", t.Context(), []string{"-steady", "90%", good, dir}, "-steady"},
		{"noisy not a percentage", t.Context(), []string{"-noisy", "2", good, dir}, "-noisy"},
		{"no folder", t.Context(), []string{good}, "a data.js and a results folder"},
		{"missing history", t.Context(), []string{filepath.Join(t.TempDir(), "none.js"), dir}, "reading the history"},
		{"mangled history", t.Context(), []string{data, dir}, "reading the history"},
		{"empty history", t.Context(), []string{empty, dir}, "no data in it"},
		{"mangled results", t.Context(), []string{good, bad}, "reading the linux results"},
		{"cancelled", cancelled, []string{good, dir}, "context canceled"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			err := run(tt.ctx, append([]string{"compare"}, tt.args...), &stdout, &stderr)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("compare = %v, want an error containing %q", err, tt.want)
			}
		})
	}
}
