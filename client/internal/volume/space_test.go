package volume

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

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

func committedAt(n uint64) func(context.Context) (uint64, error) {
	return func(context.Context) (uint64, error) { return n, nil }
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
		{"a Commit that settles after a write landed", view(60, true), func(fsys *FS) { fsys.saved(3, 10, view(60, true)) }, 40},
		// Until the push that follows, the Used space doesn't have it yet.
		{"a Commit with nothing written since", view(60, true), func(fsys *FS) { fsys.saved(3, 60, view(60, false)) }, 90},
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
	fsys.saved(3, 10, view(60, true))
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
	fsys.saved(3, 80, view(80, true))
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
	fsys.dropped(3) // overwritten: the file is empty
	if got := fsys.Space().Free; got != 42 {
		t.Errorf("after the file was emptied, Free = %d, want 42: the allocation counted whole", got)
	}
	fsys.saved(3, 0, func() (work.View, bool) { return work.View{}, false })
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
	if err := fsys.Allocate(t.Context(), 3, 1<<60); err != nil {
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
