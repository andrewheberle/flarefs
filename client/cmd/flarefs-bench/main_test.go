package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/andrewheberle/flarefs/client/internal/scenario"
)

// metricsServer serves the same counts every time, as an idle mount does,
// and calls onRequest, if set, on each request.
func metricsServer(t *testing.T, onRequest func()) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if onRequest != nil {
			onRequest()
		}
		_, _ = w.Write([]byte("flarefs_server_call_duration_seconds_count{call=\"open\",outcome=\"ok\"} 3\n"))
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

// fast are flags that keep a run against a plain folder short.
var fast = []string{"-repeat", "1", "-gap", "0", "-quiet", "10ms"}

func bench(ctx context.Context, args ...string) (string, error) {
	var stdout, stderr bytes.Buffer
	err := run(ctx, append(append([]string{}, fast...), args...), &stdout, &stderr)
	return stdout.String(), err
}

func isEmpty(t *testing.T, dir string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Errorf("%s holds %d entries, want none: the working folder wasn't removed", dir, len(entries))
	}
}

func TestRunReportsAndRemovesTheFolder(t *testing.T) {
	mount := t.TempDir()
	results := filepath.Join(t.TempDir(), "results.json")
	out, err := bench(t.Context(), "-a", mount, "-a-metrics", metricsServer(t, nil),
		"-run", "^create-rename-delete$", "-folder", "work", "-results", results)
	if err != nil {
		t.Fatalf("run = %v\n%s", err, out)
	}
	if !strings.Contains(out, "create-rename-delete (warm cache, 1 measured runs)") {
		t.Errorf("no report:\n%s", out)
	}
	// A plain folder makes no server calls, so on Linux, which has a
	// budget, every budgeted count differs, and the run still succeeds.
	if want := "differs from the budget: create: Session a's commit: the budget is 1, the run made 0"; runtime.GOOS == "linux" && !strings.Contains(out, want) {
		t.Errorf("no budget difference reported, want %q:\n%s", want, out)
	}
	isEmpty(t, mount)

	b, err := os.ReadFile(results)
	if err != nil {
		t.Fatal(err)
	}
	var r scenario.Results
	if err := json.Unmarshal(b, &r); err != nil {
		t.Fatal(err)
	}
	if r.Platform != runtime.GOOS || r.Target != "a mount, with flarefs-bench" || len(r.Scenarios) != 1 || r.Scenarios[0].Scenario != "create-rename-delete" {
		t.Errorf("results = %+v", r)
	}
}

func TestRunSkipsWhatItCantRun(t *testing.T) {
	mount := t.TempDir()
	out, err := bench(t.Context(), "-a", mount, "-a-metrics", metricsServer(t, nil))
	if err != nil {
		t.Fatalf("run = %v\n%s", err, out)
	}
	sharing := "skipping sharing-violation: it runs on windows only"
	if runtime.GOOS == "windows" {
		sharing = "skipping sharing-violation: it needs Session b's mount (-b)"
	}
	for _, want := range []string{
		"skipping list-folder: it needs a cold cache, which needs -restart",
		"skipping lookup-missing: it needs a cold cache, which needs -restart",
		"skipping write-large-file-warm: it needs a restart that keeps the cache, which flarefs-bench makes only with -volume",
		"skipping save-seen: it needs Session b's mount (-b)",
		sharing,
		"create-rename-delete (warm cache",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("the output lacks %q:\n%s", want, out)
		}
	}
	isEmpty(t, mount)
}

func TestRunRestartsForAColdCache(t *testing.T) {
	mount := t.TempDir()
	log := filepath.Join(t.TempDir(), "restarts")
	out, err := bench(t.Context(), "-a", mount, "-a-metrics", metricsServer(t, nil),
		"-run", "^lookup-missing$", "-repeat", "2", "-restart", `echo restarted >> "`+log+`"`)
	if err != nil {
		t.Fatalf("run = %v\n%s", err, out)
	}
	b, err := os.ReadFile(log)
	if err != nil {
		t.Fatalf("the restart command didn't run: %v", err)
	}
	if n := strings.Count(string(b), "restarted"); n != 2 {
		t.Errorf("the restart command ran %d times, want once per run, 2", n)
	}
	if !strings.Contains(out, "lookup-missing (cold cache, 2 measured runs)") {
		t.Errorf("no report:\n%s", out)
	}
	isEmpty(t, mount)
}

