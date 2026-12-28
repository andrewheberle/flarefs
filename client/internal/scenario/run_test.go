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
	"testing/synctest"
	"time"

	flarefsv1 "github.com/andrewheberle/flarefs/client/internal/gen/flarefs/v1"
	"github.com/andrewheberle/flarefs/client/internal/metrics"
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

func (f *filesTarget) Counts(ctx context.Context, _ string) (Counts, InFlight, error) {
	c, _, err := Scrape(ctx, http.DefaultClient, f.url)
	return c, InFlight{}, err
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

// rowsTarget is a filesTarget whose server also counts rows: one read by a
// lookup for each file there is, 100 more in run 1, and one written by an
// alarm each time it's asked.
type rowsTarget struct {
	*filesTarget
	asked int64
}

func (r *rowsTarget) Rows(context.Context) (*Rows, error) {
	r.asked++
	var read int64
	err := filepath.WalkDir(string(r.Folder), func(p string, d fs.DirEntry, err error) error {
		if err == nil && d.Type().IsRegular() {
			read++
			if filepath.Base(filepath.Dir(p)) == "run1" {
				read += 100
			}
		}
		return err
	})
	return &Rows{Calls: map[string]RowCount{"lookup": {Read: read}}, Apart: map[string]RowCount{"alarm": {Written: r.asked}}}, err
}

func TestRunCountsRows(t *testing.T) {
	tests := []struct {
		name, header string
		want         Counts
		varied       bool
		repeat       int
	}{
		// The chunks of fixed content are new to the server in run 1 alone.
		{"fixed content leaves run 1 out", "content fixed\nrepeat 3\n", Counts{"rows_read": 1}, false, 0},
		{"a warmup leaves it out already", "content fixed\nrepeat 2\nwarmup 1\n", Counts{"rows_read": 1}, false, 0},
		{"random content keeps it", "repeat 2\n", Counts{"rows_read": 101}, true, 0},
		{"nothing is left of one run", "content fixed\n", nil, false, 0},
		{"fewer runs than the scenario's", "content fixed\nrepeat 4\n", Counts{"rows_read": 1}, false, 2},
		{"more runs make more folders", "repeat 2\n", nil, false, 3},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			sc, err := Parse(strings.NewReader(tt.header+"action add\nseed a.txt 10 ok\n"), "rows")
			if err != nil {
				t.Fatal(err)
			}
			r, err := Run(t.Context(), sc, &rowsTarget{filesTarget: newFilesTarget(t)}, Options{Repeat: tt.repeat, Quiet: 10 * time.Millisecond})
			if err != nil {
				t.Fatal(err)
			}
			a := r.Actions[0]
			if !reflect.DeepEqual(a.Counts[Volume], tt.want) || a.Varied[Volume] != tt.varied || r.RowsCounted() != (tt.want != nil) {
				t.Errorf("rows %v (varied %v, counted %v), want %v (varied %v)", a.Counts[Volume], a.Varied, r.RowsCounted(), tt.want, tt.varied)
			}
			if got := len(r.Varied()) > 0; got != tt.varied {
				t.Errorf("varied actions %v, want some: %v", r.Varied(), tt.varied)
			}
			if len(a.TimesMS) != r.Runs {
				t.Errorf("%d times of %d measured runs: the times still use run 1", len(a.TimesMS), r.Runs)
			}
			if tt.want == nil {
				return
			}
			split := &Rows{Calls: map[string]RowCount{"lookup": {Read: tt.want["rows_read"]}}, Apart: map[string]RowCount{"alarm": {Written: 1}}}
			if !reflect.DeepEqual(a.Rows, split) {
				t.Errorf("by kind of call: %v, want %v", a.Rows, split)
			}
		})
	}
}

// TestRunMakesItsFoldersFirst checks that every run has the same folders
// beside its own, as the rows a listing reads depend on them.
func TestRunMakesItsFoldersFirst(t *testing.T) {
	sc, err := Parse(strings.NewReader("repeat 2\naction a\nlist . ok\n"), "folders")
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name   string
		repeat int
		want   []string
	}{
		{"the scenario's runs", 0, []string{"run1", "run2", "spare"}},
		{"fewer runs", 1, []string{"run1", "run2", "spare"}},
		{"more runs", 3, []string{"run1", "run2", "run3", "spare"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			logf := func(string, ...any) {
				var got []string
				entries, err := os.ReadDir(dir)
				for _, e := range entries {
					got = append(got, e.Name())
				}
				if err != nil || !reflect.DeepEqual(got, tt.want) {
					t.Errorf("folders %v, %v after a run, want %v", got, err, tt.want)
				}
			}
			if _, err := Run(t.Context(), sc, Folder(dir), Options{Repeat: tt.repeat, Logf: logf}); err != nil {
				t.Fatal(err)
			}
		})
	}
}

// releasesTarget is a plain folder where each new file sends a Release that
// isn't waited for, as a close does, counted by the client's own metrics.
type releasesTarget struct {
	Folder
	m *metrics.Metrics
	// held is how long the server takes to answer the nth Release, or less
	// than 0 for never.
	held func(n int) time.Duration
	sent int
}

func (r *releasesTarget) Call(context.Context, *flarefsv1.ClientMessage) (*flarefsv1.Reply, error) {
	return nil, errors.New("only Releases are sent")
}

func (r *releasesTarget) Send(context.Context, *flarefsv1.ClientMessage) (func(context.Context) (*flarefsv1.Reply, error), error) {
	held := r.held(r.sent)
	return func(ctx context.Context) (*flarefsv1.Reply, error) {
		if held < 0 {
			<-ctx.Done()
			return nil, ctx.Err()
		}
		return &flarefsv1.Reply{}, sleep(ctx, held)
	}, nil
}

