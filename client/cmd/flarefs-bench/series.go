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
	Name string `json:"name"`
	Unit string `json:"unit"`
	// Value is the action's fastest measured run (#880). Until then it was
	// the median, so bench-data's older values are medians.
	Value float64 `json:"value"`
	// Range is a note of the median and the slowest run, for a reader. The
	// older ones give the p90.
	Range string `json:"range,omitempty"`
	Extra string `json:"extra,omitempty"`
	// median and slowest are for the report's tables. bench-data has them
	// only in Range, so they're zero in a point read from it.
	median, slowest float64
}

// floorMS is the least time a point gives. A run under it made no round
// trip, as the integration proxy's are 60 ms, so the cache answered it, and
// its time is noise: a change from 0.3 ms to 0.6 ms would double it. A
// round trip added to every run still shows.
const floorMS = 5

// seriesName is the name bench-data records a platform's times under.
// Until #582 it was scenarios-PLATFORM-steady, beside a set of the actions
// marked noisy, and bench-data's history was renamed with it.
func seriesName(platform string) string { return "scenarios-" + platform }

// runSeries turns a results file into the points bench-data records.
func runSeries(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("flarefs-bench series", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() {
		_, _ = fmt.Fprint(stderr, `Usage: flarefs-bench series [flags] RESULTS.json

Turns a results file, from the integration harness or from flarefs-bench
-results, into github-action-benchmark's customSmallerIsBetter JSON: each
action's fastest measured run, named SCENARIO/ACTION. A time under `+fmt.Sprint(floorMS)+` ms is given as `+fmt.Sprint(floorMS)+` ms.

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

// series returns the points of every action in res, in its order, leaving
// out an action with no times.
func series(res *scenario.Results) []point {
	pts := []point{}
	for _, sc := range res.Scenarios {
		for _, a := range sc.Actions {
			if len(a.TimesMS) == 0 {
				continue
			}
			median, slowest := pointMS(a.MedianMS), pointMS(slices.Max(a.TimesMS))
			pts = append(pts, point{
				Name:    sc.Scenario + "/" + a.Name,
				Unit:    "ms",
				Value:   pointMS(slices.Min(a.TimesMS)),
				Range:   fmt.Sprintf("median %.1f, slowest %.1f", median, slowest),
				Extra:   fmt.Sprintf("%d runs, %s cache", sc.Runs, sc.Cache),
				median:  median,
				slowest: slowest,
			})
		}
	}
	return pts
}

// pointMS is a time as a point gives it: floorMS at least, to 0.1 ms.
func pointMS(v float64) float64 { return math.Round(max(v, floorMS)*10) / 10 }