func TestWriteReportSaysWhatDidNotOverlap(t *testing.T) {
	var out strings.Builder
	err := writeReport(&out, &scenario.Result{
		Scenario: "list-during-write", Cache: "cold", Runs: 1,
		Actions:       []scenario.ActionResult{{Name: "list", TimesMS: []float64{1}}},
		NotOverlapped: []scenario.NotOverlapped{{Run: 1, Action: "list", Line: 28, Kind: scenario.OpList}},
	})
	if err != nil {
		t.Errorf("writeReport = %v, want no error", err)
	}
	if want := "  didn't overlap: run 1, list, line 28 (list): the background had already ended"; !strings.Contains(out.String(), want) {
		t.Errorf("the report lacks %q:\n%s", want, out.String())
	}
}

func TestWriteReportSaysRowsWereNotChecked(t *testing.T) {
	budget, err := scenario.LoadBudget("create-rename-delete")
	if err != nil {
		t.Fatal(err)
	}
	r := &scenario.Result{Scenario: "create-rename-delete", Cache: "warm", Runs: 1}
	for _, name := range []string{"create", "rename", "delete"} {
		c := scenario.Counts{}
		for k, n := range budget {
			if k.Action == name && k.Platform == runtime.GOOS && k.Session == "a" {
				c[k.Counter] = n
			}
		}
		r.Actions = append(r.Actions, scenario.ActionResult{Name: name, Counts: map[string]scenario.Counts{"a": c}, TimesMS: []float64{1}})
	}
	var out strings.Builder
	if err := writeReport(&out, r); err != nil {
		t.Fatal(err)
	}
	if want := "  not checked: the rows the server read and wrote"; !strings.Contains(out.String(), want) {
		t.Errorf("the report lacks %q:\n%s", want, out.String())
	}
	if strings.Contains(out.String(), "differs from the budget") {
		t.Errorf("the report has a mismatch for what a real mount can't count:\n%s", out.String())
	}
}

// budgetResults writes a results file of create-rename-delete/create on
// Windows from target, then of another scenario whose counts varied if
// varied is set, and returns its path.
func budgetResults(t *testing.T, target string, varied bool) string {
	t.Helper()
	r := scenario.Results{Platform: "windows", Target: target, Scenarios: []*scenario.Result{{
		Scenario: "create-rename-delete",
		Actions: []scenario.ActionResult{{
			Name:   "create",
			Counts: map[string]scenario.Counts{"a": {"open": 9, "fs/Create": 3}, scenario.Volume: {"rows_read": 70}},
		}},
	}}}
	if varied {
		r.Scenarios = append(r.Scenarios, &scenario.Result{Scenario: "save-seen", Actions: []scenario.ActionResult{{Name: "save", Varied: map[string]bool{"a": true}}}})
	}
	path := filepath.Join(t.TempDir(), "results.json")
	if err := r.WriteFile(path); err != nil {
		t.Fatal(err)
	}
	return path
}

