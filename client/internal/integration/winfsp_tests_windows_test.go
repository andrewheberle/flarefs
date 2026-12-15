//go:build integration && posix && windows

package integration

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// winfspTestsComplete is the line winfsp-tests ends a run with. A failing
// test aborts the run before it, and the exit code is 0 either way.
const winfspTestsComplete = "--- COMPLETE ---"

// TestWinfspTests runs WinFsp's winfsp-tests against a mount, in --external
// mode from a folder of its own, leaving out the tests that
// testdata/winfsp-tests.txt lists. It fails unless the run completes. It
// runs the winfsp-tests-x64.exe that FLAREFS_WINFSP_TESTS names. With
// FLAREFS_POSIX_RESULTS set, it writes winfsp-tests' output, and its list of
// tests, to winfsp-tests.log and winfsp-tests-list.log in that folder.
func TestWinfspTests(t *testing.T) {
	exe := os.Getenv("FLAREFS_WINFSP_TESTS")
	if exe == "" {
		t.Skip("FLAREFS_WINFSP_TESTS doesn't name winfsp-tests-x64.exe")
	}
	excluded, err := winfspTestsExclusions(filepath.Join("testdata", "winfsp-tests.txt"))
	if err != nil {
		t.Fatal(err)
	}
	m := startMount(t, t.TempDir())
	defer m.stop()

	work := m.path("winfsp-tests")
	if err := os.Mkdir(work, 0o755); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Minute)
	defer cancel()
	list, _ := exec.CommandContext(ctx, exe, "--list").CombinedOutput()
	writePosixResult(t, "winfsp-tests-list.log", list)

	args := append([]string{"--external", "--resilient"}, excluded...)
	cmd := exec.CommandContext(ctx, exe, args...)
	cmd.Dir = work
	start := time.Now()
	out, err := cmd.CombinedOutput()
	t.Logf("winfsp-tests %s took %s:\n%s", strings.Join(args, " "), time.Since(start).Round(time.Second), out)
	writePosixResult(t, "winfsp-tests.log", out)

	var exit *exec.ExitError
	switch {
	case ctx.Err() != nil:
		t.Errorf("winfsp-tests didn't finish within its time: %v", ctx.Err())
	case errors.As(err, &exit):
		t.Errorf("winfsp-tests exited with %d", exit.ExitCode())
	case err != nil:
		t.Errorf("running winfsp-tests: %v", err)
	}
	if !bytes.Contains(out, []byte(winfspTestsComplete)) {
		t.Errorf("winfsp-tests stopped before %q: a test failed", winfspTestsComplete)
	}
	if lost := lostConnection(m); lost != "" {
		t.Errorf("lost the connection to the server: %s", lost)
	}
}

// winfspTestsExclusions reads the exclusions file at path, and returns its
// names as winfsp-tests arguments, -NAME. Blank lines and lines starting
// with # are skipped.
func winfspTestsExclusions(path string) ([]string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	var args []string
	s := bufio.NewScanner(f)
	for s.Scan() {
		line := strings.TrimSpace(s.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		args = append(args, "-"+line)
	}
	return args, s.Err()
}

// writePosixResult writes b to name in the folder FLAREFS_POSIX_RESULTS
// names, if it's set.
func writePosixResult(t *testing.T, name string, b []byte) {
	t.Helper()
	dir := os.Getenv("FLAREFS_POSIX_RESULTS")
	if dir == "" {
		return
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Error(err)
		return
	}
	if err := os.WriteFile(filepath.Join(dir, name), b, 0o644); err != nil {
		t.Error(err)
	}
}
