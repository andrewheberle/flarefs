package scenario

import (
	"bytes"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path"
	"slices"
	"strings"
	"time"
)

// files holds the scenarios and their budgets.
//
//go:embed scenarios
var files embed.FS

// Dir is the folder, relative to this package, that holds the scenarios
// and their budgets, for writing a budget from a run.
const Dir = "scenarios"

// All returns every embedded scenario, sorted by name.
func All() ([]*Scenario, error) {
	names, err := fs.Glob(files, Dir+"/*.scn")
	if err != nil {
		return nil, err
	}
	var all []*Scenario
	for _, n := range names {
		b, err := files.ReadFile(n)
		if err != nil {
			return nil, err
		}
		sc, err := Parse(bytes.NewReader(b), strings.TrimSuffix(path.Base(n), ".scn"))
		if err != nil {
			return nil, err
		}
		all = append(all, sc)
	}
	slices.SortFunc(all, func(x, y *Scenario) int { return strings.Compare(x.Name, y.Name) })
	return all, nil
}

// BudgetFile is the file name of scenario name's budget.
func BudgetFile(name string) string { return name + ".budget" }

// LoadBudget returns scenario name's embedded budget, or an empty one if
// it has none yet.
func LoadBudget(name string) (Budget, error) {
	b, err := files.ReadFile(Dir + "/" + BudgetFile(name))
	if errors.Is(err, fs.ErrNotExist) {
		return Budget{}, nil
	}
	if err != nil {
		return nil, err
	}
	return ParseBudget(bytes.NewReader(b))
}

// ActionNames returns the names of sc's actions, in order.
func (sc *Scenario) ActionNames() []string {
	var names []string
	for _, a := range sc.Actions {
		names = append(names, a.Name)
	}
	return names
}

// Report writes a scenario's result as text: for each action, the median
// and p90 time, and each Session's counts.
func Report(w io.Writer, r *Result) error {
	var b strings.Builder
	fmt.Fprintf(&b, "%s (%s cache, %d measured runs)\n", r.Scenario, r.Cache, r.Runs)
	for _, a := range r.Actions {
		fmt.Fprintf(&b, "  %-12s median %7.1f ms  p90 %7.1f ms", a.Name, a.MedianMS, a.P90MS)
		for _, s := range slices.Sorted(maps.Keys(a.Counts)) {
			fmt.Fprintf(&b, "  %s: %s", s, formatCounts(a.Counts[s]))
			if a.Varied[s] {
				b.WriteString(" (varied between runs)")
			}
		}
		b.WriteString("\n")
	}
	_, err := io.WriteString(w, b.String())
	return err
}

// formatCounts lists budgeted counters first, then the fs/ ones.
func formatCounts(c Counts) string {
	if len(c) == 0 {
		return "none"
	}
	keys := slices.SortedFunc(maps.Keys(c), func(x, y string) int {
		fx, fy := strings.HasPrefix(x, FSPrefix), strings.HasPrefix(y, FSPrefix)
		if fx != fy {
			if fx {
				return 1
			}
			return -1
		}
		return strings.Compare(x, y)
	})
	parts := make([]string, len(keys))
	for i, k := range keys {
		parts[i] = fmt.Sprintf("%s %d", k, c[k])
	}
	return strings.Join(parts, ", ")
}

// HarnessTarget starts the Target of the integration harness's results.
const HarnessTarget = "integration harness"

// Results are a run of the suite, as the machine-readable results file
// holds them.
type Results struct {
	// Platform is the GOOS the suite ran on, and Target what it ran
	// against, such as the integration harness.
	Platform string `json:"platform"`
	Target   string `json:"target"`
	// CPU names the machine's processor, as CPU gives it, or is empty if
	// it's unknown, as in results from before #581. A CI runner's CPU
	// decides some actions' times.
	CPU       string    `json:"cpu,omitempty"`
	Started   time.Time `json:"started"`
	Scenarios []*Result `json:"scenarios"`
}

// WriteFile writes the results to path as JSON.
func (r *Results) WriteFile(path string) error {
	b, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return fmt.Errorf("writing the results: %w", err)
	}
	if err := os.WriteFile(path, append(b, '\n'), 0o644); err != nil {
		return fmt.Errorf("writing the results: %w", err)
	}
	return nil
}
