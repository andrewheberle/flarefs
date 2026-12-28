package scenario

import (
	"reflect"
	"strings"
	"testing"
)

func TestParseBudget(t *testing.T) {
	b, err := ParseBudget(strings.NewReader("# header\nsave linux a commit 1\nsave linux a upload 2 # trailing\n\nsave windows b changes 1\n"))
	if err != nil {
		t.Fatal(err)
	}
	want := Budget{
		{"save", "linux", "a", "commit"}:    1,
		{"save", "linux", "a", "upload"}:    2,
		{"save", "windows", "b", "changes"}: 1,
	}
	if !reflect.DeepEqual(b, want) {
		t.Errorf("budget = %v", b)
	}
}

func TestParseBudgetRefuses(t *testing.T) {
	tests := []struct{ name, text, want string }{
		{"too few fields", "save linux a 1\n", "want action, platform"},
		{"not a count", "save linux a commit many\n", "isn't a count"},
		{"zero", "save linux a commit 0\n", "isn't a count above zero"},
		{"duplicate", "save linux a commit 1\nsave linux a commit 2\n", "a second count"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := ParseBudget(strings.NewReader(tt.text)); err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("ParseBudget = %v, want an error containing %q", err, tt.want)
			}
		})
	}
}

func TestCheck(t *testing.T) {
	budget := Budget{
		{"save", "linux", "a", "open"}:     1,
		{"save", "linux", "a", "commit"}:   1,
		{"save", "linux", "b", "changes"}:  1,
		{"save", "windows", "a", "commit"}: 5,
	}
	result := func(a, b Counts) *Result {
		return &Result{Actions: []ActionResult{{Name: "save", Counts: map[string]Counts{"a": a, "b": b}}}}
	}
	tests := []struct {
		name string
		r    *Result
		want []string
	}{
		{
			name: "match, ignoring fs counters",
			r:    result(Counts{"open": 1, "commit": 1, "fs/write": 9}, Counts{"changes": 1}),
		},
		{
			name: "one call more",
			r:    result(Counts{"open": 1, "commit": 1, "release": 1}, Counts{"changes": 1}),
			want: []string{"save: Session a's release: the budget is 0, the run made 1"},
		},
		{
			name: "one call fewer",
			r:    result(Counts{"commit": 1}, Counts{"changes": 1}),
			want: []string{"save: Session a's open: the budget is 1, the run made 0"},
		},
		{
			name: "the other Session",
			r:    result(Counts{"open": 1, "commit": 1}, Counts{}),
			want: []string{"save: Session b's changes: the budget is 1, the run made 0"},
		},
		{
			name: "varied",
			r: &Result{Actions: []ActionResult{{
				Name: "save", Counts: map[string]Counts{"a": {"open": 1, "commit": 1}, "b": {"changes": 1}}, Varied: map[string]bool{"a": true},
			}}},
			want: []string{"save: Session a's counts differed between runs, so they can't be checked against the budget"},
		},
		{
			name: "a plain folder has nothing to check",
			r:    &Result{Actions: []ActionResult{{Name: "save"}}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got []string
			for _, m := range budget.Check("linux", tt.r) {
				got = append(got, m.String())
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("Check = %q\nwant %q", got, tt.want)
			}
		})
	}
}

