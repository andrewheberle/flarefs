package volume

import (
	"bytes"
	"context"
	"errors"
	"io"
	"io/fs"
	"slices"
	"testing"

	flarefsv1 "github.com/andrewheberle/flarefs/client/internal/gen/flarefs/v1"
	"github.com/andrewheberle/flarefs/client/internal/session"
	"github.com/andrewheberle/flarefs/client/internal/vfs"
	"github.com/andrewheberle/flarefs/client/internal/winfsp"
)

// Windows values WinFsp's callbacks are given.
const (
	winOpen          = 1 << 24 // FILE_OPEN, with no options
	winDeleteOnClose = 0x00001000
	winRead          = 0x0001
	winWrite         = 0x0002
	winDelete        = 0x00010000
	winShareAll      = 7
	winCleanupDelete = 0x01

	winPathA = `\Docs\a.txt`
)

// deletes is a mount as WinFsp's driver sees it, on a fake server: the
// adapter's callbacks over this package's FS.
type deletes struct {
	t    *testing.T
	s    *server
	fsys *FS
	w    *winfsp.FS
	// refuse, if set, is what the server refuses to mark a file with.
	refuse flarefsv1.Code
	// refuseSaves has it refuse Commits.
	refuseSaves bool
}

func newDeletes(t *testing.T) *deletes {
	t.Helper()
	d := &deletes{t: t, s: newServer()}
	d.fsys = newWriteFS(t, d.s, t.TempDir())
	d.fsys.call = &interceptor{d.s, func(_ context.Context, m *flarefsv1.ClientMessage) (bool, error) {
		switch {
		case m.GetSetDelete().GetDeletePending() && d.refuse != 0:
			return true, &session.RefusalError{Code: d.refuse}
		case m.GetCommit() != nil && d.refuseSaves:
			return true, session.ErrDisconnected
		}
		return false, nil
	}}
	d.w = winfsp.NewFS(t.Context(), d.fsys, nil, nil)
	return d
}

func (d *deletes) open(access, options uint32) uintptr {
	d.t.Helper()
	fc, _, err := d.w.Open(winPathA, winOpen|options, access, winShareAll)
	if err != nil {
		d.t.Fatal(err)
	}
	return fc
}

func (d *deletes) write(fc uintptr, data string) {
	d.t.Helper()
	if _, _, err := d.w.Write(fc, []byte(data), 0, false, false); err != nil {
		d.t.Fatal(err)
	}
}

func (d *deletes) reads(fc uintptr, want string) {
	d.t.Helper()
	buf := make([]byte, 100)
	n, err := d.w.Read(fc, buf, 0)
	if err != nil && err != io.EOF || !bytes.Equal(buf[:n], []byte(want)) {
		d.t.Errorf("read %q, %v; want %q", buf[:n], err, want)
	}
}

// pending checks whether the file is on the server and Delete pending.
func (d *deletes) pending(want bool) {
	d.t.Helper()
	d.s.mu.Lock()
	defer d.s.mu.Unlock()
	if f := d.s.files[3]; f == nil || f.deletePending != want {
		d.t.Errorf("the server's file is %+v, want it there, Delete pending: %t", f, want)
	}
}

func (d *deletes) gone() {
	d.t.Helper()
	d.s.mu.Lock()
	defer d.s.mu.Unlock()
	if f := d.s.files[3]; f != nil {
		d.t.Errorf("the server still has %+v", f)
	}
	if len(d.s.handles) != 0 {
		d.t.Errorf("Handles %v left", d.s.handles)
	}
}

// saved checks that the file is there, unmarked, with content.
func (d *deletes) saved(content string) {
	d.t.Helper()
	d.pending(false)
	if d.t.Failed() {
		return // it may have gone
	}
	if got, _ := d.s.content(3); got != content {
		d.t.Errorf("the server's file holds %q, want %q", got, content)
	}
}

// clearElsewhere is another Session clearing the mark, and this one hearing.
func (d *deletes) clearElsewhere() {
	d.t.Helper()
	d.s.mu.Lock()
	f := d.s.files[3]
	if f != nil {
		f.deletePending = false
	}
	d.s.mu.Unlock()
	if f == nil {
		d.t.Fatal("the file has gone already")
	}
	d.fsys.Stale(3)
}

// waysToDelete are how a program marks a file: with SetDelete, or by opening
// it with FILE_DELETE_ON_CLOSE.
var waysToDelete = []struct {
	name    string
	options uint32
}{{"SetDelete", 0}, {"delete-on-close", winDeleteOnClose}}

