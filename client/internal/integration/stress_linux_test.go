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
	"slices"
	"testing"
	"time"
)

// stressFailure matches the lines stress-ng logs when a stressor fails or
// hits an error. Some stressors log them and still exit 0.
var stressFailure = regexp.MustCompile(`(?m)^stress-ng: (fail|error):.*$`)

// stressMetric matches a stressor's line in the table metrics-brief prints,
// for its name and its real time in seconds. The table's two header lines
// have no numbers in those columns, so they don't match.
var stressMetric = regexp.MustCompile(`(?m)^stress-ng: metrc: \[\d+\] (\S+) +\d+ +(\d+\.\d+) `)

// stressTimeout matches the timeout in a job file.
var stressTimeout = regexp.MustCompile(`(?m)^timeout (\S+)$`)

// stressTimedOut names the stressors whose metrics in stress-ng's output show
// they ran for limit or longer, with their times. A time is the average of the
// stressor's instances, so one that hung while another finished can go unseen.
// Output without any times is an error, as it leaves the timeout unchecked.
func stressTimedOut(out []byte, limit time.Duration) ([]string, error) {
	metrics := stressMetric.FindAllSubmatch(out, -1)
	if len(metrics) == 0 {
		return nil, errors.New("stress-ng's output has no times for its stressors")
	}
	var timedOut []string
	for _, m := range metrics {
		took, err := time.ParseDuration(string(m[2]) + "s")
		if err != nil {
			return nil, fmt.Errorf("reading %s's time: %w", m[1], err)
		}
		if took >= limit {
			timedOut = append(timedOut, fmt.Sprintf("%s ran for %s", m[1], took))
		}
	}
	return timedOut, nil
}

// stressJobTimeout returns the timeout a stress-ng job file sets.
func stressJobTimeout(job []byte) (time.Duration, error) {
	m := stressTimeout.FindSubmatch(job)
	if m == nil {
		return 0, errors.New("the job file sets no timeout")
	}
	timeout, err := time.ParseDuration(string(m[1]))
	if err != nil {
		return 0, fmt.Errorf("reading the job file's timeout: %w", err)
	}
	return timeout, nil
}

// TestStressNG runs stress-ng's jobs in testdata, each against a mount of its
// own: stress-ng.job, whose stressors end on their op counts, and
// stress-ng-timed.job, whose stressors run to its timeout. It fails if
// stress-ng exits non-zero or logs a failure or an error, or if a stressor in
// stress-ng.job runs to that file's timeout, on average over its instances,
// which stress-ng itself counts as passed. With FLAREFS_POSIX_RESULTS set, it writes each job's output to a log
// named after it in that folder.
func TestStressNG(t *testing.T) {
	stressNG, err := exec.LookPath("stress-ng")
	if err != nil {
		t.Skip("stress-ng isn't installed")
	}
	t.Run("stress-ng", func(t *testing.T) { runStressJob(t, stressNG, "stress-ng", true) })
	t.Run("stress-ng-timed", func(t *testing.T) { runStressJob(t, stressNG, "stress-ng-timed", false) })
}

// runStressJob runs testdata/<name>.job with the stress-ng binary, in a folder
// on a new mount. With endsOnOps, a stressor that runs to the job's timeout
// fails the test.
func runStressJob(t *testing.T, stressNG, name string, endsOnOps bool) {
	job, err := filepath.Abs(filepath.Join("testdata", name+".job"))
	if err != nil {
		t.Fatal(err)
	}
	var limit time.Duration
	if endsOnOps {
		b, err := os.ReadFile(job)
		if err != nil {
			t.Fatal(err)
		}
		if limit, err = stressJobTimeout(b); err != nil {
			t.Fatal(err)
		}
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
	if endsOnOps {
		timedOut, terr := stressTimedOut(out, limit)
		// Without a clean exit, the missing times are part of a failure
		// reported above.
		if terr != nil && err == nil {
			t.Error(terr)
		}
		for _, s := range timedOut {
			t.Errorf("%s, so it reached the job's %s timeout rather than its op count", s, limit)
		}
	}
	if lost := lostConnection(m); lost != "" {
		t.Errorf("lost the connection to the server: %s", lost)
	}
}

// The metrics come from the posix job's logs. This test and the next start with
// TestStressNG so that the job's -run includes them.
func TestStressNGTimedOut(t *testing.T) {
	const (
		header = "stress-ng: metrc: [19560] stressor       bogo ops real time  usr time  sys time   bogo ops/s     bogo ops/s\n" +
			"stress-ng: metrc: [19560]                           (secs)    (secs)    (secs)   (real time) (usr+sys time)\n"
		chmod    = "stress-ng: metrc: [19560] chmod                 8     50.33      0.01      0.06         0.16         111.70\n"
		copyFile = "stress-ng: metrc: [19560] copy-file            32      0.56      0.00      0.03        57.34        1155.15\n"
		filename = "stress-ng: metrc: [19560] filename            138    120.18      0.03      0.34         1.15         377.04\n"
		passed   = "stress-ng: info:  [19560] passed: 4: chmod (2) filename (2)\n"
	)
	for _, tt := range []struct {
		name    string
		out     string
		limit   time.Duration
		want    []string
		wantErr bool
	}{
		{name: "finished", out: header + chmod + copyFile + passed, limit: 120 * time.Second},
		{name: "timed out", out: header + chmod + filename + copyFile + passed, limit: 120 * time.Second, want: []string{"filename ran for 2m0.18s"}},
		{name: "exactly the timeout", out: header + filename, limit: 120180 * time.Millisecond, want: []string{"filename ran for 2m0.18s"}},
		{name: "several timed out", out: header + chmod + filename, limit: 50 * time.Second, want: []string{"chmod ran for 50.33s", "filename ran for 2m0.18s"}},
		{name: "only the header", out: header + passed, limit: 120 * time.Second, wantErr: true},
		{name: "no metrics", out: passed, limit: 120 * time.Second, wantErr: true},
		{name: "no output", limit: 120 * time.Second, wantErr: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got, err := stressTimedOut([]byte(tt.out), tt.limit)
			if (err != nil) != tt.wantErr {
				t.Fatalf("stressTimedOut() error = %v, want an error: %t", err, tt.wantErr)
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("stressTimedOut() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestStressNGJobTimeout(t *testing.T) {
	for _, tt := range []struct {
		name    string
		job     string
		want    time.Duration
		wantErr bool
	}{
		{name: "set", job: "# timeout 5s\nrun sequential\ntimeout 180s\nmetrics-brief\n", want: 180 * time.Second},
		{name: "missing", job: "# timeout 5s\nrun sequential\n", wantErr: true},
		{name: "no unit", job: "timeout 180\n", wantErr: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got, err := stressJobTimeout([]byte(tt.job))
			if (err != nil) != tt.wantErr {
				t.Fatalf("stressJobTimeout() error = %v, want an error: %t", err, tt.wantErr)
			}
			if got != tt.want {
				t.Errorf("stressJobTimeout() = %s, want %s", got, tt.want)
			}
		})
	}
}