func TestCheckRowsAndBytes(t *testing.T) {
	budget := Budget{
		{"save", "linux", "a", "upload"}:            1,
		{"save", "linux", "a", "upload_bytes"}:      20480,
		{"save", "linux", Volume, "rows_read"}:      71,
		{"save", "linux", Volume, "rows_written"}:   11,
		{"save", "windows", "a", "upload"}:          1,
		{"save", "windows", Volume, "rows_read"}:    71,
		{"save", "darwin", "a", "upload"}:           1,
		{"save", "darwin", "a", "upload_bytes"}:     20480,
		{"save", "freebsd", Volume, "rows_read"}:    71,
		{"save", "freebsd", Volume, "rows_written"}: 11,
	}
	uploaded := Counts{"upload": 1, "upload_bytes": 20480}
	rows := Counts{"rows_read": 71, "rows_written": 11}
	const update = "write them with FLAREFS_BENCH_UPDATE=1, or with flarefs-bench budget from CI's results file (client/internal/scenario/scenarios/README.md)"
	tests := []struct {
		name, platform string
		counts         map[string]Counts
		want           []string
	}{
		{"match", "linux", map[string]Counts{"a": uploaded, Volume: rows}, nil},
		{
			"more of each", "linux",
			map[string]Counts{"a": {"upload": 1, "upload_bytes": 20481}, Volume: {"rows_read": 72, "rows_written": 12}},
			[]string{
				"save: Session a's upload_bytes: the budget is 20480, the run made 20481",
				"save: the Volume's rows_read: the budget is 71, the run made 72",
				"save: the Volume's rows_written: the budget is 11, the run made 12",
			},
		},
		{"no rows at all, which a budget can't list", "darwin", map[string]Counts{"a": uploaded, Volume: {}}, nil},
		{"rows not counted, as on a real mount", "linux", map[string]Counts{"a": uploaded}, nil},
		{
			"a budget from before bytes", "windows", map[string]Counts{"a": uploaded, Volume: {"rows_read": 71}},
			[]string{"the budget has no lines for the bytes sent on windows: " + update},
		},
		{
			"a budget from before rows", "darwin", map[string]Counts{"a": uploaded, Volume: rows},
			[]string{"the budget has no lines for the rows read and written on darwin: " + update},
		},
		{
			"a first upload isn't an old budget", "freebsd", map[string]Counts{"a": uploaded, Volume: rows},
			[]string{
				"save: Session a's upload: the budget is 0, the run made 1",
				"save: Session a's upload_bytes: the budget is 0, the run made 20480",
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got []string
			for _, m := range budget.Check(tt.platform, &Result{Actions: []ActionResult{{Name: "save", Counts: tt.counts}}}) {
				got = append(got, m.String())
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("Check = %q\nwant %q", got, tt.want)
			}
		})
	}
}

// TestWithKeepsRowsNotCounted checks that a budget written from a run that
// couldn't count rows keeps those it had.
func TestWithKeepsRowsNotCounted(t *testing.T) {
	old := Budget{
		{"save", "linux", "a", "open"}:         3,
		{"save", "linux", Volume, "rows_read"}: 71,
	}
	tests := []struct {
		name   string
		counts map[string]Counts
		want   Budget
	}{
		{"not counted", map[string]Counts{"a": {"open": 1}}, Budget{{"save", "linux", "a", "open"}: 1, {"save", "linux", Volume, "rows_read"}: 71}},
		{"counted", map[string]Counts{"a": {"open": 1}, Volume: {"rows_read": 5}}, Budget{{"save", "linux", "a", "open"}: 1, {"save", "linux", Volume, "rows_read"}: 5}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := old.With("linux", &Result{Actions: []ActionResult{{Name: "save", Counts: tt.counts}}}); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("With = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestWithAndWrite(t *testing.T) {
	old := Budget{
		{"save", "linux", "a", "open"}:     3,
		{"save", "windows", "a", "commit"}: 5,
	}
	r := &Result{Actions: []ActionResult{
		{Name: "save", Counts: map[string]Counts{"a": {"open": 1, "commit": 1, "fs/write": 4}}},
		{Name: "after", Counts: map[string]Counts{"a": {"lookup": 2}}},
	}}
	var w strings.Builder
	if err := old.With("linux", r).Write(&w, []string{"save", "after"}); err != nil {
		t.Fatal(err)
	}
	want := BudgetHeader + `save linux a commit 1
save linux a open 1
save windows a commit 5
after linux a lookup 2
`
	if w.String() != want {
		t.Errorf("written:\n%s\nwant:\n%s", w.String(), want)
	}
	back, err := ParseBudget(strings.NewReader(w.String()))
	if err != nil {
		t.Fatal(err)
	}
	if len(back.Check("linux", r)) != 0 {
		t.Errorf("the written budget doesn't match the run it came from: %v", back.Check("linux", r))
	}
}
