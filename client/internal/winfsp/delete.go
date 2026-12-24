package winfsp

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"

	"github.com/andrewheberle/flarefs/client/internal/logattr"
	"github.com/andrewheberle/flarefs/client/internal/tracing"
	"github.com/andrewheberle/flarefs/client/internal/vfs"
)

// WinFsp's driver keeps the mark for deletion on the FileNode, which it
// finds by name, and gives FspCleanupDelete to the last close there. If
// another Session has moved a file away and put another at its name, the two
// can share a FileNode (#573), so the flag can come with the Cleanup of a
// file nobody deleted (#577). The FS refuses most opens that would share one
// (attach.go), but not those of a folder, or of a file at a name where a
// folder is still open.
//
// So the FS keeps the mark itself, by file ID, and deletes a marked file at
// the last close of it on this machine, with the flag or without. The mark is
// set by a SetDelete that succeeds, or at the Cleanup of an open with
// FILE_DELETE_ON_CLOSE, and goes with a SetDelete that clears it or with the
// last handle to the file.
//
// An open that marked the file and closes before the last one is kept: its
// Handle stays until the last close (#613). The file then stays on the server
// for the opens that remain, as one that only reads may have no Handle of
// its own (ADR 0006), and there's a Handle with delete access to delete it
// through.

// mark is a file or folder marked for deletion on this machine. FS.mu guards
// it.
type mark struct {
	// accepted is set once the server has marked the file Delete pending for
	// this machine. A delete-on-close open may not have managed it yet.
	accepted bool
	// by are the opens that marked it.
	by map[*file]bool
	// kept are those of them that have been cleaned up since.
	kept []*file
}

// markLocked returns the mark on fl's file, made if there's none, noting that
// fl marked it, with f.mu held.
func (f *FS) markLocked(fl *file) *mark {
	m := f.marked[fl.id]
	if m == nil {
		m = &mark{by: map[*file]bool{}}
		f.marked[fl.id] = m
	}
	m.by[fl] = true
	return m
}

// unmark forgets the mark on the file or folder id, as SetDelete cleared it,
// and closes the opens kept for it, which saves their changes.
func (f *FS) unmark(ctx context.Context, id uint64) {
	f.mu.Lock()
	m := f.marked[id]
	delete(f.marked, id)
	f.mu.Unlock()
	if m != nil {
		f.closeKept(ctx, m, false)
	}
}

// deletedStill reports whether fl's file is one a Cleanup here deleted, or a
// rename here replaced. If another Session, which had it open, has called the
// delete off since, it isn't, and what's written through fl from then on is to
// be saved again (ADR 0007). There's no calling off a replacement.
func (f *FS) deletedStill(ctx context.Context, fc uintptr, fl *file) bool {
	fl.mu.Lock()
	deleted, replaced := fl.deleted, fl.replaced
	fl.mu.Unlock()
	if replaced {
		return true
	}
	if !deleted {
		return false
	}
	switch e, err := f.fsys.GetInfo(ctx, fl.id); {
	case errors.Is(err, vfs.ErrRolledBack):
		return false // the write fails, and says so
	case err != nil || e.DeletePending:
		return true
	}
	fl.mu.Lock()
	fl.deleted = false
	fl.mu.Unlock()
	if fl.writes {
		f.lingers(fc) // for the Close that saves it
	}
	return false
}

// deletedHere notes that by's Cleanup deletes its file, so that what's written
// through views of it that other opens here left isn't saved either.
func (f *FS) deletedHere(by *file) {
	for _, fl := range f.viewsOf(by.id) {
		if fl == by {
			continue
		}
		fl.mu.Lock()
		fl.deleted = true
		fl.mu.Unlock()
	}
}

// replacedHere notes that a rename here has replaced the file id, so that
// what's written through views of it isn't saved either. Views are all that's
// left of it: the driver refuses to replace a file that has a handle open.
func (f *FS) replacedHere(id uint64) {
	for _, fl := range f.viewsOf(id) {
		fl.mu.Lock()
		fl.replaced = true
		fl.mu.Unlock()
	}
}

// viewsOf returns the opens of the file id that have been cleaned up, and so
// are there only for a view that may be left.
func (f *FS) viewsOf(id uint64) []*file {
	f.mu.Lock()
	defer f.mu.Unlock()
	var views []*file
	for _, fl := range f.files {
		if fl.id == id && fl.cleaned {
			views = append(views, fl)
		}
	}
	return views
}

// openLocked reports whether this machine has a handle to the file or folder
// id, with f.mu held. A view that stays doesn't count: if the server refused
// the delete, the file can be opened again meanwhile, and closing it then
// mustn't delete it.
func (f *FS) openLocked(id uint64) bool {
	for _, fl := range f.files {
		if fl.id == id && !fl.cleaned {
			return true
		}
	}
	return false
}

