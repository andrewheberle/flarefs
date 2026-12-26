package volume

import (
	"testing"

	flarefsv1 "github.com/andrewheberle/flarefs/client/internal/gen/flarefs/v1"
	"github.com/andrewheberle/flarefs/client/internal/vfs"
)

// TestChangesToAFileWithoutAName checks which changes to an open file are
// saved once its name has gone: none if this machine took it, as nobody can
// open the file again, and all of them if another did, which its history
// then keeps.
func TestChangesToAFileWithoutAName(t *testing.T) {
	unlink := func(t *testing.T, _ *server, fsys *FS) {
		if err := fsys.Unlink(t.Context(), 2, "a.txt", false); err != nil {
			t.Fatal(err)
		}
	}
	replace := func(t *testing.T, _ *server, fsys *FS) {
		_, f, err := fsys.Create(t.Context(), 2, "new.txt", vfs.CreateOptions{})
		if err != nil {
			t.Fatal(err)
		}
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}
		if _, err := fsys.Rename(t.Context(), 2, "new.txt", 2, "a.txt"); err != nil {
			t.Fatal(err)
		}
	}
	elsewhere := func(_ *testing.T, s *server, fsys *FS) {
		s.mu.Lock()
		s.loseName(3)
		s.mu.Unlock()
		fsys.Apply([]*flarefsv1.Change{{Id: 3, Parent: 2, Kind: flarefsv1.ChangeKind_CHANGE_KIND_UNLINKED}})
	}
	// Another Session renamed the file and gave its name to another, which
	// this machine then removed, before its cache heard of either.
	another := func(t *testing.T, s *server, fsys *FS) {
		s.mu.Lock()
		s.files[3].name = "moved.txt"
		s.files[50] = &sfile{parent: 2, name: "a.txt", gen: 1}
		s.mu.Unlock()
		unlink(t, s, fsys)
	}
	older := func(t *testing.T, s *server, fsys *FS) {
		s.hideRemoved = true
		unlink(t, s, fsys)
	}
	tests := []struct {
		name  string
		lose  func(t *testing.T, s *server, fsys *FS)
		saved bool
	}{
		{"unlinked here", unlink, false},
		{"replaced here", replace, false},
		{"unlinked elsewhere", elsewhere, true},
		{"another file unlinked by its old name", another, true},
		{"unlinked here, on an older server", older, true},
	}
	for _, tt := range tests {
		for _, first := range []bool{true, false} {
			name := tt.name + ", then written"
			if first {
				name = tt.name + ", written before and after"
			}
			t.Run(name, func(t *testing.T) {
				ctx := t.Context()
				s := newServer()
				fsys := newWriteFS(t, s, t.TempDir())
				f, err := fsys.OpenWrite(ctx, 3, true)
				if err != nil {
					t.Fatal(err)
				}
				if first {
					mustWrite(t, f, "first", 0)
				}
				tt.lose(t, s, fsys)
				mustWrite(t, f, "again", 0)
				if err := f.Flush(ctx); err != nil {
					t.Fatal(err)
				}
				if got := readAll(t, f)[:5]; got != "again" {
					t.Errorf("read %q after a flush, want again", got)
				}
				commits, uploads, _ := s.counts()
				if (commits > 0) != tt.saved || (uploads > 0) != tt.saved {
					t.Errorf("%d Commits and %d uploads, want it saved: %v", commits, uploads, tt.saved)
				}
				if err := f.Close(); err != nil {
					t.Fatal(err)
				}
				if n := fsys.work.Len(); n != 0 {
					t.Errorf("%d Working copies left after the close, want none", n)
				}
			})
		}
	}
}

// TestUnlinkDropsChangesLeftUnsaved checks that removing a file also removes
// changes to it that an earlier save couldn't commit.
func TestUnlinkDropsChangesLeftUnsaved(t *testing.T) {
	ctx := t.Context()
	s := newServer()
	fsys := newWriteFS(t, s, t.TempDir())
	f, err := fsys.OpenWrite(ctx, 3, false)
	if err != nil {
		t.Fatal(err)
	}
	mustWrite(t, f, "unsaved", 0)
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	if n := fsys.work.Len(); n != 1 {
		t.Fatalf("%d Working copies, want the one left unsaved", n)
	}
	if err := fsys.Unlink(ctx, 2, "a.txt", false); err != nil {
		t.Fatal(err)
	}
	if n := fsys.work.Len(); n != 0 {
		t.Errorf("%d Working copies after the unlink, want none", n)
	}
}

