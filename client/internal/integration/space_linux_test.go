//go:build integration && linux

package integration

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"regexp"
	"strconv"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// errDiskFull is the error a write past a Volume's size fails with.
var errDiskFull error = syscall.ENOSPC

// errFileTooLarge is the error a file with too many chunks fails with.
var errFileTooLarge error = syscall.EFBIG

// statSpace returns the total and free bytes statfs reports for dir.
func statSpace(t *testing.T, dir string) (total, free uint64) {
	t.Helper()
	var st syscall.Statfs_t
	if err := syscall.Statfs(dir, &st); err != nil {
		t.Fatal(err)
	}
	return st.Blocks * uint64(st.Bsize), st.Bavail * uint64(st.Bsize)
}

// The modes of fallocate(2).
const (
	fallocKeepSize  = unix.FALLOC_FL_KEEP_SIZE
	fallocPunchHole = unix.FALLOC_FL_PUNCH_HOLE
)

// fallocate calls fallocate(2) on path, opened with flag.
func fallocate(path string, flag int, mode uint32, off, length int64) error {
	f, err := os.OpenFile(path, flag, 0o644)
	if err != nil {
		return err
	}
	err = syscall.Fallocate(int(f.Fd()), mode, off, length)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return err
}

// wantSize checks that path's size is want.
func wantSize(t *testing.T, path string, want int64) {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Errorf("stat: %v", err)
	} else if info.Size() != want {
		t.Errorf("the file's size is %d, want %d", info.Size(), want)
	}
}

// metered is a mount that serves its metrics.
type metered struct {
	*mount
	addr string
}

func startMetered(t *testing.T, vol string) metered {
	t.Helper()
	m := startMountOf(t, vol, "", "--metrics-addr", "127.0.0.1:0")
	found := metricsAddr.FindStringSubmatch(m.logText())
	if found == nil {
		t.Fatalf("no metrics address in the log:\n%s", m.logText())
	}
	return metered{m, found[1]}
}

// count returns the value of the counter that series names, or 0 if it
// hasn't been counted.
func (m metered) count(series string) int {
	m.t.Helper()
	resp, err := http.Get("http://" + m.addr + "/metrics")
	if err != nil {
		m.t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		m.t.Fatal(err)
	}
	found := regexp.MustCompile(`(?m)^` + regexp.QuoteMeta(series) + ` (\d+)$`).FindSubmatch(b)
	if found == nil {
		return 0
	}
	n, _ := strconv.Atoi(string(found[1]))
	return n
}

func (m metered) ops(op string) int {
	return m.count(fmt.Sprintf(`flarefs_fs_operation_duration_seconds_count{op=%q,outcome="ok"}`, op)) +
		m.count(fmt.Sprintf(`flarefs_fs_operation_duration_seconds_count{op=%q,outcome="error"}`, op))
}

func (m metered) commits() int {
	return m.count(`flarefs_commit_duration_seconds_count{outcome="ok"}`)
}

// TestFallocateOneCall reserves 16 MiB for a new file: one FALLOCATE and
// no writes, rather than glibc's write to every 4 KiB block, and the file
// reads back as 16 MiB of zeros from another cache (#459).
func TestFallocateOneCall(t *testing.T) {
	m := startMetered(t, volume)
	path := m.path("fallocate-new.bin")
	t.Cleanup(func() { _ = os.Remove(path) })
	writes := m.ops("write")
	if err := fallocate(path, os.O_RDWR|os.O_CREATE|os.O_TRUNC, 0, 0, 16<<20); err != nil {
		t.Fatalf("fallocate: %v", err)
	}
	if got := m.ops("fallocate"); got != 1 {
		t.Errorf("%d FALLOCATE requests, want 1", got)
	}
	if got := m.ops("write") - writes; got != 0 {
		t.Errorf("%d writes, want none", got)
	}
	again := m.remount(false)
	b, err := os.ReadFile(again.path("fallocate-new.bin"))
	if err != nil {
		t.Fatal(err)
	}
	if got, want := runs(b), "16777216 NUL"; got != want {
		t.Errorf("after a remount, the file holds %s, want %s", got, want)
	}
}

