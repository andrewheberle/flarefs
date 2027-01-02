package volume

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	flarefsv1 "github.com/andrewheberle/flarefs/client/internal/gen/flarefs/v1"
	"github.com/andrewheberle/flarefs/client/internal/session"
	"github.com/andrewheberle/flarefs/client/internal/vfs"
	"github.com/andrewheberle/flarefs/client/internal/work"
)

func TestSpace(t *testing.T) {
	tests := []struct {
		name  string
		usage *session.Usage
		want  vfs.Space
	}{
		{"before the Hello", nil, vfs.Space{Total: 1 << 50, Free: 1 << 50}},
		{"unlimited", &session.Usage{Used: 400}, vfs.Space{Total: 1 << 50, Free: 1<<50 - 400}},
		{"with a size", &session.Usage{Limited: true, Size: 1000, Used: 400}, vfs.Space{Total: 1000, Free: 600}},
		{"full", &session.Usage{Limited: true, Size: 1000, Used: 1000}, vfs.Space{Total: 1000}},
		{"over the size", &session.Usage{Limited: true, Size: 1000, Used: 1500}, vfs.Space{Total: 1000}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fsys := newWriteFS(t, newServer(), t.TempDir())
			if tt.usage != nil {
				fsys.SetUsage(*tt.usage)
			}
			if got := fsys.Space(); got != tt.want {
				t.Errorf("Space() = %+v, want %+v", got, tt.want)
			}
		})
	}
}

// TestGrowthPastTheSizeIsRefused checks that a write or size change that
// would take the Used space and this machine's unsaved growth past the
// Volume size fails at once, while shrinks and writes within the file's
// size go on (ADR 0037).
func TestGrowthPastTheSizeIsRefused(t *testing.T) {
	s := newServer() // a.txt holds "original", 8 bytes
	fsys := newWriteFS(t, s, t.TempDir())
	ctx := t.Context()
	fsys.SetUsage(session.Usage{Limited: true, Size: 20, Used: 8})
	h, err := fsys.OpenWrite(ctx, 3, true)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = h.Close() }()
	mustWrite(t, h, "0123456789ab", 8) // to 20 bytes: exactly full
	if got := fsys.Space(); got != (vfs.Space{Total: 20}) {
		t.Errorf("after growing to the size, Space() = %+v", got)
	}
	if _, err := h.WriteAt(ctx, []byte("!"), 20); !errors.Is(err, vfs.ErrNoSpace) {
		t.Errorf("a write past the size: %v, want ErrNoSpace", err)
	}
	if err := h.Truncate(ctx, 21); !errors.Is(err, vfs.ErrNoSpace) {
		t.Errorf("extending past the size: %v, want ErrNoSpace", err)
	}
	mustWrite(t, h, "O", 0) // within the file's size
	if err := h.Truncate(ctx, 10); err != nil {
		t.Errorf("a shrink: %v", err)
	}
	if got := fsys.Space(); got != (vfs.Space{Total: 20, Free: 10}) {
		t.Errorf("after shrinking to 10 bytes, Space() = %+v", got)
	}
	// A second file's growth counts with the first's.
	_, other, err := fsys.Create(ctx, 2, "b.txt", vfs.CreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = other.Close() }()
	mustWrite(t, other, "0123456789", 0)
	if _, err := other.WriteAt(ctx, []byte("!"), 10); !errors.Is(err, vfs.ErrNoSpace) {
		t.Errorf("a second file's write past the size: %v, want ErrNoSpace", err)
	}
	if got := readAll(t, h); got != "Original01" {
		t.Errorf("a.txt reads %q", got)
	}
	if commits, _, _ := s.counts(); commits != 0 {
		t.Errorf("%d Commits: the refusals should need no call", commits)
	}
}

// TestCommitSettlesGrowth checks that a Commit stops counting the file's
// growth, which the server's Used space now has.
func TestCommitSettlesGrowth(t *testing.T) {
	s := newServer()
	fsys := newWriteFS(t, s, t.TempDir())
	ctx := t.Context()
	fsys.SetUsage(session.Usage{Limited: true, Size: 20, Used: 8})
	h, err := fsys.OpenWrite(ctx, 3, true)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = h.Close() }()
	mustWrite(t, h, "0123456789ab", 8)
	if err := h.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	// The push that follows the Commit.
	fsys.SetUsage(session.Usage{Limited: true, Size: 20, Used: 20})
	if got := fsys.Space(); got != (vfs.Space{Total: 20}) {
		t.Errorf("after the Commit, Space() = %+v: the growth is counted twice or not at all", got)
	}
	fsys.SetUsage(session.Usage{Limited: true, Size: 30, Used: 20})
	mustWrite(t, h, "0123456789", 20)
	if _, err := h.WriteAt(ctx, []byte("!"), 30); !errors.Is(err, vfs.ErrNoSpace) {
		t.Errorf("a write past the new size: %v, want ErrNoSpace", err)
	}
}

func TestUnlimitedVolumeRefusesNothing(t *testing.T) {
	fsys := newWriteFS(t, newServer(), t.TempDir())
	fsys.SetUsage(session.Usage{Used: 1 << 40})
	h, err := fsys.OpenWrite(t.Context(), 3, true)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = h.Close() }()
	mustWrite(t, h, strings.Repeat("x", 1000), 0)
	if err := h.Truncate(t.Context(), 1<<20); err != nil {
		t.Errorf("extending on an unlimited Volume: %v", err)
	}
}

// TestFullVolumeRefusalKeepsTheWorkingCopy checks that a save the server
// refuses because the Volume is full fails with ErrNoSpace, keeps the
// changes in the Working copy, and logs that the Volume is full.
func TestFullVolumeRefusalKeepsTheWorkingCopy(t *testing.T) {
	s := newServer()
	var logged bytes.Buffer
	fsys := newWriteFS(t, s, t.TempDir(), func(o *Options) { o.Logger = slog.New(slog.NewTextHandler(&logged, nil)) })
	ctx := t.Context()
	h, err := fsys.OpenWrite(ctx, 3, true)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = h.Close() }()
	mustWrite(t, h, " and more", 8)
	s.mu.Lock()
	s.refuseCommits = flarefsv1.Code_CODE_NO_SPACE
	s.mu.Unlock()
	if err := h.Flush(ctx); !errors.Is(err, vfs.ErrNoSpace) {
		t.Fatalf("Flush: %v, want ErrNoSpace", err)
	}
	if !strings.Contains(logged.String(), "the Volume is full") {
		t.Errorf("logged %q: want a line saying the Volume is full", logged.String())
	}
	if e, err := fsys.GetInfo(ctx, 3); err != nil || e.Size != 17 {
		t.Errorf("GetInfo = %v, %v: want the Working copy's 17 bytes", e, err)
	}
	// Once there's room, the next save commits the changes kept.
	s.mu.Lock()
	s.refuseCommits = flarefsv1.Code_CODE_UNSPECIFIED
	s.mu.Unlock()
	if err := h.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.content(3); got != "original and more" {
		t.Errorf("server has %q", got)
	}
}

