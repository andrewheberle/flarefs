package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func run1(commit string, pts ...point) entry {
	var e entry
	e.Commit.ID = commit
	e.Benches = pts
	return e
}

func ms(name string, v float64) point { return point{Name: name, Unit: "ms", Value: v} }

func TestCompare(t *testing.T) {
	tests := []struct {
		name     string
		runs     []entry
		wantPrev string
		want     []breach
	}{
		{"no runs", nil, "", nil},
		{"one run", []entry{run1("a", ms("x", 10))}, "", nil},
		{"under the threshold", []entry{run1("a", ms("x", 100)), run1("b", ms("x", 120))}, "a", nil},
		{"over the threshold", []entry{run1("a", ms("x", 100), ms("y", 50)), run1("b", ms("x", 121), ms("y", 40))}, "a",
			[]breach{{Name: "x", Prev: 100, Now: 121, Ratio: 1.21}}},
		// A re-run of a commit is compared with the commit before it.
		{"same commit again", []entry{run1("a", ms("x", 100)), run1("b", ms("x", 100)), run1("b", ms("x", 200))}, "a",
			[]breach{{Name: "x", Prev: 100, Now: 200, Ratio: 2}}},
		{"new action", []entry{run1("a", ms("x", 100)), run1("b", ms("x", 100), ms("new", 900))}, "a", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cur, prev, over := compare(tt.runs, 1.2)
			if (cur == nil) != (len(tt.runs) == 0) {
				t.Fatalf("cur = %v", cur)
			}
			gotPrev := ""
			if prev != nil {
				gotPrev = prev.Commit.ID
			}
			if gotPrev != tt.wantPrev {
				t.Errorf("prev = %q, want %q", gotPrev, tt.wantPrev)
			}
			if !reflect.DeepEqual(over, tt.want) {
				t.Errorf("over = %+v, want %+v", over, tt.want)
			}
		})
	}
}

func TestReport(t *testing.T) {
	runs := []entry{run1("0123456789abcdef", ms("read/read", 100)), run1("fedcba9876543210", ms("read/read", 150))}
	tests := []struct {
		name string
		runs []entry
		want string
	}{
		{"none", nil, "**n:** no runs recorded."},
		{"first", runs[:1], "no earlier run from another commit"},
		{"fine", []entry{runs[0], runs[0]}, "no earlier run"},
		{"over", runs, ":warning: 1 of 1 actions took more than 120% of their time at 0123456.\n\n| Action | Before (ms) | Now (ms) | Ratio |\n|-|-|-|-|\n| `read/read` | 100.0 | 150.0 | 1.50 |"},
		{"under", []entry{runs[0], run1("b", ms("read/read", 110))}, "no action took more than 120% of its time at 0123456."},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := report("n", "120%", tt.runs, 1.2); !strings.Contains(got, tt.want) {
				t.Errorf("report = %q, want it to contain %q", got, tt.want)
			}
		})
	}
}

func TestRunCompare(t *testing.T) {
	data := filepath.Join(t.TempDir(), "data.js")
	js := `window.BENCHMARK_DATA = {
  "lastUpdate": 1,
  "repoUrl": "https://github.com/x/y",
  "entries": {
    "scenarios-linux-steady": [
      {"commit": {"id": "aaaaaaa1"}, "date": 1, "tool": "customSmallerIsBetter", "benches": [{"name": "list-folder/list", "unit": "ms", "value": 164}]},
      {"commit": {"id": "bbbbbbb2"}, "date": 2, "tool": "customSmallerIsBetter", "benches": [{"name": "list-folder/list", "unit": "ms", "value": 220}]}
    ]
  }
}`
	if err := os.WriteFile(data, []byte(js), 0o644); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	if err := run(t.Context(), []string{"compare", "-name", "scenarios-linux-steady", "-threshold", "120%", data}, &stdout, &stderr); err != nil {
		t.Fatalf("compare = %v\n%s", err, stderr.String())
	}
	if !strings.Contains(stdout.String(), "| `list-folder/list` | 164.0 | 220.0 | 1.34 |") {
		t.Errorf("compare = %s", stdout.String())
	}
	stdout.Reset()
	if err := run(t.Context(), []string{"compare", "-name", "scenarios-windows-steady", "-threshold", "120%", data}, &stdout, &stderr); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(stdout.String(), "no runs recorded") {
		t.Errorf("an unknown name = %s", stdout.String())
	}
}

func TestRunCompareRefuses(t *testing.T) {
	data := filepath.Join(t.TempDir(), "data.js")
	if err := os.WriteFile(data, []byte("window.BENCHMARK_DATA = {"), 0o644); err != nil {
		t.Fatal(err)
	}
	empty := filepath.Join(t.TempDir(), "empty.js")
	if err := os.WriteFile(empty, nil, 0o644); err != nil {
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
		{"no name", t.Context(), []string{"-threshold", "120%", data}, "-name is required"},
		{"no threshold", t.Context(), []string{"-name", "n", data}, "-threshold"},
		{"not a percentage", t.Context(), []string{"-name", "n", "-threshold", "1.2", data}, "isn't a percentage"},
		{"not over 100%", t.Context(), []string{"-name", "n", "-threshold", "90%", data}, "isn't a percentage"},
		{"no file", t.Context(), []string{"-name", "n", "-threshold", "120%"}, "one data.js"},
		{"missing file", t.Context(), []string{"-name", "n", "-threshold", "120%", filepath.Join(t.TempDir(), "none.js")}, "reading the history"},
		{"mangled", t.Context(), []string{"-name", "n", "-threshold", "120%", data}, "reading the history"},
		{"empty", t.Context(), []string{"-name", "n", "-threshold", "120%", empty}, "no data in it"},
		{"cancelled", cancelled, []string{"-name", "n", "-threshold", "120%", data}, "context canceled"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			err := run(tt.ctx, append([]string{"compare"}, tt.args...), &stdout, &stderr)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("err = %v, want %q", err, tt.want)
			}
		})
	}
}