func (r *releasesTarget) Counts(ctx context.Context, _ string) (Counts, InFlight, error) {
	files := 0
	err := filepath.WalkDir(string(r.Folder), func(_ string, d fs.DirEntry, err error) error {
		if err == nil && d.Type().IsRegular() {
			files++
		}
		return err
	})
	if err != nil {
		return nil, InFlight{}, err
	}
	for r.sent < files {
		r.sent++
		wait, err := r.m.Calls(r).Send(ctx, &flarefsv1.ClientMessage{Call: &flarefsv1.ClientMessage_Release{Release: &flarefsv1.Release{}}})
		if err != nil {
			return nil, InFlight{}, err
		}
		go func() { _, _ = wait(ctx) }()
	}
	rec := httptest.NewRecorder()
	r.m.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	c, f, err := ParseMetrics(rec.Body)
	if err == nil && f == nil {
		err = errors.New("the metrics don't say what's in progress")
	}
	if err != nil {
		return nil, InFlight{}, err
	}
	return c, *f, nil
}

const closes = "repeat 3\naction close\nseed x 1 ok\naction after\nstat x ok\n"

func TestRunWaitsForALateReply(t *testing.T) {
	sc, err := Parse(strings.NewReader(closes), "closes")
	if err != nil {
		t.Fatal(err)
	}
	synctest.Test(t, func(t *testing.T) {
		// Only run 2's reply is later than the quiet time.
		tgt := &releasesTarget{Folder: Folder(t.TempDir()), m: metrics.New(), held: func(n int) time.Duration {
			if n == 2 {
				return 2 * DefaultQuiet
			}
			return 0
		}}
		r, err := Run(t.Context(), sc, tgt, Options{})
		if err != nil {
			t.Fatal(err)
		}
		want := map[string]Counts{"close": {"release": 1}, "after": {}}
		for _, a := range r.Actions {
			if !reflect.DeepEqual(a.Counts["a"], want[a.Name]) || a.Varied != nil {
				t.Errorf("%s: counts %v, want %v in every run, got %v", a.Name, a.Counts["a"], want[a.Name], a.PerRun)
			}
		}
	})
}

func TestRunGivesUpOnWhatNeverFinishes(t *testing.T) {
	sc, err := Parse(strings.NewReader(closes), "closes")
	if err != nil {
		t.Fatal(err)
	}
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		tgt := &releasesTarget{Folder: Folder(t.TempDir()), m: metrics.New(), held: func(int) time.Duration { return -1 }}
		start := time.Now()
		_, err := Run(ctx, sc, tgt, Options{})
		const want = "still in progress after 30s: Session a: server calls 1, chunk uploads 0, chunk downloads 0"
		if err == nil || err.Error() != want {
			t.Errorf("Run = %v, want %q", err, want)
		}
		if took := time.Since(start); took < settleWithin || took > settleWithin+time.Second {
			t.Errorf("gave up after %s, want %s", took, settleWithin)
		}
	})
}

// busyTarget is a plain folder whose counts never change, and whose Session
// b has something in progress until a time.
type busyTarget struct {
	Folder
	busy  InFlight
	until time.Time
}

func (b *busyTarget) Counts(_ context.Context, session string) (Counts, InFlight, error) {
	if session == "b" && time.Now().Before(b.until) {
		return Counts{"open": 1}, b.busy, nil
	}
	return Counts{"open": 1}, InFlight{}, nil
}

func TestSettleWaitsForEverySession(t *testing.T) {
	tests := []struct {
		name    string
		busy    InFlight
		takes   time.Duration
		wantErr string
	}{
		{"a call", InFlight{Calls: 1}, time.Second, ""},
		{"an upload", InFlight{Uploads: 1}, time.Second, ""},
		{"a download", InFlight{Downloads: 1}, time.Second, ""},
		{"transfers that never finish", InFlight{Uploads: 2, Downloads: 3}, time.Hour,
			"still in progress after 30s: Session b: server calls 0, chunk uploads 2, chunk downloads 3"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				start := time.Now()
				_, err := settle(t.Context(), &busyTarget{busy: tt.busy, until: start.Add(tt.takes)}, []string{"a", "b"}, DefaultQuiet)
				if tt.wantErr != "" {
					if err == nil || err.Error() != tt.wantErr {
						t.Errorf("settle = %v, want %q", err, tt.wantErr)
					}
					return
				}
				if err != nil {
					t.Fatal(err)
				}
				// The quiet time starts once nothing is in progress.
				if took := time.Since(start); took < tt.takes+DefaultQuiet || took > tt.takes+DefaultQuiet+100*time.Millisecond {
					t.Errorf("settled after %s, want about %s", took, tt.takes+DefaultQuiet)
				}
			})
		})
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
	ar := summarise("act", []string{"a"}, perRun, nil, []time.Duration{3 * time.Millisecond, time.Millisecond, 2 * time.Millisecond})
	if !ar.Varied["a"] || len(ar.PerRun) != 3 {
		t.Errorf("varied %v, %d runs kept", ar.Varied, len(ar.PerRun))
	}
	if ar.MedianMS != 2 || ar.P90MS != 3 {
		t.Errorf("median %v, p90 %v, want 2 and 3", ar.MedianMS, ar.P90MS)
	}
	// fs/ counters alone differing isn't a variation.
	ar = summarise("act", []string{"a"}, perRun[:2], nil, nil)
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
