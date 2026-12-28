//go:build integration && bench

package integration

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/andrewheberle/flarefs/client/internal/data"
	"github.com/andrewheberle/flarefs/client/internal/scenario"
)

// The scenario suite (#162) runs with the bench tag as well as the
// integration tag:
//
//	go test -tags integration,bench -count=1 -v -run TestScenarios ./internal/integration/
//
// FLAREFS_BENCH_REPEAT overrides each scenario's repeat count,
// FLAREFS_BENCH_RESULTS names a file to write the results to as JSON, and
// FLAREFS_BENCH_UPDATE=1 writes each scenario's budget for this platform
// from the run, instead of checking it.

// This build is the suite's, so its server counts rows.
func init() { suiteWorker = "test/counting-worker.ts" }

// gap is the wait before each action: longer than the 1 s FUSE lets the
// kernel cache names and attributes for (gofuse.DefaultTimeout).
const gap = 1100 * time.Millisecond

// TestScenarios runs every scenario for this platform against mounts of
// the Volume through the proxy, one per Session, and checks each action's
// counts against the scenario's budget.
func TestScenarios(t *testing.T) {
	// Without jitter, so times stay comparable from run to run (#395).
	was := env.proxy.setJitter(false)
	t.Cleanup(func() { env.proxy.setJitter(was) })
	all, err := scenario.All()
	if err != nil {
		t.Fatal(err)
	}
	repeat := 0
	if v := os.Getenv("FLAREFS_BENCH_REPEAT"); v != "" {
		if repeat, err = strconv.Atoi(v); err != nil {
			t.Fatalf("FLAREFS_BENCH_REPEAT: %v", err)
		}
	}
	update := os.Getenv("FLAREFS_BENCH_UPDATE") == "1"
	results := &scenario.Results{Platform: runtime.GOOS, Target: scenario.HarnessTarget + ", proxy profile " + env.profile.name, CPU: scenario.CPU(), Started: time.Now().UTC()}
	var mu sync.Mutex
	t.Cleanup(func() {
		if path := os.Getenv("FLAREFS_BENCH_RESULTS"); path != "" {
			if err := results.WriteFile(path); err != nil {
				t.Error(err)
			}
		}
	})
	for _, sc := range all {
		t.Run(sc.Name, func(t *testing.T) {
			if !sc.RunsOn(runtime.GOOS) {
				t.Skipf("runs on %v only", sc.Platforms)
			}
			tgt := newMountsTarget(t, sc)
			watch := watchForStall(t, tgt)
			r, err := scenario.Run(t.Context(), sc, tgt, scenario.Options{Repeat: repeat, Gap: gap, Logf: watch.logf})
			watch.stop()
			if err != nil {
				t.Fatal(err)
			}
			if err := tgt.noteRetries(t.Context()); err != nil {
				t.Fatal(err)
			}
			if lost := lostConnection(tgt.all()...); lost != "" {
				t.Fatalf("the counts mean nothing: %s", lost)
			}
			var report bytes.Buffer
			_ = scenario.Report(&report, r)
			t.Logf("\n%s", report.String())
			// Before the result is kept or a budget written, as its times
			// and counts aren't those of a sound run.
			if err := tgt.retries.Err(); err != nil {
				t.Fatal(err)
			}
			if len(r.NotOverlapped) > 0 {
				for _, n := range r.NotOverlapped {
					t.Errorf("didn't overlap: %s", n)
				}
				return
			}
			mu.Lock()
			results.Scenarios = append(results.Scenarios, r)
			mu.Unlock()
			budget, err := scenario.LoadBudget(sc.Name)
			if err != nil {
				t.Fatal(err)
			}
			if !r.RowsCounted() {
				t.Log("the rows weren't counted, so they're neither checked nor written: they need the scenario's own number of runs or fewer, and 2 or more if its content is fixed")
			}
			if update {
				if varied := r.Varied(); len(varied) > 0 {
					t.Fatalf("the counts of %s differed between runs, so they can't be a budget", strings.Join(varied, ", "))
				}
				if err := budget.With(runtime.GOOS, r).WriteFile(filepath.Join("..", "scenario", scenario.Dir), sc); err != nil {
					t.Fatal(err)
				}
				t.Logf("wrote %s", scenario.BudgetFile(sc.Name))
				return
			}
			for _, m := range budget.Check(runtime.GOOS, r) {
				t.Error(m)
			}
		})
	}
}