// cleanupMarkedLocked returns the mark on fl's file, or nil if there's none,
// as fl is cleaned up, with f.mu held and fl.cleaned set. With last, no
// handle to the file remains here, so the mark is forgotten, and the caller
// is to act on it. Otherwise, fl.kept is set if fl marked the file.
func (f *FS) cleanupMarkedLocked(fl *file) (m *mark, last bool) {
	if fl.deleteOnClose {
		// This asks for the delete again, even if an earlier mark was
		// accepted, as another Session may have cleared that.
		f.markLocked(fl).accepted = false
	}
	m = f.marked[fl.id]
	switch {
	case m == nil:
		return nil, false
	case !f.openLocked(fl.id):
		delete(f.marked, fl.id)
		return m, true
	case m.by[fl]:
		fl.kept = true
		m.kept = append(m.kept, fl)
	}
	return m, false
}

// keep keeps fl's Handle until its file's last close here, and marks the file
// Delete pending for m if the server hasn't yet. If that fails, it's tried
// again at the last close.
func (f *FS) keep(ctx context.Context, fl *file, m *mark) error {
	fl.h.Keep()
	pending, err := f.pending(ctx, fl, m)
	f.mu.Lock()
	m.accepted = m.accepted || pending
	name := fl.name
	f.mu.Unlock()
	if err != nil {
		f.log.WarnContext(ctx, "deleting a file as it was closed: this is tried again once nothing here has it open",
			tracing.LogName("file", name), logattr.Local("err", err))
	}
	return err
}

// pending reports whether fl's file is Delete pending, or gone. If it isn't,
// it's marked so through fl, but only if m hasn't been accepted yet: if it
// has, another Session cleared it since, and the delete is off.
func (f *FS) pending(ctx context.Context, fl *file, m *mark) (bool, error) {
	f.mu.Lock()
	accepted := m.accepted
	f.mu.Unlock()
	e, err := f.fsys.GetInfo(ctx, fl.id)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return true, nil
	case err != nil:
		return false, fmt.Errorf("finding whether a file is Delete pending: %w", err)
	case e.DeletePending:
		return true, nil
	case accepted:
		return false, nil
	}
	if _, err := fl.h.SetDelete(ctx, true); err != nil {
		return false, err
	}
	return true, nil
}

// finishMarked closes the opens kept for m, as fl was the last open of the
// file here, and reports whether the server is to delete it. If it isn't,
// its changes are to be saved.
func (f *FS) finishMarked(ctx context.Context, fl *file, m *mark) (del bool, err error) {
	through := fl
	if len(m.kept) > 0 {
		through = m.kept[0] // it has delete access, as fl may not
	}
	if del, err = f.pending(ctx, through, m); err != nil {
		f.mu.Lock()
		name := fl.name
		f.mu.Unlock()
		f.log.WarnContext(ctx, "deleting a file at its last close here: its changes are saved instead",
			tracing.LogName("file", name), logattr.Local("err", err))
	}
	f.closeKept(ctx, m, del)
	return del, err
}

// closeKept cleans up the opens kept for m, deleting the file if del is set
// and saving its changes if not, and closes those WinFsp has closed. m is no
// longer in f.marked, so no more are added.
func (f *FS) closeKept(ctx context.Context, m *mark, del bool) {
	for _, fl := range m.kept {
		f.mu.Lock()
		name := fl.name
		f.mu.Unlock()
		// It's logged, and Close tries again.
		_ = f.cleanUp(ctx, fl, name, del)
		f.mu.Lock()
		fl.kept = false
		closed := fl.closed
		f.mu.Unlock()
		if closed {
			_ = f.finalClose(ctx, fl) // logged
		}
	}
}

// closeMarked acts on the mark on the file or folder id, if there's one,
// once the driver has closed its last open here with no Cleanup, as it does
// with an open it refuses.
func (f *FS) closeMarked(ctx context.Context, id uint64) {
	f.mu.Lock()
	m := f.marked[id]
	if m == nil || f.openLocked(id) {
		f.mu.Unlock()
		return
	}
	delete(f.marked, id)
	f.mu.Unlock()
	if len(m.kept) > 0 {
		_, _ = f.finishMarked(ctx, m.kept[0], m) // logged
	}
}

// cleanUp releases fl's Handle, and commits what was written, or drops it if
// the server is to delete the file. A failure is logged, and Close tries the
// commit again.
func (f *FS) cleanUp(ctx context.Context, fl *file, name string, del bool) error {
	// Cleared before the commit, not after: a write that comes during it
	// may miss it.
	fl.mu.Lock()
	fl.unsaved, fl.deleted = false, del
	fl.mu.Unlock()
	if del {
		f.deletedHere(fl)
	}
	err := fl.h.Cleanup(ctx, del)
	if err != nil && !del {
		fl.mu.Lock()
		fl.unsaved = true
		fl.mu.Unlock()
	}
	if err != nil {
		f.log.WarnContext(ctx, "closing a file", tracing.LogName("file", name), slog.Bool("delete", del), logattr.Local("err", err))
	}
	if fl.writes && !fl.folder && !del {
		f.lingers(fl.fc)
	}
	return err
}
