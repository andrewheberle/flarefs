//go:build integration && posix && linux

package integration

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"testing"
	"time"
)

// stressFailure matches the lines stress-ng logs when a stressor fails or
// hits an error. Some stressors log them and still exit 0.
var stressFailure = regexp.MustCompile(`(?m)^stress-ng: (fail|error):.*$`)

// TestStressNG runs stress-ng's jobs in testdata, each against a mount of its
// own: stress-ng.job, whose stressors end on their op counts, and
// stress-ng-timed.job, whose stressors run to its timeout. It fails if
// stress-ng exits non-zero or logs a failure or an error. With
// FLAREFS_POSIX_RESULTS set, it writes each job's output to a log named after
// it in that folder.
func TestStressNG(t *testing.T) {
	stressNG, err := exec.LookPath("stress-ng")
	if err != nil {
		t.Skip("stress-ng isn't installed")
	}
	for _, name := range []string{"stress-ng", "stress-ng-timed"} {
		t.Run(name, func(t *testing.T) { runStressJob(t, stressNG, name) })
	}
}

// runStressJob runs testdata/<name>.job with the stress-ng binary, in a folder
// on a new mount.
func runStressJob(t *testing.T, stressNG, name string) {
	job, err := filepath.Abs(filepath.Join("testdata", name+".job"))
	if err != nil {
		t.Fatal(err)
	}
	m := startMount(t, t.TempDir())
	defer m.stop()

	work := m.path(name)
	// The files for the fstat stressor, which uses /dev unless told where.
	files := filepath.Join(work, "files")
	if err := os.MkdirAll(files, 0o755); err != nil {
		t.Fatal(err)
	}
	for i := range 4 {
		if err := writeFile(filepath.Join(files, fmt.Sprintf("%d.txt", i)), []byte("fstat")); err != nil {
			t.Fatal(err)
		}
	}

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, stressNG, "--job", job, "--temp-path", work, "--fstat-dir", files)
	cmd.Dir = work
	start := time.Now()
	out, err := cmd.CombinedOutput()
	t.Logf("stress-ng took %s:\n%s", time.Since(start).Round(time.Second), out)
	if dir := os.Getenv("FLAREFS_POSIX_RESULTS"); dir != "" {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Error(err)
		} else if err := os.WriteFile(filepath.Join(dir, name+".log"), out, 0o644); err != nil {
			t.Error(err)
		}
	}

	var exit *exec.ExitError
	switch {
	case ctx.Err() != nil:
		t.Errorf("stress-ng didn't finish within its time: %v", ctx.Err())
	case errors.As(err, &exit):
		t.Errorf("stress-ng exited with %d", exit.ExitCode())
	case err != nil:
		t.Errorf("running stress-ng: %v", err)
	}
	for _, line := range stressFailure.FindAll(out, -1) {
		t.Errorf("%s", bytes.TrimSpace(line))
	}
	if lost := lostConnection(m); lost != "" {
		t.Errorf("lost the connection to the server: %s", lost)
	}
}
