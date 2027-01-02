package volume

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"strings"
	"sync/atomic"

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
	return f.current(func() (vfs.Entry, error) { return f.Cache.Resolve(ctx, path) })
}

// Open implements vfs.Classic. An open that only finds what's there, and
// that the server wouldn't register a Handle for, is answered from the
// cache with no call (ADR 0006), and so is one that only finds a folder
// and asks for no delete access (opensFolder), and one that only reads and
// clashes with this Session's own opens (clashesWithOwn). The rest are one
// Open call by path (ADR 0010). The server's Sharing violation drops the
// cached listing of the folder, since another Session is working in it:
// Office's next lookup of the owner file then finds who has the document
// open.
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
	if skips := skipsServer(req); skips || f.opensFolder(req) {
		e, err := f.Resolve(ctx, req.Path)
		missing := errors.Is(err, fs.ErrNotExist) && !errors.Is(err, vfs.ErrPathNotFound)
		switch {
		case err == nil && !skips && !e.Folder:
			// A push replaced the folder with a file meanwhile: only the
			// server can answer an open of that.
		case err == nil:
			if err := check(e, req.Want); err != nil {
				return vfs.Entry{}, nil, fmt.Errorf("opening %s: %w", tracing.Quote(strings.Join(req.Path, `\`)), err)
			}
			h := f.newHandle(ctx, e, 0, false, o, 0, keptShareMode(req))
			h.path = req.Path
			return e, h, nil
		case missing && req.Disposition == vfs.DispositionOpenIf, !skips:
			// The server creates it, or answers what the cache no longer
			// holds.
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
	// Overwritten or superseded, rather than made.
	replaced := func(e vfs.Entry, r *flarefsv1.OpenResult) bool {
		return !r.GetCreated() && !e.Folder && replaces(req.Disposition)
	}
	var known uint64
	if e, ok := f.Cached(req.Path); ok {
		known = e.ID
	}
	r, err := f.openContent(ctx, o, known, func(e vfs.Entry, r *flarefsv1.OpenResult) {
		f.Created(e)
		if replaced(e, r) {
			// The content cached is gone.
			f.extents.Apply([]*flarefsv1.Change{{Id: e.ID, Kind: flarefsv1.ChangeKind_CHANGE_KIND_CONTENT}})
		}
	})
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
	empty := r.GetCreated()
	if replaced(e, r) {
		// Any content this machine was writing to it is gone too, as on a
		// local disk. Opens of a version from before the one overwritten
		// keep theirs, and what they haven't saved. Another open mustn't run
		// between the caches having the new Generation and this: see
		// handle.overwriteThere.
		empty = true
		f.work.Leave(e.ID, e.Generation-1)
		c, _ := f.work.AcquireAt(e.ID, e.Generation-1)
		c.Overwritten(e.Generation)
		f.saved(e.ID, e.Generation, 0, f.growthOf(e.ID))
		// This Session's own change: its other opens of the file go on.
		f.advanced(e.ID, e.Generation, true, c)
		f.work.Release(c)
	}
	h := f.newHandle(ctx, e, r.GetHandle(), empty, o, opened, keptShareMode(req))
	h.path = req.Path
	return f.withWorkingCopy(e), h, nil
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

// opensFolder reports whether an open only finds a folder the cache
// holds, without asking for delete access, so it's answered from the cache
// with no Handle registered, whatever else it asks for and shares (ADR
// 0006). A folder has no content, and renames and deletes of names in it
// go by their own calls, which the server never checks against the
// folder's Handles; renaming or deleting the folder itself needs delete
// access. Windows opens a rename's target folder to add a file, and Go's
// os.ReadDir lists one without sharing delete.
func (f *FS) opensFolder(req vfs.OpenRequest) bool {
	if req.Access.Delete || (req.Disposition != vfs.DispositionOpen && req.Disposition != vfs.DispositionOpenIf) {
		return false
	}
	e, ok := f.Cached(req.Path)
	return ok && e.Folder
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
	reply, err := h.fs.callRecording(ctx, &flarefsv1.ClientMessage{Call: &flarefsv1.ClientMessage_SetDelete{SetDelete: &flarefsv1.SetDelete{
		Id: h.id, Handle: handle, DeletePending: pending,
	}}}, func(reply *flarefsv1.Reply) {
		if r := reply.GetSetDelete(); r != nil {
			h.fs.Updated(meta.EntryOf(r))
			if r.GetDeletePending() && reply.GetSoleHolder() {
				h.fs.markSoleHolder(h.id)
			} else {
				h.fs.forgetSoleHolder(h.id)
			}
		}
	})
	if err != nil {
		return vfs.Entry{}, fmt.Errorf("marking %d Delete pending (%t): %w", h.id, pending, err)
	}
	r := reply.GetSetDelete()
	if r == nil {
		return vfs.Entry{}, errors.New("the server answered SetDelete with something else")
	}
	return h.fs.withWorkingCopy(meta.EntryOf(r)), nil
}

// Rename implements vfs.Handle.
func (h *handle) Rename(ctx context.Context, to []string, replace bool) (vfs.Entry, error) {
	handle, err := h.through(ctx)
	if err != nil {
		return vfs.Entry{}, err
	}
	var dropped atomic.Bool
	defer func() {
		if dropped.Load() {
			h.fs.logDropped(ctx, to)
		}
	}()
	reply, err := h.fs.callRecording(ctx, &flarefsv1.ClientMessage{Call: &flarefsv1.ClientMessage_Rename{Rename: &flarefsv1.Rename{
		Id: h.id, Handle: handle, To: to, Replace: replace,
	}}}, func(reply *flarefsv1.Reply) {
		if r := reply.GetRename(); r != nil {
			h.fs.Renamed(meta.EntryOf(r))
			// Before anything else hears that the name is another file's, or a
			// save under way could make a Conflicted copy. abandon does the
			// rest, which can block, and so can the log.
			dropped.Store(h.fs.work.MarkGone(reply.GetRemoved()))
		}
	})
	if err != nil {
		return vfs.Entry{}, fmt.Errorf("renaming %d to %s: %w", h.id, tracing.Quote(strings.Join(to, `\`)), err)
	}
	r := reply.GetRename()
	if r == nil {
		return vfs.Entry{}, errors.New("the server answered Rename with something else")
	}
	e := meta.EntryOf(r)
	h.mu.Lock()
	h.path = to
	h.mu.Unlock()
	if h.copy != nil && h.copy.HasContent() {
		// For a Recovered copy, if it comes to that.
		_ = h.copy.SetPath(to)
	}
	h.fs.abandon(ctx, reply.GetRemoved())
	return h.fs.withWorkingCopy(e), nil
}

// settableAttributes are the Windows attributes a client can set, as
// SETTABLE_ATTRIBUTES in the server's volume.ts has them, and archive is
// FILE_ATTRIBUTE_ARCHIVE, which the server sets with every Commit.
const (
	settableAttributes = 0x1 | 0x2 | 0x4 | archive | 0x100 | 0x2000
	archive            = 0x20
)

// Overwrite implements vfs.Handle. It empties the Working copy, with no call,
// and the Commit at Cleanup takes that to the server with the attributes
// (overwriteHere). Where it can't, it overwrites the file on the server.
func (h *handle) Overwrite(ctx context.Context, supersede bool, attributes uint32) (vfs.Entry, error) {
	if h.folder {
		return vfs.Entry{}, vfs.ErrIsFolder
	}
	// It waits while a reconnect registers the Handle again, which finds out
	// whether another Session has changed the file.
	first, err := h.through(ctx)
	if err != nil {
		return vfs.Entry{}, err
	}
	// This one's replace any that an earlier overwrite left.
	earlier := h.fs.unconfirmed.take(h.id)
	e, ok, err := h.overwriteHere(ctx, attributes)
	if !ok && err == nil {
		e, err = h.overwriteThere(ctx, first, supersede, attributes)
	}
	if err != nil && earlier != nil {
		h.fs.unconfirmed.keep(h.id, earlier)
	}
	return e, err
}

// overwriteHere empties the Working copy and marks it dirty, holding the
// attributes for the Commit, as truncating a file to open it does on Linux
// (ADR 0010). The open keeps its Handle, which no other Session can write
// the file beside (ADR 0043), so other Sessions read what the file had until
// the Commit. A Commit under way for another open here goes on, and this
// comes after it.
//
// It reports false, having changed nothing, if the overwrite has to be made
// on the server: the server doesn't apply a Commit's attributes, the open
// can't write, as one that supersedes the file with only delete access can't,
// or another Session has changed the file since the open, so that a Commit
// would go to a Conflicted copy.
func (h *handle) overwriteHere(ctx context.Context, attributes uint32) (_ vfs.Entry, ok bool, err error) {
	if !h.writable || !h.fs.takesAttributes() || h.isStale() || h.older() || h.copy.Abandoned() {
		return vfs.Entry{}, false, nil
	}
	e, err := h.fs.Cache.GetInfo(ctx, h.id)
	if err != nil {
		return vfs.Entry{}, false, err
	}
	if e.Generation > h.copy.Generation() {
		return vfs.Entry{}, false, nil
	}
	if err := h.fill(ctx, true); err != nil {
		return vfs.Entry{}, false, err
	}
	done, err := h.reserve(ctx, 0)
	if err != nil {
		return vfs.Entry{}, false, err
	}
	defer done()
	if err := h.copy.Overwrite(ctx, attributes&settableAttributes|archive, e.Attributes); err != nil {
		return vfs.Entry{}, false, err
	}
	h.mu.Lock()
	h.content = nil
	h.mu.Unlock()
	return h.fs.withWorkingCopy(e), true, nil
}

// overwriteThere opens the file again, overwriting it, with the open's own
// access and Share mode, and releases first, its Handle, for the second,
// without waiting for the reply.
//
// The caches have the new Generation before the Working copy goes on to it
// here, where a save has them the other way round (commitCall). An open made
// in between could get a Working copy of its own, and what was written through
// it would then be dropped, with no error. Only WinFsp prevents that: it holds
// a lock during an overwrite that keeps every other open on the mount out
// (src/dll/fsop.c). So don't let opens run during an overwrite without closing
// that gap first (#685).
func (h *handle) overwriteThere(ctx context.Context, first uint64, supersede bool, attributes uint32) (vfs.Entry, error) {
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
	r, err := h.fs.open(ctx, o, func(e vfs.Entry, _ *flarefsv1.OpenResult) {
		if e.ID != h.id {
			return // another file's, which is refused below
		}
		h.fs.Updated(e)
		h.fs.extents.Apply([]*flarefsv1.Change{{Id: e.ID, Kind: flarefsv1.ChangeKind_CHANGE_KIND_CONTENT}})
	})
	if err != nil {
		return vfs.Entry{}, fmt.Errorf("overwriting %s: %w", tracing.Quote(strings.Join(path, `\`)), err)
	}
	e := meta.EntryOf(r.GetEntry())
	if e.ID != h.id {
		h.fs.releaseQuietly(ctx, r.GetHandle())
		return vfs.Entry{}, fmt.Errorf("overwriting %s: another file has its name: %w", tracing.Quote(strings.Join(path, `\`)), fs.ErrNotExist)
	}
	// Another Session may have saved the file since it was opened here, as
	// after a reconnect. Opens of a version from before the one overwritten
	// keep theirs, as in Open, and this one goes on to the current one.
	h.fs.work.Leave(h.id, e.Generation-1)
	c, _ := h.fs.work.AcquireAt(h.id, e.Generation-1)
	h.mu.Lock()
	old := h.copy
	h.copy = c
	h.mu.Unlock()
	h.fs.work.Release(old)
	c.Overwritten(e.Generation)
	h.fs.saved(h.id, e.Generation, 0, h.fs.growthOf(h.id))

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
		// Without waiting for the reply, which would add a round trip to
		// the overwrite (#511).
		h.fs.releaseLater(ctx, h.id, first, nil)
	} else {
		// A reconnect is registering the Handle again meanwhile, and
		// registers its own.
		h.fs.releaseQuietly(ctx, r.GetHandle())
	}
	return h.fs.withWorkingCopy(e), nil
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

// Keep implements vfs.Handle.
func (h *handle) Keep() { h.closing() }

// Cleanup implements vfs.Handle.
func (h *handle) Cleanup(ctx context.Context, del bool) error {
	h.closing()
	if del {
		h.cleanupDelete(ctx)
		return nil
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
		r, err = h.fs.open(ctx, o, nil)
	}
	if err == nil && meta.EntryOf(r.GetEntry()).ID != h.id {
		h.fs.releaseQuietly(ctx, r.GetHandle())
		err = fmt.Errorf("another file has its name: %w", fs.ErrNotExist)
	}
	if err != nil && !refusedOpen(err) {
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

// cleanupDelete lets go of a file or folder that's Delete pending, which the
// server removes once no Session has a Handle on it, or that has gone
// already. What this machine wrote to it is dropped, though another Session
// that has it open could still call the delete off (ADR 0007). Opens of a
// version from before the one deleted keep theirs.
func (h *handle) cleanupDelete(ctx context.Context) {
	dropped := false
	if h.copy != nil && h.copy.HasContent() && h.fs.work.Current(h.id) == h.copy {
		// Asked only when there's content to drop: the first open here to be
		// cleaned up settles it for the rest, and leaves the file's entry
		// stale, so that asking again would call the server.
		if e, err := h.fs.Cache.GetInfo(ctx, h.id); err == nil {
			h.fs.work.Renew(h.id, e.Generation)
		}
		if h.fs.work.Current(h.id) == h.copy {
			dropped = h.copy.Discard()
		}
	}
	// Nor is what was written to an earlier version saved.
	older, err := h.fs.work.AbandonOlder(ctx, h.id)
	h.fs.noteAbandoned(ctx, h.id, err)
	if dropped || older {
		path, err := h.fs.cachedPath(ctx, h.id)
		if err != nil {
			h.mu.Lock()
			path = h.path
			h.mu.Unlock()
		}
		h.fs.logDropped(ctx, path)
	}
	h.fs.dropped(h.id)
	// The server says nothing to this Session when it removes the file.
	h.releaseDeleted(ctx)
}

// releaseAtCleanup releases the Handle, so other Sessions can open the
// file at once, rather than at Close, without waiting for the reply (see
// FS.releaseLater). A Handle being registered again is released by the
// round registering it. stale drops what the release may have made stale
// in the cache: it's called once the Release is sent, so this Session's
// next lookup reaches the server after the Release, and again once it's
// answered.
func (h *handle) releaseAtCleanup(ctx context.Context, stale func()) {
	reg, _ := h.letGo()
	if reg.state == registered && reg.handle != 0 {
		h.fs.releaseLater(ctx, h.id, reg.handle, stale)
	}
	stale()
}

// releaseDeleted is releaseAtCleanup for a file or folder that's Delete
// pending. If no other Session has a Handle on it, nor can get one while
// it's marked, and this is the last handle to it here, the server removes
// it at this Release. It's then dropped from the cache by its ID as the
// Release is sent, so a lookup of its name or another in its folder makes
// no call (#509). If the reply doesn't come, the Release may not have
// reached the server, or the reconnect may not have resumed the Session,
// whose Handle then stays for its grace (ADR 0040), so the folder's listing
// is asked for again. Otherwise only its entry is.
func (h *handle) releaseDeleted(ctx context.Context) {
	stale := func() { h.fs.Stale(h.id) }
	reg, removes := h.letGo()
	if reg.state != registered || reg.handle == 0 {
		stale()
		return
	}
	if !removes {
		h.fs.releaseLater(ctx, h.id, reg.handle, stale)
		stale()
		return
	}
	ctx = context.WithoutCancel(ctx)
	wait, err := h.fs.call.Send(ctx, &flarefsv1.ClientMessage{Call: &flarefsv1.ClientMessage_Release{Release: &flarefsv1.Release{Handle: reg.handle}}})
	if err != nil {
		h.fs.logRelease(ctx, h.id, reg.handle, err)
		h.fs.releaseAfterReconnect(ctx, reg.handle, err, stale)
		stale()
		return
	}
	folder, deleted := h.fs.Deleted(h.id)
	go func() {
		_, err := wait(ctx)
		if err == nil {
			return
		}
		relist := func() {
			if deleted {
				h.fs.StaleListing(folder)
			}
		}
		relist()
		h.fs.logRelease(ctx, h.id, reg.handle, err)
		h.fs.releaseAfterReconnect(ctx, reg.handle, err, relist)
	}()
}

// letGo notes that h is cleaned up and forgets it, returning its
// registration as it was, and whether releasing it removes its file
// (FS.dropHandle).
func (h *handle) letGo() (registration, bool) {
	h.mu.Lock()
	h.cleaned = true
	reg := h.reg
	if reg.state == registered {
		h.reg.handle = 0
	}
	h.mu.Unlock()
	return reg, h.fs.dropHandle(h)
}
