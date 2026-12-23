package volume

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"strings"

	flarefsv1 "github.com/andrewheberle/flarefs/client/internal/gen/flarefs/v1"
	"github.com/andrewheberle/flarefs/client/internal/meta"
	"github.com/andrewheberle/flarefs/client/internal/session"
	"github.com/andrewheberle/flarefs/client/internal/tracing"
	"github.com/andrewheberle/flarefs/client/internal/vfs"
	"google.golang.org/protobuf/proto"
)

var _ vfs.Classic = (*FS)(nil)

// dispositions maps each vfs.Disposition to the proto's.
var dispositions = map[vfs.Disposition]flarefsv1.Disposition{
	vfs.DispositionSupersede:   flarefsv1.Disposition_DISPOSITION_SUPERSEDE,
	vfs.DispositionOpen:        flarefsv1.Disposition_DISPOSITION_OPEN,
	vfs.DispositionCreate:      flarefsv1.Disposition_DISPOSITION_CREATE,
	vfs.DispositionOpenIf:      flarefsv1.Disposition_DISPOSITION_OPEN_IF,
	vfs.DispositionOverwrite:   flarefsv1.Disposition_DISPOSITION_OVERWRITE,
	vfs.DispositionOverwriteIf: flarefsv1.Disposition_DISPOSITION_OVERWRITE_IF,
}

var wants = map[vfs.Want]flarefsv1.Want{
	vfs.WantAny:    flarefsv1.Want_WANT_UNSPECIFIED,
	vfs.WantFile:   flarefsv1.Want_WANT_FILE,
	vfs.WantFolder: flarefsv1.Want_WANT_FOLDER,
}

// Resolve implements vfs.Classic, with the size of a file being written.
func (f *FS) Resolve(ctx context.Context, path []string) (vfs.Entry, error) {
	e, err := f.Cache.Resolve(ctx, path)
	if err != nil {
		return e, err
	}
	return f.overlay(e), nil
}

