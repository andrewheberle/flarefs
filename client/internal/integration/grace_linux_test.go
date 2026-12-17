//go:build integration && linux

package integration

import (
	"os"
	"strings"
	"testing"
	"time"
)

// TestDropWithinTheGraceKeepsTheLock holds a file open for writing on a
// mount whose connection then drops for less than its Session's grace
// (ADR 0040). Another Session's open of the file for writing is refused
// throughout the outage, and once the mount reconnects it resumes its
// Session, so its change is committed to the file itself, with no
// Conflicted copy and no Handle registered again.
func TestDropWithinTheGraceKeepsTheLock(t *testing.T) {
	a := startMount(t, "")
	b := startMountAt(t, env.server, "")
	const name = "held-through-a-drop.txt"
	original := []byte("the original content\n")
	if err := writeFile(a.path(name), original); err != nil {
		t.Fatal(err)
	}
	eventually(t, 5*time.Second, "b reads the file", func() bool { return contentIs(b.path(name), original) })

	f, err := os.OpenFile(a.path(name), os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	if _, err := f.WriteAt([]byte("MINE"), 0); err != nil {
		t.Fatal(err)
	}
	refused := func(when string) {
		t.Helper()
		g, err := os.OpenFile(b.path(name), os.O_RDWR, 0)
		if err == nil {
			_ = g.Close()
		}
		if !isBusy(err) {
			t.Errorf("another Session's open for writing %s = %v, want EBUSY: the dropped Session still holds it", when, err)
		}
	}

	env.proxy.setDown(true)
	// Up again if the test fails meanwhile, so later tests' mounts connect.
	defer env.proxy.setDown(false)
	refused("as the connection drops")
	time.Sleep(3 * time.Second)
	refused("3 s into the outage")
	env.proxy.setDown(false)

	// Fsync commits, through the Handle the resumed Session kept.
	if err := f.Sync(); err != nil {
		t.Fatalf("committing after the drop: %v", err)
	}
	want := []byte("MINEoriginal content\n")
	eventually(t, 10*time.Second, "b reads the change", func() bool { return contentIs(b.path(name), want) })
	refused("after the reconnect")
	if err := f.Close(); err != nil {
		t.Errorf("closing: %v", err)
	}
	log := a.logText()
	if !strings.Contains(log, `msg="session resumed"`) {
		t.Errorf("the mount's log has no resume:\n%s", log)
	}
	if n := strings.Count(log, `msg="session started"`); n != 1 {
		t.Errorf("%d Sessions started, want 1: the reconnect should resume it", n)
	}
	noConflictedCopy(t, a)
}

// TestDropPastTheGraceRegistersAgain holds a file open for writing on a
// mount whose connection then drops for longer than its Session's grace
// (ADR 0040). Once the grace has ended, another Session can open the file
// for writing. The mount's reconnect can't resume its Session, so it starts
// a new one and registers its Handle again, and its change, the file being
// unchanged meanwhile, is still committed to the file itself.
func TestDropPastTheGraceRegistersAgain(t *testing.T) {
	a := startMount(t, "")
	b := startMountAt(t, env.server, "")
	const name = "held-past-the-grace.txt"
	original := []byte("the original content\n")
	if err := writeFile(a.path(name), original); err != nil {
		t.Fatal(err)
	}
	eventually(t, 5*time.Second, "b reads the file", func() bool { return contentIs(b.path(name), original) })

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
	start := time.Now()
	// Opened and closed again without a change, once the grace has let it go.
	eventually(t, sessionGrace+15*time.Second, "b opens the file for writing", func() bool {
		g, err := os.OpenFile(b.path(name), os.O_RDWR, 0)
		if err != nil {
			return false
		}
		return g.Close() == nil
	})
	if waited := time.Since(start); waited < sessionGrace-time.Second {
		t.Errorf("b opened the file for writing %v into the outage, before the %v grace ended", waited, sessionGrace)
	}
	env.proxy.setDown(false)

	if err := f.Sync(); err != nil {
		t.Fatalf("committing after the drop: %v", err)
	}
	want := []byte("MINEoriginal content\n")
	eventually(t, 10*time.Second, "b reads the change", func() bool { return contentIs(b.path(name), want) })
	if err := f.Close(); err != nil {
		t.Errorf("closing: %v", err)
	}
	log := a.logText()
	if strings.Contains(log, `msg="session resumed"`) {
		t.Errorf("the mount resumed a Session past its grace:\n%s", log)
	}
	if n := strings.Count(log, `msg="session started"`); n != 2 {
		t.Errorf("%d Sessions started, want 2: the reconnect should start a new one", n)
	}
	noConflictedCopy(t, a)
}

// noConflictedCopy fails t if m's root holds a Conflicted copy.
func noConflictedCopy(t *testing.T, m *mount) {
	t.Helper()
	entries, err := os.ReadDir(m.dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.Contains(e.Name(), "conflicted copy") {
			t.Errorf("a Conflicted copy was made: %s", e.Name())
		}
	}
}
