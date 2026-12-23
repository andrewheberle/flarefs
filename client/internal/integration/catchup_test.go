//go:build integration

package integration

import (
	"os"
	"regexp"
	"testing"
	"time"
)

// reconnectedCaughtUp matches the log line of a reconnect that kept the
// caches and was sent changes.
var reconnectedCaughtUp = regexp.MustCompile(`msg=reconnected .*caught_up=true changes=[1-9]`)

// TestReconnectCatchesUp drops a mount's connection while another mount
// changes what the first has cached: a file's content, a new file, a
// renamed one and a deleted one. The reconnect keeps the first mount's
// caches (ADR 0048), and it then sees every change.
func TestReconnectCatchesUp(t *testing.T) {
	a := startMount(t, "")
	b := startMountAt(t, env.server, "")
	if err := os.Mkdir(a.path("catch-up"), 0o777); err != nil {
		t.Fatal(err)
	}
	path := func(m *mount, name string) string { return m.path("catch-up/" + name) }
	before, after := []byte("before the drop\n"), []byte("changed during the drop\n")
	for _, name := range []string{"changed.txt", "renamed.txt", "deleted.txt", "kept.txt"} {
		if err := writeFile(path(a, name), before); err != nil {
			t.Fatal(err)
		}
		eventually(t, 5*time.Second, "both read "+name, func() bool {
			return contentIs(path(a, name), before) && contentIs(path(b, name), before)
		})
	}

	env.proxy.setDown(true)
	// Up again if the test fails meanwhile, so later tests' mounts connect.
	defer env.proxy.setDown(false)
	if err := writeFile(path(b, "changed.txt"), after); err != nil {
		t.Fatal(err)
	}
	if err := writeFile(path(b, "new.txt"), after); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(path(b, "renamed.txt"), path(b, "moved.txt")); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(path(b, "deleted.txt")); err != nil {
		t.Fatal(err)
	}
	env.proxy.setDown(false)

	gone := func(name string) bool {
		_, err := os.Stat(path(a, name))
		return os.IsNotExist(err)
	}
	eventually(t, 15*time.Second, "the first mount sees the changes", func() bool {
		return contentIs(path(a, "changed.txt"), after) && contentIs(path(a, "new.txt"), after) &&
			contentIs(path(a, "moved.txt"), before) && gone("renamed.txt") && gone("deleted.txt")
	})
	if !contentIs(path(a, "kept.txt"), before) {
		t.Error("the file nobody changed reads differently")
	}
	if log := a.logText(); !reconnectedCaughtUp.MatchString(log) {
		t.Errorf("the mount's log has no reconnect that caught up:\n%s", log)
	}
}
