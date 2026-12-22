package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// regroupHistory has list-folder/list recorded as noisy for commits a and
// b, and read-large-file-cold/read as noisy for b, as bench-data has it
// until #579's first run on main. No scenario marks either noisy now, so
// both move to steady. b's steady run is there already; a's isn't.
const regroupHistory = `window.BENCHMARK_DATA = {
  "lastUpdate": 7,
  "repoUrl": "https://github.com/x/y",
  "entries": {
    "scenarios-windows-steady": [
      {"commit": {"id": "b", "message": "x <y> & z"}, "date": 2, "tool": "t", "benches": [
        {"name": "create-rename-delete/rename", "value": 220, "range": "p90 +1.0", "unit": "ms", "extra": "9 runs, warm cache"}
      ]}
    ],
    "scenarios-windows-noisy": [
      {"commit": {"id": "a", "message": "first"}, "date": 1, "tool": "t", "benches": [
        {"name": "list-folder/list", "value": 55.5, "range": "p90 +0.4", "unit": "ms", "extra": "9 runs, warm cache"},
        {"name": "gone/gone", "value": 9, "unit": "ms"}
      ]},
      {"commit": {"id": "b", "message": "x <y> & z"}, "date": 3, "tool": "t", "benches": [
        {"name": "list-folder/list", "value": 110, "unit": "ms"},
        {"name": "read-large-file-cold/read", "value": 5000, "unit": "ms"}
      ]}
    ]
  }
}`

func writeHistory(t *testing.T, s string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "data.js")
	if err := os.WriteFile(path, []byte(s), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestRunRegroup(t *testing.T) {
	data := writeHistory(t, regroupHistory)
	var stdout, stderr bytes.Buffer
	if err := run(t.Context(), []string{"regroup", data}, &stdout, &stderr); err != nil {
		t.Fatalf("regroup = %v\n%s", err, stderr.String())
	}
	if want := "list-folder/list: 2 runs from scenarios-windows-noisy to scenarios-windows-steady\n" +
		"read-large-file-cold/read: 1 runs from scenarios-windows-noisy to scenarios-windows-steady\n"; stdout.String() != want {
		t.Errorf("moved %q\nwant %q", stdout.String(), want)
	}
	b, err := os.ReadFile(data)
	if err != nil {
		t.Fatal(err)
	}
	h, err := parseHistory(b)
	if err != nil {
		t.Fatal(err)
	}
	// Each run as COMMIT:ACTION=VALUE, oldest first.
	lines := func(name string) string {
		var got []string
		for _, e := range h.Entries[name] {
			for _, p := range e.Benches {
				got = append(got, e.Commit.ID+":"+p.Name+"="+label(p.Value))
			}
		}
		return strings.Join(got, " ")
	}
	if got, want := lines("scenarios-windows-steady"), "a:list-folder/list=56 ms b:create-rename-delete/rename=220 ms b:list-folder/list=110 ms b:read-large-file-cold/read=5.0 s"; got != want {
		t.Errorf("steady = %s\nwant %s", got, want)
	}
	// An action no scenario has stays where it is.
	if got, want := lines("scenarios-windows-noisy"), "a:gone/gone=9 ms"; got != want {
		t.Errorf("noisy = %s\nwant %s", got, want)
	}
	// github-action-benchmark cuts the prefix by its length, the dashboard
	// shows the names in the file's order, and the rest is kept as it was.
	s := string(b)
	if !strings.HasPrefix(s, historyPrefix+"{") {
		t.Errorf("the file starts %q", s[:40])
	}
	if strings.Index(s, "scenarios-windows-steady") > strings.Index(s, "scenarios-windows-noisy") {
		t.Error("the names changed order")
	}
	for _, want := range []string{`"lastUpdate": 7`, `"message": "x <y> & z"`, `"range": "p90 +0.4"`, `"extra": "9 runs, warm cache"`, `"tool": "t"`} {
		if !strings.Contains(s, want) {
			t.Errorf("the file lost %s", want)
		}
	}

	// Again, with nothing to move: the file isn't touched.
	stdout.Reset()
	if err := run(t.Context(), []string{"regroup", data}, &stdout, &stderr); err != nil {
		t.Fatal(err)
	}
	again, err := os.ReadFile(data)
	if err != nil {
		t.Fatal(err)
	}
	if stdout.Len() != 0 || !bytes.Equal(again, b) {
		t.Errorf("a second regroup moved %q, or rewrote the file", stdout.String())
	}
}

// TestRegroupOneSetOnly checks a history where the set an action moves to
// has no runs at all.
func TestRegroupOneSetOnly(t *testing.T) {
	data := writeHistory(t, `window.BENCHMARK_DATA = {"lastUpdate": 1, "repoUrl": "", "entries": {
  "scenarios-linux-noisy": [{"commit": {"id": "a"}, "date": 1, "tool": "t", "benches": [{"name": "list-folder/list", "value": 160, "unit": "ms"}]}]
}}`)
	var stdout, stderr bytes.Buffer
	if err := run(t.Context(), []string{"regroup", data}, &stdout, &stderr); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(data)
	if err != nil {
		t.Fatal(err)
	}
	h, err := parseHistory(b)
	if err != nil {
		t.Fatal(err)
	}
	if n, m := len(h.Entries["scenarios-linux-steady"]), len(h.Entries["scenarios-linux-noisy"]); n != 1 || m != 0 {
		t.Errorf("%d steady and %d noisy runs, want 1 and 0\n%s", n, m, b)
	}
	if strings.Contains(string(b), "null") {
		t.Errorf("github-action-benchmark can't append to a null:\n%s", b)
	}
}

func TestRunRegroupRefuses(t *testing.T) {
	tests := []struct {
		name, data, want string
	}{
		{"no prefix", "{}", "doesn't start with"},
		{"not JSON", historyPrefix + "{", "reading the history"},
		{"no commit", historyPrefix + `{"entries": {"scenarios-linux-noisy": [{"commit": {}, "benches": [{"name": "list-folder/list"}]}]}}`, "no commit"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			data := writeHistory(t, tt.data)
			var stdout, stderr bytes.Buffer
			err := run(t.Context(), []string{"regroup", data}, &stdout, &stderr)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("err = %v, want %q", err, tt.want)
			}
			if b, _ := os.ReadFile(data); string(b) != tt.data {
				t.Errorf("the file became %q", b)
			}
		})
	}
	var stdout, stderr bytes.Buffer
	if err := run(t.Context(), []string{"regroup"}, &stdout, &stderr); err == nil || !strings.Contains(err.Error(), "one data.js") {
		t.Errorf("no file: err = %v", err)
	}
	if err := run(t.Context(), []string{"regroup", filepath.Join(t.TempDir(), "none.js")}, &stdout, &stderr); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("missing file: err = %v", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := run(ctx, []string{"regroup", writeHistory(t, regroupHistory)}, &stdout, &stderr); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled: err = %v", err)
	}
}