// view returns a viewer of a Working copy of size bytes, dirty or not.
func view(size int64, dirty bool) viewer {
	return func() (work.View, bool) { return work.View{Size: size, Dirty: dirty}, true }
}

func committedAt(n uint64) func(context.Context) (vfs.Entry, error) {
	return func(context.Context) (vfs.Entry, error) { return vfs.Entry{Generation: 1, Size: n}, nil }
}

// TestReservationSettlesFromTheWorkingCopy checks that a change's
// reservation is released when it's done, and the file's growth set from
// its Working copy as it then is: nothing, if the change failed and left
// it clean, or what a write landing while a Commit settled left.
func TestReservationSettlesFromTheWorkingCopy(t *testing.T) {
	tests := []struct {
		name  string
		after viewer // the Working copy once the change is done
		then  func(fsys *FS)
		free  uint64
	}{
		{"a change that failed, leaving the copy clean", view(10, false), func(*FS) {}, 90},
		{"a change that landed", view(60, true), func(*FS) {}, 40},
		// The Commit read the copy at 10 bytes, before a write took it to
		// 60: settling reads it as it is, so the write's growth stays.
		{"a Commit that settles after a write landed", view(60, true), func(fsys *FS) { fsys.saved(3, 2, 10, view(60, true)) }, 40},
		// Until the push that follows, the Used space doesn't have it yet.
		{"a Commit with nothing written since", view(60, true), func(fsys *FS) { fsys.saved(3, 2, 60, view(60, false)) }, 90},
		{"a discarded copy", view(60, true), func(fsys *FS) { fsys.dropped(3) }, 90},
		{"a Volume no longer limited", view(60, true), func(fsys *FS) { fsys.SetUsage(session.Usage{Used: 10}) }, 1<<50 - 10},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fsys := newWriteFS(t, newServer(), t.TempDir())
			fsys.SetUsage(session.Usage{Limited: true, Size: 100, Used: 10})
			done, err := fsys.reserve(t.Context(), 3, 60, tt.after, committedAt(10))
			if err != nil {
				t.Fatal(err)
			}
			if got := fsys.Space().Free; got != 40 {
				t.Errorf("while the change runs, %d bytes free, want 40", got)
			}
			done()
			tt.then(fsys)
			if got := fsys.Space().Free; got != tt.free {
				t.Errorf("%d bytes free, want %d", got, tt.free)
			}
		})
	}
}

// TestOverlappingChanges checks that two changes running on one file at
// once count once, whichever is done first, and whether it landed or
// failed: a change that fails leaves the reservation the other relies on,
// and one that lands isn't counted beside it.
func TestOverlappingChanges(t *testing.T) {
	tests := []struct {
		name   string
		landed bool // whether A landed before B is done
	}{
		{"the first fails", false},
		{"the first lands", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fsys := newWriteFS(t, newServer(), t.TempDir())
			fsys.SetUsage(session.Usage{Limited: true, Size: 100, Used: 10})
			ctx := t.Context()
			var size int64 = 10
			var dirty bool
			current := func() (work.View, bool) { return work.View{Size: size, Dirty: dirty}, true }
			doneA, err := fsys.reserve(ctx, 3, 60, current, committedAt(10))
			if err != nil {
				t.Fatal(err)
			}
			doneB, err := fsys.reserve(ctx, 3, 60, current, committedAt(10))
			if err != nil {
				t.Fatal(err)
			}
			if tt.landed {
				size, dirty = 60, true
			}
			doneA()
			if got := fsys.Space().Free; got != 40 {
				t.Errorf("while B runs, %d bytes free, want 40", got)
			}
			if _, err := fsys.reserve(ctx, 4, 41, current, committedAt(0)); !errors.Is(err, vfs.ErrNoSpace) {
				t.Errorf("another file's growth past what's free: %v, want ErrNoSpace", err)
			}
			doneC, err := fsys.reserve(ctx, 4, 40, func() (work.View, bool) { return work.View{}, false }, committedAt(0))
			if err != nil {
				t.Errorf("another file's growth within what's free: %v", err)
			} else {
				doneC()
			}
			size, dirty = 60, true // B landed
			doneB()
			if got := fsys.Space().Free; got != 40 {
				t.Errorf("after B landed, %d bytes free, want 40", got)
			}
		})
	}
}

// TestKeptCopyAfterAConflict checks that a Working copy kept dirty after a
// conflicted save counts against the file's size as it now is or, if that
// can't be read, counts whole.
func TestKeptCopyAfterAConflict(t *testing.T) {
	tests := []struct {
		name       string
		readDirErr error
		free       uint64
	}{
		{"the file's size read", nil, 100 - 10 - (20 - 8)},
		{"the file's size unknown", errors.New("offline"), 100 - 10 - 20},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := newServer() // a.txt holds 8 bytes
			fsys := newWriteFS(t, s, t.TempDir())
			fsys.SetUsage(session.Usage{Limited: true, Size: 100, Used: 10})
			// The conflict dropped what's cached of the file.
			fsys.Apply([]*flarefsv1.Change{{Id: 3, Kind: flarefsv1.ChangeKind_CHANGE_KIND_CONTENT}})
			s.mu.Lock()
			s.readDirErr = tt.readDirErr
			s.mu.Unlock()
			fsys.keptAfterConflict(t.Context(), 3, view(20, true))
			if got := fsys.Space().Free; got != tt.free {
				t.Errorf("%d bytes free, want %d", got, tt.free)
			}
		})
	}
}

// TestUnlimitedVolumeTracksNoGrowth checks that settling a Commit on an
// unlimited Volume, with writes made during it, counts nothing.
func TestUnlimitedVolumeTracksNoGrowth(t *testing.T) {
	fsys := newWriteFS(t, newServer(), t.TempDir())
	fsys.SetUsage(session.Usage{Used: 10})
	fsys.saved(3, 2, 10, view(60, true))
	if got := fsys.Space(); got != (vfs.Space{Total: 1 << 50, Free: 1<<50 - 10}) {
		t.Errorf("Space() = %+v", got)
	}
}

// TestDiscardDropsGrowth checks that a Working copy dropped by an
// overwrite, or by a delete at Cleanup, stops counting against the size.
func TestDiscardDropsGrowth(t *testing.T) {
	tests := []struct {
		name    string
		discard func(t *testing.T, h vfs.Handle)
	}{
		{"overwritten", func(t *testing.T, h vfs.Handle) {
			if _, err := h.Overwrite(t.Context(), false, 0); err != nil {
				t.Fatal(err)
			}
		}},
		{"deleted at Cleanup", func(t *testing.T, h vfs.Handle) {
			if err := h.Cleanup(t.Context(), true); err != nil {
				t.Fatal(err)
			}
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fsys := newWriteFS(t, newServer(), t.TempDir())
			fsys.SetUsage(session.Usage{Limited: true, Size: 100, Used: 8})
			_, h := mustOpen(t, fsys, vfs.OpenRequest{Path: aPath, Disposition: vfs.DispositionOpen,
				Access: vfs.Access{Read: true, Write: true, Delete: true}, Share: shareRead})
			mustWrite(t, h, strings.Repeat("x", 50), 8)
			if got := fsys.Space().Free; got != 42 {
				t.Fatalf("after writing, %d bytes free, want 42", got)
			}
			tt.discard(t, h)
			if got := fsys.Space().Free; got != 92 {
				t.Errorf("after the copy was dropped, %d bytes free, want 92", got)
			}
		})
	}
}