// TestFallocateKeepsContent reserves space for files opened write-only over
// their content, and to append, where glibc's fallback fails with EBADF.
func TestFallocateKeepsContent(t *testing.T) {
	m := startMount(t, "")
	for name, flag := range map[string]int{
		"write-only": os.O_WRONLY,
		"append":     os.O_WRONLY | os.O_APPEND,
	} {
		t.Run(name, func(t *testing.T) {
			path := m.path("fallocate-" + name + ".txt")
			t.Cleanup(func() { _ = os.Remove(path) })
			if err := writeFile(path, []byte("hello")); err != nil {
				t.Fatal(err)
			}
			if err := fallocate(path, flag, 0, 0, 64<<10); err != nil {
				t.Fatalf("fallocate: %v", err)
			}
			b, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if got, want := runs(b), "1 h, 1 e, 2 l, 1 o, 65531 NUL"; got != want {
				t.Errorf("the file holds %s, want %s", got, want)
			}
		})
	}
}

// TestFallocateInsideTheFile reserves a range the file already has: its
// content and times stay as they are, and no Commit is made (#459).
func TestFallocateInsideTheFile(t *testing.T) {
	m := startMetered(t, volume)
	path := m.path("fallocate-inside.bin")
	t.Cleanup(func() { _ = os.Remove(path) })
	content := randomBytes(100 << 10)
	if err := writeFile(path, content); err != nil {
		t.Fatal(err)
	}
	var before unix.Stat_t
	if err := unix.Stat(path, &before); err != nil {
		t.Fatal(err)
	}
	commits := m.commits()
	time.Sleep(20 * time.Millisecond) // so that a change of time would show
	for _, r := range []struct{ off, length int64 }{{0, 100 << 10}, {4096, 8192}, {0, 1}} {
		t.Run(fmt.Sprintf("%d+%d", r.off, r.length), func(t *testing.T) {
			if err := fallocate(path, os.O_RDWR, 0, r.off, r.length); err != nil {
				t.Errorf("fallocate: %v", err)
			}
		})
	}
	var after unix.Stat_t
	if err := unix.Stat(path, &after); err != nil {
		t.Fatal(err)
	}
	if after.Size != before.Size || after.Mtim != before.Mtim || after.Ctim != before.Ctim {
		t.Errorf("size %d, written %v, changed %v; want %d, %v, %v as before",
			after.Size, after.Mtim, after.Ctim, before.Size, before.Mtim, before.Ctim)
	}
	if got := m.commits() - commits; got != 0 {
		t.Errorf("%d Commits, want none", got)
	}
	if !contentIs(path, content) {
		t.Error("the content changed")
	}
}

// TestFallocatePastTheVolumeSize reserves more than the Volume has free:
// both modes fail with ENOSPC, and leave the file and the free space as
// they were.
func TestFallocatePastTheVolumeSize(t *testing.T) {
	m := startMountOf(t, smallVolume, "")
	path := m.path("fallocate-full.bin")
	t.Cleanup(func() { _ = os.Remove(path) })
	content := randomBytes(100 << 10)
	if err := writeFile(path, content); err != nil {
		t.Fatal(err)
	}
	waitForFree(t, m.dir, smallVolumeSize-100<<10)
	for name, mode := range map[string]uint32{"plain": 0, "keep size": fallocKeepSize} {
		t.Run(name, func(t *testing.T) {
			if err := fallocate(path, os.O_RDWR, mode, 0, 1<<20); !errors.Is(err, syscall.ENOSPC) {
				t.Errorf("fallocate: %v, want ENOSPC", err)
			}
			wantSize(t, path, 100<<10)
			if !contentIs(path, content) {
				t.Error("the file changed")
			}
			if _, free := statSpace(t, m.dir); free != smallVolumeSize-100<<10 {
				t.Errorf("%d bytes free, want %d as before", free, smallVolumeSize-100<<10)
			}
		})
	}
}