// openDeleter opens the file and marks it, unless it's marked as it closes.
func (d *deletes) openDeleter(access, options uint32) uintptr {
	d.t.Helper()
	fc := d.open(access|winDelete, options)
	if options == 0 {
		d.mark(fc, true)
	}
	return fc
}

func (d *deletes) mark(fc uintptr, del bool) {
	d.t.Helper()
	if err := d.w.SetDelete(fc, del); err != nil {
		d.t.Fatal(err)
	}
}

// TestDeleteWhileOpenHere deletes a file through one open, a, which closes
// before another here, b (#613). The file is Delete pending from then, stays
// for b, and goes as b closes, whatever access b has.
func TestDeleteWhileOpenHere(t *testing.T) {
	bs := []struct {
		name   string
		access uint32
	}{
		{"b has no Handle", winRead},
		{"b writes, without delete access", winRead | winWrite},
		{"b has delete access", winRead | winDelete},
	}
	for _, way := range waysToDelete {
		for _, tt := range bs {
			for _, closed := range []bool{false, true} {
				name := way.name + ", " + tt.name
				if closed {
					name += ", a closed by WinFsp"
				}
				t.Run(name, func(t *testing.T) {
					d := newDeletes(t)
					b := d.open(tt.access, 0)
					a := d.openDeleter(winRead, way.options)
					d.w.Cleanup(a, "", 0)
					if closed {
						d.w.Close(a)
					}
					d.pending(true)
					d.reads(b, "original")
					if tt.access&winWrite != 0 {
						d.write(b, "mine")
					}
					d.w.Cleanup(b, winPathA, winCleanupDelete)
					d.gone()
					d.w.Close(b)
					if !closed {
						d.w.Close(a)
					}
					if n, _, _ := d.s.counts(); n != 0 {
						t.Errorf("%d Commits of a file being deleted", n)
					}
					if n := d.fsys.work.Len(); n != 0 {
						t.Errorf("%d Working copies left", n)
					}
				})
			}
		}
	}
}

// TestDeleteCalledOff clears the mark once the open that set it has closed,
// here or in another Session. Its changes stay on this machine meanwhile,
// where other opens see them, and are then saved.
func TestDeleteCalledOff(t *testing.T) {
	for _, way := range waysToDelete {
		for _, elsewhere := range []bool{false, true} {
			name := way.name + ", here"
			if elsewhere {
				name = way.name + ", elsewhere"
			}
			t.Run(name, func(t *testing.T) {
				d := newDeletes(t)
				b := d.open(winRead|winDelete, 0)
				a := d.openDeleter(winRead|winWrite, way.options)
				d.write(a, "mine")
				d.w.Cleanup(a, "", 0)
				d.w.Close(a)
				if n, _, _ := d.s.counts(); n != 0 {
					t.Errorf("%d Commits before the delete was called off", n)
				}
				d.reads(b, "mineinal")
				if elsewhere {
					d.clearElsewhere()
				} else {
					d.mark(b, false)
					d.saved("mineinal")
					d.s.mu.Lock()
					if n := len(d.s.handles); n != 1 {
						t.Errorf("%d Handles once the mark is cleared, want only b's", n)
					}
					d.s.mu.Unlock()
				}
				d.w.Cleanup(b, winPathA, winCleanupDelete)
				d.w.Close(b)
				d.saved("mineinal")
			})
		}
	}
}

// TestDeleteClearedElsewhere checks a file open once, marked here and
// unmarked by another Session: closing it doesn't mark it again.
func TestDeleteClearedElsewhere(t *testing.T) {
	d := newDeletes(t)
	a := d.openDeleter(winRead|winWrite, 0)
	d.write(a, "mine")
	d.clearElsewhere()
	d.w.Cleanup(a, winPathA, winCleanupDelete)
	d.w.Close(a)
	d.saved("mineinal")
}

