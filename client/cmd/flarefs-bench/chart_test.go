package main

import (
	"bytes"
	"context"
	"encoding/xml"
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
	got := collect(h, "linux", []string{"list-folder/list", "read/read", "gone/gone"})
	want := []line{
		{Action: "list-folder/list", Values: []float64{160, 175}, Dates: []int64{1, 3}},
		{Action: "read/read", Values: []float64{4300, 4400}, Dates: []int64{1, 3}},
		{Action: "gone/gone"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("collect = %+v\nwant %+v", got, want)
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
	if c := caption([]line{{Action: "x"}}); c != "Median ms per run on main, lower is better" {
		t.Errorf("caption with no times = %q", c)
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
  {"commit": {"id": "a"}, "date": 1797300000000, "benches": [{"name": "list-folder/list", "unit": "ms", "value": 164}]}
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