// TestScenariosRetryScrapeEnds checks that a mount whose metrics never
// arrive fails noteRetries within its time limit, and that the watchdog can
// list the mounts to kill meanwhile. Its name has CI run it with
// TestScenarios.
func TestScenariosRetryScrapeEnds(t *testing.T) {
	asked := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = http.NewResponseController(w).Flush()
		close(asked)
		<-r.Context().Done()
	}))
	t.Cleanup(srv.Close)
	m := &mountsTarget{t: t, mounts: map[string]*mount{"a": {}}, addrs: map[string]string{"a": srv.Listener.Addr().String()}}
	// Without the limit, this ends the scrape, so the test can too.
	ctx, cancel := context.WithTimeout(t.Context(), 3*scrapeWithin)
	defer cancel()
	start := time.Now()
	noted := make(chan error, 1)
	go func() { noted <- m.noteRetries(ctx) }()
	<-asked
	listed := make(chan int, 1)
	go func() { listed <- len(m.all()) }()
	select {
	case n := <-listed:
		if n != 1 {
			t.Errorf("listed %d mounts, want 1", n)
		}
	case <-time.After(scrapeWithin / 2):
		t.Error("the watchdog can't list the mounts during a scrape")
	}
	if err := <-noted; err == nil {
		t.Error("noteRetries took metrics that never arrived")
	}
	if took := time.Since(start); took > 2*scrapeWithin {
		t.Errorf("noteRetries took %s, want about %s", took, scrapeWithin)
	}
}

// TestScenariosRetryQuotesTheLog checks that a retry fails the check with
// the line the mount logged of it, and no other. Its name has CI run it
// with TestScenarios.
func TestScenariosRetryQuotesTheLog(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = fmt.Fprintln(w, `flarefs_chunk_transfer_retries_total{direction="upload"} 1`)
	}))
	t.Cleanup(srv.Close)
	const line = `level=DEBUG msg="trying a chunk transfer again" direction=upload cause=EOF`
	log := filepath.Join(t.TempDir(), "mount.log")
	if err := os.WriteFile(log, []byte("level=INFO msg=mounted\n"+line+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	m := &mountsTarget{t: t, mounts: map[string]*mount{"a": {log: log}}, addrs: map[string]string{"a": srv.Listener.Addr().String()}}
	if err := m.noteRetries(t.Context()); err != nil {
		t.Fatal(err)
	}
	const want = "a chunk transfer stalled or failed: session a tried 1 upload requests again\n  session a: " + line
	if err := m.retries.Err(); err == nil || err.Error() != want {
		t.Errorf("Err = %v, want %s", err, want)
	}
}

// TestScenariosNeedWhatIsInProgress checks that a mount whose metrics don't
// say what's in progress is an error, rather than counts that may miss a
// late reply. Its name has CI run it with TestScenarios.
func TestScenariosNeedWhatIsInProgress(t *testing.T) {
	const counted = `flarefs_server_call_duration_seconds_count{call="release",outcome="ok"} 1` + "\n"
	const inProgress = "flarefs_server_calls_in_flight 1\n" +
		`flarefs_chunk_transfers_in_flight{direction="upload"} 0` + "\n" +
		`flarefs_chunk_transfers_in_flight{direction="download"} 0` + "\n"
	tests := []struct {
		name, metrics string
		wantErr       bool
	}{
		{"given", counted + inProgress, false},
		{"missing", counted, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				_, _ = fmt.Fprint(w, tt.metrics)
			}))
			t.Cleanup(srv.Close)
			m := &mountsTarget{t: t, addrs: map[string]string{"a": srv.Listener.Addr().String()}}
			c, f, err := m.Counts(t.Context(), "a")
			if tt.wantErr {
				if err == nil {
					t.Errorf("Counts = %v, %v, want an error", c, f)
				}
				return
			}
			if err != nil || c["release"] != 1 || f.Calls != 1 {
				t.Errorf("Counts = %v, %v, %v, want 1 release and 1 call in progress", c, f, err)
			}
		})
	}
}

// stallAfter is how long a scenario may go without finishing a run before
// it's taken to have stalled: over 5 times the longest that a passing run
// takes, about 53 s for one of write-large-file in CI.
const stallAfter = 5 * time.Minute

// stallWatch fails a scenario that stops making progress, and shows what
// its mounts and wrangler dev were doing. Without it, go test's own
// timeout ends the binary first, and neither log is shown (#564).
type stallWatch struct {
	t stallLog
	// after is stallAfter, and every how often it checks, except in tests.
	after, every time.Duration
	// hops returns the proxies the mounts' traffic passes.
	hops func() []*proxy

	mu   sync.Mutex
	last time.Time
	done chan struct{}
	once sync.Once
	wg   sync.WaitGroup
}

// stallLog is what a stallWatch needs of a *testing.T.
type stallLog interface {
	Helper()
	Logf(format string, args ...any)
	Errorf(format string, args ...any)
}

