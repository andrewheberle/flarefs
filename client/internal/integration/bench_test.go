//go:build integration && bench

package integration

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"sync"
	"testing"
	"time"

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
	results := &scenario.Results{Platform: runtime.GOOS, Target: "integration harness, proxy profile " + env.profile.name, Started: time.Now().UTC()}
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
			r, err := scenario.Run(t.Context(), sc, tgt, scenario.Options{Repeat: repeat, Gap: gap, Logf: t.Logf})
			if err != nil {
				t.Fatal(err)
			}
			if lost := lostConnection(tgt.all()...); lost != "" {
				t.Fatalf("the counts mean nothing: %s", lost)
			}
			var report bytes.Buffer
			_ = scenario.Report(&report, r)
			t.Logf("\n%s", report.String())
			mu.Lock()
			results.Scenarios = append(results.Scenarios, r)
			mu.Unlock()
			budget, err := scenario.LoadBudget(sc.Name)
			if err != nil {
				t.Fatal(err)
			}
			if update {
				writeBudget(t, sc, budget.With(runtime.GOOS, r))
				return
			}
			for _, m := range budget.Check(runtime.GOOS, r) {
				t.Error(m)
			}
		})
	}
}

// writeBudget writes b as sc's budget, in the source tree.
func writeBudget(t *testing.T, sc *scenario.Scenario, b scenario.Budget) {
	t.Helper()
	var buf bytes.Buffer
	if err := b.Write(&buf, sc.ActionNames()); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join("..", "scenario", scenario.Dir, scenario.BudgetFile(sc.Name))
	if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Logf("wrote %s", path)
}

// mountsTarget runs a scenario on mounts through the proxy, one for each
// of its Sessions, in a folder of its own.
type mountsTarget struct {
	t      *testing.T
	folder string
	mu     sync.Mutex
	mounts map[string]*mount
	addrs  map[string]string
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

func (m *mountsTarget) Counts(ctx context.Context, session string) (scenario.Counts, error) {
	m.mu.Lock()
	addr := m.addrs[session]
	m.mu.Unlock()
	return scenario.Scrape(ctx, http.DefaultClient, "http://"+addr+"/metrics")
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
func (m *mountsTarget) Restart(_ context.Context, keep bool) error {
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
