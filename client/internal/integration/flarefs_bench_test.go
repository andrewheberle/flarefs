//go:build integration

package integration

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// TestFlarefsBenchMountsItself runs cmd/flarefs-bench with mounts it starts
// itself, against the harness's server, and checks that it leaves nothing
// behind: after a few scenarios that need a cold cache, a kept one and two
// Sessions, and after an interrupt in the middle of one.
func TestFlarefsBenchMountsItself(t *testing.T) {
	bench := filepath.Join(t.TempDir(), "flarefs-bench"+exeSuffix)
	build := exec.Command("go", "build", "-o", bench, "./cmd/flarefs-bench")
	build.Dir = "../.."
	build.Env = append(os.Environ(), "CGO_ENABLED=0")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("building flarefs-bench: %v\n%s", err, out)
	}
	// start starts it with args, and returns its output so far, and its end.
	start := func(t *testing.T, tmp, vol string, args ...string) (cmd *exec.Cmd, out *syncBuffer, ended <-chan error) {
		t.Helper()
		out = &syncBuffer{}
		cmd = exec.Command(bench, append([]string{"-volume", vol, "-flarefs", env.bin, "-server", "http://" + env.server}, args...)...)
		cmd.Env = append(os.Environ(), storeSignIn(t, env.server, signedIn(t))...)
		cmd.Env = append(cmd.Env, "TMPDIR="+tmp, "TMP="+tmp, "TEMP="+tmp)
		cmd.Stdout, cmd.Stderr = out, out
		newProcessGroup(cmd)
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		done := make(chan error, 1)
		go func() { done <- cmd.Wait() }()
		return cmd, out, done
	}
	// nothingLeft checks that the folder of the mounts' folders is empty, which
	// it can't be with a Volume still mounted in it, and that the Volume's root
	// has no working folder.
	nothingLeft := func(t *testing.T, tmp string) {
		t.Helper()
		left, err := os.ReadDir(tmp)
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range left {
			t.Errorf("it left %s in the temp folder", e.Name())
		}
		root, err := os.ReadDir(startMountAt(t, env.server, "").dir)
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range root {
			if strings.HasPrefix(e.Name(), "flarefs-bench-") {
				t.Errorf("it left %s in the Volume", e.Name())
			}
		}
	}
	tempFolder := func(t *testing.T) string {
		t.Helper()
		tmp, err := os.MkdirTemp(env.tmp, "flarefs-bench-tmp-")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Remove(tmp) }) // not what's in it, which could be a mount
		return tmp
	}

	t.Run("a whole run", func(t *testing.T) {
		tmp := tempFolder(t)
		cmd, out, ended := start(t, tmp, volume, "-repeat", "1", "-run", "^(read-large-file-cold|read-scattered-cold|save-seen|write-large-file-warm)$")
		select {
		case err := <-ended:
			if err != nil {
				t.Errorf("flarefs-bench: %v", err)
			}
		case <-time.After(4 * time.Minute):
			killTree(cmd.Process.Pid)
			t.Fatalf("flarefs-bench didn't end:\n%s", out)
		}
		text := out.String()
		for _, want := range []string{"read-large-file-cold (cold cache", "read-scattered-cold (cold cache", "save-seen (warm cache", "write-large-file-warm (kept cache"} {
			if !strings.Contains(text, want) {
				t.Errorf("no report of %q", want)
			}
		}
		// Chunks a cache still held wouldn't be downloaded.
		for line := range strings.Lines(text) {
			if strings.Contains(line, "differs from the budget") && strings.Contains(line, "download") {
				t.Error(strings.TrimSpace(line))
			}
		}
		nothingLeft(t, tmp)
		if t.Failed() {
			t.Logf("its output:\n%s", text)
		}
	})

	t.Run("an interrupted run", func(t *testing.T) {
		tmp := tempFolder(t)
		cmd, out, ended := start(t, tmp, volume, "-repeat", "50", "-run", "^save-seen$")
		defer func() {
			if t.Failed() {
				t.Logf("its output:\n%s", out)
			}
		}()
		eventually(t, time.Minute, "its first run", func() bool { return strings.Contains(out.String(), "run 1 of 50") })
		interruptGroup(t, cmd)
		select {
		case err := <-ended:
			if err == nil {
				t.Error("an interrupted run succeeded")
			}
		case <-time.After(time.Minute):
			killTree(cmd.Process.Pid)
			t.Fatal("flarefs-bench didn't end within a minute of an interrupt")
		}
		nothingLeft(t, tmp)
	})

	t.Run("no such Volume", func(t *testing.T) {
		tmp := tempFolder(t)
		_, out, ended := start(t, tmp, "no-such-volume")
		if err := <-ended; err == nil || !strings.Contains(out.String(), `the server has no Volume "no-such-volume"`) {
			t.Errorf("flarefs-bench = %v, want it to say there's no such Volume:\n%s", err, out)
		}
	})
}

// syncBuffer is a buffer that can be read while it's written.
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(b []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(b)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}