// Open implements vfs.Classic. An open that only finds what's there, and
// that the server wouldn't register a Handle for, is answered from the
// cache with no call (ADR 0006), and so is an open that only reads and
// clashes with this Session's own opens (clashesWithOwn). The rest are one
// Open call by path
// (ADR 0010). The server's Sharing violation drops the cached listing of
// the folder, since another Session is working in it: Office's next lookup
// of the owner file then finds who has the document open.
func (f *FS) Open(ctx context.Context, req vfs.OpenRequest) (vfs.Entry, vfs.Handle, error) {
	d, ok := dispositions[req.Disposition]
	if !ok {
		return vfs.Entry{}, nil, fmt.Errorf("opening %s: disposition %d", tracing.Quote(strings.Join(req.Path, `\`)), req.Disposition)
	}
	want, ok := wants[req.Want]
	if !ok {
		return vfs.Entry{}, nil, fmt.Errorf("opening %s: want %d", tracing.Quote(strings.Join(req.Path, `\`)), req.Want)
	}
	o := &flarefsv1.Open{
		Path:        req.Path,
		Disposition: d,
		Want:        want,
		Attributes:  req.Attributes,
		Access:      protoAccess(req.Access),
		Share:       protoAccess(req.Share),
	}
	if skipsServer(req) {
		e, err := f.Resolve(ctx, req.Path)
		missing := errors.Is(err, fs.ErrNotExist) && !errors.Is(err, vfs.ErrPathNotFound)
		switch {
		case err == nil:
			if err := check(e, req.Want); err != nil {
				return vfs.Entry{}, nil, fmt.Errorf("opening %s: %w", tracing.Quote(strings.Join(req.Path, `\`)), err)
			}
			return e, f.newHandle(e, 0, false, o, 0, keptShareMode(req)), nil
		case missing && req.Disposition == vfs.DispositionOpenIf:
			// The server creates it.
		default:
			return vfs.Entry{}, nil, fmt.Errorf("opening %s: %w", tracing.Quote(strings.Join(req.Path, `\`)), err)
		}
	}
	if f.clashesWithOwn(req) {
		return vfs.Entry{}, nil, fmt.Errorf("opening %s: %w", tracing.Quote(strings.Join(req.Path, `\`)), &session.RefusalError{
			Code: flarefsv1.Code_CODE_SHARING_VIOLATION, Detail: "this Session's own open of the file conflicts",
		})
	}
	opened := f.beginOpen()
	defer f.endOpen()
	r, err := f.open(ctx, o)
	if err != nil {
		if code(err) == flarefsv1.Code_CODE_SHARING_VIOLATION && len(req.Path) > 0 {
			// While the folder is still cached, so finding the file's ID
			// doesn't list it.
			if req.Access.Write || replaces(req.Disposition) {
				f.refusedWriter(ctx, err, 0, req.Path)
			}
			f.StaleFolder(req.Path[:len(req.Path)-1])
		}
		return vfs.Entry{}, nil, fmt.Errorf("opening %s: %w", tracing.Quote(strings.Join(req.Path, `\`)), err)
	}
	e := meta.EntryOf(r.GetEntry())
	f.Created(e)
	empty := r.GetCreated()
	if !empty && !e.Folder && replaces(req.Disposition) {
		// Overwritten or superseded: the content cached, and any this
		// machine was writing, is gone, as on a local disk. Opens of a
		// version from before the one overwritten keep theirs, unless it has
		// unsaved changes: that one is every open's here, whichever version
		// it's based on (ADR 0043).
		empty = true
		f.extents.Apply([]*flarefsv1.Change{{Id: e.ID, Kind: flarefsv1.ChangeKind_CHANGE_KIND_CONTENT}})
		f.work.Renew(e.ID, e.Generation-1)
		if c := f.work.Peek(e.ID); c != nil {
			c.Discard()
			f.work.Release(c)
		}
		f.dropped(e.ID)
		// This Session's own change: its other opens of the file go on.
		if c := f.work.Current(e.ID); c != nil {
			f.advanced(e.ID, e.Generation, true, c)
		}
	}
	h := f.newHandle(e, r.GetHandle(), empty, o, opened, keptShareMode(req))
	return f.overlay(e), h, nil
}

// skipsServer reports whether an open can be answered from the cache: it
// only finds what's there, and asks for no read, write or delete, or only
// reads and shares all three, so the server wouldn't register a Handle
// (ADR 0006).
func skipsServer(req vfs.OpenRequest) bool {
	if req.Disposition != vfs.DispositionOpen && req.Disposition != vfs.DispositionOpenIf {
		return false
	}
	a := req.Access
	return !a.Write && !a.Delete && (!a.Read || req.Share == vfs.ShareAll)
}

// check refuses e as the server would for an open wanting want.
func check(e vfs.Entry, want vfs.Want) error {
	switch {
	case e.DeletePending:
		return vfs.ErrDeletePending
	case want == vfs.WantFile && e.Folder:
		return vfs.ErrIsFolder
	case want == vfs.WantFolder && !e.Folder:
		return vfs.ErrNotFolder
	}
	return nil
}

// replaces reports whether the disposition replaces a file that exists.
func replaces(d vfs.Disposition) bool {
	return d == vfs.DispositionOverwrite || d == vfs.DispositionOverwriteIf || d == vfs.DispositionSupersede
}

func protoAccess(a vfs.Access) *flarefsv1.Access {
	return &flarefsv1.Access{Read: a.Read, Write: a.Write, Delete: a.Delete}
}

// SetDelete implements vfs.Handle.
func (h *handle) SetDelete(ctx context.Context, pending bool) (vfs.Entry, error) {
	handle, err := h.through(ctx)
	if err != nil {
		return vfs.Entry{}, err
	}
	reply, err := h.fs.call.Call(ctx, &flarefsv1.ClientMessage{Call: &flarefsv1.ClientMessage_SetDelete{SetDelete: &flarefsv1.SetDelete{
		Id: h.id, Handle: handle, DeletePending: pending,
	}}})
	if err != nil {
		return vfs.Entry{}, fmt.Errorf("marking %d Delete pending (%t): %w", h.id, pending, err)
	}
	r := reply.GetSetDelete()
	if r == nil {
		return vfs.Entry{}, errors.New("the server answered SetDelete with something else")
	}
	e := meta.EntryOf(r)
	h.fs.Updated(e)
	return h.fs.overlay(e), nil
}

// Rename implements vfs.Handle.
func (h *handle) Rename(ctx context.Context, to []string, replace bool) (vfs.Entry, error) {
	handle, err := h.through(ctx)
	if err != nil {
		return vfs.Entry{}, err
	}
	reply, err := h.fs.call.Call(ctx, &flarefsv1.ClientMessage{Call: &flarefsv1.ClientMessage_Rename{Rename: &flarefsv1.Rename{
		Id: h.id, Handle: handle, To: to, Replace: replace,
	}}})
	if err != nil {
		return vfs.Entry{}, fmt.Errorf("renaming %d to %s: %w", h.id, tracing.Quote(strings.Join(to, `\`)), err)
	}
	r := reply.GetRename()
	if r == nil {
		return vfs.Entry{}, errors.New("the server answered Rename with something else")
	}
	e := meta.EntryOf(r)
	h.fs.Renamed(e)
	if h.copy != nil && h.copy.HasContent() {
		// For a Recovered copy, if it comes to that.
		_ = h.copy.SetPath(to)
	}
	return h.fs.overlay(e), nil
}

// Overwrite implements vfs.Handle. It opens the file again, overwriting
// it, with the open's own access and Share mode, and releases the first
// Handle for the second.
func (h *handle) Overwrite(ctx context.Context, supersede bool, attributes uint32) (vfs.Entry, error) {
	if h.folder {
		return vfs.Entry{}, vfs.ErrIsFolder
	}
	first, err := h.through(ctx)
	if err != nil {
		return vfs.Entry{}, err
	}
	path, err := h.fs.Path(ctx, h.id)
	if err != nil {
		return vfs.Entry{}, err
	}
	o := proto.CloneOf(h.reopen)
	o.Path, o.Attributes = path, attributes
	o.Disposition = flarefsv1.Disposition_DISPOSITION_OVERWRITE
	if supersede {
		o.Disposition = flarefsv1.Disposition_DISPOSITION_SUPERSEDE
	}
	r, err := h.fs.open(ctx, o)
	if err != nil {
		return vfs.Entry{}, fmt.Errorf("overwriting %s: %w", tracing.Quote(strings.Join(path, `\`)), err)
	}
	e := meta.EntryOf(r.GetEntry())
	if e.ID != h.id {
		h.fs.releaseQuietly(ctx, r.GetHandle())
		return vfs.Entry{}, fmt.Errorf("overwriting %s: another file has its name: %w", tracing.Quote(strings.Join(path, `\`)), fs.ErrNotExist)
	}
	h.fs.Updated(e)
	h.fs.extents.Apply([]*flarefsv1.Change{{Id: e.ID, Kind: flarefsv1.ChangeKind_CHANGE_KIND_CONTENT}})
	// Another Session may have saved the file since it was opened here, as
	// after a reconnect. Opens of a version from before the one overwritten
	// keep theirs, as in Open, and this one goes on to the current one.
	c, _ := h.fs.work.AcquireAt(h.id, e.Generation-1)
	h.mu.Lock()
	old := h.copy
	h.copy = c
	h.mu.Unlock()
	h.fs.work.Release(old)
	if c.HasContent() {
		c.Discard()
	}
	h.fs.dropped(h.id)

	h.fs.advanced(h.id, e.Generation, true, c)
	h.mu.Lock()
	swapped := h.reg.state == registered && h.reg.handle == first
	if swapped {
		h.reg.handle = r.GetHandle()
	}
	// The content is replaced whole, so nothing of an earlier Generation
	// is left to mix with, unless another Session has changed it since.
	h.gen, h.created, h.content = e.Generation, true, nil
	h.stale = h.foreign > e.Generation
	h.mu.Unlock()
	if swapped {
		h.fs.releaseQuietly(ctx, first)
	} else {
		// A reconnect is registering the Handle again meanwhile, and
		// registers its own.
		h.fs.releaseQuietly(ctx, r.GetHandle())
	}
	return h.fs.overlay(e), nil
}

// through returns the Handle to make a call through, waiting while a
// reconnect registers it again.
func (h *handle) through(ctx context.Context) (uint64, error) {
	handle, err := h.registered(ctx)
	if errors.Is(err, errLost) {
		return 0, &session.RefusalError{Code: flarefsv1.Code_CODE_NO_HANDLE, Detail: err.Error()}
	}
	if err != nil {
		return 0, err
	}
	if handle == 0 {
		return 0, &session.RefusalError{Code: flarefsv1.Code_CODE_ACCESS_DENIED, Detail: "the open has no Handle: it asked for no delete access"}
	}
	return handle, nil
}

// Cleanup implements vfs.Handle.
func (h *handle) Cleanup(ctx context.Context, del bool) error {
	h.cleaning.Store(true)
	if del {
		return h.cleanupDelete(ctx)
	}
	if err := h.Flush(ctx); err != nil && !h.savedElsewhere(err) {
		return err
	}
	// Another Session may have marked the file, so this release removed
	// it; the server says nothing to this Session when it does. A save
	// that went to a Conflicted copy left nothing to commit, and WinFsp
	// can't report it at Cleanup, so it's only logged, as the Commit did:
	// an error here would make Close commit again through the Handle
	// released here.
	h.releaseAtCleanup(ctx, func() { h.fs.StaleIfDeletePending(h.id) })
	return nil
}

// openToSave opens the file again after Cleanup released its Handle, to
// commit what was written since: a view of a mapped file outlives the
// close (ADR 0047). The Handle is the open's own until it's released again,
// so a reconnect meanwhile registers it like any other, on the terms it was
// opened with here. If the server
// refuses the open, or the file has gone from its path, the Handle is lost,
// so the changes go to a Conflicted copy. Any other error is returned, and
// leaves the changes in the Working copy.
//
// The open asks only to write, and shares everything, whatever the first
// one asked for: only another Session that has the file open for writing,
// or denies writing, stands in its way (ADR 0043).
func (h *handle) openToSave(ctx context.Context) error {
	opened := h.fs.beginOpen()
	defer h.fs.endOpen()
	reopen := &flarefsv1.Open{
		Disposition: flarefsv1.Disposition_DISPOSITION_OPEN, Want: flarefsv1.Want_WANT_FILE,
		Access: &flarefsv1.Access{Write: true}, Share: protoAccess(vfs.ShareAll),
	}
	path, err := h.fs.Path(ctx, h.id)
	var r *flarefsv1.OpenResult
	if err == nil {
		o := proto.CloneOf(reopen)
		o.Path = path
		r, err = h.fs.open(ctx, o)
	}
	if err == nil && meta.EntryOf(r.GetEntry()).ID != h.id {
		h.fs.releaseQuietly(ctx, r.GetHandle())
		err = fmt.Errorf("another file has its name: %w", fs.ErrNotExist)
	}
	if err != nil && code(err) == flarefsv1.Code_CODE_UNSPECIFIED && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("opening file %d again to save writes made after its close: %w", h.id, err)
	}
	h.mu.Lock()
	h.cleaned = false
	h.reopen = reopen
	h.reg = registration{handle: r.GetHandle()}
	if err != nil {
		h.reg.state = lost
	}
	h.mu.Unlock()
	if err == nil {
		h.fs.addHandle(h, opened)
		return nil
	}
	h.fs.log.ErrorContext(ctx, "can't open a file again to save writes made after its close: they go to a Conflicted copy",
		tracing.LogPath("file", path), slog.Any("err", err))
	if code(err) == flarefsv1.Code_CODE_SHARING_VIOLATION {
		h.fs.logHolders(ctx, h.id, path)
	}
	return nil
}

// savedElsewhere reports whether err is a Flush's that saved every change
// to a Conflicted copy, leaving nothing for the Handle to commit (#434).
func (h *handle) savedElsewhere(err error) bool {
	if !errors.Is(err, vfs.ErrChangedElsewhere) {
		return false
	}
	v, ok := h.copy.View()
	return !ok || !v.Dirty
}

// cleanupDelete deletes the file or folder: it's marked Delete pending, if
// it isn't already, and the server removes it once no Session has a Handle
// on it. What this machine wrote to it is dropped, unless it wasn't deleted
// because the Volume was rolled back: then it's still to be recovered.
func (h *handle) cleanupDelete(ctx context.Context) error {
	var markErr error
	e, err := h.fs.Cache.GetInfo(ctx, h.id)
	switch {
	case err == nil && !e.DeletePending:
		_, markErr = h.SetDelete(ctx, true)
	case err != nil && !errors.Is(err, fs.ErrNotExist):
		markErr = err
	}
	if err == nil {
		// Opens of a version from before the one deleted keep theirs.
		h.fs.work.Renew(h.id, e.Generation)
	}
	if h.copy != nil && h.copy.HasContent() && h.fs.work.Current(h.id) == h.copy && !errors.Is(markErr, vfs.ErrRolledBack) {
		h.copy.Discard()
	}
	h.fs.dropped(h.id)
	// The server says nothing to this Session when it removes the file.
	h.releaseAtCleanup(ctx, func() { h.fs.Stale(h.id) })
	return markErr
}

// releaseAtCleanup releases the Handle, so other Sessions can open the
// file at once, rather than at Close, without waiting for the reply (see
// FS.releaseLater). A Handle being registered again is released by the
// round registering it. stale drops what the release may have made stale
// in the cache: it's called once the Release is sent, so this Session's
// next lookup reaches the server after the Release, and again once it's
// answered.
func (h *handle) releaseAtCleanup(ctx context.Context, stale func()) {
	h.mu.Lock()
	h.cleaned = true
	reg := h.reg
	if reg.state == registered {
		h.reg.handle = 0
	}
	h.mu.Unlock()
	h.fs.dropHandle(h)
	if reg.state == registered && reg.handle != 0 {
		h.fs.releaseLater(ctx, h.id, reg.handle, stale)
	}
	stale()
}
