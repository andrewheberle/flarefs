//go:build integration && posix && windows

package integration

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode"
)

// winfspTestsComplete is the line winfsp-tests ends a run with. A failing
// test aborts the run before it, and the exit code is 0 either way.
const winfspTestsComplete = "--- COMPLETE ---"

// TestWinfspTests runs WinFsp's winfsp-tests against a mount, in --external
// mode from a folder of its own, leaving out the tests that
// testdata/winfsp-tests.txt lists. It fails unless the run completes. It
// runs the winfsp-tests-x64.exe that FLAREFS_WINFSP_TESTS names. With
// FLAREFS_POSIX_RESULTS set, it writes winfsp-tests' output, and its list of
// tests, to winfsp-tests.log and winfsp-tests-list.log in that folder. With
// FLAREFS_WINFSP_TESTS_EACH set to 1, or to a comma-separated list of
// tests, it runs those tests one at a time instead, exclusions included.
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

	ctx, cancel := context.WithTimeout(context.Background(), 24*time.Minute)
	defer cancel()
	list, _ := exec.CommandContext(ctx, exe, "--list").CombinedOutput()
	writePosixResult(t, "winfsp-tests-list.log", list)

	// The mount is a network drive, so the names Windows gives back start
	// with its UNC prefix.
	prefix := fmt.Sprintf(`--share-prefix=\flarefs\%s-%c`, volume, unicode.ToLower(rune(m.dir[0])))
	if each := os.Getenv("FLAREFS_WINFSP_TESTS_EACH"); each != "" {
		if each != "1" {
			list = []byte(strings.ReplaceAll(each, ",", " "))
		}
		winfspTestsEach(ctx, t, exe, work, prefix, list)
		return
	}

	args := append([]string{"--external", "--resilient", prefix}, excluded...)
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

// winfspTestsEach runs each test in list on its own, in a folder of its
// own, excluded or not, and logs which pass and how the others fail. It's
// for working out the exclusions, as a run of the whole suite stops at its
// first failure.
func winfspTestsEach(ctx context.Context, t *testing.T, exe, work, prefix string, list []byte) {
	var summary strings.Builder
	for _, name := range strings.Fields(string(list)) {
		dir := filepath.Join(work, name)
		if err := os.Mkdir(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		tctx, cancel := context.WithTimeout(ctx, 8*time.Minute)
		cmd := exec.CommandContext(tctx, exe, "--external", "--resilient", prefix, name)
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		timedOut := tctx.Err() != nil
		cancel()
		result := "OK"
		if timedOut {
			result = "TIMEOUT"
		} else if err != nil || !bytes.Contains(out, []byte(winfspTestsComplete)) {
			result = "KO"
		}
		fmt.Fprintf(&summary, "EACH %s %s", result, name)
		if result != "OK" {
			for _, line := range strings.Split(string(out), "\n") {
				if strings.Contains(line, "ASSERT") || strings.Contains(line, "KO") {
					fmt.Fprintf(&summary, " | %s", strings.TrimSpace(line))
				}
			}
			if err != nil {
				fmt.Fprintf(&summary, " | %v", err)
			}
		}
		summary.WriteString("\n")
	}
	t.Logf("winfsp-tests one at a time:\n%s", summary.String())
	writePosixResult(t, "winfsp-tests-each.log", []byte(summary.String()))
	if strings.Contains(summary.String(), "EACH KO ") || strings.Contains(summary.String(), "EACH TIMEOUT ") {
		t.Error("some tests failed")
	}
}
