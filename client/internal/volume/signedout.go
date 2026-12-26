package volume

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/andrewheberle/flarefs/client/internal/data"
	flarefsv1 "github.com/andrewheberle/flarefs/client/internal/gen/flarefs/v1"
	"github.com/andrewheberle/flarefs/client/internal/session"
	"github.com/andrewheberle/flarefs/client/internal/tracing"
	"github.com/andrewheberle/flarefs/client/internal/vfs"
	"github.com/andrewheberle/flarefs/client/internal/work"
)

// signIn is whether the mount's sign-in lasts. Once it ends, the mount is
// Signed out (ADR 0044): every call fails with vfs.ErrSignedOut, those under
// way included, until SignIn. Two exceptions keep the mount itself usable:
// the root's attributes are answered, so a drive can still be mapped, and so
// is the Volume's size and free space, as last known.
type signIn struct {
	out atomic.Bool
	// ended counts the times the sign-in has ended, so a call finds out that
	// it did meanwhile, even if there's another by the time it fails.
	ended atomic.Uint64

	// mu guards the changes to the above, and unsaved.
	mu sync.Mutex
	// unsaved are the saves that failed because of it, by Working copy, for
	// saveUnsaved. A failure noted again has a new value.
	unsaved map[*work.Copy]*unsavedCopy
	// dropper has the kernel forget what it has cached, or is nil.
	dropper vfs.ContentDropper
	// saving is held by saveUnsaved, so two don't save the same one.
	saving sync.Mutex
	// since is when the Volume was mounted, for a root the cache lacks.
	since time.Time
}

// unsavedCopy is a Working copy whose save failed while Signed out.
type unsavedCopy struct {
	e *era
	// id is the server's, and path where the file was, if that's known.
	id   uint64
	path []string
}

// SignOut makes every call fail with vfs.ErrSignedOut until SignIn, and has
// the kernel forget the content it has cached of open files, which it would
// go on answering reads from. It doesn't block.
func (v *Volume) SignOut() {
	v.signIn.mu.Lock()
	defer v.signIn.mu.Unlock()
	// In this order, for begin: once ended counts it, out is set.
	v.signIn.out.Store(true)
	v.signIn.ended.Add(1)
	if v.signIn.dropper != nil {
		v.signIn.dropper.DropContent()
	}
}

// SignedOut reports whether the mount is Signed out.
func (v *Volume) SignedOut() bool { return v.signIn.out.Load() }

// SignOuts counts the calls to SignOut, for SignIn. It waits for one under
// way.
func (v *Volume) SignOuts() uint64 {
	v.signIn.mu.Lock()
	defer v.signIn.mu.Unlock()
	return v.signIn.ended.Load()
}

// SignIn lets calls through again, once the Session for a new sign-in is
// open and Reconnected has been called for it, and saves in the background
// what couldn't be saved while Signed out. signOuts is what SignOuts was
// before that sign-in was used: if it has ended since too, the mount stays
// Signed out, and SignIn returns false.
func (v *Volume) SignIn(signOuts uint64) bool {
	v.signIn.mu.Lock()
	defer v.signIn.mu.Unlock()
	if v.signIn.ended.Load() != signOuts {
		return false
	}
	v.signIn.out.Store(false)
	if len(v.signIn.unsaved) > 0 {
		v.wg.Go(v.saveUnsaved)
	}
	return true
}

// signedIn returns nil unless the mount is Signed out. If it is, it asks
// whether there's a new sign-in first, waiting for the answer.
func (v *Volume) signedIn(ctx context.Context) error {
	if !v.SignedOut() {
		return nil
	}
	if v.opts.CheckSignIn != nil {
		v.opts.CheckSignIn(ctx, true)
	}
	if !v.SignedOut() {
		return nil
	}
	return vfs.ErrSignedOut
}

// op is one call on the Volume, in the era it began in.
type op struct {
	*era
	v *Volume
	// ended is signIn.ended as it began.
	ended uint64
}

// newOp returns a call on e that begins now, whether or not the mount is
// Signed out.
func (v *Volume) newOp(e *era) op { return op{era: e, v: v, ended: v.signIn.ended.Load()} }

// begin starts a call on e, or refuses it if the mount is Signed out.
func (v *Volume) begin(ctx context.Context, e *era) (op, error) {
	// Before asking whether it's signed in, so a sign-in that ends in between
	// is one that ended during the call.
	o := v.newOp(e)
	if err := v.signedIn(ctx); err != nil {
		return op{}, err
	}
	return o, nil
}

// failed returns err, or why it is if that's a Rollback or the sign-in's end
// meanwhile. What the server or the file itself refused stays as it is.
func (o op) failed(err error) error { return o.signedOut(o.era.failed(err)) }

