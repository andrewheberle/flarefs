package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/andrewheberle/flarefs/client/internal/scenario"
)

// timed is an action's result with its measured runs' times, in the order
// they ran, and their median.
func timed(name string, median float64, times ...float64) scenario.ActionResult {
	return scenario.ActionResult{Name: name, TimesMS: times, MedianMS: median, P90MS: slices.Max(times)}
}

func TestSeries(t *testing.T) {
	tests := []struct {
		name   string
		action scenario.ActionResult
		want   point
	}{
		{"the fastest of three, one much slower", timed("a", 101, 101, 100.04, 900),
			point{Value: 100, Range: "median 101.0, slowest 900.0"}},
		{"the fastest of two", timed("a", 200, 260.26, 200),
			point{Value: 200, Range: "median 200.0, slowest 260.3"}},
		{"one run", timed("a", 200, 200),
			point{Value: 200, Range: "median 200.0, slowest 200.0"}},
		// The cache answered it.
		{"under the floor", timed("a", 0.31, 0.4, 0.31, 0.3),
			point{Value: 5, Range: "median 5.0, slowest 5.0"}},
		{"only its fastest under the floor", timed("a", 60, 0.3, 60, 61),
			point{Value: 5, Range: "median 60.0, slowest 61.0"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := series(&scenario.Results{Scenarios: []*scenario.Result{
				{Scenario: "s", Cache: "warm", Runs: 3, Actions: []scenario.ActionResult{tt.action}},
			}})
			if len(got) != 1 {
				t.Fatalf("series = %+v, want one point", got)
			}
			g := got[0]
			if g.Name != "s/a" || g.Unit != "ms" || g.Extra != "3 runs, warm cache" {
				t.Errorf("point = %+v", g)
			}
			if g.Value != tt.want.Value || g.Range != tt.want.Range {
				t.Errorf("value %v, range %q, want %v, %q", g.Value, g.Range, tt.want.Value, tt.want.Range)
			}
		})
	}
}

// An action with no times has nothing to judge: 5 ms would look faster.
func TestSeriesLeavesOutAnActionWithNoTimes(t *testing.T) {
	got := series(&scenario.Results{Scenarios: []*scenario.Result{
		{Scenario: "s", Actions: []scenario.ActionResult{{Name: "none"}, timed("a", 100, 100)}},
	}})
	if len(got) != 1 || got[0].Name != "s/a" {
		t.Errorf("series = %+v, want s/a alone", got)
	}
}

func TestSeriesEmptyIsAnArray(t *testing.T) {
	b, err := json.Marshal(series(&scenario.Results{}))
	if err != nil {
		t.Fatal(err)
	}
	if string(b) != "[]" {
		t.Errorf("no points = %s, want []", b)
	}
}

func TestRunSeries(t *testing.T) {
	dir := t.TempDir()
	in := filepath.Join(dir, "results.json")
	res := &scenario.Results{Platform: "windows", Scenarios: []*scenario.Result{
		{Scenario: "read-large-file-cold", Cache: "cold", Runs: 3, Actions: []scenario.ActionResult{timed("read", 5000, 5100, 5000)}},
		{Scenario: "list-folder", Cache: "warm", Runs: 9, Actions: []scenario.ActionResult{timed("list", 220, 220, 230)}},
	}}
	if err := res.WriteFile(in); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(dir, "windows.json")
	var stdout, stderr bytes.Buffer
	if err := run(t.Context(), []string{"series", "-o", out, in}, &stdout, &stderr); err != nil {
		t.Fatalf("series = %v\n%s", err, stderr.String())
	}
	b, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	var got []point
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Name != "read-large-file-cold/read" || got[0].Value != 5000 || got[1].Name != "list-folder/list" {
		t.Errorf("series = %+v", got)
	}

	// Without -o, to standard output.
	if err := run(t.Context(), []string{"series", in}, &stdout, &stderr); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(stdout.String(), `"name": "list-folder/list"`) {
		t.Errorf("stdout = %s", stdout.String())
	}
}

func TestRunSeriesNamesMissingScenarios(t *testing.T) {
	in := filepath.Join(t.TempDir(), "results.json")
	res := &scenario.Results{Platform: "linux", Scenarios: []*scenario.Result{
		{Scenario: "list-folder", Cache: "warm", Runs: 9, Actions: []scenario.ActionResult{timed("list", 164, 164)}},
	}}
	if err := res.WriteFile(in); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	if err := run(t.Context(), []string{"series", in}, &stdout, &stderr); err != nil {
		t.Fatal(err)
	}
	// sharing-violation runs on Windows only, so Linux doesn't miss it.
	if s := stderr.String(); !strings.Contains(s, "scenarios that run on linux: ") || !strings.Contains(s, " create-rename-delete,") || strings.Contains(s, "sharing-violation") {
		t.Errorf("stderr = %q", s)
	}
}

func TestRunSeriesCancelled(t *testing.T) {
	dir := t.TempDir()
	in := filepath.Join(dir, "results.json")
	if err := (&scenario.Results{Platform: "linux"}).WriteFile(in); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(dir, "out.json")
	if err := os.WriteFile(out, []byte("before"), 0o644); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	var stdout, stderr bytes.Buffer
	if err := run(ctx, []string{"series", "-o", out, in}, &stdout, &stderr); !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v, want context.Canceled", err)
	}
	if b, _ := os.ReadFile(out); string(b) != "before" {
		t.Errorf("the output became %q", b)
	}
}

func TestRunSeriesRefuses(t *testing.T) {
	notJSON := filepath.Join(t.TempDir(), "results.json")
	if err := os.WriteFile(notJSON, []byte("{"), 0o644); err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name string
		args []string
		want string
	}{
		// The sets are gone (#582).
		{"a set", []string{"series", "-set", "steady", "x.json"}, "flag provided but not defined: -set"},
		{"no file", []string{"series"}, "one results file"},
		{"missing file", []string{"series", filepath.Join(t.TempDir(), "none.json")}, "reading the results"},
		{"not JSON", []string{"series", notJSON}, "reading the results"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			err := run(t.Context(), tt.args, &stdout, &stderr)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("err = %v, want %q", err, tt.want)
			}
		})
	}
}
