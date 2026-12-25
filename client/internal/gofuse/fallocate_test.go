//go:build linux

package gofuse

import (
	"context"
	"fmt"
	"math"
	"strings"
	"sync"
	"syscall"
	"testing"

	"github.com/andrewheberle/flarefs/client/internal/vfs"
	"github.com/hanwen/go-fuse/v2/fuse"
)

// fallocate sends the kernel's FALLOCATE for an open.
func (k *kernel) fallocate(node, fh, off, length uint64, mode uint32) fuse.Status {
	return k.r.Fallocate(nil, &fuse.FallocateIn{InHeader: fuse.InHeader{NodeId: node}, Fh: fh, Offset: off, Length: length, Mode: mode})
}

func (k *kernel) flush(node, fh uint64) {
	k.t.Helper()
	if st := k.r.Flush(nil, &fuse.FlushIn{InHeader: fuse.InHeader{NodeId: node}, Fh: fh}); st != fuse.OK {
		k.t.Fatalf("Flush = %v", st)
	}
}

func (k *kernel) openWrite(node uint64) uint64 {
	k.t.Helper()
	fh, st := k.tryOpen(node, syscall.O_RDWR)
	if st != fuse.OK {
		k.t.Fatalf("Open(%#x) = %v", node, st)
	}
	return fh
}

// TestFallocatePastTheEndExtendsTheFile reserves space past the end of a
// file, which makes it that long, as ftruncate would (#459).
func TestFallocatePastTheEndExtendsTheFile(t *testing.T) {
	k := newKernel(t)
	node := k.lookup()
	fh := k.openWrite(node)
	if st := k.fallocate(node, fh, 5, 20, 0); st != fuse.OK {
		t.Fatalf("Fallocate = %v", st)
	}
	k.flush(node, fh)
	k.close(node, fh)
	want := string(letters(0)) + strings.Repeat("\x00", 15)
	if got := string(k.fsys.contents[3]); got != want {
		t.Errorf("the file holds %q, want %q", got, want)
	}
}

// TestFallocateAfterAFlushIsCommittedAtRelease extends the file after the
// open's last flush has begun, as when a dup of its descriptor closes while
// the call runs: the Release commits it.
func TestFallocateAfterAFlushIsCommittedAtRelease(t *testing.T) {
	k := newKernel(t)
	node := k.lookup()
	fh := k.openWrite(node)
	k.flush(node, fh)
	if st := k.fallocate(node, fh, 0, 20, 0); st != fuse.OK {
		t.Fatalf("Fallocate = %v", st)
	}
	k.close(node, fh)
	if got := len(k.fsys.contents[3]); got != 20 {
		t.Errorf("after the Release, the file has %d bytes committed, want 20", got)
	}
}

// TestFtruncateAfterAFlushIsCommittedAtRelease changes the size through an
// open after its last flush has begun, as TestFallocateAfterAFlushIsCommittedAtRelease does
// with fallocate: the Release commits it.
func TestFtruncateAfterAFlushIsCommittedAtRelease(t *testing.T) {
	k := newKernel(t)
	node := k.lookup()
	fh := k.openWrite(node)
	k.flush(node, fh)
	in := &fuse.SetAttrIn{SetAttrInCommon: fuse.SetAttrInCommon{InHeader: fuse.InHeader{NodeId: node}, Valid: fuse.FATTR_SIZE | fuse.FATTR_FH, Fh: fh, Size: 4}}
	if st := k.r.SetAttr(nil, in, &fuse.AttrOut{}); st != fuse.OK {
		t.Fatalf("SetAttr = %v", st)
	}
	k.close(node, fh)
	if got := string(k.fsys.contents[3]); got != "aaaa" {
		t.Errorf("after the Release, the file has %q committed, want \"aaaa\"", got)
	}
}

// TestFallocateInsideTheFileDoesNothing reserves a range the file already
// has: nothing is written, and no Commit is made at the close (#459).
func TestFallocateInsideTheFileDoesNothing(t *testing.T) {
	k := newKernel(t)
	node := k.lookup()
	fh := k.openWrite(node)
	k.fsys.takeLog()
	for _, r := range []struct{ off, length uint64 }{{0, 10}, {3, 4}, {9, 1}, {10, 0}} {
		t.Run(fmt.Sprintf("%d+%d", r.off, r.length), func(t *testing.T) {
			if st := k.fallocate(node, fh, r.off, r.length, 0); st != fuse.OK {
				t.Errorf("Fallocate = %v", st)
			}
		})
	}
	k.flush(node, fh)
	k.close(node, fh)
	if log := k.fsys.takeLog(); len(log) != 0 {
		t.Errorf("the file system was asked to %q, want nothing", log)
	}
}