// TestFallocateKeepSizeHeldUntilTheLastClose reserves space without
// changing the file: until its last close, the Volume shows less free, and
// another file's write that needs it fails (#459).
func TestFallocateKeepSizeHeldUntilTheLastClose(t *testing.T) {
	m := startMountOf(t, smallVolume, "")
	path, other := m.path("fallocate-kept.bin"), m.path("fallocate-other.bin")
	t.Cleanup(func() {
		_ = os.Remove(path)
		_ = os.Remove(other)
	})
	waitForFree(t, m.dir, smallVolumeSize)
	a, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = a.Close() }()
	b, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = b.Close() }()
	if err := syscall.Fallocate(int(a.Fd()), fallocKeepSize, 0, 200<<10); err != nil {
		t.Fatalf("fallocate: %v", err)
	}
	wantSize(t, path, 0)
	if _, free := statSpace(t, m.dir); free != smallVolumeSize-200<<10 {
		t.Errorf("%d bytes free while reserved, want %d", free, smallVolumeSize-200<<10)
	}
	if err := writeFile(other, randomBytes(100<<10)); !errors.Is(err, syscall.ENOSPC) {
		t.Errorf("writing another file into the reserved space: %v, want ENOSPC", err)
	}
	if err := a.Close(); err != nil {
		t.Fatal(err)
	}
	if _, free := statSpace(t, m.dir); free != smallVolumeSize-200<<10 {
		t.Errorf("%d bytes free with one open left, want %d still reserved", free, smallVolumeSize-200<<10)
	}
	if err := b.Close(); err != nil {
		t.Fatal(err)
	}
	waitForFree(t, m.dir, smallVolumeSize)
	if err := writeFile(other, randomBytes(100<<10)); err != nil {
		t.Errorf("writing another file after the last close: %v", err)
	}
}