// TestAcceptedCommitSettlesIfItsStateCantBeSaved checks that a Commit the
// server accepted stops counting the file's growth, even if the Working
// copy's state can't be saved afterwards.
func TestAcceptedCommitSettlesIfItsStateCantBeSaved(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root writes to a read-only folder")
	}
	s := newServer()
	root := t.TempDir()
	fsys := newWriteFS(t, s, root)
	ctx := t.Context()
	fsys.SetUsage(session.Usage{Limited: true, Size: 100, Used: 8})
	h, err := fsys.OpenWrite(ctx, 3, true)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = h.Close() }()
	mustWrite(t, h, strings.Repeat("x", 50), 8)
	s.onUpload = func() { lockDir(t, root) }
	if err := h.Flush(ctx); err == nil {
		t.Log("the state was saved anyway")
	}
	unlockDir(t, root)
	if got, _ := s.content(3); len(got) != 58 {
		t.Fatalf("server has %d bytes: the Commit should land", len(got))
	}
	fsys.SetUsage(session.Usage{Limited: true, Size: 100, Used: 58})
	if got := fsys.Space().Free; got != 42 {
		t.Errorf("%d bytes free, want 42: the Commit's growth is counted twice", got)
	}
}

// lockDir makes root and every folder in it read-only, so nothing more can
// be saved there, until unlockDir. It has no effect on Windows.
func lockDir(t *testing.T, root string) {
	t.Helper()
	t.Cleanup(func() { unlockDir(t, root) })
	chmodDirs(t, root, 0o500)
}

func unlockDir(t *testing.T, root string) {
	t.Helper()
	chmodDirs(t, root, 0o700)
}

func chmodDirs(t *testing.T, root string, mode os.FileMode) {
	t.Helper()
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return os.Chmod(path, mode)
		}
		return nil
	})
	if err != nil {
		t.Error(err)
	}
}

// TestKeptCopyCountsWholeWhileItsSizeIsRead checks that a Working copy kept
// after a conflicted save counts whole while the file's new size is read,
// as another machine may have shrunk the file.
func TestKeptCopyCountsWholeWhileItsSizeIsRead(t *testing.T) {
	s := newServer() // a.txt holds 8 bytes
	fsys := newWriteFS(t, s, t.TempDir())
	fsys.SetUsage(session.Usage{Limited: true, Size: 100, Used: 10})
	// Counted from 80 bytes, the copy's 80 add nothing.
	fsys.saved(3, 2, 80, view(80, true))
	fsys.Apply([]*flarefsv1.Change{{Id: 3, Kind: flarefsv1.ChangeKind_CHANGE_KIND_CONTENT}})
	reading, release := make(chan struct{}), make(chan struct{})
	s.mu.Lock()
	s.onReadDir = func() {
		close(reading)
		<-release
	}
	s.mu.Unlock()
	done := make(chan struct{})
	go func() {
		defer close(done)
		fsys.keptAfterConflict(t.Context(), 3, view(80, true))
	}()
	<-reading
	if got := fsys.Space().Free; got != 10 {
		t.Errorf("while the size is read, %d bytes free, want 10: the copy should count whole", got)
	}
	close(release)
	<-done
	if got := fsys.Space().Free; got != 18 {
		t.Errorf("once the size is read, %d bytes free, want 18", got)
	}
}

// TestAllocation checks that a size allocated to an open file counts
// against the Volume's free space past its committed size, with its growth
// rather than added to it, until it's deallocated (#411).
func TestAllocation(t *testing.T) {
	s := newServer() // a.txt holds "original", 8 bytes
	fsys := newWriteFS(t, s, t.TempDir())
	ctx := t.Context()
	fsys.SetUsage(session.Usage{Limited: true, Size: 100, Used: 8})
	if err := fsys.Allocate(ctx, 3, 50); err != nil {
		t.Fatal(err)
	}
	if got := fsys.Space().Free; got != 50 {
		t.Errorf("after allocating 50 bytes to an 8-byte file, Free = %d, want 50", got)
	}
	if err := fsys.Allocate(ctx, 3, 30); err != nil {
		t.Errorf("a smaller allocation: %v", err)
	}
	if err := fsys.Allocate(ctx, 3, 101); !errors.Is(err, vfs.ErrNoSpace) {
		t.Errorf("an allocation past the size: %v, want ErrNoSpace", err)
	}
	if got := fsys.Space().Free; got != 50 {
		t.Errorf("after a smaller and a refused allocation, Free = %d, want 50", got)
	}
	h, err := fsys.OpenWrite(ctx, 3, true)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = h.Close() }()
	mustWrite(t, h, strings.Repeat("x", 32), 8) // to 40 bytes, within the allocation
	if got := fsys.Space().Free; got != 50 {
		t.Errorf("after writing within the allocation, Free = %d, want 50", got)
	}
	mustWrite(t, h, strings.Repeat("x", 20), 40) // to 60 bytes, past it
	if got := fsys.Space().Free; got != 40 {
		t.Errorf("after writing past the allocation, Free = %d, want 40", got)
	}
	fsys.Deallocate(3)
	if got := fsys.Space().Free; got != 40 {
		t.Errorf("after deallocating, Free = %d, want the growth's 40", got)
	}
	if _, err := h.WriteAt(ctx, []byte("!"), 100); !errors.Is(err, vfs.ErrNoSpace) {
		t.Errorf("a write past the size: %v, want ErrNoSpace", err)
	}
}

// TestAllocationOutlivesItsGrowth checks that an allocation stays counted
// when the file's Working copy is dropped, and once it's saved, and that
// it goes with Deallocate.
func TestAllocationOutlivesItsGrowth(t *testing.T) {
	fsys := newWriteFS(t, newServer(), t.TempDir())
	ctx := t.Context()
	fsys.SetUsage(session.Usage{Limited: true, Size: 100, Used: 8})
	if err := fsys.Allocate(ctx, 3, 50); err != nil {
		t.Fatal(err)
	}
	fsys.saved(3, 2, 0, view(0, false)) // overwritten: the file is empty
	if got := fsys.Space().Free; got != 42 {
		t.Errorf("after the file was emptied, Free = %d, want 42: the allocation counted whole", got)
	}
	fsys.saved(3, 2, 0, func() (work.View, bool) { return work.View{}, false })
	if got := fsys.Space().Free; got != 42 {
		t.Errorf("after a save with nothing to count, Free = %d, want 42", got)
	}
	fsys.Deallocate(3)
	if got := fsys.Space().Free; got != 92 {
		t.Errorf("after deallocating, Free = %d, want 92", got)
	}
}