// TestFallocateRefusesOtherModes refuses every mode but plain and
// FALLOC_FL_KEEP_SIZE with EOPNOTSUPP, never ENOSYS, after which the kernel
// would send none (#459). A plain one still works after.
func TestFallocateRefusesOtherModes(t *testing.T) {
	const (
		punchHole = 0x02
		noHide    = 0x04
		collapse  = 0x08
		zero      = 0x10
		insert    = 0x20
		unshare   = 0x40
	)
	modes := map[string]uint32{
		"punch hole":         fallocKeepSize | punchHole,
		"punch hole alone":   punchHole,
		"no hide stale":      noHide,
		"collapse range":     collapse,
		"zero range":         zero,
		"zero range, kept":   zero | fallocKeepSize,
		"insert range":       insert,
		"unshare range":      unshare,
		"a mode yet to come": 0x80,
		"every bit":          ^uint32(0),
	}
	for name, mode := range modes {
		t.Run(name, func(t *testing.T) {
			k := newKernel(t)
			node := k.lookup()
			fh := k.openWrite(node)
			k.fsys.takeLog()
			if st := k.fallocate(node, fh, 0, 100, mode); st != fuse.Status(syscall.EOPNOTSUPP) {
				t.Errorf("Fallocate(mode %#x) = %v, want EOPNOTSUPP", mode, st)
			}
			k.flush(node, fh)
			if log := k.fsys.takeLog(); len(log) != 0 {
				t.Errorf("the file system was asked to %q, want nothing", log)
			}
			if st := k.fallocate(node, fh, 0, 100, 0); st != fuse.OK {
				t.Errorf("a plain Fallocate after it = %v", st)
			}
			k.close(node, fh)
		})
	}
}

// TestFallocateRefusesARangeThatOverflows refuses a range whose end
// overflows, or can't be a file's size, rather than wrapping it around.
func TestFallocateRefusesARangeThatOverflows(t *testing.T) {
	ranges := map[string]struct{ off, length uint64 }{
		"the end wraps around":  {math.MaxUint64 - 4, 10},
		"the end is past int64": {math.MaxInt64, 1},
		"the length alone is":   {0, 1 << 63},
	}
	for name, rg := range ranges {
		for _, mode := range []uint32{0, 1} {
			t.Run(fmt.Sprintf("%s, mode %d", name, mode), func(t *testing.T) {
				k := newKernel(t)
				node := k.lookup()
				fh := k.openWrite(node)
				k.fsys.takeLog()
				if st := k.fallocate(node, fh, rg.off, rg.length, mode); st != fuse.Status(syscall.EFBIG) {
					t.Errorf("Fallocate = %v, want EFBIG", st)
				}
				k.flush(node, fh)
				if log := k.fsys.takeLog(); len(log) != 0 {
					t.Errorf("the file system was asked to %q, want nothing", log)
				}
				k.close(node, fh)
			})
		}
	}
}

// allocFS is a file system that counts space allocated to open files
// against a Volume's size, as volume.FS does (ADR 0037). Its files' sizes
// are already counted, so only an allocation past one takes space.
type allocFS struct {
	*versionedFS
	// size is the Volume's size, or 0 for none.
	size uint64

	// allocMu guards allocated.
	allocMu   sync.Mutex
	allocated map[uint64]uint64
	// afterAllocate, if set, runs once, after an allocation is counted.
	afterAllocate func()
}

func newAllocKernel(t *testing.T, size uint64) (*kernel, *allocFS) {
	k := newKernel(t)
	a := &allocFS{versionedFS: k.fsys, size: size, allocated: map[uint64]uint64{}}
	k.r.fsys = a
	return k, a
}

func (a *allocFS) Allocate(ctx context.Context, id, size uint64) error {
	if a.size == 0 {
		return nil
	}
	e, err := a.GetInfo(ctx, id)
	if err != nil {
		return err
	}
	a.allocMu.Lock()
	if size > a.allocated[id] {
		if size > e.Size && size-e.Size > a.freeLocked()+a.pastEndLocked(id) {
			a.allocMu.Unlock()
			return fmt.Errorf("allocating %d bytes: %w", size, vfs.ErrNoSpace)
		}
		a.allocated[id] = size
	}
	a.allocMu.Unlock()
	once(&a.afterAllocate)
	return nil
}

func (a *allocFS) Deallocate(id uint64) {
	a.allocMu.Lock()
	defer a.allocMu.Unlock()
	delete(a.allocated, id)
}

// pastEndLocked is how much of the file id's allocation is past its size.
// a.allocMu is held.
func (a *allocFS) pastEndLocked(id uint64) uint64 {
	a.mu.Lock()
	size := a.entries[id].Size
	a.mu.Unlock()
	return max(a.allocated[id], size) - size
}

// freeLocked is the Volume's free space. a.allocMu is held.
func (a *allocFS) freeLocked() uint64 {
	a.mu.Lock()
	var used uint64
	for _, e := range a.entries {
		used += e.Size
	}
	a.mu.Unlock()
	for id := range a.allocated {
		used += a.pastEndLocked(id)
	}
	return a.size - min(used, a.size)
}

func (a *allocFS) Space() vfs.Space {
	a.allocMu.Lock()
	defer a.allocMu.Unlock()
	return vfs.Space{Total: a.size, Free: a.freeLocked()}
}

// free is the free space statfs shows, in bytes.
func (k *kernel) free() uint64 {
	k.t.Helper()
	var out fuse.StatfsOut
	if st := k.r.StatFs(nil, &fuse.InHeader{}, &out); st != fuse.OK {
		k.t.Fatalf("StatFs = %v", st)
	}
	return out.Bfree * uint64(out.Bsize)
}