// TestNoConflictedCopyOfAnUnlinkedFile checks that a file this machine
// unlinked isn't brought back as a Conflicted copy when a reconnect loses
// its Handle.
func TestNoConflictedCopyOfAnUnlinkedFile(t *testing.T) {
	ctx := t.Context()
	s := newServer()
	fsys := newWriteFS(t, s, t.TempDir())
	f, err := fsys.OpenWrite(ctx, 3, false)
	if err != nil {
		t.Fatal(err)
	}
	mustWrite(t, f, "scratch", 0)
	if err := fsys.Unlink(ctx, 2, "a.txt", false); err != nil {
		t.Fatal(err)
	}
	s.mu.Lock()
	clear(s.handles)
	delete(s.files, 3)
	s.mu.Unlock()
	fsys.Reconnected(false)
	if _, err := f.(*handle).registered(ctx); err == nil {
		t.Fatal("the Handle was registered again")
	}
	mustWrite(t, f, "more", 0)
	if err := f.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	entries, err := fsys.ReadDir(ctx, 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Errorf("the folder has %+v, want nothing", entries)
	}
}

// TestUnlinkDuringASave checks that a save under way when this machine removes
// the file never makes a Conflicted copy, whenever the removal comes.
func TestUnlinkDuringASave(t *testing.T) {
	unlink := func(t *testing.T, fsys *FS) {
		if err := fsys.Unlink(t.Context(), 2, "a.txt", false); err != nil {
			t.Error(err)
		}
	}
	tests := []struct {
		name string
		// lost says the Handle was lost, so the save goes straight to a
		// Conflicted copy. Otherwise another Session saved first.
		lost bool
		// before removes the file before the save starts on its content,
		// rather than during its first upload.
		before  bool
		uploads int
	}{
		{"before its content is read", false, true, 0},
		{"while uploading, then refused as stale", false, false, 1},
		{"while uploading a Conflicted copy", true, false, 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := t.Context()
			s := newServer()
			fsys := newWriteFS(t, s, t.TempDir())
			f, err := fsys.OpenWrite(ctx, 3, false)
			if err != nil {
				t.Fatal(err)
			}
			mustWrite(t, f, "scratch", 0)
			s.mu.Lock()
			s.files[3].gen++ // another Session's save
			s.mu.Unlock()
			if tt.before {
				unlink(t, fsys)
			} else {
				s.onUpload = func() { unlink(t, fsys) }
			}
			h := f.(*handle)
			id, err := h.registered(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := fsys.commit(ctx, h.copy, h.id, id, tt.lost); err != nil {
				t.Errorf("commit: %v", err)
			}
			if commits, uploads, _ := s.counts(); commits != 0 || uploads != tt.uploads {
				t.Errorf("%d Commits and %d uploads, want none and %d", commits, uploads, tt.uploads)
			}
			if got := readAll(t, f)[:7]; got != "scratch" {
				t.Errorf("read %q after the save, want scratch", got)
			}
			if err := f.Close(); err != nil {
				t.Fatal(err)
			}
			entries, err := fsys.ReadDir(ctx, 2)
			if err != nil {
				t.Fatal(err)
			}
			if len(entries) != 0 {
				t.Errorf("the folder has %+v, want nothing", entries)
			}
		})
	}
}

// TestSizeOfAFileWithoutANameAfterALostReply saves an open file that another
// machine deleted, and loses the save's reply. There's no name to ask the
// server about it by, so it's shown as it was while the change was unsaved,
// not as it was before (#817).
func TestSizeOfAFileWithoutANameAfterALostReply(t *testing.T) {
	s := newServer()
	fsys := newWriteFS(t, s, t.TempDir())
	f, err := fsys.OpenWrite(t.Context(), 3, true)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	s.mu.Lock()
	s.loseName(3)
	s.mu.Unlock()
	fsys.Apply([]*flarefsv1.Change{{Id: 3, Parent: 2, Kind: flarefsv1.ChangeKind_CHANGE_KIND_UNLINKED}})
	mustWrite(t, f, "0123456789", 0)
	unsaved, err := fsys.GetInfo(t.Context(), 3)
	if err != nil || unsaved.Size != 10 {
		t.Fatalf("before the save, %+v, %v: want the 10 bytes written", unsaved, err)
	}
	left := losing(fsys, s, lose{"commit", true, nil})
	if err := f.Flush(t.Context()); err != nil {
		t.Fatal(err)
	}
	if l := left(); len(l) != 0 {
		t.Fatalf("not lost: %v", l)
	}
	want := unsaved
	want.Generation = 2
	if got, err := fsys.GetInfo(t.Context(), 3); err != nil || got != want {
		t.Errorf("after it, %+v, %v: want %+v", got, err, want)
	}
}
