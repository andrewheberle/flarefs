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
	noisy := map[string]bool{"read/read": true}
	tests := []struct {
		name  string
		noisy bool
		want  []point
	}{
		{"steady", false, []point{
			{Name: "save/save", Unit: "ms", Value: 492.3, Range: "p90 +18.2", Extra: "9 runs, warm cache"},
			// Under the floor: the cache answered it.
			{Name: "save/look", Unit: "ms", Value: floorMS, Range: "p90 +0.1", Extra: "9 runs, warm cache"},
		}},
		{"noisy", true, []point{
			{Name: "read/read", Unit: "ms", Value: 4344, Range: "p90 +56.0", Extra: "3 runs, cold cache"},
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := series(res, noisy, tt.noisy); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("series = %+v\nwant %+v", got, tt.want)
			}
		})
	}
}

func TestSeriesEmptyIsAnArray(t *testing.T) {
	b, err := json.Marshal(series(&scenario.Results{}, nil, true))
	if err != nil {
		t.Fatal(err)
	}
	if string(b) != "[]" {
		t.Errorf("an empty set = %s, want []", b)
	}
}

func TestNoisyActionsComeFromTheScenarios(t *testing.T) {
	all := []*scenario.Scenario{{Name: "s", Actions: []scenario.Action{{Name: "a", Noisy: true}, {Name: "b"}}}}
	if got, want := noisyActions(all), map[string]bool{"s/a": true}; !reflect.DeepEqual(got, want) {
		t.Errorf("noisy = %v, want %v", got, want)
	}
}

// TestNoActionIsNoisy checks that no scenario marks an action noisy: CI's
// report measures each action's noise instead (#576), so every action's
// history moves to the steady set, and #582 removes the sets.
func TestNoActionIsNoisy(t *testing.T) {
	all, err := scenario.All()
	if err != nil {
		t.Fatal(err)
	}
	if noisy := noisyActions(all); len(noisy) > 0 {
		t.Errorf("noisy actions: %v", noisy)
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
	out := filepath.Join(dir, "noisy.json")
	var stdout, stderr bytes.Buffer
	if err := run(t.Context(), []string{"series", "-set", "noisy", "-o", out, in}, &stdout, &stderr); err != nil {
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
	// No action is noisy now.
	if len(got) != 0 {
		t.Errorf("noisy = %+v", got)
	}

	stdout.Reset()
	if err := run(t.Context(), []string{"series", "-set", "steady", in}, &stdout, &stderr); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(stdout.String(), `"name": "list-folder/list"`) || !strings.Contains(stdout.String(), `"name": "read-large-file-cold/read"`) {
		t.Errorf("steady = %s", stdout.String())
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
	if err := run(t.Context(), []string{"series", "-set", "steady", in}, &stdout, &stderr); err != nil {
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
	if err := run(ctx, []string{"series", "-set", "steady", "-o", out, in}, &stdout, &stderr); !errors.Is(err, context.Canceled) {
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
		{"no set", []string{"series", "x.json"}, "-set must be steady or noisy"},
		{"bad set", []string{"series", "-set", "all", "x.json"}, "-set must be steady or noisy"},
		{"no file", []string{"series", "-set", "steady"}, "one results file"},
		{"missing file", []string{"series", "-set", "steady", filepath.Join(t.TempDir(), "none.json")}, "reading the results"},
		{"not JSON", []string{"series", "-set", "steady", notJSON}, "reading the results"},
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
