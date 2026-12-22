package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/andrewheberle/flarefs/client/internal/scenario"
)

func TestSeries(t *testing.T) {
	res := &scenario.Results{Platform: "linux", Scenarios: []*scenario.Result{
		{Scenario: "save", Cache: "warm", Runs: 9, Actions: []scenario.ActionResult{
			{Name: "save", MedianMS: 492.34, P90MS: 510.5},
			{Name: "look", MedianMS: 0.31, P90MS: 0.4},
		}},
		{Scenario: "read", Cache: "cold", Runs: 3, Actions: []scenario.ActionResult{
			{Name: "read", MedianMS: 4344, P90MS: 4400},
		}},
	}}
	want := []point{
		{Name: "save/save", Unit: "ms", Value: 492.3, Range: "p90 +18.2", Extra: "9 runs, warm cache"},
		// Under the floor: the cache answered it.
		{Name: "save/look", Unit: "ms", Value: floorMS, Range: "p90 +0.1", Extra: "9 runs, warm cache"},
		{Name: "read/read", Unit: "ms", Value: 4344, Range: "p90 +56.0", Extra: "3 runs, cold cache"},
	}
	if got := series(res); !reflect.DeepEqual(got, want) {
		t.Errorf("series = %+v\nwant %+v", got, want)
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
		{Scenario: "read-large-file-cold", Cache: "cold", Runs: 3, Actions: []scenario.ActionResult{{Name: "read", MedianMS: 5000, P90MS: 5100}}},
		{Scenario: "list-folder", Cache: "warm", Runs: 9, Actions: []scenario.ActionResult{{Name: "list", MedianMS: 220, P90MS: 230}}},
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
		{Scenario: "list-folder", Cache: "warm", Runs: 9, Actions: []scenario.ActionResult{{Name: "list", MedianMS: 164}}},
	}}
	if err := res.WriteFile(in); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	if err := run(t.Context(), []string{"series", in}, &stdout, &stderr); err != nil {
		t.Fatal(err)
	}
	// sharing-violation runs on Windows only, so Linux doesn't miss it.
	if s := stderr.String(); !strings.Contains(s, "scenarios that run on linux: create-rename-delete,") || strings.Contains(s, "sharing-violation") {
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