// TestDeleteOnCloseRefused has the server refuse to mark the file, as when
// it was made read-only since it was opened. It stays, so its changes are
// saved, at Close if Cleanup can't.
func TestDeleteOnCloseRefused(t *testing.T) {
	t.Run("the only open", func(t *testing.T) {
		d := newDeletes(t)
		d.refuse = flarefsv1.Code_CODE_CANNOT_DELETE
		a := d.openDeleter(winRead|winWrite, winDeleteOnClose)
		d.write(a, "mine")
		d.w.Cleanup(a, winPathA, winCleanupDelete)
		d.saved("mineinal")
		d.w.Close(a)
	})
	t.Run("the save fails at Cleanup", func(t *testing.T) {
		d := newDeletes(t)
		d.refuse, d.refuseSaves = flarefsv1.Code_CODE_CANNOT_DELETE, true
		a := d.openDeleter(winRead|winWrite, winDeleteOnClose)
		d.write(a, "mine")
		d.w.Cleanup(a, winPathA, winCleanupDelete)
		d.saved("original")
		d.refuseSaves = false
		d.w.Close(a)
		d.saved("mineinal")
	})
	for _, again := range []bool{false, true} {
		name := "with another open, and accepted at the last close"
		if again {
			name = "with another open, and refused again"
		}
		t.Run(name, func(t *testing.T) {
			d := newDeletes(t)
			d.refuse = flarefsv1.Code_CODE_SHARING_VIOLATION
			b := d.open(winRead|winWrite, 0)
			a := d.openDeleter(winRead, winDeleteOnClose)
			d.write(b, "mine")
			d.w.Cleanup(a, "", 0)
			d.w.Close(a)
			d.pending(false)
			if !again {
				d.refuse = 0
			}
			d.w.Cleanup(b, winPathA, winCleanupDelete)
			d.w.Close(b)
			if again {
				d.saved("mineinal")
			} else {
				d.gone()
			}
		})
	}
}

// TestKeptOpenStopsCounting checks that an open kept for a delete the server
// hasn't accepted doesn't clash with a new one, as the kernel has stopped
// counting it.
func TestKeptOpenStopsCounting(t *testing.T) {
	s := newServer()
	fsys := newWriteFS(t, s, t.TempDir())
	_, h := mustOpen(t, fsys, vfs.OpenRequest{Path: aPath, Disposition: vfs.DispositionOpen,
		Access: vfs.Access{Read: true, Delete: true}, Share: vfs.Access{Delete: true}})
	reader := vfs.OpenRequest{Path: aPath, Disposition: vfs.DispositionOpen, Access: readOnly, Share: shareRead}
	if !fsys.clashesWithOwn(reader) {
		t.Fatal("no clash before the open is kept")
	}
	h.Keep()
	if fsys.clashesWithOwn(reader) {
		t.Error("an open that's been kept still clashes")
	}
}

// TestKeptHandleOutlivesAReconnect checks that a kept open's Handle is among
// those a reconnect resumes, and goes with the file.
func TestKeptHandleOutlivesAReconnect(t *testing.T) {
	d := newDeletes(t)
	b := d.open(winRead, 0)
	a := d.openDeleter(winRead, winDeleteOnClose)
	d.w.Cleanup(a, "", 0)
	d.w.Close(a)
	if ids := d.fsys.ResumeHandles(); len(ids) != 1 {
		t.Fatalf("a reconnect resumes Handles %v, want the kept one", ids)
	}
	d.fsys.Reconnected(true)
	d.w.Cleanup(b, winPathA, winCleanupDelete)
	d.gone()
}

// TestKeptOpenIsRecoveredAfterARollback rolls the Volume back while an open
// that's to delete the file is kept: the delete went with the Rollback, so
// the open's changes are recovered.
func TestKeptOpenIsRecoveredAfterARollback(t *testing.T) {
	for _, way := range waysToDelete {
		t.Run(way.name, func(t *testing.T) {
			s := newServer()
			v := testVolumeOn(t, s, s, t.TempDir())
			d := &deletes{t: t, s: s, w: winfsp.NewFS(t.Context(), v, nil, nil)}
			b := d.open(winRead, 0)
			a := d.openDeleter(winRead|winWrite, way.options)
			d.write(a, "mine")
			d.w.Cleanup(a, "", 0)
			d.w.Close(a)
			rollBack(s, v, "two")
			d.w.Cleanup(b, winPathA, winCleanupDelete)
			d.w.Close(b)
			v.wg.Wait()
			if got, ok := s.named(2, recoveredA); !ok || got != "mineinal" {
				t.Errorf("the Recovered copy holds %q, %t; want the unsaved changes", got, ok)
			}
		})
	}
}