func TestUnlimitedVolumeAllocatesNothing(t *testing.T) {
	fsys := newWriteFS(t, newServer(), t.TempDir())
	fsys.SetUsage(session.Usage{Used: 8})
	if err := fsys.Allocate(t.Context(), 3, 256<<30); err != nil {
		t.Errorf("Allocate: %v", err)
	}
	if got := fsys.Space(); got != (vfs.Space{Total: 1 << 50, Free: 1<<50 - 8}) {
		t.Errorf("Space() = %+v", got)
	}
	fsys.Deallocate(3)
}

// TestAllocationAfterConflict checks that an allocation kept after a
// conflicted save, whose Working copy is dropped, counts past the file's
// size as it now is, not whole: the file wasn't emptied.
func TestAllocationAfterConflict(t *testing.T) {
	fsys := newWriteFS(t, newServer(), t.TempDir()) // a.txt holds 8 bytes
	ctx := t.Context()
	fsys.SetUsage(session.Usage{Limited: true, Size: 100, Used: 8})
	if err := fsys.Allocate(ctx, 3, 50); err != nil {
		t.Fatal(err)
	}
	fsys.keptAfterConflict(ctx, 3, view(0, false))
	if got := fsys.Space().Free; got != 50 {
		t.Errorf("after a conflicted save, Free = %d, want 50: the file's 8 bytes counted twice", got)
	}
}

// TestAllocationCountsWholeWhileItsSizeIsRead checks that an allocation kept
// after a conflicted save, whose Working copy is dropped, counts whole until
// the file's new size is read, as another machine may have shrunk it.
func TestAllocationCountsWholeWhileItsSizeIsRead(t *testing.T) {
	s := newServer() // a.txt holds 8 bytes
	fsys := newWriteFS(t, s, t.TempDir())
	fsys.SetUsage(session.Usage{Limited: true, Size: 100, Used: 10})
	if err := fsys.Allocate(t.Context(), 3, 50); err != nil {
		t.Fatal(err)
	}
	if got := fsys.Space().Free; got != 48 {
		t.Fatalf("with 50 bytes allocated to an 8-byte file, %d bytes free, want 48", got)
	}
	// The conflict dropped what's cached of the file.
	fsys.Apply([]*flarefsv1.Change{{Id: 3, Kind: flarefsv1.ChangeKind_CHANGE_KIND_CONTENT}})
	read := false
	s.mu.Lock()
	s.onReadDir = func() {
		read = true
		if got := fsys.Space().Free; got != 40 {
			t.Errorf("while the size is read, %d bytes free, want 40: the allocation should count whole", got)
		}
	}
	s.mu.Unlock()
	fsys.keptAfterConflict(t.Context(), 3, view(0, false))
	if !read {
		t.Fatal("the size wasn't read")
	}
	if got := fsys.Space().Free; got != 48 {
		t.Errorf("once the size is read, %d bytes free, want 48", got)
	}
}

// TestSavedElsewhereWhileAConflictsSizeIsRead has another Session save a file,
// and its push arrive, while this machine reads the file's size after a
// conflicted save. What's kept here counts from the size pushed, whether the
// read then fails or has the older size.
func TestSavedElsewhereWhileAConflictsSizeIsRead(t *testing.T) {
	kept := []struct {
		name string
		view viewer
	}{
		{"unsaved changes", view(50, true)},
		{"an allocation", view(0, false)},
	}
	reads := []struct {
		name string
		err  error
		// push is how far the push gets before the read's answer is used.
		push func(v *Volume, changes []*flarefsv1.Change)
	}{
		{"the read fails", errors.New("offline"), func(v *Volume, changes []*flarefsv1.Change) { v.Apply(changes) }},
		// The answer had left the cache by the time the push reached that, so
		// only the count hears of it here.
		{"the read has the older size", nil, func(v *Volume, changes []*flarefsv1.Change) { v.cur.Load().fs.resized(changes) }},
	}
	for _, k := range kept {
		for _, read := range reads {
			for _, size := range []int{2, 30} {
				t.Run(fmt.Sprintf("%s/%s/saved at %d bytes", k.name, read.name, size), func(t *testing.T) {
					s := newServer() // a.txt holds 8 bytes
					c := &thenElsewhere{server: s}
					v := testVolumeOn(t, c, s, t.TempDir())
					find(t, v, "Docs", "a.txt")
					tellUsage(v, s)
					if err := v.Allocate(t.Context(), 3, 50); err != nil {
						t.Fatal(err)
					}
					// The conflict dropped what's cached of the file.
					v.Apply([]*flarefsv1.Change{{Id: 3, Kind: flarefsv1.ChangeKind_CHANGE_KIND_CONTENT}})
					s.mu.Lock()
					s.readDirErr = read.err
					s.mu.Unlock()
					pushed := false
					c.elsewhere = func() {
						s.commitElsewhere(3, bytes.Repeat([]byte("t"), size))
						tellUsage(v, s)
						read.push(v, []*flarefsv1.Change{s.contentChange(3)})
						pushed = true
					}
					c.is = func(m *flarefsv1.ClientMessage) bool { return m.GetReadDir() != nil }
					v.cur.Load().fs.keptAfterConflict(t.Context(), 3, k.view)
					if !pushed {
						t.Fatal("the push didn't come while the size was read")
					}
					if got := v.Space().Free; got != 38 {
						t.Errorf("%d bytes free, want 38", got)
					}
				})
			}
		}
	}
}

// heldHere is how a test has a machine hold 50 bytes for a.txt, which holds
// 8: set aside for it, or unsaved. let lets go of them, with its last close.
var heldHere = []struct {
	name string
	hold func(t *testing.T, v *Volume, id uint64) (let func())
}{
	{"set aside", func(t *testing.T, v *Volume, id uint64) func() {
		if err := v.Allocate(t.Context(), id, 50); err != nil {
			t.Fatal(err)
		}
		return func() { v.Deallocate(id) }
	}},
	{"unsaved", func(t *testing.T, v *Volume, id uint64) func() {
		h, err := v.OpenWrite(t.Context(), id, true)
		if err != nil {
			t.Fatal(err)
		}
		mustWrite(t, h, strings.Repeat("x", 42), 8)
		return func() {
			if err := h.Flush(t.Context()); !errors.Is(err, vfs.ErrChangedElsewhere) {
				t.Errorf("Flush = %v, want vfs.ErrChangedElsewhere", err)
			}
			if err := h.Close(); err != nil {
				t.Error(err)
			}
		}
	}},
}

