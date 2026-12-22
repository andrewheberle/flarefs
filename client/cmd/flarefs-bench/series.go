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

// runSeries turns a results file into the points of one set: the actions
// marked noisy, or the others.
func runSeries(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("flarefs-bench series", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() {
		_, _ = fmt.Fprint(stderr, `Usage: flarefs-bench series -set steady|noisy [flags] RESULTS.json

Turns a results file, from the integration harness or from flarefs-bench
-results, into github-action-benchmark's customSmallerIsBetter JSON: each
action's median time, named SCENARIO/ACTION. -set picks the actions marked
noisy in their scenario, or the others, for bench-data's two sets. No action
is marked now (#576). A time under `+fmt.Sprint(floorMS)+` ms is given as `+fmt.Sprint(floorMS)+` ms.

`)
		fs.PrintDefaults()
	}
	var set, out string
	fs.StringVar(&set, "set", "", "steady or noisy (required)")
	fs.StringVar(&out, "o", "", "the file to write, in place of standard output")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if set != "steady" && set != "noisy" {
		return errors.New("-set must be steady or noisy")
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
	pts := series(&res, noisyActions(all), set == "noisy")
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

// noisyActions returns the actions marked noisy, as SCENARIO/ACTION.
func noisyActions(all []*scenario.Scenario) map[string]bool {
	noisy := map[string]bool{}
	for _, sc := range all {
		for _, a := range sc.Actions {
			if a.Noisy {
				noisy[sc.Name+"/"+a.Name] = true
			}
		}
	}
	return noisy
}

// series returns the points of the noisy actions, or of the others. The
// marks come from the scenarios, not the results, so results written
// before an action was marked, or with an older scenario, split the same
// way. An action no scenario has any more is steady.
func series(res *scenario.Results, noisy map[string]bool, wantNoisy bool) []point {
	pts := []point{}
	for _, sc := range res.Scenarios {
		for _, a := range sc.Actions {
			name := sc.Scenario + "/" + a.Name
			if noisy[name] != wantNoisy {
				continue
			}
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