// TestCallsOfADelete checks that a file open once is deleted with the calls
// it always was.
func TestCallsOfADelete(t *testing.T) {
	for _, way := range waysToDelete {
		t.Run(way.name, func(t *testing.T) {
			d := newDeletes(t)
			if _, err := d.w.SecurityByName(winPathA); err != nil { // as WinFsp does first
				t.Fatal(err)
			}
			before := len(d.s.callKinds())
			a := d.openDeleter(0, way.options)
			d.w.Cleanup(a, winPathA, winCleanupDelete)
			d.w.Close(a)
			if got, want := d.s.callKinds()[before:], []string{"open", "set_delete", "release"}; !slices.Equal(got, want) {
				t.Errorf("calls %q, want %q", got, want)
			}
			d.gone()
		})
	}
}

// TestCallsOfADeleteWhileOpenHere checks that letting go of the open kept for
// a delete, and of the last one, only releases their Handles: the first drops
// the changes and the file's cached entry, and the second mustn't ask for it.
func TestCallsOfADeleteWhileOpenHere(t *testing.T) {
	for _, way := range waysToDelete {
		t.Run(way.name, func(t *testing.T) {
			d := newDeletes(t)
			b := d.open(winRead|winWrite, 0)
			a := d.openDeleter(winRead|winWrite, way.options)
			d.write(a, "mine")
			d.write(b, "yours")
			d.w.Cleanup(a, "", 0)
			before := len(d.s.callKinds())
			d.w.Cleanup(b, winPathA, winCleanupDelete)
			if got, want := d.s.callKinds()[before:], []string{"release", "release"}; !slices.Equal(got, want) {
				t.Errorf("calls %q at the last close, want %q", got, want)
			}
			d.gone()
		})
	}
}

// TestListingKeptAfterADelete checks that deleting a file leaves its folder's
// listing cached (#509). With no other Session holding the file, its name
// goes from the cache as its last close here releases it, with no call to
// find that out. With one, the server keeps the file Delete pending, so only
// its entry is asked for again.
func TestListingKeptAfterADelete(t *testing.T) {
	tests := []struct {
		name          string
		heldElsewhere bool
		// calls are the calls a lookup of the deleted name makes after.
		calls []string
	}{
		{"held here alone", false, nil},
		{"held elsewhere too", true, []string{"read_dir"}},
	}
	for _, way := range waysToDelete {
		for _, tt := range tests {
			t.Run(way.name+", "+tt.name, func(t *testing.T) {
				d := newDeletes(t)
				ctx := t.Context()
				if tt.heldElsewhere {
					d.s.holdElsewhere(3)
				}
				a := d.openDeleter(winRead, way.options)
				// Looked up before the Release is answered, as Word does.
				holdReplies(t, d.s)
				d.w.Cleanup(a, winPathA, winCleanupDelete)
				d.w.Close(a)
				before := len(d.s.callKinds())
				if _, err := d.fsys.Lookup(ctx, 2, "b.txt"); !errors.Is(err, fs.ErrNotExist) {
					t.Errorf("Lookup(b.txt) = %v, want not found", err)
				}
				if got := d.s.callKinds()[before:]; len(got) != 0 {
					t.Errorf("calls %q looking up another name, want none", got)
				}
				e, err := d.fsys.Lookup(ctx, 2, "a.txt")
				switch {
				case tt.heldElsewhere && (err != nil || !e.DeletePending):
					t.Errorf("Lookup(a.txt) = %+v, %v; want it Delete pending", e, err)
				case !tt.heldElsewhere && !errors.Is(err, fs.ErrNotExist):
					t.Errorf("Lookup(a.txt) = %+v, %v; want not found", e, err)
				}
				if got := d.s.callKinds()[before:]; !slices.Equal(got, tt.calls) {
					t.Errorf("calls %q looking up the deleted name, want %q", got, tt.calls)
				}
			})
		}
	}
}

// soleHolderOf reports whether fsys counts on holding every Handle on the
// file id.
func (f *FS) soleHolderOf(id uint64) bool {
	f.hmu.Lock()
	defer f.hmu.Unlock()
	return f.soleHolder[id]
}

