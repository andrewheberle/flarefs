//go:build integration

package integration

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestRollbackKeepsUnsavedWork gives the Volume another Incarnation, as a
// Rollback does (ADR 0027), while a mount with unsaved changes is
// disconnected. Once it reconnects, the file it had open is of no use, its
// changes are in a Recovered copy rather than in the file, and reads see
// what the server has. The next mount has nothing more to react to, until
// the Incarnation changes while nothing is mounted.
func TestRollbackKeepsUnsavedWork(t *testing.T) {
	a := startMount(t, "")
	b := startMountAt(t, env.server, "")
	const name, other = "open-at-a-rollback.txt", "cached-at-a-rollback.txt"
	original, changed := []byte("the original content\n"), []byte("changed meanwhile\n")
	for _, n := range []string{name, other} {
		if err := writeFile(a.path(n), original); err != nil {
			t.Fatal(err)
		}
	}
	eventually(t, 5*time.Second, "b reads the file", func() bool { return contentIs(b.path(other), original) })

	f, err := os.OpenFile(a.path(name), os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	if _, err := f.WriteAt([]byte("MINE"), 0); err != nil {
		t.Fatal(err)
	}

	env.proxy.setDown(true)
	// Up again if the test fails meanwhile, so later tests' mounts connect.
	defer env.proxy.setDown(false)
	rollBackVolume(t)
	if err := writeFile(b.path(other), changed); err != nil {
		t.Fatal(err)
	}
	env.proxy.setDown(false)

	const rolledBack = `msg="the Volume was rolled back`
	eventually(t, 15*time.Second, "the mount notices the Rollback", func() bool { return strings.Contains(a.logText(), rolledBack) })
	if _, err := f.WriteAt([]byte("LATE"), 0); err == nil {
		t.Error("the file open since before the Rollback can still be written")
	}
	if err := f.Sync(); err == nil {
		t.Error("its changes were reported saved")
	}
	_ = f.Close()

	recovered := func() []string {
		names, err := filepath.Glob(a.path("open-at-a-rollback (* unsaved changes *).txt"))
		if err != nil {
			t.Fatal(err)
		}
		return names
	}
	eventually(t, 15*time.Second, "the Recovered copy", func() bool {
		names := recovered()
		return len(names) == 1 && contentIs(names[0], []byte("MINEoriginal content\n"))
	})
	eventually(t, 5*time.Second, "reads see the server's content", func() bool {
		return contentIs(a.path(name), original) && contentIs(a.path(other), changed)
	})
	// The mount goes on as usual.
	if err := writeFile(a.path(name), changed); err != nil {
		t.Fatalf("saving the file after the Rollback: %v", err)
	}
	eventually(t, 5*time.Second, "b reads it", func() bool { return contentIs(b.path(name), changed) })
	if names, err := filepath.Glob(a.path("*-at-a-rollback (*conflicted copy*")); err != nil || len(names) != 0 {
		t.Errorf("Conflicted copies %q, %v: the unsaved changes should only be recovered", names, err)
	}

	a = a.remount(true)
	if !contentIs(a.path(name), changed) {
		t.Error("the next mount doesn't read the file")
	}
	if log := a.logText(); strings.Contains(log, rolledBack) {
		t.Errorf("the next mount took the same Incarnation for another:\n%s", log)
	}
	a.stop()
	rollBackVolume(t)
	a = a.remount(true)
	if log := a.logText(); !strings.Contains(log, rolledBack) {
		t.Errorf("the mount after a Rollback while nothing was mounted didn't notice it:\n%s", log)
	}
	if !contentIs(a.path(name), changed) {
		t.Error("the mount after it doesn't read the file")
	}
	if names := recovered(); len(names) != 1 {
		t.Errorf("Recovered copies %q, want only the first", names)
	}
}

// rollBackVolume gives the Volume another Incarnation, and no Handles,
// with its content left as it is.
func rollBackVolume(t *testing.T) {
	t.Helper()
	volumeSQL(t, "DELETE FROM handles")
	volumeSQL(t, "UPDATE incarnation SET value = randomblob(16)")
}