// tellUsage gives v a Volume size of 100 bytes, and the Used space: the
// server's files, and 12 bytes more. It returns the Used space.
func tellUsage(v *Volume, s *server) uint64 {
	used := uint64(12)
	s.mu.Lock()
	for _, f := range s.files {
		used += uint64(len(f.content))
	}
	s.mu.Unlock()
	v.SetUsage(session.Usage{Limited: true, Size: 100, Used: used})
	return used
}

// TestSavedElsewhereAtANewSize checks the free space once another Session has
// saved, at a new size, a file that this machine has space set aside or
// unsaved changes for, whether a push or a reconnect's catch-up says so
// (#748).
func TestSavedElsewhereAtANewSize(t *testing.T) {
	heard := []struct {
		name string
		hear func(v *Volume, s *server)
	}{
		{"a push", func(v *Volume, s *server) {
			tellUsage(v, s)
			v.Apply([]*flarefsv1.Change{s.contentChange(3)})
		}},
		{"a catch-up", func(v *Volume, s *server) {
			v.ResumeHandles()
			v.Hello(caughtUp("one"))
			tellUsage(v, s)
			v.CatchUp([]*flarefsv1.Change{s.contentChange(3)})
			v.Reconnected(true)
		}},
	}
	// Each case is the sizes the file is saved at, in turn, and the free
	// space after the last.
	saves := []struct {
		name  string
		sizes []int
		free  uint64
	}{
		{"shrank", []int{2}, 38},
		{"grew", []int{30}, 38},
		{"grew to what's held", []int{50}, 38},
		{"grew past what's held", []int{60}, 28},
		{"grew past what's held, then shrank", []int{60, 2}, 38},
	}
	for _, held := range heldHere {
		for _, how := range heard {
			for _, tt := range saves {
				t.Run(held.name+"/"+how.name+"/"+tt.name, func(t *testing.T) {
					s := newServer()
					v := testVolume(t, s, t.TempDir())
					id := find(t, v, "Docs", "a.txt").ID
					tellUsage(v, s)
					let := held.hold(t, v, id)
					if got := v.Space().Free; got != 38 {
						t.Fatalf("holding 50 bytes, %d bytes free, want 38", got)
					}
					for _, size := range tt.sizes {
						s.commitElsewhere(id, bytes.Repeat([]byte("t"), size))
						how.hear(v, s)
					}
					if got := v.Space().Free; got != tt.free {
						t.Errorf("%d bytes free, want %d", got, tt.free)
					}
					// Another file can use what's free, and no more.
					_, other, err := v.Create(t.Context(), 2, "b.txt", vfs.CreateOptions{})
					if err != nil {
						t.Fatal(err)
					}
					defer func() { _ = other.Close() }()
					if _, err := other.WriteAt(t.Context(), bytes.Repeat([]byte("o"), int(tt.free)), 0); err != nil {
						t.Errorf("a write to another file, of what's free: %v", err)
					}
					if _, err := other.WriteAt(t.Context(), []byte("!"), int64(tt.free)); !errors.Is(err, vfs.ErrNoSpace) {
						t.Errorf("a write past what's free: %v, want ErrNoSpace", err)
					}
					if err := other.Truncate(t.Context(), 0); err != nil {
						t.Fatal(err)
					}
					let()
					if used, got := tellUsage(v, s), v.Space().Free; got != 100-min(used, 100) {
						t.Errorf("after the last close, %d bytes free, with %d of 100 used", got, used)
					}
				})
			}
		}
	}
}

// thenElsewhere runs elsewhere once, after the server has answered the next
// call that is matches, before the caller has the reply. If lose is set, the
// next Commit lands, but its call fails with that. A test sets these before it
// makes the calls they're for.
type thenElsewhere struct {
	*server
	elsewhere func()

	// mu guards the fields below once calls are made, as a prefetch in the
	// background makes some too.
	mu   sync.Mutex
	is   func(*flarefsv1.ClientMessage) bool
	lose error
}

func (c *thenElsewhere) Call(ctx context.Context, m *flarefsv1.ClientMessage) (*flarefsv1.Reply, error) {
	lost, matched := c.claim(m)
	if lost != nil {
		if _, err := c.server.Call(session.WithRecord(ctx, nil), m); err != nil {
			return nil, err
		}
		return nil, lost
	}
	reply, err := c.server.Call(ctx, m)
	if matched {
		c.elsewhere()
	}
	return reply, err
}

// claim returns the error that the call m is to fail with once it has landed,
// if any, and otherwise whether elsewhere is to run after it. Call asks before
// it calls the server, as the server's answer can start a prefetch, and a call
// that makes could match too, and run elsewhere in place of this one.
func (c *thenElsewhere) claim(m *flarefsv1.ClientMessage) (lost error, matched bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.lose != nil && m.GetCommit() != nil {
		lost, c.lose = c.lose, nil
		return lost, false
	}
	if c.is != nil && c.is(m) {
		c.is = nil
		return nil, true
	}
	return nil, false
}

