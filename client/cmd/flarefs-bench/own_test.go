package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// fakeEnv, set to a folder, has the test binary stand in for flarefs: the
// folder's content/ is the Volume's content, and events what it did, a line
// each. fakeModeEnv has it fail in some way. fakeLagEnv is how long its
// process takes to end, whatever it's asked, once its mount has gone by itself.
const (
	fakeEnv     = "FLAREFS_BENCH_FAKE"
	fakeModeEnv = "FLAREFS_BENCH_FAKE_MODE"
	fakeLagEnv  = "FLAREFS_BENCH_FAKE_LAG"
)

// diesAt is which request for its metrics a mount that "dies-once" goes at.
const diesAt = 6

func TestMain(m *testing.M) {
	if dir := os.Getenv(fakeEnv); dir != "" && len(os.Args) > 1 && os.Args[1] == "mount" {
		if err := fakeFlarefs(dir, os.Getenv(fakeModeEnv), os.Args[2:]); err != nil {
			fmt.Fprintf(os.Stderr, "flarefs: %v\n", err)
			os.Exit(1)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// fakeFlarefs shows the content folder at the mountpoint, and serves metrics
// that never change, until it's interrupted.
func fakeFlarefs(dir, mode string, args []string) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	value := func(flag string) string {
		for i, a := range args {
			if a == flag {
				return args[i+1]
			}
			if v, ok := strings.CutPrefix(a, flag+"="); ok {
				return v
			}
		}
		return ""
	}
	event := func(format string, a ...any) {
		f, err := os.OpenFile(filepath.Join(dir, "events"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
		if err != nil {
			panic(err)
		}
		_, _ = fmt.Fprintf(f, format+"\n", a...)
		_ = f.Close()
	}
	cache, point := value("--cache-dir"), args[len(args)-1]
	kept, err := os.ReadDir(cache)
	if err != nil {
		return err
	}
	state := "cold"
	if len(kept) > 0 {
		state = "warm"
	}
	switch mode {
	case "signed-in-nowhere":
		return fmt.Errorf("no sign-in for https://flarefs.example.com: run \"flarefs login https://flarefs.example.com\"")
	case "no-mount":
		return fmt.Errorf("mounting %s: no such driver", point)
	case "signed-out":
		fmt.Fprintln(os.Stderr, `level=ERROR msg="signed out: the mount stays, and refuses every call until you sign in again" err="the server refused to renew the sign-in"`)
	case "no-restart":
		if b, _ := os.ReadFile(filepath.Join(dir, "events")); strings.Count(string(b), "start ") >= 1 {
			return fmt.Errorf("opening a session: the server didn't answer")
		}
	}
	if err := os.MkdirAll(filepath.Join(cache, "volumes"), 0o700); err != nil {
		return err
	}
	ln, err := net.Listen("tcp", value("--metrics-addr"))
	if err != nil {
		return err
	}
	dies, gone := make(chan struct{}), make(chan struct{})
	requests := 0
	srv := &http.Server{ReadHeaderTimeout: time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests++ // flarefs-bench asks one at a time
		if b, _ := os.ReadFile(filepath.Join(dir, "events")); mode == "dies-once" && requests == diesAt && !strings.Contains(string(b), "died") {
			event("died %s", point)
			close(dies)
			<-gone // so that the mount has gone for whoever reads the answer
		}
		_, _ = fmt.Fprint(w, "flarefs_server_calls_in_flight 0\n"+
			"flarefs_chunk_transfers_in_flight{direction=\"upload\"} 0\n"+
			"flarefs_chunk_transfers_in_flight{direction=\"download\"} 0\n")
	})}
	go func() { _ = srv.Serve(ln) }()
	fmt.Fprintf(os.Stderr, "level=INFO msg=\"serving metrics\" addr=%s metrics_path=/metrics\n", ln.Addr())
	unmount, err := fakeMount(filepath.Join(dir, "content"), point)
	if err != nil {
		return err
	}
	event("start %s %s", state, strings.Join(args, " "))
	fmt.Fprintln(os.Stderr, "level=INFO msg=mounted mountpoint="+point)
	select {
	case <-ctx.Done():
		unmount()
		event("stop %s", point)
		return nil
	case <-dies:
		unmount()
		close(gone)
		if lag := os.Getenv(fakeLagEnv); lag != "" {
			d, err := time.ParseDuration(lag)
			if err != nil {
				return err
			}
			time.Sleep(d)
		}
		return fmt.Errorf("the disk caught fire")
	}
}

// fake sets up the stand-in, and a temp folder of its own, and returns the
// stand-in's folder and the temp one.
func fake(t *testing.T, mode string) (dir, tmp string) {
	t.Helper()
	dir, tmp = t.TempDir(), t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "content"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv(fakeEnv, dir)
	t.Setenv(fakeModeEnv, mode)
	for _, name := range []string{"TMPDIR", "TMP", "TEMP"} {
		t.Setenv(name, tmp)
	}
	return dir, tmp
}

// ownBench runs the suite on mounts it starts with the stand-in.
func ownBench(ctx context.Context, t *testing.T, args ...string) (out string, err error) {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	err = run(ctx, slices.Concat(fast, []string{"-volume", "board-papers", "-flarefs", exe}, args), &stdout, &stderr)
	return stdout.String() + stderr.String(), err
}

// events returns what the stand-in did, by kind: "start", "stop" or "died".
func events(t *testing.T, dir string) map[string][]string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, "events"))
	if err != nil {
		t.Fatal(err)
	}
	got := map[string][]string{}
	for line := range strings.Lines(string(b)) {
		kind, rest, _ := strings.Cut(strings.TrimSpace(line), " ")
		got[kind] = append(got[kind], rest)
	}
	return got
}