// signedOut is failed for the sign-in's end alone.
func (o op) signedOut(err error) error {
	var r *session.RefusalError
	if err == nil || o.v.signIn.ended.Load() == o.ended || errors.Is(err, vfs.ErrRolledBack) ||
		errors.Is(err, vfs.ErrChangedElsewhere) || errors.As(err, &r) {
		return err
	}
	// Alone, as what err wraps, such as a lost connection, would be taken
	// for the reason.
	return fmt.Errorf("%w (%v)", vfs.ErrSignedOut, err)
}

// over returns vfs.ErrSignedOut if the sign-in has ended since the call
// began, even if it succeeded, for a read, whose content is then not to be
// given out.
func (o op) over() error {
	if o.v.signIn.ended.Load() == o.ended {
		return nil
	}
	return fmt.Errorf("%w: during a read", vfs.ErrSignedOut)
}

// signedOutRoot returns the root's entry while the mount is Signed out: as
// last cached, or without what isn't known. ok is false if the mount isn't
// Signed out. It starts a look for a new sign-in, without waiting for it, as
// the WinFsp network provider gives a new mount only so long to answer for
// its root (ADR 0032).
func (v *Volume) signedOutRoot(ctx context.Context) (_ vfs.Entry, ok bool) {
	if !v.SignedOut() {
		return vfs.Entry{}, false
	}
	if v.opts.CheckSignIn != nil {
		v.opts.CheckSignIn(ctx, false)
	}
	if e, ok := v.cur.Load().fs.Cached(nil); ok {
		return e, true
	}
	t := v.signIn.since
	return vfs.Entry{ID: vfs.RootID, Folder: true, Created: t, Written: t, Changed: t}, true
}

// rootInfo returns the root's entry from get, or as signedOutRoot gives it if
// the mount is Signed out, or is once get fails.
func (v *Volume) rootInfo(ctx context.Context, get func() (vfs.Entry, error)) (vfs.Entry, error) {
	if e, ok := v.signedOutRoot(ctx); ok {
		return e, nil
	}
	e, err := get()
	if errors.Is(err, vfs.ErrSignedOut) {
		if e, ok := v.signedOutRoot(ctx); ok {
			return e, nil
		}
	}
	return e, err
}

// openSignedOutRoot answers req, an open of the root while the mount is
// Signed out, with no Handle registered and no call. The open does nothing
// but give the root's attributes until the mount is signed in again.
func (v *Volume) openSignedOutRoot(ctx context.Context, req vfs.OpenRequest) (_ vfs.Entry, _ vfs.Handle, ok bool, err error) {
	root, ok := v.signedOutRoot(ctx)
	if !ok {
		return vfs.Entry{}, nil, false, nil
	}
	if req.Disposition != vfs.DispositionOpen && req.Disposition != vfs.DispositionOpenIf {
		return vfs.Entry{}, nil, true, vfs.ErrSignedOut
	}
	if err := check(root, req.Want); err != nil {
		return vfs.Entry{}, nil, true, fmt.Errorf("opening the root: %w", err)
	}
	e := v.cur.Load()
	o := &flarefsv1.Open{Disposition: dispositions[req.Disposition], Want: wants[req.Want], Access: protoAccess(req.Access), Share: protoAccess(req.Share)}
	h := e.fs.newHandle(ctx, root, 0, false, o, 0, keptShareMode(req))
	return root, &openedHandle{opened: opened{v: v, e: e, f: h}, h: h}, true, nil
}

// saveFailed notes that h's changes couldn't be saved, if err says that's
// because the mount is Signed out, for saveUnsaved. It returns err.
func (v *Volume) saveFailed(ctx context.Context, e *era, h *handle, err error) error {
	if errors.Is(err, vfs.ErrSignedOut) && h.unsaved() {
		v.keepUnsaved(ctx, e, h.id, h.copy)
	}
	return err
}

// keepUnsaved notes that c, the Working copy of e's file id, couldn't be
// saved while the mount is Signed out.
func (v *Volume) keepUnsaved(ctx context.Context, e *era, id uint64, c *work.Copy) {
	// Looked up first, as it can need a call, which fails at once here.
	path, err := e.fs.Path(ctx, id)
	if err != nil {
		path = c.State().Path
	}
	v.signIn.mu.Lock()
	defer v.signIn.mu.Unlock()
	if _, ok := v.signIn.unsaved[c]; !ok {
		v.log.WarnContext(ctx, "signed out: can't save this machine's changes to the file, which are kept until the mount is signed in again or the next start",
			slog.Uint64("id", id), tracing.LogPath("file", path))
	}
	if v.signIn.unsaved == nil {
		v.signIn.unsaved = map[*work.Copy]*unsavedCopy{}
	}
	v.signIn.unsaved[c] = &unsavedCopy{e: e, id: id, path: path}
	if !v.SignedOut() && v.ctx.Err() == nil {
		// Signed in again before this save failed.
		v.wg.Go(v.saveUnsaved)
	}
}