// TestNewerSaveHeardOfBeforeOwnIsNoted has another Session's save, and its
// push, come after the server took this machine's own change to the file, but
// before this machine has noted that, or has only just found out, the reply
// having been lost. The newer size is the one that what's set aside counts
// from.
func TestNewerSaveHeardOfBeforeOwnIsNoted(t *testing.T) {
	isExtents := func(m *flarefsv1.ClientMessage) bool { return m.GetGetExtents() != nil }
	// unsure makes a save that lands, but whose reply doesn't come.
	unsure := func(t *testing.T, h vfs.Handle) {
		t.Helper()
		mustWrite(t, h, strings.Repeat("x", 12), 8) // to 20 bytes
		if err := h.Flush(t.Context()); !errors.Is(err, session.ErrNoReply) {
			t.Fatalf("Flush = %v, want session.ErrNoReply", err)
		}
	}
	// save makes one that lands, though another Session may have overtaken the
	// open by then.
	save := func(t *testing.T, h vfs.Handle, overtaken bool) {
		t.Helper()
		var want error
		if overtaken {
			want = vfs.ErrChangedElsewhere
		}
		if err := h.Flush(t.Context()); !errors.Is(err, want) {
			t.Fatalf("Flush = %v, want %v", err, want)
		}
	}
	own := []struct {
		name string
		is   func(*flarefsv1.ClientMessage) bool
		lose error // the first save's reply is lost, with this
		do   func(t *testing.T, v *Volume, h vfs.Handle, overtaken bool)
	}{
		{"a save", func(m *flarefsv1.ClientMessage) bool { return m.GetCommit() != nil }, nil, func(t *testing.T, _ *Volume, h vfs.Handle, overtaken bool) {
			mustWrite(t, h, strings.Repeat("x", 12), 8) // to 20 bytes
			save(t, h, overtaken)
		}},
		{"a save whose reply was lost", isExtents, session.ErrConnectionLost, func(t *testing.T, _ *Volume, h vfs.Handle, overtaken bool) {
			mustWrite(t, h, strings.Repeat("x", 12), 8) // to 20 bytes
			save(t, h, overtaken)
		}},
		{"a save found by the next to have landed", isExtents, session.ErrNoReply, func(t *testing.T, _ *Volume, h vfs.Handle, overtaken bool) {
			unsure(t, h)
			save(t, h, overtaken)
		}},
		{"a save found by an open to have landed", isExtents, session.ErrNoReply, func(t *testing.T, v *Volume, h vfs.Handle, _ bool) {
			unsure(t, h)
			_, again, err := v.Open(t.Context(), classicWrite)
			if err != nil {
				t.Fatal(err)
			}
			if err := again.Close(); err != nil {
				t.Fatal(err)
			}
		}},
		{"an overwrite", func(m *flarefsv1.ClientMessage) bool { return m.GetOpen() != nil }, nil, func(t *testing.T, _ *Volume, h vfs.Handle, _ bool) {
			if _, err := h.Overwrite(t.Context(), false, 0); err != nil {
				t.Fatal(err)
			}
		}},
		{"an open that overwrites", func(m *flarefsv1.ClientMessage) bool { return m.GetOpen() != nil }, nil, func(t *testing.T, v *Volume, _ vfs.Handle, _ bool) {
			req := classicWrite
			req.Disposition = vfs.DispositionOverwrite
			_, again, err := v.Open(t.Context(), req)
			if err != nil {
				t.Fatal(err)
			}
			if err := again.Close(); err != nil {
				t.Fatal(err)
			}
		}},
	}
	saves := []struct {
		name string
		size int // or -1 for no save elsewhere
		free uint64
	}{
		{"not saved elsewhere", -1, 38},
		{"shrank", 2, 38},
		{"grew", 30, 38},
		{"grew past what's set aside", 60, 28},
	}
	for _, o := range own {
		for _, tt := range saves {
			t.Run(o.name+"/"+tt.name, func(t *testing.T) {
				s := newServer()
				c := &thenElsewhere{server: s}
				v := testVolumeOn(t, c, s, t.TempDir())
				find(t, v, "Docs", "a.txt")
				tellUsage(v, s)
				_, h, err := v.Open(t.Context(), classicWrite)
				if err != nil {
					t.Fatal(err)
				}
				defer func() { _ = h.Close() }()
				if err := v.Allocate(t.Context(), 3, 50); err != nil {
					t.Fatal(err)
				}
				answered := false
				c.elsewhere = func() {
					answered = true
					if tt.size < 0 {
						tellUsage(v, s)
						return
					}
					s.commitElsewhere(3, bytes.Repeat([]byte("t"), tt.size))
					tellUsage(v, s)
					v.Apply([]*flarefsv1.Change{s.contentChange(3)})
				}
				c.is, c.lose = o.is, o.lose
				o.do(t, v, h, tt.size >= 0)
				if !answered {
					t.Fatal("the change didn't make the call that another Session's comes after")
				}
				if got := v.Space().Free; got != tt.free {
					t.Errorf("%d bytes free, want %d", got, tt.free)
				}
				v.Deallocate(3)
				if used, got := tellUsage(v, s), v.Space().Free; got != 100-used {
					t.Errorf("after the last close, %d bytes free, with %d of 100 used", got, used)
				}
			})
		}
	}
}

// TestShrunkElsewhereUnderChangesWithinIt has another Session shrink a file
// that has unsaved changes here which didn't grow it, so nothing was counted
// for them before. They count past its new size.
func TestShrunkElsewhereUnderChangesWithinIt(t *testing.T) {
	s := newServer()
	v := testVolume(t, s, t.TempDir())
	id := find(t, v, "Docs", "a.txt").ID
	tellUsage(v, s)
	h, err := v.OpenWrite(t.Context(), id, true)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = h.Close() }()
	mustWrite(t, h, "O", 0)
	if got := v.Space().Free; got != 80 {
		t.Fatalf("after a write within the file, %d bytes free, want 80", got)
	}
	s.commitElsewhere(id, []byte("th"))
	tellUsage(v, s)
	v.Apply([]*flarefsv1.Change{s.contentChange(id)})
	if got := v.Space().Free; got != 80 {
		t.Errorf("%d bytes free, want 80: 14 used, and 6 unsaved past the file's 2", got)
	}
}

// TestResizedWhileItsSizeIsRead has another Session's save, and its push,
// come between this machine reading the file's size, to set space aside, and
// counting from it.
func TestResizedWhileItsSizeIsRead(t *testing.T) {
	s := newServer()
	v := testVolume(t, s, t.TempDir())
	id := find(t, v, "Docs", "a.txt").ID
	tellUsage(v, s)
	fsys := v.cur.Load().fs
	done, err := fsys.reserve(t.Context(), id, 50, view(50, true), func(ctx context.Context) (vfs.Entry, error) {
		e, err := fsys.Cache.GetInfo(ctx, id)
		s.commitElsewhere(id, bytes.Repeat([]byte("t"), 30))
		tellUsage(v, s)
		v.Apply([]*flarefsv1.Change{s.contentChange(id)})
		return e, err
	})
	if err != nil {
		t.Fatal(err)
	}
	defer done()
	if got := v.Space().Free; got != 38 {
		t.Errorf("%d bytes free, want 38", got)
	}
}

// onChunking runs f as a Commit's content has been cut into chunks, the first
// time.
type onChunking struct{ f func() }

func (*onChunking) ObserveCommit(context.Context, time.Duration, error) {}
func (o *onChunking) ObserveChunking(context.Context, time.Duration) {
	if f := o.f; f != nil {
		o.f = nil
		f()
	}
}

