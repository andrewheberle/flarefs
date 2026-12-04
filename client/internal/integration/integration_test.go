//go:build integration && linux

package integration

import (
	"errors"
	"os"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestTwoMountsSeeEachOthersChanges(t *testing.T) {
	a := startMount(t, "")
	b := startMount(t, "")
	tests := []struct {
		name     string
		from, to *mount
	}{
		{"a to b", a, b},
		{"b to a", b, a},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			name := "seen-" + strings.ReplaceAll(tt.name, " ", "-") + ".txt"
			// The other mount looks first, so it has the name cached as
			// missing.
			if _, err := os.Stat(tt.to.path(name)); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("Stat before the write = %v", err)
			}
			content := []byte("written on " + tt.name)
			if err := writeFile(tt.from.path(name), content); err != nil {
				t.Fatal(err)
			}
			took := eventually(t, 3*time.Second, "the other mount reads the new file", func() bool {
				return contentIs(tt.to.path(name), content)
			})
			t.Logf("seen after %s", took.Round(10*time.Millisecond))

			changed := []byte("changed on " + tt.name)
			if err := writeFile(tt.from.path(name), changed); err != nil {
				t.Fatal(err)
			}
			took = eventually(t, 3*time.Second, "the other mount reads the change", func() bool {
				return contentIs(tt.to.path(name), changed)
			})
			t.Logf("change seen after %s", took.Round(10*time.Millisecond))
		})
	}
}

func TestKillMidSaveKeepsThePreviousSave(t *testing.T) {
	cache := t.TempDir()
	a := startMount(t, cache)
	b := startMount(t, "")
	const name = "killed.txt"
	first := []byte("the first save\n")
	if err := writeFile(a.path(name), first); err != nil {
		t.Fatal(err)
	}
	eventually(t, 3*time.Second, "b reads the first save", func() bool { return contentIs(b.path(name), first) })

	// The second save starts, with the traffic held, and the client is
	// killed during it.
	second := randomBytes(4 << 20)
	f, err := os.OpenFile(a.path(name), os.O_WRONLY|os.O_TRUNC, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.Write(second); err != nil {
		t.Fatal(err)
	}
	env.proxy.stall(true)
	closed := make(chan error, 1)
	go func() { closed <- f.Close() }()
	time.Sleep(500 * time.Millisecond)
	a.kill()
	env.proxy.stall(false)
	if err := <-closed; err == nil {
		t.Log("the close finished before the kill: the save wasn't cut short")
	}

	// The Volume keeps the first save.
	time.Sleep(time.Second)
	if !contentIs(b.path(name), first) {
		t.Fatal("after the kill, the file doesn't hold the first save")
	}

	// The next start saves the second as a Recovered copy beside it.
	startMount(t, cache)
	var recovered string
	eventually(t, 10*time.Second, "a Recovered copy appears", func() bool {
		entries, err := os.ReadDir(b.dir)
		if err != nil {
			return false
		}
		for _, e := range entries {
			if strings.HasPrefix(e.Name(), "killed (") && strings.Contains(e.Name(), "unsaved changes") {
				recovered = e.Name()
				return true
			}
		}
		return false
	})
	if !contentIs(b.path(recovered), second) {
		t.Errorf("the Recovered copy %q doesn't hold the second save", recovered)
	}
	if !contentIs(b.path(name), first) {
		t.Error("the file no longer holds the first save")
	}
}

func TestDropMidUploadWithinTheTimeout(t *testing.T) {
	a := startMount(t, "", "--reconnect-timeout", "30s")
	b := startMount(t, "")
	const name = "dropped.bin"
	content := randomBytes(16 << 20)
	env.proxy.whenUploading(func() { env.proxy.outage(3 * time.Second) })
	if err := writeFile(a.path(name), content); err != nil {
		t.Fatalf("saving across a 3 s outage: %v", err)
	}
	eventually(t, 10*time.Second, "b reads the save", func() bool { return contentIs(b.path(name), content) })
}

func TestDropPastTheTimeoutLosesNothing(t *testing.T) {
	a := startMount(t, "", "--reconnect-timeout", "3s")
	b := startMount(t, "")
	const name = "timed-out.bin"
	content := randomBytes(16 << 20)
	outage := make(chan struct{})
	env.proxy.whenUploading(func() {
		env.proxy.outage(8 * time.Second)
		close(outage)
	})
	err := writeFile(a.path(name), content)
	if !errors.Is(err, syscall.EIO) {
		t.Fatalf("saving across an 8 s outage with a 3 s timeout = %v, want EIO", err)
	}
	<-outage

	// The changes are still in the Working copy: the next close of the
	// file commits them.
	eventually(t, 15*time.Second, "a later close commits the save", func() bool {
		f, err := os.OpenFile(a.path(name), os.O_WRONLY, 0)
		if err != nil {
			return false
		}
		return f.Close() == nil
	})
	eventually(t, 10*time.Second, "b reads the save", func() bool { return contentIs(b.path(name), content) })
}
