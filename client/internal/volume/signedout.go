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

// signIn is whether the server lets the mount in. It's shut out once its
// sign-in ends, Signed out, or the server refuses it for another reason, with
// No access (ADR 0044): every call fails with vfs.ErrSignedOut or
// vfs.ErrNoAccess, those under way included, until SignIn. Once its service
// key is refused, they fail with vfs.ErrKeyRefused for good. A sign-in that
// lapsed, as it expired too long ago and couldn't be renewed, shuts the mount
// out in the same way, with vfs.ErrSignInLapsed, until it's renewed. Two exceptions
// keep the mount itself usable: the root's attributes are answered, so a
// drive can still be mapped, and so is the Volume's size and free space, as
// last known.
type signIn struct {
	// out is why the mount is shut out, or nil while it isn't, and last is
	// why it last was.
	out, last atomic.Pointer[error]
	// ended counts the times the mount was shut out, so a call finds out
	// that it was meanwhile, even if it's let in again by the time it fails.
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

// unsavedCopy is a Working copy whose save failed while the mount was shut
// out.
type unsavedCopy struct {
	e *era
	// id is the server's, and path where the file was, if that's known.
	id   uint64
	path []string
}

// SignOut makes every call fail with vfs.ErrSignedOut until SignIn, and has
// the kernel forget the content it has cached of open files, which it would
// go on answering reads from. It doesn't block.
func (v *Volume) SignOut() { v.shutOut(vfs.ErrSignedOut) }

// LoseAccess is SignOut for a server that refuses the mount for reason, where
// signing in again wouldn't help: calls fail with vfs.ErrNoAccess. It reports
// whether the mount had access, or was Signed out, until now.
func (v *Volume) LoseAccess(reason error) bool {
	// Not wrapped, as a call would then be taken to fail for the reason.
	was := v.shutOut(fmt.Errorf("%w (%v)", vfs.ErrNoAccess, reason))
	return was == nil || errors.Is(*was, vfs.ErrSignedOut) || errors.Is(*was, vfs.ErrSignInLapsed)
}

// RefuseKey is SignOut for a mount whose service key the server refuses:
// calls fail with vfs.ErrKeyRefused, with no look at whether the mount is let
// in again, and nothing called later changes that.
func (v *Volume) RefuseKey() { v.shutOut(vfs.ErrKeyRefused) }

// keyRefused reports whether the mount's service key was refused.
func (v *Volume) keyRefused() bool { return errors.Is(v.shutOutBy(), vfs.ErrKeyRefused) }

// shutOut makes every call fail with err until SignIn, unless the service key
// was refused, and returns what they failed with until now, or nil.
func (v *Volume) shutOut(err error) (was *error) {
	v.signIn.mu.Lock()
	defer v.signIn.mu.Unlock()
	if v.keyRefused() {
		return v.signIn.out.Load()
	}
	return v.shutOutLocked(err)
}

// shutOutLocked makes every call fail with err, and returns what they failed
// with until now, or nil. signIn.mu is held.
func (v *Volume) shutOutLocked(err error) (was *error) {
	// In this order, for begin: once ended counts it, out and last are set.
	v.signIn.last.Store(&err)
	was = v.signIn.out.Swap(&err)
	v.signIn.ended.Add(1)
	if v.signIn.dropper != nil {
		v.signIn.dropper.DropContent()
	}
	return was
}

// ShutOut reports whether the server doesn't let the mount in: it's Signed
// out, has No access or had its service key refused. One whose sign-in lapsed
// is only offline.
func (v *Volume) ShutOut() bool {
	err := v.shutOutBy()
	return err != nil && !errors.Is(err, vfs.ErrSignInLapsed)
}

// SignedOut reports whether the mount is Signed out.
func (v *Volume) SignedOut() bool { return errors.Is(v.shutOutBy(), vfs.ErrSignedOut) }

// NoAccess reports whether the mount has No access.
func (v *Volume) NoAccess() bool { return errors.Is(v.shutOutBy(), vfs.ErrNoAccess) }

// shutOutBy returns what calls fail with while the mount is shut out, or nil.
func (v *Volume) shutOutBy() error {
	if err := v.signIn.out.Load(); err != nil {
		return *err
	}
	return nil
}

// SignOuts counts the times the mount was shut out, for SignIn. It waits
// for one under way.
func (v *Volume) SignOuts() uint64 {
	v.signIn.mu.Lock()
	defer v.signIn.mu.Unlock()
	return v.signIn.ended.Load()
}

// SignIn lets calls through again, once the server has let the mount in with
// a new Session and Reconnected has been called for it, and saves in the
// background what couldn't be saved while it was shut out. signOuts is what
// SignOuts was before that Session was opened: if the mount has been shut out
// since too, or its service key was refused, it stays so, and SignIn returns
// false.
func (v *Volume) SignIn(signOuts uint64) bool {
	v.signIn.mu.Lock()
	defer v.signIn.mu.Unlock()
	if v.signIn.ended.Load() != signOuts || v.keyRefused() {
		return false
	}
	v.letInLocked()
	return true
}

// letInLocked lets calls through again, and saves in the background what
// couldn't be saved meanwhile. signIn.mu is held.
func (v *Volume) letInLocked() {
	v.signIn.out.Store(nil)
	if len(v.signIn.unsaved) > 0 && v.ctx.Err() == nil {
		v.wg.Go(v.saveUnsaved)
	}
}

// letIn returns nil unless the mount is shut out. If it is, it asks whether
// it's let in again first, waiting for the answer. If it isn't, it has a
// sign-in that has expired renewed first, which can shut it out.
func (v *Volume) letIn(ctx context.Context) error {
	if v.ShutOut() {
		v.checkSignIn(ctx, true)
		return v.shutOutBy()
	}
	if v.opts.KeepSignedIn != nil {
		if err := v.opts.KeepSignedIn(ctx); err != nil {
			return fmt.Errorf("renewing the sign-in: %w", err)
		}
	}
	return v.checkLapse()
}

// checkLapse shuts the mount out if its sign-in has lapsed, or lets it in
// again if that's why it was and it has been renewed since. It returns what
// calls fail with then, or nil.
func (v *Volume) checkLapse() error {
	if v.opts.SignInLapsed == nil || v.shutOutBy() == nil && !v.opts.SignInLapsed() {
		return v.shutOutBy()
	}
	v.signIn.mu.Lock()
	defer v.signIn.mu.Unlock()
	// Asked again with the lock held, so a renewal since isn't missed.
	lapsed, was := v.opts.SignInLapsed(), v.shutOutBy()
	switch {
	case lapsed && was == nil:
		v.log.Error("offline: the sign-in expired more than a day ago and couldn't be renewed: the mount stays, and refuses every call until it is")
		v.shutOutLocked(vfs.ErrSignInLapsed)
	case !lapsed && errors.Is(was, vfs.ErrSignInLapsed):
		v.log.Info("the sign-in was renewed: the mount goes on")
		v.letInLocked()
	}
	return v.shutOutBy()
}

// checkSignIn looks whether the mount is let in again, waiting for the answer
// if wait is set. A refused service key never is, and a sign-in that lapsed is
// renewed at the next call that isn't for the root.
func (v *Volume) checkSignIn(ctx context.Context, wait bool) {
	if v.opts.CheckSignIn != nil && v.ShutOut() && !v.keyRefused() {
		v.opts.CheckSignIn(ctx, wait)
	}
}

// op is one call on the Volume, in the era it began in.
type op struct {
	*era
	v *Volume
	// ended is signIn.ended as it began.
	ended uint64
}

// newOp returns a call on e that begins now, whether or not the mount is
// shut out.
func (v *Volume) newOp(e *era) op { return op{era: e, v: v, ended: v.signIn.ended.Load()} }

// begin starts a call on e, or refuses it if the mount is shut out.
func (v *Volume) begin(ctx context.Context, e *era) (op, error) {
	// Before asking whether it's let in, so if it's shut out in between, that
	// was during the call.
	o := v.newOp(e)
	if err := v.letIn(ctx); err != nil {
		return op{}, err
	}
	return o, nil
}

// failed returns err, or why it is if that's a Rollback or the mount being
// shut out meanwhile. What the server or the file itself refused stays as it
// is.
func (o op) failed(err error) error { return o.cutShort(o.era.failed(err)) }

// cutShort is failed for the mount being shut out alone.
func (o op) cutShort(err error) error {
	if err == nil || o.v.signIn.ended.Load() == o.ended || errors.Is(err, vfs.ErrRolledBack) ||
		errors.Is(err, vfs.ErrChangedElsewhere) || refusedCall(err) {
		return err
	}
	// Alone, as what err wraps, such as a lost connection, would be taken
	// for the reason.
	return fmt.Errorf("%w (%v)", *o.v.signIn.last.Load(), err)
}

// refusedCall reports whether err is the server refusing a call, rather than
// the client's protocol version at a reconnect's Hello, which ends the
// Session and fails the calls waiting for it.
func refusedCall(err error) bool {
	c := code(err)
	return c != flarefsv1.Code_CODE_UNSPECIFIED && c != flarefsv1.Code_CODE_UNSUPPORTED_PROTOCOL
}

// refusedOpen reports whether err, from opening a file by its path, is about
// that file, which the server refused or which has gone. Any other may pass,
// so the file can be tried again on the next connection.
func refusedOpen(err error) bool {
	return refusedCall(err) || errors.Is(err, fs.ErrNotExist)
}

// over returns why the mount is shut out if it was since the call began, even
// if the call succeeded, for a read, whose content is then not to be given
// out.
func (o op) over() error {
	if o.v.signIn.ended.Load() == o.ended {
		return nil
	}
	return fmt.Errorf("%w: during a read", *o.v.signIn.last.Load())
}

// shutOutRoot returns the root's entry while the mount is shut out: as last
// cached, or without what isn't known. ok is false if the mount isn't shut
// out. It starts a look at whether it's let in again, without waiting for it,
// as the WinFsp network provider gives a new mount only so long to answer for
// its root (ADR 0032).
func (v *Volume) shutOutRoot(ctx context.Context) (_ vfs.Entry, ok bool) {
	if v.shutOutBy() == nil {
		return vfs.Entry{}, false
	}
	v.checkSignIn(ctx, false)
	if e, ok := v.cur.Load().fs.Cached(nil); ok {
		return e, true
	}
	t := v.signIn.since
	return vfs.Entry{ID: vfs.RootID, Folder: true, Created: t, Written: t, Changed: t}, true
}

// rootInfo returns the root's entry from get, or as shutOutRoot gives it if
// the mount is shut out, or is once get fails.
func (v *Volume) rootInfo(ctx context.Context, get func() (vfs.Entry, error)) (vfs.Entry, error) {
	if e, ok := v.shutOutRoot(ctx); ok {
		return e, nil
	}
	e, err := get()
	if vfs.IsShutOut(err) {
		if e, ok := v.shutOutRoot(ctx); ok {
			return e, nil
		}
	}
	return e, err
}

// openShutOutRoot answers req, an open of the root while the mount is
// shut out, with no Handle registered and no call. The open does nothing but
// give the root's attributes until the mount is let in again.
func (v *Volume) openShutOutRoot(ctx context.Context, req vfs.OpenRequest) (_ vfs.Entry, _ vfs.Handle, ok bool, err error) {
	root, ok := v.shutOutRoot(ctx)
	if !ok {
		return vfs.Entry{}, nil, false, nil
	}
	if req.Disposition != vfs.DispositionOpen && req.Disposition != vfs.DispositionOpenIf {
		err := v.shutOutBy()
		if err == nil {
			return vfs.Entry{}, nil, false, nil // let in again since
		}
		return vfs.Entry{}, nil, true, err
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
// because the mount is shut out, for saveUnsaved. It returns err.
func (v *Volume) saveFailed(ctx context.Context, e *era, h *handle, err error) error {
	if vfs.IsShutOut(err) && h.unsaved() {
		v.keepUnsaved(ctx, e, h.id, h.copy)
	}
	return err
}

// keepUnsaved notes that c, the Working copy of e's file id, couldn't be
// saved while the mount is shut out.
func (v *Volume) keepUnsaved(ctx context.Context, e *era, id uint64, c *work.Copy) {
	// Looked up first, as it can need a call, which fails at once here.
	path, err := e.fs.Path(ctx, id)
	if err != nil {
		path = c.State().Path
	}
	v.signIn.mu.Lock()
	defer v.signIn.mu.Unlock()
	if _, ok := v.signIn.unsaved[c]; !ok {
		v.log.WarnContext(ctx, "the mount is refusing every call: can't save this machine's changes to the file, which are kept until it goes on or the next start",
			slog.Uint64("id", id), tracing.LogPath("file", path))
	}
	if v.signIn.unsaved == nil {
		v.signIn.unsaved = map[*work.Copy]*unsavedCopy{}
	}
	v.signIn.unsaved[c] = &unsavedCopy{e: e, id: id, path: path}
	if v.shutOutBy() == nil && v.ctx.Err() == nil {
		// Let in again before this save failed.
		v.wg.Go(v.saveUnsaved)
	}
}

// saveUnsaved saves what couldn't be saved while the mount was shut out, now
// that it's let in again. If the connection drops, it tries again. If it's
// shut out again, what's left waits for the next time, and what fails for any
// other reason stays on this machine, for its next save or the next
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
			if v.shutOutBy() != nil {
				return
			}
			err := o.failed(u.save(v.ctx, c))
			switch {
			case v.ctx.Err() != nil || vfs.IsShutOut(err):
				return
			case disconnected(err) || errors.Is(err, session.ErrNoReply) || errors.Is(err, data.ErrTransferFailed):
				again = true
				continue
			case err == nil, errors.Is(err, vfs.ErrChangedElsewhere), errors.Is(err, vfs.ErrNoSpace), errors.Is(err, vfs.ErrRolledBack):
				// Saved, or if not, logged, or being recovered.
			default:
				v.log.ErrorContext(v.ctx, "can't save changes made to a file before the mount refused every call: they're kept on this machine, for its next save or the next start",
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
		case !refusedOpen(err) && !errors.Is(err, vfs.ErrDeletePending):
			return err
		}
		refused = err
	}
	if refused != nil {
		f.log.InfoContext(ctx, "can't open a file to save the changes made before the mount refused every call: they go to a Conflicted copy",
			tracing.LogPath("file", u.path), slog.Any("err", refused))
	}
	_, err := f.commit(ctx, c, u.id, 0, true)
	if errors.Is(err, errConflicted) {
		return fmt.Errorf("%w: %w", vfs.ErrChangedElsewhere, err)
	}
	return err
}