// TestNothingCountedForAnEarlierVersion has another Session shrink a file that
// this machine has just saved, or has late writes to, and a program here open
// the new version. Once what's left of the earlier version is saved, and the
// opens have closed, nothing here counts for the file.
func TestNothingCountedForAnEarlierVersion(t *testing.T) {
	shrink := func(v *Volume, s *server) {
		s.commitElsewhere(3, []byte("tt"))
		tellUsage(v, s)
		v.Apply([]*flarefsv1.Change{s.contentChange(3)})
	}
	isCommit := func(m *flarefsv1.ClientMessage) bool { return m.GetCommit() != nil }
	tests := []struct {
		name string
		do   func(t *testing.T, v *Volume, c *thenElsewhere)
	}{
		{"opened as the save settles", func(t *testing.T, v *Volume, c *thenElsewhere) {
			fsys := v.cur.Load().fs
			_, h := mustOpen(t, fsys, classicWrite)
			mustWrite(t, h, strings.Repeat("x", 42), 8)
			c.elsewhere, c.is = func() { shrink(v, c.server) }, isCommit
			fsys.obs = &onChunking{f: func() { mustOpen(t, fsys, classicRead) }}
			if err := h.Flush(t.Context()); !errors.Is(err, vfs.ErrChangedElsewhere) {
				t.Fatalf("Flush = %v, want vfs.ErrChangedElsewhere", err)
			}
		}},
		{"late writes to the earlier version", func(t *testing.T, v *Volume, c *thenElsewhere) {
			fsys := v.cur.Load().fs
			_, view := mustOpen(t, fsys, classicWrite)
			_, w := mustOpen(t, fsys, classicWrite)
			mustWrite(t, view, strings.Repeat("x", 50), 0)
			if err := view.Cleanup(t.Context(), false); err != nil {
				t.Fatal(err)
			}
			mustWrite(t, w, "yy", 0)
			c.elsewhere, c.is = func() { mustWrite(t, view, "late", 0) }, isCommit
			if err := errors.Join(w.Cleanup(t.Context(), false), w.Close()); err != nil {
				t.Fatal(err)
			}
			shrink(v, c.server)
			mustOpen(t, fsys, classicRead)
			if err := view.Flush(t.Context()); !errors.Is(err, vfs.ErrChangedElsewhere) {
				t.Fatalf("the late save = %v, want vfs.ErrChangedElsewhere", err)
			}
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := newServer()
			c := &thenElsewhere{server: s}
			v := testVolumeOn(t, c, s, t.TempDir())
			find(t, v, "Docs", "a.txt")
			tellUsage(v, s)
			tt.do(t, v, c)
			if used, got := tellUsage(v, s), v.Space().Free; got != 100-used {
				t.Errorf("%d bytes free, with %d of 100 used", got, used)
			}
		})
	}
}

// TestLateWritesStopCountingOnceLeft has late writes to a file that another
// Session then shrinks. Once this machine goes on to the new version, they're
// an earlier version's, to be saved as a Conflicted copy, so another file can
// use the space before that save.
func TestLateWritesStopCountingOnceLeft(t *testing.T) {
	tests := []struct {
		name string
		do   func(t *testing.T, fsys *FS, view vfs.Handle)
	}{
		{"by an open to read", func(t *testing.T, fsys *FS, _ vfs.Handle) { mustOpen(t, fsys, classicRead) }},
		{"by an open to write", func(t *testing.T, fsys *FS, _ vfs.Handle) { mustOpen(t, fsys, classicWrite) }},
		{"by a later late write", func(t *testing.T, _ *FS, view vfs.Handle) { mustWrite(t, view, "later", 0) }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := newServer()
			c := &thenElsewhere{server: s}
			v := testVolumeOn(t, c, s, t.TempDir())
			find(t, v, "Docs", "a.txt")
			tellUsage(v, s)
			fsys := v.cur.Load().fs
			_, view := mustOpen(t, fsys, classicWrite)
			_, w := mustOpen(t, fsys, classicWrite)
			mustWrite(t, view, strings.Repeat("x", 50), 0)
			if err := view.Cleanup(t.Context(), false); err != nil {
				t.Fatal(err)
			}
			mustWrite(t, w, "yy", 0)
			c.elsewhere = func() { mustWrite(t, view, "late", 0) }
			c.is = func(m *flarefsv1.ClientMessage) bool { return m.GetCommit() != nil }
			if err := errors.Join(w.Cleanup(t.Context(), false), w.Close()); err != nil {
				t.Fatal(err)
			}
			s.commitElsewhere(3, []byte("tt"))
			tellUsage(v, s)
			v.Apply([]*flarefsv1.Change{s.contentChange(3)})
			tt.do(t, fsys, view)
			if got := v.Space().Free; got != 86 {
				t.Errorf("%d bytes free, want 86, with 14 of 100 used", got)
			}
			_, other, err := v.Create(t.Context(), 2, "b.txt", vfs.CreateOptions{})
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = other.Close() }()
			if _, err := other.WriteAt(t.Context(), bytes.Repeat([]byte("o"), 86), 0); err != nil {
				t.Errorf("a write to another file, of what's free: %v", err)
			}
		})
	}
}

// callOffDelete has another Session call off the deletion of the file id, and
// returns the change that its push has.
func (s *server) callOffDelete(id uint64) *flarefsv1.Change {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.files[id].deletePending = false
	return &flarefsv1.Change{Id: id, Parent: s.files[id].parent, Kind: flarefsv1.ChangeKind_CHANGE_KIND_INFO, Entry: s.entry(id)}
}

// TestDeletionCalledOff deletes a file with space set aside for it, which
// another Session has open, and that Session calls the deletion off. The file
// stays in the Used space throughout, so what's set aside counts only past its
// size, however this machine hears of it.
func TestDeletionCalledOff(t *testing.T) {
	cleanup := func(t *testing.T, h vfs.Handle) {
		t.Helper()
		if err := h.Cleanup(t.Context(), true); err != nil {
			t.Fatal(err)
		}
	}
	tests := []struct {
		name string
		do   func(t *testing.T, v *Volume, s *server, h vfs.Handle)
	}{
		{"not yet", func(t *testing.T, _ *Volume, _ *server, h vfs.Handle) { cleanup(t, h) }},
		{"the push comes after the close", func(t *testing.T, v *Volume, s *server, h vfs.Handle) {
			cleanup(t, h)
			v.Apply([]*flarefsv1.Change{s.callOffDelete(3)})
		}},
		{"the push comes just before the close", func(t *testing.T, v *Volume, s *server, h vfs.Handle) {
			v.Apply([]*flarefsv1.Change{s.callOffDelete(3)})
			cleanup(t, h)
		}},
		{"a reconnect that can't catch up misses the push", func(t *testing.T, v *Volume, s *server, h vfs.Handle) {
			cleanup(t, h)
			s.callOffDelete(3)
			v.Hello(hello("one"))
			tellUsage(v, s)
			v.Reconnected(false)
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := newServer() // a.txt holds 8 bytes
			s.holdElsewhere(3)
			v := testVolume(t, s, t.TempDir())
			find(t, v, "Docs", "a.txt")
			tellUsage(v, s)
			req := classicWrite
			req.Access.Delete = true
			_, h, err := v.Open(t.Context(), req)
			if err != nil {
				t.Fatal(err)
			}
			if err := v.Allocate(t.Context(), 3, 50); err != nil {
				t.Fatal(err)
			}
			if _, err := h.SetDelete(t.Context(), true); err != nil {
				t.Fatal(err)
			}
			tt.do(t, v, s, h)
			if got := v.Space().Free; got != 38 {
				t.Errorf("%d bytes free, want 38: 20 used, and 42 set aside past the file's 8", got)
			}
			_, other, err := v.Create(t.Context(), 2, "b.txt", vfs.CreateOptions{})
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = other.Close() }()
			if _, err := other.WriteAt(t.Context(), bytes.Repeat([]byte("o"), 38), 0); err != nil {
				t.Errorf("a write to another file, of what's free: %v", err)
			}
			if err := other.Truncate(t.Context(), 0); err != nil {
				t.Fatal(err)
			}
			if err := h.Close(); err != nil {
				t.Fatal(err)
			}
			v.Deallocate(3)
			if got := v.Space().Free; got != 80 {
				t.Errorf("after the last close, %d bytes free, want 80", got)
			}
		})
	}
}