// nothingLeft checks that the run removed the Volume's test folder and its
// own folders, and stopped every mount cleanly.
func nothingLeft(t *testing.T, dir, tmp string) {
	t.Helper()
	isEmpty(t, filepath.Join(dir, "content"))
	isEmpty(t, tmp)
	got := events(t, dir)
	if len(got["start"]) != len(got["stop"])+len(got["died"]) {
		t.Errorf("%d mounts started, but %d stopped cleanly and %d died", len(got["start"]), len(got["stop"]), len(got["died"]))
	}
}

func TestOwnMountsRunTheSuite(t *testing.T) {
	dir, tmp := fake(t, "")
	results := filepath.Join(t.TempDir(), "results.json")
	out, err := ownBench(t.Context(), t, "-server", "https://flarefs.example.com", "-results", results,
		"-run", "^(lookup-missing|save-seen|write-large-file-warm)$")
	if err != nil {
		t.Fatalf("run = %v\n%s", err, out)
	}
	for _, want := range []string{"lookup-missing (cold cache", "save-seen (warm cache", "write-large-file-warm (kept cache"} {
		if !strings.Contains(out, want) {
			t.Errorf("no report of %q:\n%s", want, out)
		}
	}
	nothingLeft(t, dir, tmp)

	// The first start, lookup-missing's cold restart, and
	// write-large-file-warm's, which keeps the cache: two Sessions each.
	starts := events(t, dir)["start"]
	var states, caches, points []string
	for _, s := range starts {
		f := strings.Fields(s)
		states = append(states, f[0])
		points = append(points, f[len(f)-1])
		caches = append(caches, f[slices.Index(f, "--cache-dir")+1])
		for _, want := range []string{" --ignore-device-settings ", " --metrics-addr 127.0.0.1:0 ", " https://flarefs.example.com board-papers "} {
			if !strings.Contains(s, want) {
				t.Errorf("a mount was started without %q: %s", want, s)
			}
		}
	}
	if want := []string{"cold", "cold", "cold", "cold", "warm", "warm"}; !slices.Equal(states, want) {
		t.Errorf("the mounts' caches were %v, want %v", states, want)
	}
	for name, got := range map[string][]string{"cache folder": caches, "mountpoint": points} {
		if slices.Sort(got); len(slices.Compact(got)) != 2 {
			t.Errorf("the mounts don't have a %s each: %v", name, got)
		}
	}

	b, err := os.ReadFile(results)
	if err != nil {
		t.Fatal(err)
	}
	for _, private := range []string{"flarefs.example.com", "board-papers"} {
		if strings.Contains(string(b), private) {
			t.Errorf("the results name %s:\n%s", private, b)
		}
	}
}

func TestOwnMountsOnlyWhatTheScenariosNeed(t *testing.T) {
	dir, tmp := fake(t, "")
	if out, err := ownBench(t.Context(), t, "-run", "^create-rename-delete$"); err != nil {
		t.Fatalf("run = %v\n%s", err, out)
	}
	nothingLeft(t, dir, tmp)
	starts := events(t, dir)["start"]
	if len(starts) != 1 {
		t.Fatalf("%d mounts started for one Session, want 1: %v", len(starts), starts)
	}
	// With no -server, flarefs works it out.
	if strings.Contains(starts[0], "http") {
		t.Errorf("flarefs was given a server: %s", starts[0])
	}
}

