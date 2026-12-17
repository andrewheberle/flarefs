//go:build integration

package integration

import (
	"bufio"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestTwoMountsOneWriterAtATime opens a file for writing through one mount,
// and checks that the other can read it, but can't open it for writing,
// delete it or replace it until the first closes it (ADR 0043). The name
// puts it in the Windows job's mounts tests too.
func TestTwoMountsOneWriterAtATime(t *testing.T) {
	a := startMount(t, "")
	b := startMount(t, "")
	const name = "one-writer.txt"
	original := []byte("the original content\n")
	if err := writeFile(a.path(name), original); err != nil {
		t.Fatal(err)
	}
	if err := writeFile(b.path("other.txt"), []byte("another file\n")); err != nil {
		t.Fatal(err)
	}
	eventually(t, 5*time.Second, "b reads the file", func() bool { return contentIs(b.path(name), original) })

	f, err := os.OpenFile(a.path(name), os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	closed := false
	defer func() {
		if !closed {
			_ = f.Close()
		}
	}()
	if _, err := f.WriteAt([]byte("MINE"), 0); err != nil {
		t.Fatal(err)
	}

	if g, err := os.OpenFile(b.path(name), os.O_RDWR, 0); !isBusy(err) {
		if err == nil {
			_ = g.Close()
		}
		t.Errorf("b's open for writing = %v: want it refused as busy", err)
	}
	if g, err := os.OpenFile(b.path(name), os.O_WRONLY|os.O_TRUNC, 0); !isBusy(err) {
		if err == nil {
			_ = g.Close()
		}
		t.Errorf("b's open to truncate = %v: want it refused as busy", err)
	}
	if !contentIs(b.path(name), original) {
		t.Error("b can't read the last save while a writes")
	}
	if err := os.Remove(b.path(name)); !isBusy(err) {
		t.Errorf("b's delete = %v: want it refused as busy", err)
	}
	if err := os.Rename(b.path("other.txt"), b.path(name)); !isBusy(err) {
		t.Errorf("b's rename onto it = %v: want it refused as busy", err)
	}
	if _, err := os.Stat(b.path(name)); err != nil {
		t.Errorf("the file is gone from b: %v", err)
	}

	closed = true
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	want := []byte("MINEoriginal content\n")
	theirs := []byte("their content, once a closed it\n")
	eventually(t, 5*time.Second, "b reads a's save", func() bool { return contentIs(b.path(name), want) })
	// a's Handle is released after its close returns.
	eventually(t, 5*time.Second, "b writes the file once a closed it", func() bool {
		return overwriteAt(b.path(name), theirs) == nil
	})
	eventually(t, 5*time.Second, "a reads b's save", func() bool { return contentIs(a.path(name), theirs) })
	if copied := conflictedCopyOf(a.dir, name); copied != "" {
		t.Errorf("a Conflicted copy %q: want none, as the writes took turns", copied)
	}
}

// sqliteHolder is a SQLite connection held open in a Python process, as a
// database application holds one.
const sqliteHolder = `
import sqlite3, sys
db = sqlite3.connect(sys.argv[1], isolation_level=None)
db.execute("CREATE TABLE IF NOT EXISTS t (v TEXT)")
db.execute("INSERT INTO t VALUES ('from a')")
print("ready", flush=True)
sys.stdin.read()
db.close()
`

// sqliteWrite inserts a row through a connection of its own, and prints
// what it can read, or the error.
const sqliteWrite = `
import sqlite3, sys
db = sqlite3.connect(sys.argv[1], isolation_level=None)
try:
    print(db.execute("SELECT count(*) FROM t").fetchone()[0], flush=True)
    db.execute("INSERT INTO t VALUES ('from b')")
    print("inserted", flush=True)
except sqlite3.Error as e:
    print("error:", e, flush=True)
`

// python finds a Python with its sqlite3 module.
func python(t *testing.T) string {
	t.Helper()
	for _, name := range []string{"python3", "python"} {
		if p, err := exec.LookPath(name); err == nil && exec.Command(p, "-c", "import sqlite3").Run() == nil {
			return p
		}
	}
	t.Skip("no Python with sqlite3 to run SQLite")
	return ""
}

// TestTwoMountsSQLite holds a SQLite database open on one mount, and
// checks that the other opens it read-only, as SQLite does when it can't
// open it for writing, and so can read it but not write it until the first
// closes it (ADR 0043). The name puts it in the Windows job's mounts tests
// too.
func TestTwoMountsSQLite(t *testing.T) {
	py := python(t)
	a := startMount(t, "")
	b := startMount(t, "")
	const name = "two-mounts.db"
	holder := exec.Command(py, "-c", sqliteHolder, a.path(name))
	stdin, err := holder.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := holder.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	holder.Stderr = os.Stderr
	if err := holder.Start(); err != nil {
		t.Fatal(err)
	}
	released := false
	release := func() {
		if !released {
			released = true
			_ = stdin.Close()
			_ = holder.Wait()
		}
	}
	defer release()
	if line, err := bufio.NewReader(stdout).ReadString('\n'); err != nil || strings.TrimSpace(line) != "ready" {
		t.Fatalf("a's SQLite said %q, %v: want ready", line, err)
	}

	write := func() string {
		out, err := exec.Command(py, "-c", sqliteWrite, b.path(name)).CombinedOutput()
		if err != nil {
			return "failed: " + err.Error() + ": " + string(out)
		}
		// Python on Windows ends its lines with CRLF.
		return strings.TrimSpace(strings.ReplaceAll(string(out), "\r\n", "\n"))
	}
	// b sees the database once a's insert is saved, which SQLite's sync
	// does at its commit.
	var got string
	eventually(t, 5*time.Second, "b reads a's row", func() bool {
		got = write()
		return strings.HasPrefix(got, "1\n")
	})
	t.Logf("b, while a has the database open: %q", got)
	if !strings.Contains(got, "readonly") {
		t.Errorf("b's insert while a has the database open: %q, want it refused as read-only", got)
	}

	release()
	eventually(t, 5*time.Second, "b inserts once a closed the database", func() bool {
		got = write()
		return strings.HasSuffix(got, "inserted")
	})
	if !strings.HasPrefix(got, "1\n") {
		t.Errorf("b's insert: %q, want it to read a's row first", got)
	}
	for _, suffix := range []string{"-journal", "-wal"} {
		if _, err := os.Stat(filepath.Join(b.dir, name+suffix)); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s%s left behind: %v", name, suffix, err)
		}
	}
	if copied := conflictedCopyOf(b.dir, name); copied != "" {
		t.Errorf("a Conflicted copy %q: want none", copied)
	}
}