// watchForStall watches the scenario that t runs on tgt until stop.
func watchForStall(t *testing.T, tgt *mountsTarget) *stallWatch {
	w := newStallWatch(t, tgt, proxyHops, stallAfter, 10*time.Second)
	// Also on a Fatal, before the test ends, as the watch logs to t.
	t.Cleanup(w.stop)
	return w
}

// newStallWatch watches tgt, whose mounts' traffic passes hops, until stop: every
// so often, for a run that hasn't finished after so long.
func newStallWatch(t stallLog, tgt *mountsTarget, hops func() []*proxy, after, every time.Duration) *stallWatch {
	w := &stallWatch{t: t, after: after, every: every, hops: hops, last: time.Now(), done: make(chan struct{})}
	w.wg.Go(func() { w.watch(tgt) })
	return w
}

// logf logs as t.Logf does, and counts as progress.
func (w *stallWatch) logf(format string, args ...any) {
	w.t.Helper()
	w.mu.Lock()
	w.last = time.Now()
	w.mu.Unlock()
	w.t.Logf(format, args...)
}

// stop ends the watch, and waits for it.
func (w *stallWatch) stop() {
	w.once.Do(func() { close(w.done) })
	w.wg.Wait()
}

func (w *stallWatch) watch(tgt *mountsTarget) {
	tick := time.NewTicker(w.every)
	defer tick.Stop()
	for {
		select {
		case <-w.done:
			return
		case <-tick.C:
		}
		w.mu.Lock()
		idle := time.Since(w.last)
		w.mu.Unlock()
		if idle < w.after {
			continue
		}
		w.t.Errorf("no run finished for %s: the scenario has stalled", idle.Round(time.Second))
		// First, as the calls below take time, and killing the mounts ends
		// their requests.
		w.t.Logf("--- the proxies' unfinished requests, as it stalled:\n%s", hopsReport(w.hops()))
		for _, m := range tgt.all() {
			w.t.Logf("--- the end of the log of the mount on %s, as it stalled:\n%s", m.dir, lastLines(m.logText(), 300))
			w.t.Logf("--- the metrics of the mount on %s, as it stalled:\n%s", m.dir, mountMetrics(tgt, m))
		}
		if b, err := os.ReadFile(filepath.Join(env.tmp, "wrangler.log")); err == nil {
			w.t.Logf("--- the end of wrangler dev's log, as it stalled:\n%s", lastLines(string(b), 300))
		}
		// The file calls stuck on the mounts fail once their clients are
		// gone, so the scenario returns, and the test ends as a failure,
		// showing each mount's whole log and then wrangler dev's.
		for _, m := range tgt.all() {
			m.kill()
		}
		return
	}
}

// mountMetrics is the FlareFS series the mount m serves, without their
// histograms' buckets, or why they couldn't be had.
func mountMetrics(tgt *mountsTarget, m *mount) string {
	tgt.mu.Lock()
	var addr string
	for s, mnt := range tgt.mounts {
		if mnt == m {
			addr = tgt.addrs[s]
		}
	}
	tgt.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+addr+"/metrics", nil)
	if err != nil {
		return err.Error()
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err.Error()
	}
	defer func() { _ = resp.Body.Close() }()
	var out strings.Builder
	sc := bufio.NewScanner(resp.Body)
	for sc.Scan() {
		if line := sc.Text(); strings.HasPrefix(line, "flarefs_") && !strings.Contains(line, "_bucket{") {
			out.WriteString(line + "\n")
		}
	}
	if err := sc.Err(); err != nil {
		out.WriteString(err.Error())
	}
	return out.String()
}

// lastLines is the last n lines of s.
func lastLines(s string, n int) string {
	lines := strings.Split(strings.TrimRight(s, "\n"), "\n")
	if len(lines) > n {
		lines = append([]string{fmt.Sprintf("(%d lines before these)", len(lines)-n)}, lines[len(lines)-n:]...)
	}
	return strings.Join(lines, "\n")
}

// mountsTarget runs a scenario on mounts through the proxy, one for each
// of its Sessions, in a folder of its own.
type mountsTarget struct {
	t      *testing.T
	folder string
	mu     sync.Mutex
	mounts map[string]*mount
	addrs  map[string]string
	// retries counts what every mount so far tried again, as a budget
	// counts only the transfers that finished.
	retries scenario.RetryCheck
}

func newMountsTarget(t *testing.T, sc *scenario.Scenario) *mountsTarget {
	t.Helper()
	m := &mountsTarget{t: t, folder: "bench-" + sc.Name, mounts: map[string]*mount{}, addrs: map[string]string{}}
	for _, s := range sc.Sessions {
		m.mount(s, startMount(t, "", "--metrics-addr", "127.0.0.1:0"))
	}
	if err := os.Mkdir(m.mounts["a"].path(m.folder), 0o755); err != nil {
		t.Fatal(err)
	}
	return m
}

