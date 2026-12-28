package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/andrewheberle/flarefs/client/internal/scenario"
)

// runBudget writes the budgets of a results file's scenarios for its
// platform, as FLAREFS_BENCH_UPDATE=1 does from a run: for a platform the
// suite can't be run on, from the results CI keeps.
func runBudget(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("flarefs-bench budget", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() {
		_, _ = fmt.Fprint(stderr, `Usage: go run ./cmd/flarefs-bench budget [flags] RESULTS.json

Writes the budgets of the scenarios in a results file of the integration
harness's, for the platform it ran on. Run it from client/.

`)
		fs.PrintDefaults()
	}
	dir := fs.String("dir", filepath.Join("internal", "scenario", scenario.Dir), "the folder that holds the scenarios and their budgets")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return fmt.Errorf("budget takes one results file, not %d", fs.NArg())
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
	if !strings.HasPrefix(res.Target, scenario.HarnessTarget) {
		return fmt.Errorf("the results are of %s, and only the integration harness's can be a budget", res.Target)
	}
	// Everything is checked before anything is written.
	scenarios := make([]*scenario.Scenario, len(res.Scenarios))
	for i, r := range res.Scenarios {
		j := slices.IndexFunc(all, func(sc *scenario.Scenario) bool { return sc.Name == r.Scenario })
		if j < 0 {
			return fmt.Errorf("the results have a scenario this version doesn't: %s", r.Scenario)
		}
		scenarios[i] = all[j]
		if varied := r.Varied(); len(varied) > 0 {
			return fmt.Errorf("%s: the counts of %s differed between runs, so they can't be a budget", r.Scenario, strings.Join(varied, ", "))
		}
	}
	for i, r := range res.Scenarios {
		old, err := scenario.LoadBudget(r.Scenario)
		if err != nil {
			return err
		}
		if err := old.With(res.Platform, r).WriteFile(*dir, scenarios[i]); err != nil {
			return err
		}
		_, _ = fmt.Fprintf(stdout, "wrote %s for %s\n", scenario.BudgetFile(r.Scenario), res.Platform)
	}
	return nil
}
