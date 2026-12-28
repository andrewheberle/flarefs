package scenario

import (
	"bufio"
	"bytes"
	"cmp"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// Budget is the counts each of a scenario's actions is expected to make in
// one run, by platform, Session and counter. Counters it doesn't list are
// expected to be zero.
type Budget map[BudgetKey]int64

// BudgetKey says which count a budget line is for. Session is Volume for the
// rows the server read and wrote.
type BudgetKey struct {
	Action, Platform, Session, Counter string
}

// ParseBudget reads a budget file: one count per line, as action,
// platform, Session, counter and count, separated by spaces.
func ParseBudget(r io.Reader) (Budget, error) {
	b := Budget{}
	s := bufio.NewScanner(r)
	line := 0
	for s.Scan() {
		line++
		text, _, _ := strings.Cut(s.Text(), "#")
		f := strings.Fields(text)
		if len(f) == 0 {
			continue
		}
		if len(f) != 5 {
			return nil, fmt.Errorf("budget line %d: want action, platform, Session, counter and count", line)
		}
		n, err := strconv.ParseInt(f[4], 10, 64)
		if err != nil || n <= 0 {
			return nil, fmt.Errorf("budget line %d: %q isn't a count above zero", line, f[4])
		}
		k := BudgetKey{f[0], f[1], f[2], f[3]}
		if _, dup := b[k]; dup {
			return nil, fmt.Errorf("budget line %d: a second count for %s %s %s %s", line, f[0], f[1], f[2], f[3])
		}
		b[k] = n
	}
	if err := s.Err(); err != nil {
		return nil, fmt.Errorf("reading the budget: %w", err)
	}
	return b, nil
}

// Mismatch is a difference between a run and its budget.
type Mismatch struct {
	Action, Session, Counter string
	Budget, Made             int64
	// Varied says the count wasn't the same in every run, so there's no
	// one count to compare.
	Varied bool
	// Missing says what the budget has no lines for on Platform, though the
	// run counted it, as in a budget from before the suite did.
	Missing, Platform string
}

func (m Mismatch) String() string {
	if m.Missing != "" {
		return fmt.Sprintf("the budget has no lines for the %s on %s: write them with FLAREFS_BENCH_UPDATE=1, or with flarefs-bench budget from CI's results file (client/internal/scenario/scenarios/README.md)", m.Missing, m.Platform)
	}
	whose := "Session " + m.Session
	if m.Session == Volume {
		whose = "the Volume"
	}
	if m.Varied {
		return fmt.Sprintf("%s: %s's counts differed between runs, so they can't be checked against the budget", m.Action, whose)
	}
	return fmt.Sprintf("%s: %s's %s: the budget is %d, the run made %d", m.Action, whose, m.Counter, m.Budget, m.Made)
}

// has reports whether b has a line for platform that match accepts.
func (b Budget) has(platform string, match func(BudgetKey) bool) bool {
	for k := range b {
		if k.Platform == platform && match(k) {
			return true
		}
	}
	return false
}

// isRows and isBytes report whether k is a count of the Volume's rows, or of
// chunk transfers' bytes. A budget from before #881 has neither.
func isRows(k BudgetKey) bool  { return k.Session == Volume }
func isBytes(k BudgetKey) bool { return strings.HasSuffix(k.Counter, bytesSuffix) }

// Check compares a scenario's result on platform with the budget. A
// scenario with no counts, run against a plain folder, has nothing to
// check, nor do the rows of a run that couldn't count them.
func (b Budget) Check(platform string, r *Result) []Mismatch {
	var out []Mismatch
	// Zeros have no lines, so only rows that were made can lack one.
	noRows := !b.has(platform, isRows) &&
		slices.ContainsFunc(r.Actions, func(a ActionResult) bool { return len(a.Counts[Volume]) > 0 })
	if noRows {
		out = append(out, Mismatch{Missing: "rows read and written", Platform: platform})
	}
	noBytes := !b.has(platform, isBytes) &&
		b.has(platform, func(k BudgetKey) bool { return k.Counter == "upload" || k.Counter == "download" })
	if noBytes {
		out = append(out, Mismatch{Missing: "bytes sent", Platform: platform})
	}
	for _, a := range r.Actions {
		if a.Counts == nil {
			continue
		}
		for _, s := range slices.Sorted(maps.Keys(a.Counts)) {
			if s == Volume && noRows {
				continue
			}
			if a.Varied[s] {
				out = append(out, Mismatch{Action: a.Name, Session: s, Varied: true})
				continue
			}
			made := a.Counts[s].Budgeted()
			counters := map[string]bool{}
			for k := range made {
				counters[k] = true
			}
			for k := range b {
				if k.Action == a.Name && k.Platform == platform && k.Session == s {
					counters[k.Counter] = true
				}
			}
			for _, c := range slices.Sorted(maps.Keys(counters)) {
				k := BudgetKey{a.Name, platform, s, c}
				if want := b[k]; made[c] != want && (!noBytes || !isBytes(k)) {
					out = append(out, Mismatch{Action: a.Name, Session: s, Counter: c, Budget: want, Made: made[c]})
				}
			}
		}
	}
	return out
}

// With returns a copy of b with platform's counts replaced by the
// result's, for writing a budget from a run. It keeps the rows if the run
// didn't count them.
func (b Budget) With(platform string, r *Result) Budget {
	out := Budget{}
	for k, v := range b {
		if k.Platform != platform || isRows(k) && !r.RowsCounted() {
			out[k] = v
		}
	}
	for _, a := range r.Actions {
		for s, c := range a.Counts {
			for counter, n := range c.Budgeted() {
				out[BudgetKey{a.Name, platform, s, counter}] = n
			}
		}
	}
	return out
}

// BudgetHeader starts every budget file.
const BudgetHeader = `# What one run of each action costs, by platform and Session, as the
# scenario suite counts it: server calls, chunk transfers and their bytes.
# The rows the server read and wrote are for the whole Volume. Counters not
# listed are zero. Update it with the suite, rather than by hand
# (scenarios/README.md).
# action platform session counter count
`

// Write writes b in the budget file format, sorted by action in the
// order actions lists them, then platform, Session and counter.
func (b Budget) Write(w io.Writer, actions []string) error {
	order := func(a string) int {
		if i := slices.Index(actions, a); i >= 0 {
			return i
		}
		return len(actions)
	}
	keys := slices.SortedFunc(maps.Keys(b), func(x, y BudgetKey) int {
		return cmp.Or(
			cmp.Compare(order(x.Action), order(y.Action)), cmp.Compare(x.Action, y.Action),
			cmp.Compare(x.Platform, y.Platform), cmp.Compare(x.Session, y.Session), cmp.Compare(x.Counter, y.Counter))
	})
	if _, err := io.WriteString(w, BudgetHeader); err != nil {
		return err
	}
	for _, k := range keys {
		if _, err := fmt.Fprintf(w, "%s %s %s %s %d\n", k.Action, k.Platform, k.Session, k.Counter, b[k]); err != nil {
			return err
		}
	}
	return nil
}

// WriteFile writes b as sc's budget file in dir.
func (b Budget) WriteFile(dir string, sc *Scenario) error {
	var buf bytes.Buffer
	if err := b.Write(&buf, sc.ActionNames()); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, BudgetFile(sc.Name)), buf.Bytes(), 0o644); err != nil {
		return fmt.Errorf("writing the budget: %w", err)
	}
	return nil
}
