package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"os"
	"slices"
	"strings"

	"github.com/andrewheberle/flarefs/client/internal/scenario"
)

// point is one action's time, in the customSmallerIsBetter format of
// github-action-benchmark, which compares and charts CI's scenario times
// (#390).
type point struct {
	Name  string  `json:"name"`
	Unit  string  `json:"unit"`
	Value float64 `json:"value"`
	Range string  `json:"range,omitempty"`
	Extra string  `json:"extra,omitempty"`
}

// floorMS is the least time a point gives. An action under it made no
// round trip, as the integration proxy's are 60 ms, so the cache answered
// it, and its time is noise: a change from 0.3 ms to 0.6 ms would double
// it. A round trip added to it still shows.
const floorMS = 5

// seriesName is the name bench-data records a platform's times under. Its
// -steady is from when a second set held the actions marked noisy, which
// #576 and #582 removed: renaming it would split every action's line on
// the dashboard.
func seriesName(platform string) string { return "scenarios-" + platform + "-steady" }

// runSeries turns a results file into the points bench-data records.
func runSeries(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("flarefs-bench series", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() {
		_, _ = fmt.Fprint(stderr, `Usage: flarefs-bench series [flags] RESULTS.json

Turns a results file, from the integration harness or from flarefs-bench
-results, into github-action-benchmark's customSmallerIsBetter JSON: each
action's median time, named SCENARIO/ACTION. A time under `+fmt.Sprint(floorMS)+` ms is given as `+fmt.Sprint(floorMS)+` ms.

`)
		fs.PrintDefaults()
	}
	var out string
	fs.StringVar(&out, "o", "", "the file to write, in place of standard output")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return errors.New("series takes one results file")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	b, err := os.ReadFile(fs.Arg(0))
	if err != nil {
		return fmt.Errorf("reading the results: %w", err)
	}
	var res scenario.Results
	if err := json.Unmarshal(b, &res); err != nil {
		return fmt.Errorf("reading the results: %w", err)
	}
	all, err := scenario.All()
	if err != nil {
		return err
	}
	pts := series(&res)
	if gone := missing(&res, all); len(gone) > 0 {
		// A scenario that failed leaves no times, and the run is partial.
		_, _ = fmt.Fprintf(stderr, "flarefs-bench: the results have no times for %d of the scenarios that run on %s: %s\n", len(gone), res.Platform, strings.Join(gone, ", "))
	}
	j, err := json.MarshalIndent(pts, "", "  ")
	if err != nil {
		return err
	}
	j = append(j, '\n')
	if err := ctx.Err(); err != nil {
		return err
	}
	if out == "" {
		_, err = stdout.Write(j)
		return err
	}
	if err := os.WriteFile(out, j, 0o644); err != nil {
		return fmt.Errorf("writing the series: %w", err)
	}
	return nil
}

// missing returns the scenarios that run on the results' platform but
// have no times in them, sorted.
func missing(res *scenario.Results, all []*scenario.Scenario) []string {
	var gone []string
	for _, sc := range all {
		if !sc.RunsOn(res.Platform) {
			continue
		}
		if !slices.ContainsFunc(res.Scenarios, func(r *scenario.Result) bool { return r.Scenario == sc.Name }) {
			gone = append(gone, sc.Name)
		}
	}
	return gone
}

// series returns the points of every action in res, in its order.
func series(res *scenario.Results) []point {
	pts := []point{}
	for _, sc := range res.Scenarios {
		for _, a := range sc.Actions {
			name := sc.Scenario + "/" + a.Name
			pts = append(pts, point{
				Name:  name,
				Unit:  "ms",
				Value: math.Round(max(a.MedianMS, floorMS)*10) / 10,
				Range: fmt.Sprintf("p90 +%.1f", max(a.P90MS-a.MedianMS, 0)),
				Extra: fmt.Sprintf("%d runs, %s cache", sc.Runs, sc.Cache),
			})
		}
	}
	return pts
}