// TestBudgetWritesTheResultsPlatform checks that budget writes the platform
// the results are of, and leaves the others' lines alone.
func TestBudgetWritesTheResultsPlatform(t *testing.T) {
	dir := t.TempDir()
	if err := run(t.Context(), []string{"budget", "-dir", dir, budgetResults(t, "integration harness, proxy profile common", false)}, io.Discard, io.Discard); err != nil {
		t.Fatalf("budget = %v", err)
	}
	f, err := os.Open(filepath.Join(dir, "create-rename-delete.budget"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	got, err := scenario.ParseBudget(f)
	if err != nil {
		t.Fatal(err)
	}
	want, err := scenario.LoadBudget("create-rename-delete")
	if err != nil {
		t.Fatal(err)
	}
	maps.DeleteFunc(want, func(k scenario.BudgetKey, _ int64) bool { return k.Platform == "windows" })
	want[scenario.BudgetKey{Action: "create", Platform: "windows", Session: "a", Counter: "open"}] = 9
	want[scenario.BudgetKey{Action: "create", Platform: "windows", Session: scenario.Volume, Counter: "rows_read"}] = 70
	if !maps.Equal(got, want) {
		t.Errorf("the budget is %v, want %v", got, want)
	}
}

func TestBudgetRefusesWhatIsNotItsResults(t *testing.T) {
	write := func(text string) string {
		path := filepath.Join(t.TempDir(), "results.json")
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	tests := []struct {
		name string
		args []string
		want string
	}{
		{"no file", nil, "one results file, not 0"},
		{"a file that isn't there", []string{filepath.Join(t.TempDir(), "none.json")}, "reading the results"},
		{"not JSON", []string{write("results")}, "reading the results"},
		{"an unknown scenario", []string{write(`{"target": "integration harness", "scenarios": [{"scenario": "gone"}]}`)}, "a scenario this version doesn't: gone"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			err := run(t.Context(), append([]string{"budget", "-dir", dir}, tt.args...), io.Discard, io.Discard)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("budget = %v, want an error containing %q", err, tt.want)
			}
			isEmpty(t, dir)
		})
	}
}

func TestBudgetRefuses(t *testing.T) {
	tests := []struct {
		name, target string
		varied       bool
		want         string
	}{
		{"counts that varied", "integration harness, proxy profile common", true, "save-seen: the counts of save differed between runs"},
		{"a real mount's", "a mount, with flarefs-bench", false, "only the integration harness's can be a budget"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			err := run(t.Context(), []string{"budget", "-dir", dir, budgetResults(t, tt.target, tt.varied)}, io.Discard, io.Discard)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("budget = %v, want an error containing %q", err, tt.want)
			}
			isEmpty(t, dir)
		})
	}
}

func TestRunWithTwoSessions(t *testing.T) {
	// Against a plain folder, both Sessions are the same folder.
	mount := t.TempDir()
	url := metricsServer(t, nil)
	out, err := bench(t.Context(), "-a", mount, "-a-metrics", url, "-b", mount, "-b-metrics", url, "-run", "^save-seen$")
	if err != nil {
		t.Fatalf("run = %v\n%s", err, out)
	}
	if !strings.Contains(out, "save-seen (warm cache, 1 measured runs)") {
		t.Errorf("no report:\n%s", out)
	}
	isEmpty(t, mount)
}

func TestRunWarnsOfAnOlderClient(t *testing.T) {
	const inProgress = "flarefs_server_calls_in_flight 0\n" +
		"flarefs_chunk_transfers_in_flight{direction=\"upload\"} 0\n" +
		"flarefs_chunk_transfers_in_flight{direction=\"download\"} 0\n"
	older := metricsServer(t, nil)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(inProgress))
	}))
	t.Cleanup(srv.Close)
	tests := []struct {
		name, a, b string
		warned     []string // the Sessions
	}{
		{"both older", older, older, []string{"a", "b"}},
		{"one older", srv.URL, older, []string{"b"}},
		{"neither", srv.URL, srv.URL, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mount := t.TempDir()
			var stdout, stderr bytes.Buffer
			// Two scenarios, as each mount is warned of once.
			err := run(t.Context(), append(append([]string{}, fast...), "-a", mount, "-a-metrics", tt.a, "-b", mount, "-b-metrics", tt.b,
				"-run", "^(save-seen|create-rename-delete)$"), &stdout, &stderr)
			if err != nil {
				t.Fatalf("run = %v\n%s", err, stderr.String())
			}
			for _, name := range []string{"save-seen", "create-rename-delete"} {
				if !strings.Contains(stdout.String(), name+" (warm cache, 1 measured runs)") {
					t.Errorf("no report of %s:\n%s", name, stdout.String())
				}
			}
			for _, s := range []string{"a", "b"} {
				want := 0
				if slices.Contains(tt.warned, s) {
					want = 1
				}
				if got := strings.Count(stderr.String(), "warning: the mount of Session "+s+" "); got != want {
					t.Errorf("%d warnings of Session %s's mount, want %d:\n%s", got, s, want, stderr.String())
				}
			}
		})
	}
}

