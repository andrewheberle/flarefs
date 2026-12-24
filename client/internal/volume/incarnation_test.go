package volume

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/andrewheberle/flarefs/client/internal/data"
	flarefsv1 "github.com/andrewheberle/flarefs/client/internal/gen/flarefs/v1"
	"github.com/andrewheberle/flarefs/client/internal/session"
	"github.com/andrewheberle/flarefs/client/internal/vfs"
	"github.com/andrewheberle/flarefs/client/internal/work"
)

func init() { recoverRetry = time.Millisecond }

const recoveredA = "a (test-host's unsaved changes 2026-12-03 090507).txt"

// hello is a Hello's answer from a Volume whose Incarnation is inc.
func hello(inc string) session.Info { return session.Info{Incarnation: []byte(inc)} }

// testVolume is a Volume on s that keeps its files in root, having said its
// first Hello, to the Incarnation "one".
func testVolume(t *testing.T, s *server, root string) *Volume {
	t.Helper()
	return testVolumeOn(t, s, s, root)
}

// testVolumeOn is testVolume making its calls on c.
func testVolumeOn(t *testing.T, c Caller, s *server, root string) *Volume {
	t.Helper()
	store, err := data.OpenStore(t.Context(), filepath.Join(root, "chunks"), 64<<20, s, nil)
	if err != nil {
		t.Fatal(err)
	}
	// Close stops the prefetches a push starts, before the folder goes.
	t.Cleanup(store.Close)
	wd, err := work.OpenDir(filepath.Join(root, "work"))
	if err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(store.SetKey(make([]byte, data.KeyLength)), wd.SetKey(make([]byte, work.KeyLength))); err != nil {
		t.Fatal(err)
	}
	v := NewVolume(c, Options{Chunks: store, Uploader: s, Work: wd, Machine: "test-host", Now: func() time.Time { return testTime },
		IncarnationFile: filepath.Join(root, "incarnation")})
	t.Cleanup(v.Close)
	v.Hello(hello("one"))
	return v
}

// rollBack puts the server back to before a.txt had its ID: it's now 4,
// with other content, and 3 is another file's. The connection that dropped
// with it comes back.
func rollBack(s *server, v *Volume, inc string) {
	s.mu.Lock()
	s.files[3] = &sfile{parent: 2, name: "other.txt", gen: 1}
	s.put(3, []byte("another file"))
	s.files[4] = &sfile{parent: 2, name: "a.txt", gen: 1}
	s.put(4, []byte("earlier"))
	s.handles = map[uint64]uint64{}
	s.mu.Unlock()
	v.Hello(hello(inc))
	v.Reconnected(false)
}

// find resolves path.
func find(t *testing.T, v *Volume, path ...string) vfs.Entry {
	t.Helper()
	e, err := v.Resolve(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	return e
}

// TestRollbackAndAReaderFromBeforeAWrite checks what a Rollback does to an
// open from Linux that only reads, made before a program here wrote the
// file. It goes on with the version it opened if that's all it has read,
// and stops if it has read what was written, or the save took it on: the
// rest of that is gone.
func TestRollbackAndAReaderFromBeforeAWrite(t *testing.T) {
	for _, tt := range []struct {
		name        string
		read, saved bool
		// cut is the size the program here cuts the file to, if not 0, and
		// end is where the reader then finds the file's end.
		cut, end int64
		want     string
	}{
		{name: "hadn't read the changes", want: "original"},
		{name: "had read them", read: true},
		{name: "hadn't read them, but they were saved", saved: true},
		{name: "had only found the end, the same as before", end: 8, want: "original"},
		{name: "had found the end, sooner than before", cut: 4, end: 4},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ctx := t.Context()
			s := newServer()
			v := testVolume(t, s, t.TempDir())
			id := find(t, v, "Docs", "a.txt").ID
			r, err := v.OpenRead(ctx, id)
			if err != nil {
				t.Fatal(err)
			}
			if got := readAll(t, r); got != "original" {
				t.Fatalf("read %q", got)
			}
			w, err := v.OpenWrite(ctx, id, true)
			if err != nil {
				t.Fatal(err)
			}
			mustWrite(t, w, "mine", 0)
			if tt.cut > 0 {
				if err := w.Truncate(ctx, tt.cut); err != nil {
					t.Fatal(err)
				}
			}
			if tt.end > 0 {
				if n, err := r.ReadAt(ctx, make([]byte, 8), tt.end); n != 0 || !errors.Is(err, io.EOF) {
					t.Fatalf("read %d bytes at %d, %v, want io.EOF", n, tt.end, err)
				}
			}
			if tt.read {
				if got := readAll(t, r); got != "mineinal" {
					t.Fatalf("read %q of the changes", got)
				}
			}
			if tt.saved {
				if err := w.Flush(ctx); err != nil {
					t.Fatal(err)
				}
			}
			rollBack(s, v, "two")
			if tt.want == "" {
				if n, err := r.ReadAt(ctx, make([]byte, 8), 0); !errors.Is(err, vfs.ErrRolledBack) {
					t.Errorf("read %d bytes, %v, want vfs.ErrRolledBack", n, err)
				}
			} else if got := readAll(t, r); got != tt.want {
				t.Errorf("read %q, want %q still", got, tt.want)
			}
			_, _ = r.Close(), w.Close()
		})
	}
}

