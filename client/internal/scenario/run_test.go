package scenario

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"
)

// TestScenariosMatchTheLocalFileSystem runs every embedded scenario for
// this platform against a plain folder, so a scenario that records the
// wrong status fails here, and not as a FlareFS bug.
func TestScenariosMatchTheLocalFileSystem(t *testing.T) {
	all, err := All()
	if err != nil {
		t.Fatal(err)
	}
	for _, sc := range all {
		t.Run(sc.Name, func(t *testing.T) {
			if !sc.RunsOn(runtime.GOOS) {
				t.Skipf("runs on %v only", sc.Platforms)
			}
			r, err := Run(context.Background(), sc, Folder(t.TempDir()), Options{Repeat: 2})
			if err != nil {
				t.Fatal(err)
			}
			if len(r.Actions) != len(sc.Actions) {
				t.Errorf("%d action results for %d actions", len(r.Actions), len(sc.Actions))
			}
		})
	}
}

// filesTarget is a plain folder with a fake metrics endpoint, which
// serves the number of files in the folder as the count of open calls,
// and counts restarts, and those that kept the cache.
type filesTarget struct {
	Folder
	url             string
	restarts, kepts int
}

func (f *filesTarget) Counts(ctx context.Context, _ string) (Counts, error) {
	return Scrape(ctx, http.DefaultClient, f.url)
}

func (f *filesTarget) Restart(_ context.Context, keep bool) error {
	f.restarts++
	if keep {
		f.kepts++
	}
	return nil
}

func newFilesTarget(t *testing.T) *filesTarget {
	dir := t.TempDir()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		n := 0
		_ = filepath.WalkDir(dir, func(_ string, d fs.DirEntry, err error) error {
			if err == nil && d.Type().IsRegular() {
				n++
			}
			return nil
		})
		_, _ = fmt.Fprintf(w, "flarefs_server_call_duration_seconds_count{call=\"open\",outcome=\"ok\"} %d\n", n)
		_, _ = fmt.Fprintf(w, "flarefs_fs_operation_duration_seconds_count{op=\"Create\",outcome=\"ok\"} %d\n", n)
	}))
	t.Cleanup(srv.Close)
	return &filesTarget{Folder: Folder(dir), url: srv.URL}
}

