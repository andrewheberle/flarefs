package main

import (
	"bytes"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"golang.org/x/sys/unix"
)

// TestUnmountOnceUnused checks that an unmount that fails is tried again
// until it works or the mount has ended, and warned of once, and that nothing
// is unmounted while the folder doesn't have the mount.
func TestUnmountOnceUnused(t *testing.T) {
	for _, tt := range []struct {
		name string
		// freeAfter is how long files are in use.
		freeAfter time.Duration
		// detachedAfter and endedAfter, if set, are when the folder is
		// detached from outside, and when the mount has ended.
		detachedAfter, endedAfter time.Duration
		wantWarnings              int
		// wantTook is how long it goes on trying, at most.
		wantTook time.Duration
	}{
		{name: "not in use"},
		{name: "in use for a while", freeAfter: time.Minute, wantWarnings: 1, wantTook: time.Minute + unmountRetryInterval},
		{name: "unmounted from outside", freeAfter: time.Hour, endedAfter: 5 * time.Second, wantWarnings: 1, wantTook: 5 * time.Second},
		// Another mount may be on the folder by then.
		{name: "detached from outside, with files still in use", freeAfter: time.Hour, detachedAfter: 5 * time.Second, endedAfter: time.Minute, wantWarnings: 1, wantTook: time.Minute},
	} {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				start := time.Now()
				detached := func() bool { return tt.detachedAfter > 0 && time.Since(start) >= tt.detachedAfter }
				ended := make(chan struct{})
				if tt.endedAfter > 0 {
					time.AfterFunc(tt.endedAfter, func() { close(ended) })
				}
				var log bytes.Buffer
				unmount := func() error {
					if detached() {
						t.Error("unmounted what's on the folder since it was detached")
					}
					if time.Since(start) < tt.freeAfter {
						return errors.New("device or resource busy")
					}
					return nil
				}
				unmountOnceUnused(unmount, func() bool { return !detached() }, ended, slog.New(slog.NewTextHandler(&log, nil)), "/mnt")
				if took := time.Since(start); took > tt.wantTook || took < tt.wantTook-unmountRetryInterval {
					t.Errorf("tried for %v, want about %v", took, tt.wantTook)
				}
				if n := strings.Count(log.String(), "level=WARN"); n != tt.wantWarnings {
					t.Errorf("%d warnings, want %d:\n%s", n, tt.wantWarnings, log.String())
				}
			})
		})
	}
}

// TestMountCheck checks that a folder is told apart from the same path once
// it's on another mount, and that one that can't be looked at is still taken
// for the mount's.
func TestMountCheck(t *testing.T) {
	// A link moved from one mount to another stands in for a mountpoint.
	point := filepath.Join(t.TempDir(), "mountpoint")
	link := func(to string) {
		t.Helper()
		_ = os.Remove(point)
		if err := os.Symlink(to, point); err != nil {
			t.Fatal(err)
		}
	}
	link("/")
	if _, ok := mountID(point); !ok {
		t.Skip("the kernel gives no mount IDs")
	}
	ours := mountCheck(point)
	if !ours() {
		t.Error("the same mount isn't ours")
	}
	link("/proc")
	if ours() {
		t.Error("another mount is ours")
	}
	if err := os.Remove(point); err != nil {
		t.Fatal(err)
	}
	if !ours() {
		t.Error("a folder that can't be looked at isn't ours, so it would never be unmounted")
	}
}

// TestMountIDFromProc checks that /proc gives the mount IDs that statx does,
// for the kernels whose statx gives none.
func TestMountIDFromProc(t *testing.T) {
	ids := map[uint64]string{}
	for _, path := range []string{"/", "/proc"} {
		id, ok := mountIDFromProc(path)
		if !ok {
			t.Fatalf("no mount ID for %s", path)
		}
		if other, dup := ids[id]; dup {
			t.Errorf("%s and %s have the same mount ID", path, other)
		}
		ids[id] = path
		var st unix.Statx_t
		if err := unix.Statx(unix.AT_FDCWD, path, 0, unix.STATX_MNT_ID, &st); err == nil && st.Mask&unix.STATX_MNT_ID != 0 && id != st.Mnt_id {
			t.Errorf("%s's mount ID is %d, and statx says %d", path, id, st.Mnt_id)
		}
	}
	if _, ok := mountIDFromProc(filepath.Join(t.TempDir(), "missing")); ok {
		t.Error("a missing path has a mount ID")
	}
}