// endingSource runs then, if it's set, once a read of what it's the Source of
// has succeeded.
type endingSource struct {
	work.Source
	then *func()
}

func (e endingSource) ReadAt(ctx context.Context, p []byte, off int64) (int, error) {
	n, err := e.Source.ReadAt(ctx, p, off)
	if *e.then != nil {
		(*e.then)()
	}
	return n, err
}

// TestRollbackDuringAReadersRead rolls the Volume back while an open that
// only reads is reading what a program here wrote, for the first time. The
// program never gets that, so it hasn't read it, and the open goes on with
// the version it opened.
func TestRollbackDuringAReadersRead(t *testing.T) {
	const block = 4096
	ctx := t.Context()
	s := newServer()
	s.mu.Lock()
	s.put(3, bytes.Repeat([]byte("o"), 2*block))
	s.mu.Unlock()
	v := testVolume(t, s, t.TempDir())
	e := v.cur.Load()
	var then func()
	e.fs.work.SetSources(func(pieces []work.Piece, size int64, use work.SourceUse) work.Source {
		return endingSource{e.fs.source(pieces, size, use), &then}
	}, nil)
	id := find(t, v, "Docs", "a.txt").ID
	r, err := v.OpenRead(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Close() }()
	if got := half(t, r, 0); got != "oooo" {
		t.Fatalf("the reader starts with %q", got)
	}
	w, err := v.OpenWrite(ctx, id, true)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = w.Close() }()
	mustWrite(t, w, "mine", 0)
	then = e.call.end
	for _, off := range []int64{block, 0} {
		if got := half(t, r, off); got != "oooo" {
			t.Errorf("at %d, the reader reads %q, want oooo, of the version it opened", off, got)
		}
	}
}