// TestClosingAnOlderVersionKeepsNewerChangesCounted has a view of an older
// version outlast a deletion of the file here that another Session calls off,
// and newer changes to the file. What was written through the view went with
// the deletion, but the newer changes are still to be saved, so the view's
// close leaves them counted.
func TestClosingAnOlderVersionKeepsNewerChangesCounted(t *testing.T) {
	s := newServer()
	s.holdElsewhere(3)
	v := testVolume(t, s, t.TempDir())
	find(t, v, "Docs", "a.txt")
	tellUsage(v, s)
	fsys := v.cur.Load().fs
	_, view := mustOpen(t, fsys, classicWrite)
	mustWrite(t, view, "mine", 0)
	if err := view.Cleanup(t.Context(), false); err != nil {
		t.Fatal(err)
	}
	s.commitElsewhere(3, []byte("theirs!!"))
	v.Apply([]*flarefsv1.Change{s.contentChange(3)})
	mustWrite(t, view, "late", 0) // to the older version

	req := classicWrite
	req.Access.Delete = true
	_, d := mustOpen(t, fsys, req)
	if _, err := d.SetDelete(t.Context(), true); err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(d.Cleanup(t.Context(), true), d.Close()); err != nil {
		t.Fatal(err)
	}
	v.Apply([]*flarefsv1.Change{s.callOffDelete(3)})

	_, w := mustOpen(t, fsys, classicWrite)
	mustWrite(t, w, strings.Repeat("n", 42), 8)
	if got := v.Space().Free; got != 38 {
		t.Fatalf("with 42 bytes unsaved, %d bytes free, want 38", got)
	}
	if err := view.Close(); err != nil {
		t.Fatal(err)
	}
	if got := v.Space().Free; got != 38 {
		t.Errorf("once the view has closed, %d bytes free, want 38 still", got)
	}
	if err := errors.Join(w.Cleanup(t.Context(), false), w.Close()); err != nil {
		t.Fatal(err)
	}
	if used, got := tellUsage(v, s), v.Space().Free; got != 100-used {
		t.Errorf("after the last close, %d bytes free, with %d of 100 used", got, used)
	}
}

// TestALateSaveOfADeletedVersionStopsCounting has a view's late writes being
// saved as the file is deleted here, and another Session call that off before
// the save's reply is handled. The view's copy has a write made during the
// save, but it's not to be saved any more, so nothing counts, whether or not
// the view has closed.
func TestALateSaveOfADeletedVersionStopsCounting(t *testing.T) {
	s := newServer()
	s.holdElsewhere(3)
	c := &thenElsewhere{server: s}
	v := testVolumeOn(t, c, s, t.TempDir())
	find(t, v, "Docs", "a.txt")
	tellUsage(v, s)
	fsys := v.cur.Load().fs
	_, view := mustOpen(t, fsys, classicWrite)
	mustWrite(t, view, strings.Repeat("x", 52), 8) // to 60 bytes
	if err := view.Cleanup(t.Context(), false); err != nil {
		t.Fatal(err)
	}
	mustWrite(t, view, "late", 0)
	answered := false
	c.is = func(m *flarefsv1.ClientMessage) bool { return m.GetCommit() != nil }
	c.elsewhere = func() {
		answered = true
		mustWrite(t, view, "more", 4)
		s.commitElsewhere(3, []byte("theirs!!"))
		tellUsage(v, s)
		v.Apply([]*flarefsv1.Change{s.contentChange(3)})
		req := classicWrite
		req.Access.Delete = true
		_, d := mustOpen(t, fsys, req)
		if _, err := d.SetDelete(t.Context(), true); err != nil {
			t.Fatal(err)
		}
		if err := errors.Join(d.Cleanup(t.Context(), true), d.Close()); err != nil {
			t.Fatal(err)
		}
		v.Apply([]*flarefsv1.Change{s.callOffDelete(3)})
	}
	// Whether the save fails doesn't matter: its version was deleted.
	_ = view.Flush(t.Context())
	if !answered {
		t.Fatal("the late writes weren't being saved")
	}
	if got := v.Space().Free; got != 80 {
		t.Errorf("once the save has ended, %d bytes free, want 80, with nothing here to save", got)
	}
	if err := view.Close(); err != nil {
		t.Fatal(err)
	}
	if got := v.Space().Free; got != 80 {
		t.Errorf("once the view has closed, %d bytes free, want 80, with nothing here to save", got)
	}
}

// TestALateSaveOfALeftVersionStopsCounting has another Session save the file
// while a view's late writes are being saved, and a program here open that
// version and close it before the save's reply is handled. A write made
// through the view during the save goes to a Conflicted copy, so it doesn't
// count as the file's growth, even with no newer Working copy to count.
func TestALateSaveOfALeftVersionStopsCounting(t *testing.T) {
	s := newServer()
	c := &thenElsewhere{server: s}
	v := testVolumeOn(t, c, s, t.TempDir())
	find(t, v, "Docs", "a.txt")
	tellUsage(v, s)
	fsys := v.cur.Load().fs
	_, view := mustOpen(t, fsys, classicWrite)
	mustWrite(t, view, strings.Repeat("x", 52), 8) // to 60 bytes
	if err := view.Cleanup(t.Context(), false); err != nil {
		t.Fatal(err)
	}
	mustWrite(t, view, "late", 0)
	answered := false
	c.is = func(m *flarefsv1.ClientMessage) bool { return m.GetCommit() != nil }
	c.elsewhere = func() {
		answered = true
		mustWrite(t, view, "more", 4)
		s.commitElsewhere(3, []byte("theirs!!"))
		tellUsage(v, s)
		v.Apply([]*flarefsv1.Change{s.contentChange(3)})
		_, r := mustOpen(t, fsys, classicRead)
		if err := errors.Join(r.Cleanup(t.Context(), false), r.Close()); err != nil {
			t.Fatal(err)
		}
	}
	// Whether the save fails doesn't matter: the file has a newer version.
	_ = view.Flush(t.Context())
	if !answered {
		t.Fatal("the late writes weren't being saved")
	}
	if got := v.Space().Free; got != 80 {
		t.Errorf("before the view's next save, %d bytes free, want 80, with 20 of 100 used", got)
	}
	// What was written during the save is still to be saved, beside the file.
	if err := view.Flush(t.Context()); !errors.Is(err, vfs.ErrChangedElsewhere) {
		t.Errorf("the view's next save = %v, want vfs.ErrChangedElsewhere", err)
	}
	if used, got := tellUsage(v, s), v.Space().Free; got != 100-used {
		t.Errorf("after the view's next save, %d bytes free, with %d of 100 used", got, used)
	}
	if err := view.Close(); err != nil {
		t.Fatal(err)
	}
}