// TestOwnMountsSurviveAFailedScenario has Session a's mount die in the first
// scenario: the next still runs, on a new mount, and the working folder is
// removed, however long the dead mount's process takes to end.
func TestOwnMountsSurviveAFailedScenario(t *testing.T) {
	tests := []struct {
		name, lag, run, failed string
		reported               string // the scenario that still runs, if there is one
	}{
		{"ends at once", "0s", "^(create-rename-delete|lookup-missing)$", "1 of 2", "lookup-missing (cold cache"},
		{"ends later", "300ms", "^(create-rename-delete|lookup-missing)$", "1 of 2", "lookup-missing (cold cache"},
		{"only scenario, ends at once", "0s", "^create-rename-delete$", "1 of 1", ""},
		{"only scenario, ends later", "300ms", "^create-rename-delete$", "1 of 1", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir, tmp := fake(t, "dies-once")
			t.Setenv(fakeLagEnv, tt.lag)
			out, err := ownBench(t.Context(), t, "-run", tt.run)
			if err == nil || !strings.Contains(err.Error(), tt.failed+" scenarios failed: create-rename-delete") {
				t.Errorf("run = %v, want only the first scenario to fail\n%s", err, out)
			}
			for _, want := range []string{"the mount of Session a ended by itself: the disk caught fire", tt.reported} {
				if want != "" && !strings.Contains(out, want) {
					t.Errorf("the output lacks %q:\n%s", want, out)
				}
			}
			nothingLeft(t, dir, tmp)
		})
	}
}

func TestOwnMountsCleanUpWhenInterrupted(t *testing.T) {
	tests := []struct {
		name   string
		starts int // how many mounts have started when it's interrupted
	}{
		{"in a scenario", 1},
		{"after a restart", 2},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir, tmp := fake(t, "")
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			go func() {
				for ctx.Err() == nil {
					b, _ := os.ReadFile(filepath.Join(dir, "events"))
					if strings.Count(string(b), "start ") >= tt.starts {
						cancel()
					}
					time.Sleep(time.Millisecond)
				}
			}()
			out, err := ownBench(ctx, t, "-run", "^lookup-missing$", "-repeat", "50")
			if err == nil {
				t.Errorf("an interrupted run succeeded:\n%s", out)
			}
			nothingLeft(t, dir, tmp)
		})
	}
}

// newOwn makes the folders for one mount with the stand-in.
func newOwn(t *testing.T) *ownMounts {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cfg := &config{volume: "board-papers", flarefs: exe, mounts: map[string]string{}, metrics: map[string]string{}}
	own, err := newOwnMounts(cfg, []string{"a"}, os.Stderr)
	if err != nil {
		t.Fatal(err)
	}
	return own
}

// TestOwnMountsCleanUpBetweenMounts interrupts a cold restart while no mount
// is up, so that one has to be started to remove the working folder.
func TestOwnMountsCleanUpBetweenMounts(t *testing.T) {
	dir, tmp := fake(t, "")
	own := newOwn(t)
	if err := own.ensure(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(own.dirs["a"], "work", "run1"), 0o755); err != nil {
		t.Fatal(err)
	}
	interrupted, cancel := context.WithCancel(t.Context())
	cancel()
	if err := own.restart(interrupted, false); err == nil {
		t.Error("an interrupted restart succeeded")
	}
	own.folder = "work"
	if err := own.removeFolder(); err != nil {
		t.Error(err)
	}
	if err := own.close(); err != nil {
		t.Error(err)
	}
	isEmpty(t, filepath.Join(dir, "content"))
	isEmpty(t, tmp)
}

// TestOwnMountsReplaceOneThatStopsAnswering has a mount go while its process
// stays, and takes no notice of being asked to end.
func TestOwnMountsReplaceOneThatStopsAnswering(t *testing.T) {
	dir, tmp := fake(t, "dies-once")
	t.Setenv(fakeLagEnv, "2m")
	own := newOwn(t)
	var stderr bytes.Buffer
	own.stderr = &stderr
	if err := own.ensure(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(own.dirs["a"], "work", "run1"), 0o755); err != nil {
		t.Fatal(err)
	}
	own.folder = "work"
	for range diesAt {
		resp, err := http.Get(own.urls["a"])
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
	}

	// An interrupted run goes straight on to its clean-up.
	interrupted, cancel := context.WithCancel(t.Context())
	cancel()
	began := time.Now()
	if err := own.ensure(interrupted); !errors.Is(err, context.Canceled) {
		t.Errorf("ensure = %v, want it to be interrupted", err)
	}
	if took := time.Since(began); took >= stopWithin {
		t.Errorf("an interrupted run waited %v for the mount to end", took)
	}

	// Only for the mount that's gone, so that the new one has its full time.
	own.stopWithin = 50 * time.Millisecond
	if err := own.removeFolder(); err != nil {
		t.Error(err)
	}
	own.stopWithin = stopWithin
	if want := "the mount of Session a stopped answering"; !strings.Contains(stderr.String(), want) {
		t.Errorf("the output lacks %q:\n%s", want, stderr.String())
	}
	if err := own.close(); err != nil {
		t.Error(err)
	}
	nothingLeft(t, dir, tmp)
}