// TestWorkingCopiesAreCountedOnceFilled checks that a file that's only open
// isn't counted as a Working copy: the count is of what this machine holds.
func TestWorkingCopiesAreCountedOnceFilled(t *testing.T) {
	ctx := t.Context()
	s := newServer()
	v := testVolume(t, s, t.TempDir())
	id := find(t, v, "Docs", "a.txt").ID
	r, err := v.OpenRead(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	w, err := v.OpenWrite(ctx, id, true)
	if err != nil {
		t.Fatal(err)
	}
	if n := v.WorkingCopies(); n != 0 {
		t.Errorf("%d Working copies of a file nothing has written", n)
	}
	mustWrite(t, w, "mine", 0)
	if n := v.WorkingCopies(); n != 1 {
		t.Errorf("%d Working copies once it's written, want 1", n)
	}
	if err := errors.Join(w.Flush(ctx), w.Close(), r.Close()); err != nil {
		t.Error(err)
	}
	if n := v.WorkingCopies(); n != 0 {
		t.Errorf("%d Working copies once it's closed", n)
	}
}

// TestRollbackGivesUpOnEverythingKnownByID is the reaction to a Rollback
// (ADR 0027): the caches, the open Handles and the IDs given out are of no
// use, and what wasn't saved goes to a Recovered copy, though its file's ID
// is now another's.
func TestRollbackGivesUpOnEverythingKnownByID(t *testing.T) {
	ctx := t.Context()
	s := newServer()
	v := testVolume(t, s, t.TempDir())
	old := find(t, v, "Docs", "a.txt")
	server, err := v.OpenRead(ctx, old.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got := readAll(t, server); got != "original" {
		t.Fatalf("read %q", got)
	}
	writer, err := v.OpenWrite(ctx, old.ID, true)
	if err != nil {
		t.Fatal(err)
	}
	mustWrite(t, writer, "mine", 0)
	reader, err := v.OpenRead(ctx, old.ID) // of the Working copy
	if err != nil {
		t.Fatal(err)
	}
	_, deleter, err := v.Open(ctx, vfs.OpenRequest{Path: []string{"Docs", "a.txt"}, Disposition: vfs.DispositionOpen,
		Access: vfs.Access{Delete: true}, Share: vfs.ShareAll})
	if err != nil {
		t.Fatal(err)
	}

	s.mu.Lock()
	releases := s.releases
	s.mu.Unlock()
	rollBack(s, v, "two")

	gone := map[string]func() error{
		"reading the open for writing":    func() error { _, err := writer.ReadAt(ctx, make([]byte, 1), 0); return err },
		"writing it":                      func() error { _, err := writer.WriteAt(ctx, []byte("x"), 0); return err },
		"truncating it":                   func() error { return writer.Truncate(ctx, 0) },
		"flushing its unsaved changes":    func() error { return writer.Flush(ctx) },
		"reading its Working copy":        func() error { _, err := reader.ReadAt(ctx, make([]byte, 1), 0); return err },
		"deleting through an open":        func() error { _, err := deleter.SetDelete(ctx, true); return err },
		"deleting at Cleanup":             func() error { return deleter.Cleanup(ctx, true) },
		"renaming through an open":        func() error { _, _, err := deleter.Rename(ctx, []string{"b.txt"}, false); return err },
		"overwriting through an open":     func() error { _, err := deleter.Overwrite(ctx, false, 0); return err },
		"the old ID's attributes":         func() error { _, err := v.GetInfo(ctx, old.ID); return err },
		"opening the old ID":              func() error { _, err := v.OpenWrite(ctx, old.ID, true); return err },
		"truncating the old ID":           func() error { return v.Truncate(ctx, old.ID, 0) },
		"a lookup in the old folder":      func() error { _, err := v.Lookup(ctx, old.Parent, "a.txt"); return err },
		"deleting in the old folder":      func() error { return v.Unlink(ctx, old.Parent, "a.txt", false) },
		"renaming out of the old folder":  func() error { _, err := v.Rename(ctx, old.Parent, "a.txt", vfs.RootID, "a.txt"); return err },
		"renaming into the old folder":    func() error { _, err := v.Rename(ctx, vfs.RootID, "Docs", old.Parent, "x"); return err },
		"allocating to the old ID":        func() error { return v.Allocate(ctx, old.ID, 1) },
		"setting the old ID's attributes": func() error { _, err := v.SetInfo(ctx, old.ID, vfs.Info{}); return err },
	}
	for what, do := range gone {
		if err := do(); !errors.Is(err, vfs.ErrRolledBack) {
			t.Errorf("%s = %v, want vfs.ErrRolledBack", what, err)
		}
	}
	if got := readAll(t, server); got != "original" {
		t.Errorf("a file open only for reading now reads %q: it should go on with the content it opened", got)
	}
	for _, f := range []vfs.File{writer, reader, deleter, server} {
		if err := f.Close(); err != nil {
			t.Errorf("closing an open from before: %v", err)
		}
	}

	e := find(t, v, "Docs", "a.txt")
	if e.ID == old.ID || e.ID&(1<<idBits-1) != 4 || e.Parent == old.Parent {
		t.Errorf("a.txt is now ID %x in %x, which must differ from %x in %x", e.ID, e.Parent, old.ID, old.Parent)
	}
	if root, err := v.GetInfo(ctx, vfs.RootID); err != nil || root.ID != vfs.RootID {
		t.Errorf("the root = %+v, %v", root, err)
	}
	f, err := v.OpenRead(ctx, e.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got := readAll(t, f); got != "earlier" {
		t.Errorf("a.txt reads %q, want the server's content", got)
	}

	v.wg.Wait()
	if got, ok := s.named(2, recoveredA); !ok || got != "mineinal" {
		t.Errorf("the Recovered copy holds %q, %v; want the unsaved changes", got, ok)
	}
	if got, gen := s.content(3); got != "another file" || gen != 1 {
		t.Errorf("the file that now has the old ID holds %q at Generation %d: it must be left alone", got, gen)
	}
	if n := v.CommitStats().Recovered; n != 1 {
		t.Errorf("%d Recovered copies counted, want 1", n)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	// The Recovered copy has none of its own (ADR 0050).
	if n := s.releases - releases; n != 0 {
		t.Errorf("%d Handles released, want none: a number from before may now be another open's", n)
	}
	if f := s.files[3]; f == nil || f.deletePending || f.name != "other.txt" || f.parent != 2 {
		t.Errorf("the file that now has the old ID was changed: %+v", f)
	}
}

// TestFileWithAReusedIDIsWrittenAfterARollback writes the file that now has
// the old one's ID while the old one's changes can't be recovered yet, and
// checks that neither gets the other's.
func TestFileWithAReusedIDIsWrittenAfterARollback(t *testing.T) {
	ctx := t.Context()
	s := newServer()
	root := t.TempDir()
	v := testVolume(t, s, root)
	w, err := v.OpenWrite(ctx, find(t, v, "Docs", "a.txt").ID, true)
	if err != nil {
		t.Fatal(err)
	}
	mustWrite(t, w, "mine", 0)

	let := make(chan struct{})
	s.setOnCreate(func(cf *flarefsv1.CreateFile) error {
		if p := cf.GetPath(); p[len(p)-1] != recoveredA {
			return nil
		}
		select {
		case <-let:
			return nil
		default:
			return session.ErrDisconnected // tried again
		}
	})
	rollBack(s, v, "two")
	other, err := v.OpenWrite(ctx, find(t, v, "Docs", "other.txt").ID, true)
	if err != nil {
		t.Fatal(err)
	}
	mustWrite(t, other, "A", 0)
	if err := other.Flush(ctx); err != nil {
		t.Fatalf("saving the other file: %v", err)
	}
	if err := other.Close(); err != nil {
		t.Error(err)
	}
	if got, _ := s.content(3); got != "Another file" {
		t.Errorf("the other file holds %q", got)
	}
	if _, ok := s.named(2, recoveredA); ok {
		t.Fatal("recovered too soon for the test to mean anything")
	}
	close(let)
	v.wg.Wait()
	if got, ok := s.named(2, recoveredA); !ok || got != "mineinal" {
		t.Errorf("the Recovered copy holds %q, %v", got, ok)
	}
	left, err := filepath.Glob(filepath.Join(root, "work", "[0-9]*"))
	if err != nil || len(left) != 0 {
		t.Errorf("left after the recovery: %v, %v", left, err)
	}
}

// TestRolledBackAgainBeforeRecovery rolls the Volume back twice, each with
// unsaved changes, and checks that each is recovered, once.
func TestRolledBackAgainBeforeRecovery(t *testing.T) {
	ctx := t.Context()
	s := newServer()
	v := testVolume(t, s, t.TempDir())
	write := func(name, text string) {
		t.Helper()
		w, err := v.OpenWrite(ctx, find(t, v, "Docs", name).ID, true)
		if err != nil {
			t.Fatal(err)
		}
		mustWrite(t, w, text, 0)
	}
	down := func(o *flarefsv1.Open) error {
		if p := o.GetPath(); strings.Contains(p[len(p)-1], "unsaved changes") {
			return session.ErrDisconnected
		}
		return nil
	}
	write("a.txt", "first")
	s.setOnOpen(down)
	rollBack(s, v, "two")
	write("other.txt", "second")
	rollBack(s, v, "three")
	s.setOnOpen(nil)
	v.wg.Wait()
	for name, want := range map[string]string{recoveredA: "firstnal", "other (test-host's unsaved changes 2026-12-03 090507).txt": "secondr file"} {
		if got, ok := s.named(2, name); !ok || got != want {
			t.Errorf("%s holds %q, %v; want %q", name, got, ok, want)
		}
	}
	if n := v.CommitStats().Recovered; n != 2 {
		t.Errorf("%d Recovered copies, want 2", n)
	}
}

// TestChangesAfterARollbackOutliveACrash leaves changes made after a
// Rollback unsaved, and checks that the next run recovers them.
func TestChangesAfterARollbackOutliveACrash(t *testing.T) {
	s := newServer()
	root := t.TempDir()
	v := testVolume(t, s, root)
	rollBack(s, v, "two")
	w, err := v.OpenWrite(t.Context(), find(t, v, "Docs", "a.txt").ID, true)
	if err != nil {
		t.Fatal(err)
	}
	mustWrite(t, w, "LATER", 0)
	v.Close() // leaves the Working copy, as a crash does

	again := testVolume(t, s, root)
	if err := again.Recover(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got, ok := s.named(2, recoveredA); !ok || got != "LATERer" {
		t.Errorf("the Recovered copy holds %q, %v", got, ok)
	}
	if left, err := os.ReadDir(filepath.Join(root, "work")); err != nil || len(left) != 0 {
		t.Errorf("left after the recovery: %v, %v", left, err)
	}
}

// TestIncarnationIsRemembered checks what a mount makes of its first Hello,
// by what an earlier one left in the file.
func TestIncarnationIsRemembered(t *testing.T) {
	tests := []struct {
		name  string
		file  string // "" for none
		hello string
		// rolledBack is whether the chunks cached are no longer taken to
		// be in the Volume.
		rolledBack bool
		want       string
	}{
		{"never seen", "", "one", false, "6f6e65\n"},
		{"the same", "6f6e65\n", "one", false, "6f6e65\n"},
		{"another", "6f6e65\n", "two", true, "74776f\n"},
		{"a damaged file", "6f6e", "two", false, "74776f\n"},
		{"a server without one", "6f6e65\n", "", false, "6f6e65\n"},
		{"never seen, and a server without one", "", "", false, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "volume", "incarnation")
			if tt.file != "" {
				if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(tt.file), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			s := newServer()
			store, err := data.OpenStore(t.Context(), t.TempDir(), 1<<20, s, nil)
			if err != nil {
				t.Fatal(err)
			}
			// Close stops the prefetches a push starts, before the folder goes.
			t.Cleanup(store.Close)
			if err := store.SetKey(make([]byte, data.KeyLength)); err != nil {
				t.Fatal(err)
			}
			if err := store.Put([32]byte{1}, []byte("x")); err != nil {
				t.Fatal(err)
			}
			v := NewVolume(s, Options{Chunks: store, IncarnationFile: path})
			defer v.Close()
			v.Hello(hello(tt.hello))
			if got := !store.Has([32]byte{1}); got != tt.rolledBack {
				t.Errorf("the cached chunk is forgotten: %v, want %v", got, tt.rolledBack)
			}
			b, err := os.ReadFile(path)
			if err != nil && !errors.Is(err, os.ErrNotExist) {
				t.Fatal(err)
			}
			if string(b) != tt.want {
				t.Errorf("the file holds %q, want %q", b, tt.want)
			}
		})
	}
}

// waitingCaller holds each call until its context ends, as the Session does
// while its connection is down.
type waitingCaller struct{ waiting chan struct{} }

func (c waitingCaller) Call(ctx context.Context, _ *flarefsv1.ClientMessage) (*flarefsv1.Reply, error) {
	c.waiting <- struct{}{}
	<-ctx.Done()
	return nil, ctx.Err()
}

func (c waitingCaller) Send(ctx context.Context, m *flarefsv1.ClientMessage) (func(context.Context) (*flarefsv1.Reply, error), error) {
	return sendByCall(ctx, c, m)
}

// TestWaitingCallsEndAtARollback checks that a call waiting for the
// connection has ended by the time Hello returns, so the Session can't send
// its IDs to the Volume as it is now.
func TestWaitingCallsEndAtARollback(t *testing.T) {
	c := waitingCaller{make(chan struct{})}
	v := NewVolume(c, Options{})
	defer v.Close()
	v.Hello(hello("one"))
	failed := make(chan error, 1)
	go func() {
		_, err := v.ReadDir(t.Context(), vfs.RootID)
		failed <- err
	}()
	<-c.waiting
	before := v.cur.Load()
	ctx, done, err := before.call.begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer done()
	v.Hello(hello("two"))
	if ctx.Err() == nil {
		t.Error("a call's context is still live after Hello")
	}
	if err := <-failed; !errors.Is(err, vfs.ErrRolledBack) {
		t.Errorf("the call = %v, want vfs.ErrRolledBack", err)
	}
	if _, err := before.call.Call(t.Context(), &flarefsv1.ClientMessage{}); !errors.Is(err, vfs.ErrRolledBack) {
		t.Errorf("a later call of the old Incarnation's = %v, want vfs.ErrRolledBack", err)
	}
}

// idRecorder is an Invalidator and a ChangeObserver that keeps the IDs.
type idRecorder struct{ ids []uint64 }

func (r *idRecorder) InvalidateEntry(parent uint64, _ string) { r.ids = append(r.ids, parent) }
func (r *idRecorder) InvalidateInode(id uint64)               { r.ids = append(r.ids, id) }
func (r *idRecorder) InvalidateAttributes(id uint64)          { r.ids = append(r.ids, id) }
func (r *idRecorder) Changed(changes []vfs.Change) {
	for _, c := range changes {
		r.ids = append(r.ids, c.ID, c.Parent)
	}
}

// TestAdaptersAreToldTheIDsGivenOut checks that after a Rollback a push is
// passed on with the IDs lookups give, and that the space goes on being
// reported, as the Hello that said so came before it.
func TestAdaptersAreToldTheIDsGivenOut(t *testing.T) {
	s := newServer()
	v := testVolume(t, s, t.TempDir())
	inval, observer := &idRecorder{}, &idRecorder{}
	v.SetInvalidator(inval)
	v.SetObserver(observer)
	v.SetUsage(session.Usage{Limited: true, Size: 100, Used: 40})
	rollBack(s, v, "two")
	if got, want := v.Space(), (vfs.Space{Total: 100, Free: 60}); got != want {
		t.Errorf("Space() = %+v, want %+v", got, want)
	}
	e := find(t, v, "Docs", "a.txt")
	s.mu.Lock()
	entry := s.entry(4)
	s.mu.Unlock()
	v.Apply([]*flarefsv1.Change{{Id: 4, Parent: 2, Kind: flarefsv1.ChangeKind_CHANGE_KIND_CREATED, Entry: entry}})
	for name, r := range map[string]*idRecorder{"invalidator": inval, "observer": observer} {
		if len(r.ids) == 0 {
			t.Errorf("the %s wasn't told", name)
		}
		for _, id := range r.ids {
			if id != e.ID && id != e.Parent {
				t.Errorf("the %s was told of ID %x, want only %x and %x", name, id, e.ID, e.Parent)
			}
		}
	}
}

// interceptor is the server, with each call offered to on first, which
// returns false to let it through.
type interceptor struct {
	*server
	on func(context.Context, *flarefsv1.ClientMessage) (bool, error)
}

func (i *interceptor) Call(ctx context.Context, m *flarefsv1.ClientMessage) (*flarefsv1.Reply, error) {
	if taken, err := i.on(ctx, m); taken {
		return nil, err
	}
	return i.server.Call(ctx, m)
}

// TestDeleteCutShortByARollback rolls the Volume back while a delete at
// Cleanup is waiting: the file wasn't deleted, so its changes are recovered.
func TestDeleteCutShortByARollback(t *testing.T) {
	s := newServer()
	waiting := make(chan struct{})
	v := testVolumeOn(t, &interceptor{s, func(ctx context.Context, m *flarefsv1.ClientMessage) (bool, error) {
		if m.GetSetDelete() == nil {
			return false, nil
		}
		close(waiting)
		<-ctx.Done()
		return true, ctx.Err()
	}}, s, t.TempDir())
	find(t, v, "Docs", "a.txt") // as WinFsp does before each open
	_, h, err := v.Open(t.Context(), vfs.OpenRequest{Path: []string{"Docs", "a.txt"}, Disposition: vfs.DispositionOpen,
		Access: vfs.Access{Read: true, Write: true, Delete: true}, Share: vfs.ShareAll})
	if err != nil {
		t.Fatal(err)
	}
	mustWrite(t, h, "mine", 0)
	cleaned := make(chan error, 1)
	go func() { _, err := h.SetDelete(t.Context(), true); cleaned <- err }()
	<-waiting
	rollBack(s, v, "two")
	if err := <-cleaned; !errors.Is(err, vfs.ErrRolledBack) {
		t.Errorf("SetDelete = %v, want vfs.ErrRolledBack", err)
	}
	if err := h.Cleanup(t.Context(), false); !errors.Is(err, vfs.ErrRolledBack) {
		t.Errorf("Cleanup = %v, want vfs.ErrRolledBack", err)
	}
	v.wg.Wait()
	if got, ok := s.named(2, recoveredA); !ok || got != "mineinal" {
		t.Errorf("the Recovered copy holds %q, %v", got, ok)
	}
}

// TestRecoveredOnceThoughRepliesAreLost checks that a connection lost around
// the end of a recovery leaves one Recovered copy, and no empty one, though
// the clock has moved on by each try.
func TestRecoveredOnceThoughRepliesAreLost(t *testing.T) {
	tests := []struct {
		name string
		// lose is the kinds of call to lose the reply to, in order, and
		// landed is whether the server acts on them first.
		lose   []string
		landed bool
	}{
		{"the CreateFile's, which landed", []string{"create_file"}, true},
		{"the CreateFile's, which didn't", []string{"create_file"}, false},
		{"the CreateFile's, which landed, and the one sent again", []string{"create_file", "create_file"}, true},
		{"the CreateFile's, which didn't, and the one sent again", []string{"create_file", "create_file"}, false},
		{"the CreateFile's, which landed, and the check's", []string{"create_file", "lookup"}, true},
		{"the CreateFile's, which landed, and the check of its content", []string{"create_file", "get_extents"}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := newServer()
			var mu sync.Mutex
			lose := tt.lose
			root := t.TempDir()
			v := testVolumeOn(t, &interceptor{s, func(ctx context.Context, m *flarefsv1.ClientMessage) (bool, error) {
				mu.Lock()
				defer mu.Unlock()
				if len(lose) == 0 || session.CallKind(m) != lose[0] {
					return false, nil
				}
				lose = lose[1:]
				if tt.landed {
					_, _ = s.Call(ctx, m)
				}
				return true, session.ErrConnectionLost
			}}, s, root)
			w, err := v.OpenWrite(t.Context(), find(t, v, "Docs", "a.txt").ID, true)
			if err != nil {
				t.Fatal(err)
			}
			mustWrite(t, w, "mine", 0)
			var seconds atomic.Int64
			v.opts.Now = func() time.Time { return testTime.Add(time.Duration(seconds.Add(1)) * time.Second) }
			rollBack(s, v, "two")
			v.wg.Wait()
			copies := s.copies("unsaved changes")
			if len(copies) != 1 {
				t.Fatalf("Recovered copies %q, want one", copies)
			}
			mu.Lock()
			if len(lose) != 0 {
				t.Errorf("no reply to %q was lost", lose)
			}
			mu.Unlock()
			if got, _ := s.named(2, copies[0]); got != "mineinal" {
				t.Errorf("it holds %q", got)
			}
			if left, err := filepath.Glob(filepath.Join(root, "work", "[0-9]*")); err != nil || len(left) != 0 {
				t.Errorf("left after the recovery: %v, %v", left, err)
			}
		})
	}
}

// TestIncarnationIsWrittenOnceItCanBe fails to write the remembered
// Incarnation, and checks that a later Hello with the same one writes it,
// without taking it for another Rollback.
func TestIncarnationIsWrittenOnceItCanBe(t *testing.T) {
	folder := filepath.Join(t.TempDir(), "volume")
	if err := os.WriteFile(folder, nil, 0o600); err != nil { // in the folder's place
		t.Fatal(err)
	}
	path := filepath.Join(folder, "incarnation")
	v := NewVolume(newServer(), Options{})
	defer v.Close()
	v.opts.IncarnationFile = path
	v.Hello(hello("one"))
	v.Hello(hello("two"))
	era := v.cur.Load()
	if err := os.Remove(folder); err != nil {
		t.Fatal(err)
	}
	v.Hello(hello("two"))
	if got, err := readIncarnation(path); err != nil || string(got) != "two" {
		t.Errorf("the file holds %q, %v; want two", got, err)
	}
	if v.cur.Load() != era {
		t.Error("the same Incarnation was taken for another Rollback")
	}
}

// TestVolumeWorksAfterARollback makes each kind of change by the IDs given
// out after a Rollback.
func TestVolumeWorksAfterARollback(t *testing.T) {
	ctx := t.Context()
	s := newServer()
	v := testVolume(t, s, t.TempDir())
	rollBack(s, v, "two")
	a := find(t, v, "Docs", "a.txt")

	folder, err := v.Mkdir(ctx, a.Parent, "Sub")
	if err != nil {
		t.Fatal(err)
	}
	made, f, err := v.Create(ctx, folder.ID, "new.txt", vfs.CreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	mustWrite(t, f, "content", 0)
	if err := f.Truncate(ctx, 4); err != nil {
		t.Error(err)
	}
	if err := errors.Join(f.Flush(ctx), f.Close()); err != nil {
		t.Error(err)
	}
	if got, _ := s.named(folder.ID&(1<<idBits-1), "new.txt"); got != "cont" {
		t.Errorf("the new file holds %q", got)
	}
	if path, err := v.Path(ctx, made.ID); err != nil || strings.Join(path, "/") != "Docs/Sub/new.txt" {
		t.Errorf("Path = %q, %v", path, err)
	}
	moved, err := v.Rename(ctx, folder.ID, "new.txt", a.Parent, "moved.txt")
	if err != nil || moved.ID != made.ID || moved.Parent != a.Parent {
		t.Errorf("Rename = %+v, %v", moved, err)
	}
	if err := v.Truncate(ctx, made.ID, 2); err != nil {
		t.Error(err)
	}
	if e, err := v.Touch(ctx, made.ID); err != nil || e.ID != made.ID {
		t.Errorf("Touch = %+v, %v", e, err)
	}
	written := testTime
	if e, err := v.SetInfo(ctx, made.ID, vfs.Info{Written: &written}); err != nil || e.ID != made.ID {
		t.Errorf("SetInfo = %+v, %v", e, err)
	}
	if err := v.Allocate(ctx, made.ID, 10); err != nil {
		t.Error(err)
	}
	v.Deallocate(made.ID)
	entries, err := v.ReadDir(ctx, a.Parent)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if got, err := v.Lookup(ctx, a.Parent, e.Name); err != nil || got.ID != e.ID || got.Parent != a.Parent {
			t.Errorf("Lookup(%s) = %+v, %v; ReadDir gave ID %x", e.Name, got, err, e.ID)
		}
	}
	if err := errors.Join(v.Unlink(ctx, a.Parent, "moved.txt", false), v.Unlink(ctx, a.Parent, "Sub", true)); err != nil {
		t.Error(err)
	}

	_, h, err := v.Open(ctx, vfs.OpenRequest{Path: []string{"Docs", "other.txt"}, Disposition: vfs.DispositionOpen,
		Access: vfs.Access{Read: true, Write: true, Delete: true}, Share: vfs.ShareAll})
	if err != nil {
		t.Fatal(err)
	}
	if e, replaced, err := h.Rename(ctx, []string{"Docs", "renamed.txt"}, false); err != nil || e.Parent != a.Parent || replaced != 0 {
		t.Errorf("renaming through an open = %+v, replacing %x, %v", e, replaced, err)
	}
	if e, replaced, err := h.Rename(ctx, []string{"Docs", "a.txt"}, true); err != nil || e.Parent != a.Parent || replaced != a.ID {
		t.Errorf("renaming through an open over a file = %+v, replacing %x, %v; want %x replaced", e, replaced, err, a.ID)
	}
	if e, err := h.SetDelete(ctx, true); err != nil || e.Parent != a.Parent && e.Parent != 0 {
		t.Errorf("SetDelete = %+v, %v", e, err)
	}
	if err := errors.Join(h.Cleanup(ctx, true), h.Close()); err != nil {
		t.Error(err)
	}
	if v.WorkingCopies() != 0 {
		t.Errorf("%d Working copies left", v.WorkingCopies())
	}
	if st := v.MetadataStats(); st.Hits+st.Misses+st.NotFound == 0 {
		t.Error("no metadata cache counts")
	}
}
