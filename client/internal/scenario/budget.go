package scenario

import (
	"bufio"
	"cmp"
	"fmt"
	"io"
	"maps"
	"slices"
	"strconv"
	"strings"
)

// Budget is the counts each of a scenario's actions is expected to make in
// one run, by platform, Session and counter. Counters it doesn't list are
// expected to be zero.
type Budget map[BudgetKey]int64

// BudgetKey says which count a budget line is for.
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
}

func (m Mismatch) String() string {
	if m.Varied {
		return fmt.Sprintf("%s: Session %s's counts differed between runs, so they can't be checked against the budget", m.Action, m.Session)
	}
	return fmt.Sprintf("%s: Session %s's %s: the budget is %d, the run made %d", m.Action, m.Session, m.Counter, m.Budget, m.Made)
}

// Check compares a scenario's result on platform with the budget. A
// scenario with no counts, run against a plain folder, has nothing to
// check.
func (b Budget) Check(platform string, r *Result) []Mismatch {
	var out []Mismatch
	for _, a := range r.Actions {
		if a.Counts == nil {
			continue
		}
		for _, s := range slices.Sorted(maps.Keys(a.Counts)) {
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
				want := b[BudgetKey{a.Name, platform, s, c}]
				if made[c] != want {
					out = append(out, Mismatch{Action: a.Name, Session: s, Counter: c, Budget: want, Made: made[c]})
				}
			}
		}
	}
	return out
}

// With returns a copy of b with platform's counts replaced by the
// result's, for writing a budget from a run.
func (b Budget) With(platform string, r *Result) Budget {
	out := Budget{}
	for k, v := range b {
		if k.Platform != platform {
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
const BudgetHeader = `# Server calls and chunk transfers in one run of each action, by platform
# and Session, as the scenario suite counts them. Counters not listed are
# zero. Update it with the suite, rather than by hand (scenarios/README.md).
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