// TestFallocateKeepSizeOfADeletedFile deletes a file that has space reserved
// past its end while a program has it open. The server still counts the file,
// so only what's reserved past its size counts here, and another file's write
// that fits succeeds (#947).
func TestFallocateKeepSizeOfADeletedFile(t *testing.T) {
	const size, reserved, otherSize = 92 << 10, 120 << 10, 100 << 10
	m := startMountOf(t, smallVolume, "")
	path, other := m.path("fallocate-deleted.bin"), m.path("fallocate-beside.bin")
	t.Cleanup(func() {
		_ = os.Remove(path)
		_ = os.Remove(other)
	})
	waitForFree(t, m.dir, smallVolumeSize)
	if err := writeFile(path, randomBytes(size)); err != nil {
		t.Fatal(err)
	}
	waitForFree(t, m.dir, smallVolumeSize-size)
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	if err := syscall.Fallocate(int(f.Fd()), fallocKeepSize, 0, reserved); err != nil {
		t.Fatalf("fallocate: %v", err)
	}
	waitForFree(t, m.dir, smallVolumeSize-reserved)
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if _, free := statSpace(t, m.dir); free != smallVolumeSize-reserved {
		t.Errorf("%d bytes free once deleted, want %d as before", free, smallVolumeSize-reserved)
	}
	if err := writeFile(other, randomBytes(otherSize)); err != nil {
		t.Errorf("writing another file into what's free: %v", err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	waitForFree(t, m.dir, smallVolumeSize-otherSize)
}

// TestFallocateKeepSizeWithoutAVolumeSize succeeds, and changes nothing.
func TestFallocateKeepSizeWithoutAVolumeSize(t *testing.T) {
	m := startMount(t, "")
	path := m.path("fallocate-unlimited.bin")
	t.Cleanup(func() { _ = os.Remove(path) })
	if err := fallocate(path, os.O_RDWR|os.O_CREATE|os.O_TRUNC, fallocKeepSize, 0, 1<<30); err != nil {
		t.Fatalf("fallocate: %v", err)
	}
	wantSize(t, path, 0)
}

// TestFallocateOtherModes refuses the modes FlareFS doesn't support with
// EOPNOTSUPP, after which plain fallocate still works, and a range that
// overflows.
func TestFallocateOtherModes(t *testing.T) {
	m := startMount(t, "")
	path := m.path("fallocate-modes.bin")
	t.Cleanup(func() { _ = os.Remove(path) })
	if err := writeFile(path, []byte("hello")); err != nil {
		t.Fatal(err)
	}
	for name, mode := range map[string]uint32{
		"punch hole":     fallocPunchHole | fallocKeepSize,
		"zero range":     unix.FALLOC_FL_ZERO_RANGE,
		"collapse range": unix.FALLOC_FL_COLLAPSE_RANGE,
		"insert range":   unix.FALLOC_FL_INSERT_RANGE,
		"unshare range":  unix.FALLOC_FL_UNSHARE_RANGE,
	} {
		t.Run(name, func(t *testing.T) {
			if err := fallocate(path, os.O_RDWR, mode, 0, 4096); !errors.Is(err, syscall.EOPNOTSUPP) {
				t.Errorf("fallocate: %v, want EOPNOTSUPP", err)
			}
		})
	}
	if err := fallocate(path, os.O_RDWR, 0, math.MaxInt64-10, 100); err == nil {
		t.Error("a range that overflows was taken")
	}
	if err := fallocate(path, os.O_RDWR, 0, 0, 8192); err != nil {
		t.Fatalf("plain fallocate after them: %v", err)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := runs(b), "1 h, 1 e, 2 l, 1 o, 8187 NUL"; got != want {
		t.Errorf("the file holds %s, want %s", got, want)
	}
}

// TestFallocateFillsTheLocalDisk makes the local disk fill partway through
// a plain fallocate, by lowering the mount's file size limit: the file goes
// back to its old size, and can still be saved (#459, #679).
func TestFallocateFillsTheLocalDisk(t *testing.T) {
	m := startMount(t, "")
	path := m.path("fallocate-local-full.bin")
	t.Cleanup(func() { _ = os.Remove(path) })
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE|os.O_TRUNC, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	if _, err := f.Write([]byte("x")); err != nil {
		t.Fatal(err)
	}
	pid := m.cmd.Process.Pid
	var was unix.Rlimit
	if err := unix.Prlimit(pid, unix.RLIMIT_FSIZE, nil, &was); err != nil {
		t.Fatal(err)
	}
	if err := unix.Prlimit(pid, unix.RLIMIT_FSIZE, &unix.Rlimit{Cur: 4 << 20, Max: was.Max}, nil); err != nil {
		t.Fatal(err)
	}
	err = syscall.Fallocate(int(f.Fd()), 0, 0, 16<<20)
	if err := unix.Prlimit(pid, unix.RLIMIT_FSIZE, &was, nil); err != nil {
		t.Fatal(err)
	}
	if err == nil || errors.Is(err, syscall.EOPNOTSUPP) {
		t.Fatalf("fallocate past the mount's file size limit: %v, want it to fail as it fills the local disk", err)
	}
	t.Logf("fallocate past the mount's file size limit: %v", err)
	wantSize(t, path, 1)
	if err := f.Close(); err != nil {
		t.Fatalf("saving the file: %v", err)
	}
	again := m.remount(false)
	if b, err := os.ReadFile(again.path("fallocate-local-full.bin")); err != nil || !bytes.Equal(b, []byte("x")) {
		t.Errorf("after a remount, the file holds %q, %v, want \"x\"", b, err)
	}
}