func TestRunCountsEachAction(t *testing.T) {
	sc, err := Parse(strings.NewReader(`cache cold
repeat 3
warmup 1
setup
seed setup.txt 10 ok
action two
seed a.txt 10 ok
seed b.txt 10 ok
action none
stat a.txt ok
action removed
open h a.txt open d rwd ok
delete h on ok
close h ok
`), "counted")
	if err != nil {
		t.Fatal(err)
	}
	tgt := newFilesTarget(t)
	r, err := Run(context.Background(), sc, tgt, Options{Quiet: 10 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	if r.Runs != 2 || tgt.restarts != 3 || tgt.kepts != 0 {
		t.Errorf("%d measured runs and %d restarts, %d keeping the cache, want 2, 3 and 0", r.Runs, tgt.restarts, tgt.kepts)
	}
	want := map[string]Counts{
		"two":     {"open": 2, "fs/Create": 2},
		"none":    {},
		"removed": {"open": -1, "fs/Create": -1},
	}
	for _, a := range r.Actions {
		if !reflect.DeepEqual(a.Counts["a"], want[a.Name]) || a.Varied != nil {
			t.Errorf("%s: counts %v (varied %v), want %v", a.Name, a.Counts["a"], a.Varied, want[a.Name])
		}
		if len(a.TimesMS) != 2 {
			t.Errorf("%s: %d times, want 2", a.Name, len(a.TimesMS))
		}
	}
	var report strings.Builder
	if err := Report(&report, r); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(report.String(), "a: open 2, fs/Create 2") {
		t.Errorf("the report lacks the counts:\n%s", report.String())
	}
}

func TestRunKeepsTheCache(t *testing.T) {
	sc, err := Parse(strings.NewReader(`cache kept
repeat 2
setup
seed setup.txt 10 ok
action none
stat setup.txt ok
`), "kept")
	if err != nil {
		t.Fatal(err)
	}
	tgt := newFilesTarget(t)
	r, err := Run(context.Background(), sc, tgt, Options{Quiet: 10 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	if r.Cache != "kept" || tgt.restarts != 2 || tgt.kepts != 2 {
		t.Errorf("cache %q, %d restarts, %d keeping the cache, want kept, 2 and 2", r.Cache, tgt.restarts, tgt.kepts)
	}
}

func TestRunContent(t *testing.T) {
	tests := []struct {
		name   string
		header string
		// same is whether every run, in both invocations, seeds the same
		// content.
		same bool
	}{
		{"random by default", "", false},
		{"fixed", "content fixed\n", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			sc, err := Parse(strings.NewReader(tt.header+"repeat 2\nsetup\nseed doc.bin 4096 ok\nmkdir many ok\nseeds many 2 512 ok\naction a\nstat doc.bin ok\n"), "content")
			if err != nil {
				t.Fatal(err)
			}
			var files [][]byte
			for range 2 {
				tgt := newFilesTarget(t)
				if _, err := Run(context.Background(), sc, tgt, Options{Quiet: 10 * time.Millisecond}); err != nil {
					t.Fatal(err)
				}
				for _, run := range []string{"run1", "run2"} {
					for _, name := range []string{"doc.bin", "many/f002"} {
						b, err := os.ReadFile(filepath.Join(tgt.Dir("a"), run, filepath.FromSlash(name)))
						if err != nil {
							t.Fatal(err)
						}
						files = append(files, b)
					}
				}
			}
			for i := 2; i < len(files); i++ {
				if got := string(files[i]) == string(files[i%2]); got != tt.same {
					t.Errorf("file %d matches the first run's: %v, want %v", i, got, tt.same)
				}
			}
		})
	}
}

func TestRunStopsAtADifferentStatus(t *testing.T) {
	sc, err := Parse(strings.NewReader("setup\nseed x 1 ok\naction look\nstat x notfound\n"), "wrong")
	if err != nil {
		t.Fatal(err)
	}
	_, err = Run(context.Background(), sc, Folder(t.TempDir()), Options{})
	var re *ResultError
	if !errors.As(err, &re) {
		t.Fatalf("Run = %v, want a *ResultError", err)
	}
	if want := "wrong, run 1, look, line 4 (stat): want notfound, got ok"; re.Error() != want {
		t.Errorf("error = %q, want %q", re.Error(), want)
	}
}

func TestRunFind(t *testing.T) {
	// A search for one name finds it only where it is, in the case given.
	sc, err := Parse(strings.NewReader("setup\nmkdir d ok\nseed d/x 1 ok\naction look\nfind d/x ok\nfind d/y notfound\nfind x notfound\nfind e/x notfound\n"), "find")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Run(context.Background(), sc, Folder(t.TempDir()), Options{}); err != nil {
		t.Error(err)
	}
}

func TestRunClosesHandlesWhenItStops(t *testing.T) {
	// The Handle shares nothing, so on Windows the file can't be deleted
	// while it's open.
	sc, err := Parse(strings.NewReader("setup\nseed x 1 ok\naction look\nopen h x open r - ok\nstat x notfound\n"), "stops")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if _, err := Run(context.Background(), sc, Folder(dir), Options{}); err == nil {
		t.Fatal("Run succeeded, want it to stop at the stat")
	}
	path := filepath.Join(dir, "run1", "x")
	switch runtime.GOOS {
	case "linux":
		fds, err := os.ReadDir("/proc/self/fd")
		if err != nil {
			t.Fatal(err)
		}
		for _, fd := range fds {
			if target, _ := os.Readlink(filepath.Join("/proc/self/fd", fd.Name())); target == path {
				t.Errorf("descriptor %s is still open on %s", fd.Name(), path)
			}
		}
	case "windows":
		if err := os.Remove(path); err != nil {
			t.Errorf("removing the file after Run stopped: %v", err)
		}
	}
}

// runText runs the scenario in text against a new plain folder, once.
func runText(t *testing.T, text string) (*Result, string, error) {
	t.Helper()
	sc, err := Parse(strings.NewReader(text), "both")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	r, err := Run(t.Context(), sc, Folder(dir), Options{})
	return r, dir, err
}

func TestRunTimesTheForeground(t *testing.T) {
	r, _, err := runText(t, `setup
seed x 1 ok
action both
& wait 2000 ok
& stat x ok
wait 500 ok
stat x ok
wait 500 ok
stat x ok
action alone
wait 500 ok
stat x ok
`)
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range r.Actions {
		if a.MedianMS >= 500 {
			t.Errorf("%s took %v ms, want the stats' time only", a.Name, a.MedianMS)
		}
	}
	if r.NotOverlapped != nil {
		t.Errorf("not overlapped: %v, want none", r.NotOverlapped)
	}
}

func TestRunEndsWithTheBackground(t *testing.T) {
	// The second action's stat finds what the background made after the
	// foreground ended.
	_, _, err := runText(t, "action both\n& wait 1000 ok\n& mkdir d ok\nstat d notfound\naction after\nstat d ok\n")
	if err != nil {
		t.Error(err)
	}
}

func TestRunReportsWhatDidNotOverlap(t *testing.T) {
	r, _, err := runText(t, `repeat 2
setup
seed x 1 ok
action early
& wait 1000 ok
stat x ok
action late
& stat x ok
wait 500 ok
stat x ok
find x ok
`)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, n := range r.NotOverlapped {
		got = append(got, n.String())
	}
	want := []string{
		"run 1, late, line 10 (stat): the background had already ended, so its time means nothing",
		"run 1, late, line 11 (find): the background had already ended, so its time means nothing",
		"run 2, late, line 10 (stat): the background had already ended, so its time means nothing",
		"run 2, late, line 11 (find): the background had already ended, so its time means nothing",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("not overlapped:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestRunStopsAtEitherSidesStatus(t *testing.T) {
	tests := []struct {
		name, ops, want string
	}{
		// Each other side is still at work, on its own Handle, when the
		// status differs, and stops without its last operation.
		{"background", "& wait 50 ok\n& stat x notfound\nopen h x open rw rwd ok\nwait 2000 ok\nwrite h 0 1 ok\nmkdir d ok\n",
			"both, run 1, act, line 5 (stat): want notfound, got ok"},
		{"foreground", "& open h x open rw rwd ok\n& wait 2000 ok\n& write h 0 1 ok\n& mkdir d ok\nwait 50 ok\nstat x notfound\n",
			"both, run 1, act, line 9 (stat): want notfound, got ok"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, dir, err := runText(t, "setup\nseed x 1 ok\naction act\n"+tt.ops)
			var re *ResultError
			if !errors.As(err, &re) || re.Error() != tt.want {
				t.Errorf("Run = %v, want %q", err, tt.want)
			}
			if _, err := os.Stat(filepath.Join(dir, "run1", "d")); !errors.Is(err, fs.ErrNotExist) {
				t.Errorf("the other side went on: stat d = %v", err)
			}
		})
	}
}

func TestRunFixedContentWithABackground(t *testing.T) {
	// What each side writes is the same however the two interleave.
	content := func(background, foreground string) (string, string) {
		t.Helper()
		_, dir, err := runText(t, "content fixed\naction act\n& wait "+background+" ok\n& seed x 64 ok\n& wait 200 ok\nwait "+foreground+" ok\nseed y 64 ok\n")
		if err != nil {
			t.Fatal(err)
		}
		x, err := os.ReadFile(filepath.Join(dir, "run1", "x"))
		if err != nil {
			t.Fatal(err)
		}
		y, err := os.ReadFile(filepath.Join(dir, "run1", "y"))
		if err != nil {
			t.Fatal(err)
		}
		return string(x), string(y)
	}
	x1, y1 := content("0", "100")
	x2, y2 := content("100", "0")
	if x1 != x2 || y1 != y2 {
		t.Error("the content changed with the order the two sides wrote in")
	}
	if x1 == y1 {
		t.Error("both sides wrote the same content")
	}
}

func TestSummariseVaried(t *testing.T) {
	perRun := []map[string]Counts{
		{"a": {"open": 1, "fs/Read": 1}},
		{"a": {"open": 1, "fs/Read": 3}},
		{"a": {"open": 2}},
	}
	ar := summarise("act", []string{"a"}, perRun, []time.Duration{3 * time.Millisecond, time.Millisecond, 2 * time.Millisecond})
	if !ar.Varied["a"] || len(ar.PerRun) != 3 {
		t.Errorf("varied %v, %d runs kept", ar.Varied, len(ar.PerRun))
	}
	if ar.MedianMS != 2 || ar.P90MS != 3 {
		t.Errorf("median %v, p90 %v, want 2 and 3", ar.MedianMS, ar.P90MS)
	}
	// fs/ counters alone differing isn't a variation.
	ar = summarise("act", []string{"a"}, perRun[:2], nil)
	if ar.Varied != nil {
		t.Errorf("varied %v, want none", ar.Varied)
	}
}

func TestPercentile(t *testing.T) {
	v := []float64{10, 1, 9, 2, 8, 3, 7, 4, 6, 5}
	tests := []struct {
		p    float64
		want float64
	}{{0.5, 5}, {0.9, 9}, {1, 10}, {0.01, 1}}
	for _, tt := range tests {
		if got := percentile(v, tt.p); got != tt.want {
			t.Errorf("percentile(%v) = %v, want %v", tt.p, got, tt.want)
		}
	}
	if percentile(nil, 0.5) != 0 {
		t.Error("percentile of nothing isn't 0")
	}
}