func TestRunWarnsOfAnOlderClientAfterARestart(t *testing.T) {
	mount := t.TempDir()
	log := filepath.Join(t.TempDir(), "restarts")
	// The restart command starts a client without the gauges.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if _, err := os.Stat(log); err == nil {
			return
		}
		_, _ = w.Write([]byte("flarefs_server_calls_in_flight 0\n" +
			"flarefs_chunk_transfers_in_flight{direction=\"upload\"} 0\n" +
			"flarefs_chunk_transfers_in_flight{direction=\"download\"} 0\n"))
	}))
	t.Cleanup(srv.Close)
	var stdout, stderr bytes.Buffer
	err := run(t.Context(), append(append([]string{}, fast...), "-a", mount, "-a-metrics", srv.URL,
		"-run", "^lookup-missing$", "-repeat", "2", "-restart", `echo restarted >> "`+log+`"`), &stdout, &stderr)
	if err != nil {
		t.Fatalf("run = %v\n%s", err, stderr.String())
	}
	if got := strings.Count(stderr.String(), "warning: the mount of Session a "); got != 1 {
		t.Errorf("%d warnings, want 1:\n%s", got, stderr.String())
	}
}

func TestRunRefusesAnExistingFolder(t *testing.T) {
	mount := t.TempDir()
	kept := filepath.Join(mount, "work", "keep.txt")
	if err := os.Mkdir(filepath.Dir(kept), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(kept, []byte("mine"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := bench(t.Context(), "-a", mount, "-a-metrics", metricsServer(t, nil), "-folder", "work")
	if err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Errorf("run = %v, want a refusal of the existing folder", err)
	}
	if b, err := os.ReadFile(kept); err != nil || string(b) != "mine" {
		t.Errorf("the existing folder's file is %q, %v, want it untouched", b, err)
	}
}

func TestRunRemovesTheFolderWhenInterrupted(t *testing.T) {
	mount := t.TempDir()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var requests atomic.Int32
	url := metricsServer(t, func() {
		if requests.Add(1) == 5 {
			cancel()
		}
	})
	_, err := bench(ctx, "-a", mount, "-a-metrics", url, "-run", "^create-rename-delete$")
	if err == nil || !strings.Contains(err.Error(), "1 of 1 scenarios failed") {
		t.Errorf("run = %v, want the interrupted scenario to fail", err)
	}
	isEmpty(t, mount)
}

func TestRunRefuses(t *testing.T) {
	url := metricsServer(t, nil)
	down := httptest.NewServer(http.NotFoundHandler())
	down.Close()
	tests := []struct {
		name string
		args []string
		want string
	}{
		{"no mount", []string{"-a-metrics", url}, "-a and -a-metrics are required"},
		{"no metrics", []string{"-a", "MOUNT"}, "-a and -a-metrics are required"},
		{"own mounts and a running one", []string{"-volume", "v", "-flarefs", "flarefs", "-a", "MOUNT", "-a-metrics", url}, "can't go with -a, -b or -restart"},
		{"own mounts and a restart command", []string{"-volume", "v", "-flarefs", "flarefs", "-restart", "true"}, "can't go with -a, -b or -restart"},
		{"own mounts with no program", []string{"-volume", "v"}, "-volume needs -flarefs"},
		{"own mounts with a program that isn't there", []string{"-volume", "v", "-flarefs", filepath.Join("MOUNT", "none")}, "-flarefs: "},
		{"a server for a running mount", []string{"-a", "MOUNT", "-a-metrics", url, "-server", "https://x.example"}, "-flarefs and -server go with -volume"},
		{"b without its metrics", []string{"-a", "MOUNT", "-a-metrics", url, "-b", "MOUNT"}, "-b and -b-metrics go together"},
		{"an absolute folder", []string{"-a", "MOUNT", "-a-metrics", url, "-folder", filepath.Join(os.TempDir(), "x")}, "isn't a path inside the mount"},
		{"a folder outside the mount", []string{"-a", "MOUNT", "-a-metrics", url, "-folder", "../x"}, "isn't a path inside the mount"},
		{"a bad pattern", []string{"-a", "MOUNT", "-a-metrics", url, "-run", "("}, "-run"},
		{"a negative repeat", []string{"-a", "MOUNT", "-a-metrics", url, "-repeat", "-1"}, "below zero"},
		{"an argument", []string{"-a", "MOUNT", "-a-metrics", url, "extra"}, "unexpected arguments: extra"},
		{"no scenario matches", []string{"-a", "MOUNT", "-a-metrics", url, "-run", "^nothing$"}, "no scenario to run"},
		{"metrics down", []string{"-a", "MOUNT", "-a-metrics", down.URL}, "the mount of Session a"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mount := t.TempDir()
			args := make([]string, len(tt.args))
			for i, a := range tt.args {
				args[i] = strings.ReplaceAll(a, "MOUNT", mount)
			}
			_, err := bench(t.Context(), args...)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("run = %v, want an error containing %q", err, tt.want)
			}
			isEmpty(t, mount)
		})
	}
}