// TestSoleHolder checks when this Session counts on being the only one
// with a Handle on a file it marked Delete pending (#509).
func TestSoleHolder(t *testing.T) {
	tests := []struct {
		name          string
		heldElsewhere bool
		after         func(d *deletes, fc uintptr)
		want          bool
	}{
		{"marked", false, func(*deletes, uintptr) {}, true},
		{"marked while held elsewhere", true, func(*deletes, uintptr) {}, false},
		{"unmarked", false, func(d *deletes, fc uintptr) { d.mark(fc, false) }, false},
		{"after a reconnect that resumed the Session", false, func(d *deletes, _ uintptr) { d.fsys.Reconnected(true) }, true},
		{"after a reconnect to a new Session", false, func(d *deletes, _ uintptr) { d.fsys.Reconnected(false) }, false},
		{"once closed here", false, func(d *deletes, fc uintptr) {
			d.w.Cleanup(fc, winPathA, winCleanupDelete)
			d.w.Close(fc)
		}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d := newDeletes(t)
			if tt.heldElsewhere {
				d.s.holdElsewhere(3)
			}
			fc := d.openDeleter(winRead, 0)
			tt.after(d, fc)
			if got := d.fsys.soleHolderOf(3); got != tt.want {
				t.Errorf("soleHolderOf = %t, want %t", got, tt.want)
			}
		})
	}
}

// TestRemovedAtTheLastRelease checks that a file this Session alone holds,
// deleted through one open here, stays in the cache, Delete pending, while
// another open here still has it: the server keeps it until that goes.
func TestRemovedAtTheLastRelease(t *testing.T) {
	s := newServer()
	fsys := newWriteFS(t, s, t.TempDir())
	ctx := t.Context()
	deleter := vfs.OpenRequest{Path: aPath, Disposition: vfs.DispositionOpen, Access: vfs.Access{Read: true, Delete: true}, Share: vfs.ShareAll}
	_, first := mustOpen(t, fsys, deleter)
	_, second := mustOpen(t, fsys, deleter)
	if _, err := first.SetDelete(ctx, true); err != nil {
		t.Fatal(err)
	}
	if err := first.Cleanup(ctx, true); err != nil {
		t.Fatal(err)
	}
	if e, err := fsys.Resolve(ctx, aPath); err != nil || !e.DeletePending {
		t.Errorf("Resolve with an open left = %+v, %v: want it there, Delete pending", e, err)
	}
	if err := second.Cleanup(ctx, true); err != nil {
		t.Fatal(err)
	}
	before := len(s.callKinds())
	if _, err := fsys.Resolve(ctx, aPath); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("Resolve after the last release = %v, want not found", err)
	}
	// The root's entry may be fetched again, if the first Release's reply
	// came while it was fetched before, but not the folder's listing.
	if got := s.callKinds()[before:]; slices.Contains(got, "read_dir") {
		t.Errorf("calls %q, want no ReadDir", got)
	}
}

// TestDeletedFileListedAgain checks the cases where a file this Session
// alone held isn't dropped from the cache at its last release, or is asked
// for again after all: an Open under way could still add a Handle, or the
// Release's reply didn't come, so it may not have reached the server, or a
// new Session may have taken over from this one (#509).
func TestDeletedFileListedAgain(t *testing.T) {
	tests := []struct {
		name string
		// before runs ahead of the Cleanup, and returns what's to run once
		// the lookups made before the reply are checked.
		before func(d *deletes) (after func())
		// calls are those a lookup of another name in the folder makes
		// before the reply.
		calls []string
	}{
		{"an Open under way", func(d *deletes) func() {
			d.fsys.beginOpen()
			return d.fsys.endOpen
		}, nil},
		{"the reply lost", func(d *deletes) func() {
			hold := make(chan struct{})
			d.s.mu.Lock()
			d.s.holdReplies, d.s.replyErr = hold, session.ErrConnectionLost
			d.s.mu.Unlock()
			return func() { close(hold) }
		}, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d := newDeletes(t)
			ctx := t.Context()
			a := d.openDeleter(winRead, 0)
			after := tt.before(d)
			d.w.Cleanup(a, winPathA, winCleanupDelete)
			d.w.Close(a)
			before := len(d.s.callKinds())
			if _, err := d.fsys.Lookup(ctx, 2, "b.txt"); !errors.Is(err, fs.ErrNotExist) {
				t.Errorf("Lookup(b.txt) = %v, want not found", err)
			}
			if got := d.s.callKinds()[before:]; !slices.Equal(got, tt.calls) {
				t.Errorf("calls %q looking up another name, want %q", got, tt.calls)
			}
			after()
			waitFor(t, func() bool {
				before := len(d.s.callKinds())
				_, err := d.fsys.Lookup(ctx, 2, "a.txt")
				return errors.Is(err, fs.ErrNotExist) && slices.Contains(d.s.callKinds()[before:], "read_dir")
			}, "a lookup of the deleted name to ask the server")
		})
	}
}