// mount records mnt as session's mount, with where it serves metrics.
func (m *mountsTarget) mount(session string, mnt *mount) {
	m.t.Helper()
	found := metricsAddr.FindStringSubmatch(mnt.logText())
	if found == nil {
		m.t.Fatalf("no metrics address in the log:\n%s", mnt.logText())
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.mounts[session], m.addrs[session] = mnt, found[1]
}

// scrapeWithin is how long noteRetries may take.
const scrapeWithin = 5 * time.Second

// noteRetries adds what the present mounts tried again to retries. It's
// called once for each mount, as it's replaced or the scenario ends.
func (m *mountsTarget) noteRetries(ctx context.Context) error {
	m.mu.Lock()
	addrs, mounts := maps.Clone(m.addrs), maps.Clone(m.mounts)
	m.mu.Unlock()
	// The stall watchdog needs the lock to kill a mount that doesn't answer,
	// and has stopped by the scenario's end.
	ctx, cancel := context.WithTimeout(ctx, scrapeWithin)
	defer cancel()
	for s, addr := range addrs {
		if err := m.retries.Add(ctx, http.DefaultClient, s, "http://"+addr+"/metrics", mounts[s].retryLines); err != nil {
			return err
		}
	}
	return nil
}

// retryLines returns the lines m logged of the chunk requests it tried
// again.
func (m *mount) retryLines() []string {
	var lines []string
	for line := range strings.Lines(m.logText()) {
		if strings.Contains(line, `msg="`+data.RetryMessage+`"`) {
			lines = append(lines, strings.TrimSpace(line))
		}
	}
	return lines
}

func (m *mountsTarget) all() []*mount {
	m.mu.Lock()
	defer m.mu.Unlock()
	var all []*mount
	for _, mnt := range m.mounts {
		all = append(all, mnt)
	}
	return all
}

func (m *mountsTarget) Dir(session string) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.mounts[session].path(m.folder)
}

func (m *mountsTarget) Counts(ctx context.Context, session string) (scenario.Counts, scenario.InFlight, error) {
	m.mu.Lock()
	addr := m.addrs[session]
	m.mu.Unlock()
	c, f, err := scenario.Scrape(ctx, http.DefaultClient, "http://"+addr+"/metrics")
	if err != nil {
		return nil, scenario.InFlight{}, err
	}
	// The harness built the client, so without these the counts could miss
	// a late reply unnoticed.
	if f == nil {
		return nil, scenario.InFlight{}, errors.New("the mount's metrics don't say what's in progress")
	}
	return c, *f, nil
}

// Rows returns the rows the server has read and written for the Volume, from
// the route server/test/counting-worker.ts adds. It asks the server itself,
// so the proxy sees nothing more than the mounts' traffic.
func (m *mountsTarget) Rows(ctx context.Context) (*scenario.Rows, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+env.server+"/test/rows/"+volume, nil)
	if err != nil {
		return nil, fmt.Errorf("reading the rows: %w", err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("reading the rows: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("reading the rows: %s", resp.Status)
	}
	var rows scenario.Rows
	if err := json.NewDecoder(resp.Body).Decode(&rows); err != nil {
		return nil, fmt.Errorf("reading the rows: %w", err)
	}
	return &rows, nil
}

// Restart remounts every Session's mount, with an empty cache unless keep
// is set, then looks
// up the scenario's folder, so the cache holds the root's listing before
// the run is counted. A desktop's file services look in the root of every
// new mount (GNOME's trash looks up .Trash-UID there), which fetches the
// root's listing at a time of their choosing. Fetching it here first
// makes the counts the same with or without them, so a cold run counts
// the calls below the root. A cold run also empties the proxy's edge
// cache.
func (m *mountsTarget) Restart(ctx context.Context, keep bool) error {
	// Their counts go with them.
	if err := m.noteRetries(ctx); err != nil {
		return err
	}
	if !keep {
		// Cold at the edge too, as S4's first downloads were.
		env.proxy.forgetCache()
	}
	m.mu.Lock()
	mounts := make(map[string]*mount, len(m.mounts))
	for s, mnt := range m.mounts {
		mounts[s] = mnt
	}
	m.mu.Unlock()
	for s, mnt := range mounts {
		mnt = mnt.remount(keep)
		m.mount(s, mnt)
		if _, err := os.Stat(mnt.path(m.folder)); err != nil {
			return fmt.Errorf("looking up the scenario's folder after remounting: %w", err)
		}
	}
	return nil
}