// TestFallocateKeepSizeReservesUntilTheLastClose reserves space without
// changing the file, which statfs shows as less free space until the
// file's last close on this machine, even when its opens are of two
// versions with a node each (#459).
func TestFallocateKeepSizeReservesUntilTheLastClose(t *testing.T) {
	k, _ := newAllocKernel(t, 1<<20)
	before := k.free()
	first := k.lookup()
	a := k.openWrite(first)
	b := k.openWrite(first)
	k.fsys.takeLog()
	if st := k.fallocate(first, a, 0, 64<<10, fallocKeepSize); st != fuse.OK {
		t.Fatalf("Fallocate = %v", st)
	}
	if got, want := k.free(), before-(64<<10)+4096; got != want {
		t.Errorf("reserving 64 KiB for a file of 10 bytes leaves %d bytes free, want %d", got, want)
	}
	k.wantShows("the open", first, a, "10 a, size 10")

	// Another Session saves the file, which is opened again here.
	k.fsys.saveElsewhere()
	second := k.lookup()
	c := k.openWrite(second)
	k.fsys.takeLog()
	k.flush(first, a)
	k.close(first, a)
	k.close(first, b)
	if got, want := k.free(), before-(64<<10)+4096; got != want {
		t.Errorf("with an open of the next version left, %d bytes are free, want %d, the reservation held", got, want)
	}
	k.flush(second, c)
	k.close(second, c)
	if got := k.free(); got != before {
		t.Errorf("after the last close, %d bytes are free, want %d as before", got, before)
	}
	if log := k.fsys.takeLog(); len(log) != 0 {
		t.Errorf("the file system was asked to %q, want nothing", log)
	}
}

// TestFallocateKeepSizeThatDoesntFit refuses a reservation the Volume's
// free space can't hold, with ENOSPC, and leaves the free space as it was.
func TestFallocateKeepSizeThatDoesntFit(t *testing.T) {
	k, _ := newAllocKernel(t, 64<<10)
	before := k.free()
	node := k.lookup()
	fh := k.openWrite(node)
	if st := k.fallocate(node, fh, 0, 1<<20, fallocKeepSize); st != fuse.Status(syscall.ENOSPC) {
		t.Errorf("Fallocate = %v, want ENOSPC", st)
	}
	if got := k.free(); got != before {
		t.Errorf("%d bytes are free, want %d as before", got, before)
	}
	k.wantShows("the open", node, fh, "10 a, size 10")
	k.close(node, fh)
}

// TestFallocateKeepSizeWithoutAVolumeSize succeeds and does nothing.
func TestFallocateKeepSizeWithoutAVolumeSize(t *testing.T) {
	for name, fsys := range map[string]func(k *kernel){
		"a Volume without a size":           func(k *kernel) { k.r.fsys = &allocFS{versionedFS: k.fsys, allocated: map[uint64]uint64{}} },
		"a file system that can't allocate": func(*kernel) {},
	} {
		t.Run(name, func(t *testing.T) {
			k := newKernel(t)
			fsys(k)
			node := k.lookup()
			fh := k.openWrite(node)
			if st := k.fallocate(node, fh, 0, 1<<40, fallocKeepSize); st != fuse.OK {
				t.Errorf("Fallocate = %v", st)
			}
			k.wantShows("the open", node, fh, "10 a, size 10")
			k.close(node, fh)
		})
	}
}

// TestFallocateKeepSizeRacingTheLastClose closes the file while a
// reservation for it is being counted. It mustn't be left behind.
func TestFallocateKeepSizeRacingTheLastClose(t *testing.T) {
	t.Run("closed while it's counted", func(t *testing.T) {
		k, a := newAllocKernel(t, 1<<20)
		node := k.lookup()
		fh := k.openWrite(node)
		a.afterAllocate = func() { k.close(node, fh) }
		// It may succeed or find the file closed: either way, nothing is
		// left reserved.
		_ = k.fallocate(node, fh, 0, 64<<10, fallocKeepSize)
		a.allocMu.Lock()
		defer a.allocMu.Unlock()
		if len(a.allocated) != 0 {
			t.Errorf("after the last close, %v is still allocated", a.allocated)
		}
	})
	t.Run("many at once", func(t *testing.T) {
		k, a := newAllocKernel(t, 1<<30)
		node := k.lookup()
		var wg sync.WaitGroup
		for i := range 8 {
			wg.Go(func() {
				for j := range 50 {
					fh := k.openWrite(node)
					rest := make(chan struct{})
					go func() {
						defer close(rest)
						_ = k.fallocate(node, fh, 0, uint64(4096*(i*50+j+1)), fallocKeepSize)
					}()
					if j%2 == 0 {
						<-rest
					}
					k.close(node, fh)
					<-rest
				}
			})
		}
		wg.Wait()
		a.allocMu.Lock()
		defer a.allocMu.Unlock()
		if len(a.allocated) != 0 {
			t.Errorf("after every open closed, %v is still allocated", a.allocated)
		}
	})
}