// saveUnsaved saves what couldn't be saved while the mount was Signed out,
// now that it's signed in again. If the connection drops, it tries again. If
// the sign-in ends again, what's left waits for the next, and what fails for
// any other reason stays on this machine, for its next save or the next
// start.
func (v *Volume) saveUnsaved() {
	v.signIn.saving.Lock()
	defer v.signIn.saving.Unlock()
	for {
		v.signIn.mu.Lock()
		left := make(map[*work.Copy]*unsavedCopy, len(v.signIn.unsaved))
		for c, u := range v.signIn.unsaved {
			left[c] = u
		}
		v.signIn.mu.Unlock()
		again := false
		for c, u := range left {
			o := v.newOp(u.e)
			if v.SignedOut() {
				return
			}
			err := o.failed(u.save(v.ctx, c))
			switch {
			case v.ctx.Err() != nil || errors.Is(err, vfs.ErrSignedOut):
				return
			case disconnected(err) || errors.Is(err, session.ErrNoReply) || errors.Is(err, data.ErrTransferFailed):
				again = true
				continue
			case err == nil, errors.Is(err, vfs.ErrChangedElsewhere), errors.Is(err, vfs.ErrNoSpace), errors.Is(err, vfs.ErrRolledBack):
				// Saved, or if not, logged, or being recovered.
			default:
				v.log.ErrorContext(v.ctx, "can't save changes made to a file before the mount was signed out: they're kept on this machine, for its next save or the next start",
					tracing.LogPath("file", u.path), slog.Any("err", err))
			}
			v.signIn.mu.Lock()
			if v.signIn.unsaved[c] == u { // and not noted again meanwhile
				delete(v.signIn.unsaved, c)
			}
			v.signIn.mu.Unlock()
		}
		if !again {
			return
		}
		select {
		case <-v.ctx.Done():
			return
		case <-time.After(recoverRetry):
		}
	}
}

// save commits c, if it still has unsaved changes: through an open that
// shares it, or else one of its own. If the file can't be opened for
// writing, or another version of it has been opened here since, the changes
// go to a Conflicted copy.
func (u unsavedCopy) save(ctx context.Context, c *work.Copy) error {
	f := u.e.fs
	if !f.work.Hold(c) {
		return nil // saved, dropped, or its era is over
	}
	defer f.work.Release(c)
	unsaved := func() bool { return !c.Abandoned() && c.State().Dirty }
	var err error
	// An open can close as its Handle is used here, which releases that.
	for range 3 {
		if !unsaved() {
			return nil
		}
		if h := f.writerOf(u.id, c); h != nil {
			err = h.Flush(ctx)
		} else {
			err = u.saveClosed(ctx, c)
		}
		if code(err) != flarefsv1.Code_CODE_NO_HANDLE {
			break
		}
	}
	return err
}

// writerOf returns an open for writing here of the file id that shares c,
// or nil.
func (f *FS) writerOf(id uint64, c *work.Copy) *handle {
	f.hmu.Lock()
	hs := slices.Clone(f.handles[id])
	f.hmu.Unlock()
	for _, h := range hs {
		h.mu.Lock()
		ok := h.writable && !h.closed && h.copy == c
		h.mu.Unlock()
		if ok {
			return h
		}
	}
	return nil
}

// saveClosed is save for a file no open here has.
func (u unsavedCopy) saveClosed(ctx context.Context, c *work.Copy) error {
	f := u.e.fs
	if _, err := f.Cache.GetInfo(ctx, u.id); errors.Is(err, fs.ErrNotExist) && len(u.path) > 0 {
		// The cache may have let go of it meanwhile: this lists its folder.
		if _, err := f.Cache.Resolve(ctx, u.path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	var refused error
	if f.work.Current(u.id) == c {
		h, err := f.OpenWrite(ctx, u.id, false)
		switch {
		case err == nil && h.(*handle).copy == c:
			err := h.Flush(ctx)
			_ = h.Close()
			return err
		case err == nil:
			_ = h.Close()
		case code(err) == flarefsv1.Code_CODE_UNSPECIFIED && !errors.Is(err, fs.ErrNotExist) && !errors.Is(err, vfs.ErrDeletePending):
			return err
		}
		refused = err
	}
	if refused != nil {
		f.log.InfoContext(ctx, "can't open a file to save the changes made before the mount was signed out: they go to a Conflicted copy",
			tracing.LogPath("file", u.path), slog.Any("err", refused))
	}
	_, err := f.commit(ctx, c, u.id, 0, true)
	if errors.Is(err, errConflicted) {
		return fmt.Errorf("%w: %w", vfs.ErrChangedElsewhere, err)
	}
	return err
}