// TestOwnMountsSayWhenTheFolderCannotBeSeen cleans up through a new mount that
// doesn't show the working folder, which mustn't pass for having removed it.
func TestOwnMountsSayWhenTheFolderCannotBeSeen(t *testing.T) {
	dir, tmp := fake(t, "")
	own := newOwn(t)
	own.folder = "work"
	if err := own.removeFolder(); !errors.Is(err, os.ErrNotExist) || !strings.Contains(err.Error(), "work may still be in the Volume's root") {
		t.Errorf("removeFolder = %v, want it to say the folder wasn't removed", err)
	}
	if err := own.close(); err != nil {
		t.Error(err)
	}
	nothingLeft(t, dir, tmp)
}

// TestOwnMountsKeepWhatTheyDidNotMake puts a file where only flarefs-bench's
// own folders should be, as a Volume still mounted there would: it's left
// alone, and the run says so.
func TestOwnMountsKeepWhatTheyDidNotMake(t *testing.T) {
	for _, in := range []string{".", "mount-a"} {
		t.Run(in, func(t *testing.T) {
			if in == "mount-a" && os.PathSeparator == '\\' {
				t.Skip("a mount on Windows has no folder")
			}
			_, tmp := fake(t, "")
			own := newOwn(t)
			kept := filepath.Join(own.root, in, "folder", "keep.txt")
			if err := os.Mkdir(filepath.Dir(kept), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(kept, []byte("mine"), 0o644); err != nil {
				t.Fatal(err)
			}
			if err := own.close(); err == nil || !strings.Contains(err.Error(), "cleaning up "+tmp) {
				t.Errorf("close = %v, want it to name the folder it left", err)
			}
			if b, err := os.ReadFile(kept); err != nil || string(b) != "mine" {
				t.Errorf("the file is %q, %v, want it untouched", b, err)
			}
			if _, err := os.Stat(filepath.Join(own.root, "cache-a")); !os.IsNotExist(err) {
				t.Errorf("its own cache folder is still there: %v", err)
			}
		})
	}
}

func TestOwnMountsSayWhyTheyCannotStart(t *testing.T) {
	tests := []struct{ name, mode, want string }{
		{"not signed in", "signed-in-nowhere", `no sign-in for https://flarefs.example.com: run "flarefs login`},
		{"a sign-in that's refused", "signed-out", "the server refused to renew the sign-in"},
		{"no FUSE or WinFsp", "no-mount", "no such driver"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir, tmp := fake(t, tt.mode)
			out, err := ownBench(t.Context(), t, "-run", "^lookup-missing$")
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("run = %v, want an error containing %q\n%s", err, tt.want, out)
			}
			isEmpty(t, filepath.Join(dir, "content"))
			isEmpty(t, tmp)
		})
	}
}

// TestOwnMountsSayWhatTheyLeave has the server stop answering at the first
// restart, so the working folder can't be removed.
func TestOwnMountsSayWhatTheyLeave(t *testing.T) {
	_, tmp := fake(t, "no-restart")
	out, err := ownBench(t.Context(), t, "-run", "^lookup-missing$", "-folder", "work")
	if want := "work is still in the Volume's root: starting the mount of Session a: opening a session: the server didn't answer"; err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("run = %v, want an error containing %q\n%s", err, want, out)
	}
	isEmpty(t, tmp)
}

func TestOwnMountsSayAViewerCannotRunTheSuite(t *testing.T) {
	if os.Getuid() <= 0 {
		t.Skip("needs a folder this user can't write to, which takes Linux and a user other than root")
	}
	dir, tmp := fake(t, "")
	content := filepath.Join(dir, "content")
	if err := os.Chmod(content, 0o555); err != nil {
		t.Fatal(err)
	}
	_, err := ownBench(t.Context(), t, "-run", "^create-rename-delete$")
	if err == nil || !strings.Contains(err.Error(), "a Viewer") {
		t.Errorf("run = %v, want it to say the account is a Viewer", err)
	}
	nothingLeft(t, dir, tmp)
}
