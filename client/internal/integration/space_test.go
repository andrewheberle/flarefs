//go:build integration

package integration

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// waitForFree waits for the mount to report want bytes free, as the server's
// Usage push follows a save.
func waitForFree(t *testing.T, dir string, want uint64) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		_, free := statSpace(t, dir)
		if free == want {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("the mount reports %d bytes free, want %d", free, want)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// TestVolumeSize checks a Volume with a size (ADR 0037): statfs reports
// it and what's free, a write that would pass it fails as a full disk, and
// deleting a file frees its space.
func TestVolumeSize(t *testing.T) {
	m := startMountOf(t, smallVolume, "")
	if total, _ := statSpace(t, m.dir); total != smallVolumeSize {
		t.Fatalf("the mount reports %d bytes in all, want %d", total, smallVolumeSize)
	}
	waitForFree(t, m.dir, smallVolumeSize)

	const kept = 100 << 10
	a := filepath.Join(m.dir, "a.bin")
	b := filepath.Join(m.dir, "b.bin")
	// The Volume outlives the test: leave it empty, for a run with -count.
	// Registered after the mount's cleanup, so it runs first.
	t.Cleanup(func() {
		_ = os.Remove(a)
		_ = os.Remove(b)
	})
	if err := os.WriteFile(a, bytes.Repeat([]byte("a"), kept), 0o644); err != nil {
		t.Fatal(err)
	}
	waitForFree(t, m.dir, smallVolumeSize-kept)

	err := os.WriteFile(b, bytes.Repeat([]byte("b"), 200<<10), 0o644)
	if !errors.Is(err, errDiskFull) {
		t.Fatalf("writing past the size: %v, want %v", err, errDiskFull)
	}
	if err := os.Remove(b); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(a); err != nil {
		t.Fatal(err)
	}
	waitForFree(t, m.dir, smallVolumeSize)
	if err := os.WriteFile(b, bytes.Repeat([]byte("b"), 200<<10), 0o644); err != nil {
		t.Fatalf("writing within the size once there's room: %v", err)
	}
}
