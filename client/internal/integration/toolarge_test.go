//go:build integration

package integration

import (
	"bytes"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// lowLimitClient builds a client whose limit is 16 chunks a file, not 400,000.
func lowLimitClient(t *testing.T) oldClient {
	t.Helper()
	low := oldClient{version: "lowlimit", bin: filepath.Join(t.TempDir(), "flarefs"+exeSuffix)}
	build := exec.Command("go", "build", "-tags", "lowlimit", "-o", low.bin, "./cmd/flarefs")
	build.Dir = "../.."
	build.Env = append(os.Environ(), "CGO_ENABLED=0")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("building the client: %v\n%s", err, out)
	}
	return low
}

// TestFileTooLarge mounts with a client whose limit is 16 chunks a file, so
// 1 MiB always fits and over 16 MiB never does. A program is told
// with the system's own error for a file too large, whether it writes,
// sets a size or flushes, and what it wrote is kept over two more starts. Then
// a client with the usual limit recovers it.
func TestFileTooLarge(t *testing.T) {
	low := lowLimitClient(t)
	var m *mount
	low.run(func() { m = startMount(t, "") })
	dir := "toolarge"
	if err := os.Mkdir(m.path(dir), 0o755); err != nil {
		t.Fatal(err)
	}
	content := randomBytes(8 << 20)

	// A program that writes from start to end and closes, without flushing.
	f, err := os.Create(m.path(filepath.Join(dir, "copied.bin")))
	if err != nil {
		t.Fatal(err)
	}
	_, err = io.Copy(f, bytes.NewReader(content))
	if !errors.Is(err, errFileTooLarge) {
		t.Errorf("writing past the limit = %v, want %v", err, errFileTooLarge)
	}
	if err := f.Close(); err != nil {
		t.Errorf("closing it: %v", err)
	}

	f, err = os.Create(m.path(filepath.Join(dir, "sized.bin")))
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Truncate(16<<20 + 1); !errors.Is(err, errFileTooLarge) {
		t.Errorf("setting a size that never fits = %v, want %v", err, errFileTooLarge)
	}
	if err := f.Close(); err != nil {
		t.Errorf("closing it: %v", err)
	}

	// A file changed in the middle, which is checked at the save.
	name := filepath.Join(dir, "changed.bin")
	f, err = os.Create(m.path(name))
	if err != nil {
		t.Fatal(err)
	}
	for _, w := range []struct{ from, to int }{{0, 1 << 20}, {1 << 20, 3 << 19}, {0, 1}, {3 << 19, len(content)}} {
		if _, err := f.WriteAt(content[w.from:w.to], int64(w.from)); err != nil {
			t.Fatal(err)
		}
	}
	if err := f.Sync(); !errors.Is(err, errFileTooLarge) {
		t.Errorf("saving it = %v, want %v", err, errFileTooLarge)
	}
	_ = f.Close() // fails on Linux, as the save does
	if got, err := os.ReadFile(m.path(name)); err != nil || !bytes.Equal(got, content) {
		t.Errorf("it reads %d bytes, %v: want the %d written", len(got), err, len(content))
	}

	const kept = "can't be recovered, as they make a file with too many chunks for a Volume"
	for start := range 2 {
		low.run(func() { m = m.remount(true) })
		eventually(t, 10*time.Second, "the log says the changes are kept", func() bool { return strings.Contains(m.logText(), kept) })
		if got := unsavedCopies(t, m.path(dir)); len(got) != 0 {
			t.Errorf("start %d made the copies %q", start, got)
		}
	}
	m = m.remount(true)
	eventually(t, 20*time.Second, "the changes are recovered", func() bool {
		names := unsavedCopies(t, m.path(dir))
		if len(names) != 1 {
			return false
		}
		got, err := os.ReadFile(m.path(filepath.Join(dir, names[0])))
		return err == nil && bytes.Equal(got, content)
	})
}

// unsavedCopies returns the names of the Recovered copies in dir.
func unsavedCopies(t *testing.T, dir string) (names []string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.Contains(e.Name(), "unsaved changes") {
			names = append(names, e.Name())
		}
	}
	return names
}
