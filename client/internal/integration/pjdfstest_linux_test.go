//go:build integration && posix && linux

package integration

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"testing"
	"time"
)

// pjdfstestGroups are the pjdfstest groups that fit FlareFS. symlink, link,
// mkfifo and mknod are left out, as FlareFS refuses those calls by design.
var pjdfstestGroups = []string{
	"chmod::", "chown::", "ftruncate::", "mkdir::", "open::", "posix_fallocate::",
	"rename::", "rmdir::", "truncate::", "unlink::", "utimensat::",
}

// pjdfstestFailure matches a test pjdfstest reports as failed, or as passed
// although testdata/pjdfstest.toml expects it to fail.
var pjdfstestFailure = regexp.MustCompile(`(?m)^(\S+)\s+(FAILED|PASSED UNEXPECTEDLY)$`)

// TestPjdfstest runs pjdfstest, unprivileged, against a mount, in a folder
// of its own, with testdata/pjdfstest.toml. It fails on any test that fails
// and isn't listed there as an expected failure, and on any listed test
// that passes. It runs the pjdfstest that FLAREFS_PJDFSTEST names, or the
// one on the PATH. With FLAREFS_POSIX_RESULTS set, it writes pjdfstest's
// output to pjdfstest.log in that folder.
func TestPjdfstest(t *testing.T) {
	pjdfstest := os.Getenv("FLAREFS_PJDFSTEST")
	if pjdfstest == "" {
		var err error
		if pjdfstest, err = exec.LookPath("pjdfstest"); err != nil {
			t.Skip("pjdfstest isn't installed, and FLAREFS_PJDFSTEST is unset")
		}
	}
	config, err := filepath.Abs(filepath.Join("testdata", "pjdfstest.toml"))
	if err != nil {
		t.Fatal(err)
	}
	m := startMount(t, t.TempDir())
	defer m.stop()

	work := m.path("pjdfstest")
	if err := os.Mkdir(work, 0o755); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()
	args := append([]string{"-c", config, "-p", work, "--"}, pjdfstestGroups...)
	cmd := exec.CommandContext(ctx, pjdfstest, args...)
	cmd.Dir = work
	cmd.Env = append(os.Environ(), "NO_COLOR=1")
	start := time.Now()
	out, err := cmd.CombinedOutput()
	t.Logf("pjdfstest took %s:\n%s", time.Since(start).Round(time.Second), out)
	if dir := os.Getenv("FLAREFS_POSIX_RESULTS"); dir != "" {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Error(err)
		} else if err := os.WriteFile(filepath.Join(dir, "pjdfstest.log"), out, 0o644); err != nil {
			t.Error(err)
		}
	}

	var exit *exec.ExitError
	switch {
	case ctx.Err() != nil:
		t.Errorf("pjdfstest didn't finish within its time: %v", ctx.Err())
	case errors.As(err, &exit):
		t.Errorf("pjdfstest exited with %d", exit.ExitCode())
	case err != nil:
		t.Errorf("running pjdfstest: %v", err)
	}
	for _, match := range pjdfstestFailure.FindAllSubmatch(out, -1) {
		t.Errorf("%s: %s", match[1], match[2])
	}
	if lost := lostConnection(m); lost != "" {
		t.Errorf("lost the connection to the server: %s", lost)
	}
}