func TestMetricsURL(t *testing.T) {
	tests := []struct{ in, want string }{
		{"127.0.0.1:9464", "http://127.0.0.1:9464/metrics"},
		{"[::1]:9464", "http://[::1]:9464/metrics"},
		{"https://example.test/m", "https://example.test/m"},
	}
	for _, tt := range tests {
		if got := metricsURL(tt.in); got != tt.want {
			t.Errorf("metricsURL(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

func TestConvert(t *testing.T) {
	out := filepath.Join(t.TempDir(), "word.scn")
	var stdout, stderr bytes.Buffer
	err := run(t.Context(), []string{"convert", "-name", "word", "-root", `\\flarefs\board\Board Papers`, "-doc", "Quarterly Report.docx",
		"-process", "WINWORD.EXE", "-o", out, filepath.Join("..", "..", "internal", "scenario", "testdata", "procmon-word.csv")}, &stdout, &stderr)
	if err != nil {
		t.Fatalf("convert = %v\n%s", err, stderr.String())
	}
	b, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := scenario.Parse(bytes.NewReader(b), "word"); err != nil {
		t.Errorf("the scenario written doesn't parse: %v", err)
	}
	if want := "flarefs-bench: 31 operations, 0 of them guesses to review."; !strings.Contains(stderr.String(), want) {
		t.Errorf("stderr = %q, want it to contain %q", stderr.String(), want)
	}
}

func TestConvertRefuses(t *testing.T) {
	tests := []struct {
		name string
		args []string
		want string
	}{
		{"no capture", []string{"convert", "-name", "x", "-root", `X:\D`, "-doc", "a.docx"}, "one capture file"},
		{"a missing capture", []string{"convert", "-name", "x", "-root", `X:\D`, "-doc", "a.docx", filepath.Join(t.TempDir(), "none.csv")}, "opening the capture"},
		{"no root", []string{"convert", "-name", "x", "-doc", "a.docx", filepath.Join("..", "..", "internal", "scenario", "testdata", "procmon-word.csv")}, "root"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			if err := run(t.Context(), tt.args, &stdout, &stderr); err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("run = %v, want an error containing %q", err, tt.want)
			}
		})
	}
}
