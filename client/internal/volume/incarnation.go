package volume

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	flarefsv1 "github.com/andrewheberle/flarefs/client/internal/gen/flarefs/v1"
	"github.com/andrewheberle/flarefs/client/internal/logattr"
	"github.com/andrewheberle/flarefs/client/internal/meta"
	"github.com/andrewheberle/flarefs/client/internal/session"
	"github.com/andrewheberle/flarefs/client/internal/tracing"
	"github.com/andrewheberle/flarefs/client/internal/vfs"
	"github.com/andrewheberle/flarefs/client/internal/work"
)

// Volume is a mounted Volume, across its Incarnations (ADR 0027). A
// Rollback puts the server's record back to an earlier time, after which it
// gives out again the IDs, Generations and Handles it had given since, for
// other files. So everything the client knows by them belongs to one
// Incarnation, and is kept in an FS of its own: the caches, the open
// Handles and the Working copies. When a Hello gives another Incarnation,
// Volume starts an empty FS and serves that instead. The old one makes no
// more calls, its opens fail with vfs.ErrRolledBack, and its unsaved
// changes are saved as Recovered copies, by path.
//
// What an adapter keeps by ID, as the kernel does on Linux, can outlive an
// FS too. So the IDs Volume gives out carry a count of the Rollbacks it has
// seen, and one from before the last is refused with vfs.ErrRolledBack. The
// root's is always vfs.RootID.
type Volume struct {
	call   Caller
	opts   Options
	log    *slog.Logger
	counts *counts

	// cur is the current Incarnation's, replaced under mu.
	cur atomic.Pointer[era]

	mu sync.Mutex
	// incarnation is the one the last Hello gave, or that a run before
	// this remembered; nil if none has. greeted is set by the first Hello.
	incarnation []byte
	greeted     bool
	// unwritten says incarnation is still to be written to
	// Options.IncarnationFile.
	unwritten bool
	// kept are the folder listings an earlier mount kept, until the first
	// Hello.
	kept *keptListings
	// usage, inval and observer are for the next FS.
	usage    *session.Usage
	inval    vfs.Invalidator
	observer vfs.ChangeObserver
	// cached is the metadata cache counts of the FSes replaced.
	cached meta.Stats

	// recovering is held while leftovers are saved, so that no two saves
	// are of the same ones.
	recovering sync.Mutex
	// signIn is whether the mount is shut out: Signed out, with No access, or
	// with its service key refused.
	signIn signIn
	// ctx ends the recoveries running in the background, at Close, and wg
	// waits for them.
	ctx  context.Context
	stop context.CancelFunc
	wg   sync.WaitGroup
}

var _ vfs.Classic = (*Volume)(nil)

// NewVolume returns the Volume, calling c. It reads the Incarnation an
// earlier run remembered; if it can't, the next Hello's is taken as the
// first seen. It reads the folder listings an earlier mount kept, too; if
// it can't, the caches start empty.
func NewVolume(c Caller, opts Options) *Volume {
	if opts.Logger == nil {
		opts.Logger = slog.New(slog.DiscardHandler)
	}
	opts.counts = &counts{}
	v := &Volume{call: c, opts: opts, log: opts.Logger, counts: opts.counts}
	v.signIn.since = time.Now()
	v.ctx, v.stop = context.WithCancel(context.Background())
	if opts.IncarnationFile != "" {
		inc, err := readIncarnation(opts.IncarnationFile)
		if err != nil {
			v.log.Warn("can't read which Incarnation of the Volume this machine last used, so a Rollback since then won't be noticed", slog.Any("err", err))
		}
		v.incarnation = inc
	}
	if opts.ListingsFile != "" {
		kept, err := readListings(opts.ListingsFile)
		if err != nil {
			// Its text may hold the cache folder's path.
			v.log.Warn("can't read the folder listings kept at the last unmount, so they start empty", logattr.Local("err", err))
			v.discardListings()
		}
		v.kept = kept
	}
	v.cur.Store(newEra(0, c, opts))
	return v
}

// era is what belongs to one Incarnation of the Volume.
type era struct {
	// n counts the Rollbacks seen before it.
	n    uint64
	fs   *FS
	call *eraCaller
}

func newEra(n uint64, c Caller, opts Options) *era {
	call := &eraCaller{next: c, calls: map[uint64]context.CancelFunc{}}
	return &era{n: n, fs: New(call, opts), call: call}
}

// idBits is how many bits the server's IDs have: they're integers that
// JavaScript holds exactly.
const idBits = 53

// tag returns id, one of the server's, as Volume gives it out: with the
// era above it, which wraps round after 2,048 Rollbacks in one mount.
func (e *era) tag(id uint64) uint64 {
	if id <= vfs.RootID {
		return id
	}
	return id | e.n<<idBits
}

func (e *era) entry(en vfs.Entry) vfs.Entry {
	en.ID, en.Parent = e.tag(en.ID), e.tag(en.Parent)
	return en
}

// failed returns err, or if the Volume was rolled back meanwhile, which is
// then why, vfs.ErrRolledBack.
func (e *era) failed(err error) error {
	if err == nil || !e.call.ended() || errors.Is(err, vfs.ErrRolledBack) {
		return err
	}
	return rolledBack(err)
}

// rolledBack wraps vfs.ErrRolledBack alone, as what err wraps, such as
// io.EOF or a lost connection, would be taken for the reason.
func rolledBack(err error) error { return fmt.Errorf("%w (%v)", vfs.ErrRolledBack, err) }

// on begins a call in the current era, and returns the server's ID that id,
// as given out, stands for in it. It refuses the call if the mount is Signed
// out.
func (v *Volume) on(ctx context.Context, id uint64) (op, uint64, error) {
	e, err := v.begin(ctx, v.cur.Load())
	if err != nil {
		return op{}, 0, err
	}
	plain, err := e.plain(id)
	return e, plain, err
}

// plain returns the server's ID that id, as given out, stands for in e.
func (e *era) plain(id uint64) (uint64, error) {
	if id <= vfs.RootID {
		return id, nil
	}
	plain := id & (1<<idBits - 1)
	if e.tag(plain) != id {
		return 0, fmt.Errorf("file %d: %w", plain, vfs.ErrRolledBack)
	}
	return plain, nil
}

// eraCaller makes one era's calls, until it ends: a call under way or
// waiting then is ended too, before the next Incarnation's connection is
// used, so no ID of this one's goes out on it.
type eraCaller struct {
	next Caller

	mu    sync.Mutex
	over  bool
	last  uint64
	calls map[uint64]context.CancelFunc
}

// begin returns the context for a call, which end ends, and what to call
// once it's done.
func (c *eraCaller) begin(ctx context.Context) (context.Context, func(), error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.over {
		return nil, nil, vfs.ErrRolledBack
	}
	ctx, cancel := context.WithCancel(ctx)
	c.last++
	n := c.last
	c.calls[n] = cancel
	return ctx, func() {
		cancel()
		c.mu.Lock()
		defer c.mu.Unlock()
		delete(c.calls, n)
	}, nil
}

// end ends the calls there are, and refuses any more. The calls' contexts
// have ended when it returns.
func (c *eraCaller) end() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.over = true
	for _, cancel := range c.calls {
		cancel()
	}
}

func (c *eraCaller) ended() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.over
}

// Call implements Caller.
func (c *eraCaller) Call(ctx context.Context, msg *flarefsv1.ClientMessage) (*flarefsv1.Reply, error) {
	ctx, done, err := c.begin(ctx)
	if err != nil {
		return nil, err
	}
	defer done()
	reply, err := c.next.Call(ctx, msg)
	if err != nil && c.ended() {
		return nil, rolledBack(err)
	}
	return reply, err
}

// Send implements Caller.
func (c *eraCaller) Send(ctx context.Context, msg *flarefsv1.ClientMessage) (func(context.Context) (*flarefsv1.Reply, error), error) {
	ctx, done, err := c.begin(ctx)
	if err != nil {
		return nil, err
	}
	defer done()
	wait, err := c.next.Send(ctx, msg)
	if err != nil && c.ended() {
		return nil, rolledBack(err)
	}
	return wait, err
}

// Hello is for the Session's OnHello. If the Volume's Incarnation isn't the
// one last seen, it was rolled back: everything known of it by ID is
// dropped, and changes not yet saved are saved as Recovered copies in the
// background. The first Incarnation seen is only remembered, as a server
// from before Incarnations, which gives none, leaves things as they are.
// Unless the Session catches up on the changes it missed (ADR 0048), the
// caches are cleared. The folder listings an earlier mount kept are
// restored before the first, if they are at all.
func (v *Volume) Hello(info session.Info) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if !info.CaughtUp {
		v.cur.Load().fs.Reset()
	}
	v.kept = nil
	first := !v.greeted
	v.greeted = true
	if len(info.Incarnation) == 0 {
		return
	}
	changed := string(info.Incarnation) != string(v.incarnation)
	if changed && v.incarnation != nil {
		v.log.Warn("the Volume was rolled back to an earlier time: files open on this machine must be opened again, and changes not yet saved are kept as Recovered copies",
			slog.Bool("since_last_run", first))
		if v.opts.Chunks != nil {
			v.opts.Chunks.ForgetSeen()
		}
		if !first {
			v.nextEra(info.CacheKey)
		}
		// Otherwise nothing has been read or opened yet, and the Working
		// copies an earlier run left are recovered by path in any case.
	}
	if changed {
		v.incarnation = append([]byte(nil), info.Incarnation...)
		v.unwritten = v.opts.IncarnationFile != ""
	}
	if !v.unwritten {
		return
	}
	if err := writeIncarnation(v.opts.IncarnationFile, v.incarnation); err != nil {
		v.log.Warn("can't remember the Volume's Incarnation for the next start; will try again at the next reconnect", slog.Any("err", err))
		return
	}
	v.unwritten = false
}

// nextEra replaces the current FS with an empty one, whose Working copies
// are sealed with cacheKey, and recovers the old one's unsaved changes in
// the background. v.mu is held.
func (v *Volume) nextEra(cacheKey []byte) {
	old := v.cur.Load()
	opts := v.opts
	if opts.Work != nil {
		// In a folder of their own, as a new file can have the ID of one
		// whose changes are still to be recovered.
		dir, err := opts.Work.NewSub()
		if err == nil && len(cacheKey) > 0 {
			// The Device's row may have been rolled back too, and made anew.
			err = dir.SetKey(cacheKey)
		}
		if err != nil {
			v.log.Error("can't prepare for new Working copies: files can't be changed until the Volume is mounted again", slog.Any("err", err))
		}
		opts.Work = dir
	}
	next := newEra(old.n+1, v.call, opts)
	if v.usage != nil {
		next.fs.SetUsage(*v.usage)
	}
	v.tell(next)

	// Ended first, so what fails because of it finds out why.
	old.call.end()
	old.fs.retire()
	v.cur.Store(next)
	s := old.fs.Stats()
	v.cached.Hits += s.Hits
	v.cached.NotFound += s.NotFound
	v.cached.Misses += s.Misses

	if old.fs.work == nil {
		return
	}
	v.wg.Go(func() {
		old.fs.work.SetPaths(func(id uint64) ([]string, error) { return old.fs.Path(v.ctx, id) })
		old.fs.work.Close()
		v.recoverRolledBack(old.fs.work)
	})
}

// retire stops registering Handles again.
func (f *FS) retire() {
	f.rmu.Lock()
	defer f.rmu.Unlock()
	if f.cancelRound != nil {
		f.cancelRound()
	}
}

// recoverRetry is how long recoverRolledBack waits before it tries again.
var recoverRetry = 2 * time.Second

// recoverRolledBack saves the unsaved changes in d, closed as the Volume
// was rolled back, as Recovered copies. If the connection drops, or the
// Volume is rolled back again, it tries again; for any other failure it
// keeps the changes for the next start.
func (v *Volume) recoverRolledBack(d *work.Dir) {
	v.recovering.Lock()
	defer v.recovering.Unlock()
	kept := map[string]bool{}
	for v.recoverOnce(d, kept) {
		select {
		case <-v.ctx.Done():
			return
		case <-time.After(recoverRetry):
		}
	}
	v.tidy(d)
}

// recoverOnce tries to save each leftover in d, and reports whether to try
// those that are left again. It adds those that only a later start can save to
// kept, by name, and leaves out those there: trying them again would only ask
// the Volume again for the chunks they lack.
func (v *Volume) recoverOnce(d *work.Dir, kept map[string]bool) (again bool) {
	left, _, err := d.Leftovers(v.ctx)
	if err != nil {
		v.log.Error("can't look for changes made before the Volume was rolled back; will look again at the next start", logattr.Local("err", err))
		return false
	}
	for _, st := range left {
		if kept[st.Name()] {
			continue
		}
		f := v.cur.Load().fs
		keeps, err := f.waitsForChunks(v.ctx, d, st)
		if err == nil && !keeps {
			keeps, err = f.recoverOne(v.ctx, d, st, "the Volume was rolled back before these changes were saved: kept them as a Recovered copy beside the file")
		}
		kept[st.Name()] = keeps
		switch {
		case err == nil:
		case v.ctx.Err() != nil:
			return false
		case disconnected(err) || errors.Is(err, vfs.ErrRolledBack):
			v.log.Info("can't recover changes made before the Volume was rolled back yet; will try again",
				tracing.LogPath("file", st.Path), slog.Any("err", err))
			again = true
		default:
			v.log.Error("can't recover changes made before the Volume was rolled back; will try again at the next start",
				tracing.LogPath("file", st.Path), slog.Any("err", err))
		}
	}
	return again
}

// tidy removes d's folder if it's done with: one an earlier Rollback made,
// with nothing left in it.
func (v *Volume) tidy(d *work.Dir) {
	if d != v.opts.Work {
		d.RemoveIfEmpty()
	}
}

// Recover saves the changes an earlier run left unsaved, as FS.Recover
// does, including those it made after a Rollback. Call it at the start,
// once the Working copies have the key.
func (v *Volume) Recover(ctx context.Context) error {
	v.recovering.Lock()
	defer v.recovering.Unlock()
	err := v.cur.Load().fs.recoverCrashed(ctx, v.opts.Work)
	subs, subsErr := v.opts.Work.Subs()
	errs := []error{err, subsErr}
	for _, d := range subs {
		errs = append(errs, v.cur.Load().fs.recoverCrashed(ctx, d))
		v.tidy(d)
	}
	return errors.Join(errs...)
}

// Close stops what runs in the background, and closes the Working copies,
// keeping those with unsaved changes for the next start. Close the Session
// first.
func (v *Volume) Close() {
	v.stop()
	v.wg.Wait()
	if d := v.cur.Load().fs.work; d != nil {
		d.Close()
		v.tidy(d)
	}
}

// WorkingCopies returns how many Working copies there are, as work.Dir's
// Len does.
func (v *Volume) WorkingCopies() int {
	if d := v.cur.Load().fs.work; d != nil {
		return d.Len()
	}
	return 0
}

// CommitStats returns the Volume's Commit counts.
func (v *Volume) CommitStats() CommitStats { return v.counts.CommitStats() }

// MetadataStats returns how the metadata cache has answered.
func (v *Volume) MetadataStats() meta.Stats {
	v.mu.Lock()
	defer v.mu.Unlock()
	s := v.cur.Load().fs.Stats()
	return meta.Stats{Hits: v.cached.Hits + s.Hits, NotFound: v.cached.NotFound + s.NotFound, Misses: v.cached.Misses + s.Misses}
}

// Apply is for the Session's OnChanges: see FS.Apply.
func (v *Volume) Apply(changes []*flarefsv1.Change) { v.cur.Load().fs.Apply(changes) }

// CatchUp is for the Session's OnCatchUp: see FS.CatchUp.
func (v *Volume) CatchUp(changes []*flarefsv1.Change) { v.cur.Load().fs.CatchUp(changes) }

// Folders is for the Session's OnFolders.
func (v *Volume) Folders(folders []*flarefsv1.Entry) { v.cur.Load().fs.Folders(folders) }

// SetUsage is for the Session's OnUsage: see FS.SetUsage.
func (v *Volume) SetUsage(u session.Usage) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.usage = &u
	v.cur.Load().fs.SetUsage(u)
}

// ResumeHandles is for the Session's Handles: see FS.ResumeHandles.
func (v *Volume) ResumeHandles() []uint64 { return v.cur.Load().fs.ResumeHandles() }

// Reconnected is for the Session's OnReconnect: see FS.Reconnected.
// The server has just accepted the sign-in, so one that lapsed has been renewed.
func (v *Volume) Reconnected(resumed bool) {
	v.cur.Load().fs.Reconnected(resumed)
	_ = v.checkLapse()
}

// Renewed is for the Session's OnRenewed: a mount whose sign-in lapsed goes on
// at once, with the saves that failed since, rather than at its next call.
func (v *Volume) Renewed() { _ = v.checkLapse() }

// Reset is for the Session's OnCachesStale: see FS.Reset.
func (v *Volume) Reset() { v.cur.Load().fs.Reset() }

// SetInvalidator sets who is told about invalidations: see
// meta.Cache.SetInvalidator. It isn't told of a Rollback: the IDs the
// kernel knows are refused after one, and it finds each name's new ID by
// looking it up again.
func (v *Volume) SetInvalidator(inv vfs.Invalidator) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.inval = inv
	v.signIn.mu.Lock()
	v.signIn.dropper, _ = inv.(vfs.ContentDropper)
	if v.signIn.dropper != nil && v.shutOutBy() != nil {
		// Shut out since the kernel's mount came up, which may have cached
		// content by then, with no one to tell.
		v.signIn.dropper.DropContent()
	}
	v.signIn.mu.Unlock()
	v.tell(v.cur.Load())
}

// SetObserver sets who is told of each push of changes: see
// meta.Cache.SetObserver.
func (v *Volume) SetObserver(o vfs.ChangeObserver) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.observer = o
	v.tell(v.cur.Load())
}

// tell sets who e's cache tells of changes, by the IDs Volume gives out.
// v.mu is held.
func (v *Volume) tell(e *era) {
	var inv vfs.Invalidator
	if v.inval != nil {
		inv = eraInvalidator{e: e, next: v.inval}
	}
	var o vfs.ChangeObserver
	if v.observer != nil {
		o = eraObserver{e: e, next: v.observer}
	}
	e.fs.SetInvalidator(inv)
	e.fs.SetObserver(o)
}

type eraInvalidator struct {
	e    *era
	next vfs.Invalidator
}

func (i eraInvalidator) InvalidateEntry(parent uint64, name string) {
	i.next.InvalidateEntry(i.e.tag(parent), name)
}
func (i eraInvalidator) InvalidateInode(id uint64)      { i.next.InvalidateInode(i.e.tag(id)) }
func (i eraInvalidator) InvalidateAttributes(id uint64) { i.next.InvalidateAttributes(i.e.tag(id)) }

type eraObserver struct {
	e    *era
	next vfs.ChangeObserver
}

func (o eraObserver) Changed(changes []vfs.Change) {
	for i := range changes {
		changes[i].ID, changes[i].Parent = o.e.tag(changes[i].ID), o.e.tag(changes[i].Parent)
	}
	o.next.Changed(changes)
}

// Space returns the Volume's size and free space: see FS.Space.
func (v *Volume) Space() vfs.Space { return v.cur.Load().fs.Space() }

// Allocate allocates size bytes to an open file: see FS.Allocate.
func (v *Volume) Allocate(ctx context.Context, id, size uint64) error {
	e, id, err := v.on(ctx, id)
	if err != nil {
		return err
	}
	return e.failed(e.fs.Allocate(ctx, id, size))
}

// Deallocate releases the size allocated to a file: see FS.Deallocate. What
// was allocated before a Rollback went with it.
func (v *Volume) Deallocate(id uint64) {
	e := v.cur.Load()
	if id, err := e.plain(id); err == nil {
		e.fs.Deallocate(id)
	}
}

// Path returns the names from the root down to the file or folder.
func (v *Volume) Path(ctx context.Context, id uint64) ([]string, error) {
	e, id, err := v.on(ctx, id)
	if err != nil {
		return nil, err
	}
	path, err := e.fs.Path(ctx, id)
	return path, e.failed(err)
}

// Lookup implements vfs.FileSystem.
func (v *Volume) Lookup(ctx context.Context, parent uint64, name string) (vfs.Entry, error) {
	e, parent, err := v.on(ctx, parent)
	if err != nil {
		return vfs.Entry{}, err
	}
	en, err := e.fs.Lookup(ctx, parent, name)
	return e.entry(en), e.failed(err)
}

// GetInfo implements vfs.FileSystem. The root's is answered even while the
// mount is shut out.
func (v *Volume) GetInfo(ctx context.Context, id uint64) (vfs.Entry, error) {
	if id == vfs.RootID {
		return v.rootInfo(ctx, func() (vfs.Entry, error) { return v.getInfo(ctx, id) })
	}
	return v.getInfo(ctx, id)
}

func (v *Volume) getInfo(ctx context.Context, id uint64) (vfs.Entry, error) {
	e, id, err := v.on(ctx, id)
	if err != nil {
		return vfs.Entry{}, err
	}
	en, err := e.fs.GetInfo(ctx, id)
	return e.entry(en), e.failed(err)
}

// ReadDir implements vfs.FileSystem.
func (v *Volume) ReadDir(ctx context.Context, folder uint64) ([]vfs.Entry, error) {
	e, folder, err := v.on(ctx, folder)
	if err != nil {
		return nil, err
	}
	entries, err := e.fs.ReadDir(ctx, folder)
	if err != nil {
		return nil, e.failed(err)
	}
	for i := range entries { // FS.ReadDir's own copy
		entries[i] = e.entry(entries[i])
	}
	return entries, nil
}

// OpenRead implements vfs.FileSystem. A file read from the server's content
// goes on reading it after a Rollback, as its chunks are named by their
// hashes, and no Handle holds it.
func (v *Volume) OpenRead(ctx context.Context, id uint64) (vfs.File, error) {
	e, id, err := v.on(ctx, id)
	if err != nil {
		return nil, err
	}
	h, err := e.fs.openRead(ctx, id)
	if err != nil {
		return nil, e.failed(err)
	}
	return &openedReader{opened: opened{v: v, e: e.era, f: h}, h: h}, nil
}

// OpenWrite implements vfs.FileSystem.
func (v *Volume) OpenWrite(ctx context.Context, id uint64, read bool) (vfs.File, error) {
	e, id, err := v.on(ctx, id)
	if err != nil {
		return nil, err
	}
	h, err := e.fs.OpenWrite(ctx, id, read)
	if err != nil {
		return nil, e.failed(err)
	}
	return &opened{v: v, e: e.era, f: h}, nil
}

// Create implements vfs.FileSystem.
func (v *Volume) Create(ctx context.Context, parent uint64, name string, opts vfs.CreateOptions) (vfs.Entry, vfs.File, error) {
	e, parent, err := v.on(ctx, parent)
	if err != nil {
		return vfs.Entry{}, nil, err
	}
	en, h, err := e.fs.Create(ctx, parent, name, opts)
	if err != nil {
		return vfs.Entry{}, nil, e.failed(err)
	}
	return e.entry(en), &opened{v: v, e: e.era, f: h}, nil
}

// Mkdir implements vfs.FileSystem.
func (v *Volume) Mkdir(ctx context.Context, parent uint64, name string) (vfs.Entry, error) {
	e, parent, err := v.on(ctx, parent)
	if err != nil {
		return vfs.Entry{}, err
	}
	en, err := e.fs.Mkdir(ctx, parent, name)
	return e.entry(en), e.failed(err)
}

// Unlink implements vfs.FileSystem.
func (v *Volume) Unlink(ctx context.Context, parent uint64, name string, folder bool) error {
	e, parent, err := v.on(ctx, parent)
	if err != nil {
		return err
	}
	return e.failed(e.fs.Unlink(ctx, parent, name, folder))
}

// Rename implements vfs.FileSystem.
func (v *Volume) Rename(ctx context.Context, parent uint64, name string, newParent uint64, newName string) (vfs.Entry, error) {
	e, parent, err := v.on(ctx, parent)
	if err != nil {
		return vfs.Entry{}, err
	}
	to, newParent, err := v.on(ctx, newParent)
	if err != nil {
		return vfs.Entry{}, err
	}
	if to.era != e.era {
		return vfs.Entry{}, vfs.ErrRolledBack // between the two
	}
	en, err := e.fs.Rename(ctx, parent, name, newParent, newName)
	return e.entry(en), e.failed(err)
}

// SetInfo implements vfs.FileSystem.
func (v *Volume) SetInfo(ctx context.Context, id uint64, info vfs.Info) (vfs.Entry, error) {
	e, id, err := v.on(ctx, id)
	if err != nil {
		return vfs.Entry{}, err
	}
	en, err := e.fs.SetInfo(ctx, id, info)
	return e.entry(en), e.failed(err)
}

// Touch sets a file's written and change times to now: see FS.Touch.
func (v *Volume) Touch(ctx context.Context, id uint64) (vfs.Entry, error) {
	e, id, err := v.on(ctx, id)
	if err != nil {
		return vfs.Entry{}, err
	}
	en, err := e.fs.Touch(ctx, id)
	return e.entry(en), e.failed(err)
}

// Truncate implements vfs.FileSystem.
func (v *Volume) Truncate(ctx context.Context, id uint64, size int64) error {
	e, id, err := v.on(ctx, id)
	if err != nil {
		return err
	}
	if err = e.failed(e.fs.Truncate(ctx, id, size)); vfs.IsShutOut(err) {
		if c := e.fs.work.Current(id); c != nil && !c.Abandoned() && c.State().Dirty {
			v.keepUnsaved(ctx, e.era, id, c)
		}
	}
	return err
}

// Resolve implements vfs.Classic. The root is found even while the mount is
// shut out.
func (v *Volume) Resolve(ctx context.Context, path []string) (vfs.Entry, error) {
	if len(path) == 0 {
		return v.rootInfo(ctx, func() (vfs.Entry, error) { return v.resolve(ctx, path) })
	}
	return v.resolve(ctx, path)
}

func (v *Volume) resolve(ctx context.Context, path []string) (vfs.Entry, error) {
	e, err := v.begin(ctx, v.cur.Load())
	if err != nil {
		return vfs.Entry{}, err
	}
	en, err := e.fs.Resolve(ctx, path)
	return e.entry(en), e.failed(err)
}

// Open implements vfs.Classic. The root can be opened even while the mount
// is shut out.
func (v *Volume) Open(ctx context.Context, req vfs.OpenRequest) (vfs.Entry, vfs.Handle, error) {
	if len(req.Path) > 0 {
		return v.open(ctx, req)
	}
	if en, h, ok, err := v.openShutOutRoot(ctx, req); ok {
		return en, h, err
	}
	en, h, err := v.open(ctx, req)
	if vfs.IsShutOut(err) {
		// It was shut out meanwhile.
		if en, h, ok, err := v.openShutOutRoot(ctx, req); ok {
			return en, h, err
		}
	}
	return en, h, err
}

func (v *Volume) open(ctx context.Context, req vfs.OpenRequest) (vfs.Entry, vfs.Handle, error) {
	e, err := v.begin(ctx, v.cur.Load())
	if err != nil {
		return vfs.Entry{}, nil, err
	}
	en, h, err := e.fs.Open(ctx, req)
	if err != nil {
		return vfs.Entry{}, nil, e.failed(err)
	}
	return e.entry(en), &openedHandle{opened: opened{v: v, e: e.era, f: h}, h: h}, nil
}

// opened is an open file or folder of one era, which fails once it's over,
// and while the mount is shut out.
type opened struct {
	v *Volume
	e *era
	f vfs.File
}

// Version implements vfs.Versioned.
func (o *opened) Version() any {
	if v, ok := o.f.(vfs.Versioned); ok {
		return v.Version()
	}
	return o
}

// Superseded implements vfs.Versioned.
func (o *opened) Superseded(gen uint64) bool {
	v, ok := o.f.(vfs.Versioned)
	return ok && v.Superseded(gen)
}

// At implements vfs.Versioned.
func (o *opened) At(e vfs.Entry) vfs.Entry {
	if v, ok := o.f.(vfs.Versioned); ok {
		return v.At(e)
	}
	return e
}

// over returns vfs.ErrRolledBack once the open's era is.
func (o *opened) over() error {
	if o.e.call.ended() {
		return fmt.Errorf("using an open from before: %w", vfs.ErrRolledBack)
	}
	return nil
}

// begin starts a call through the open, or refuses it if its era is over or
// the mount is shut out.
func (o *opened) begin(ctx context.Context) (op, error) {
	call, err := o.v.begin(ctx, o.e)
	if err != nil {
		return op{}, err
	}
	return call, o.over()
}

// ReadAt implements vfs.File.
func (o *opened) ReadAt(ctx context.Context, p []byte, off int64) (int, error) {
	call, err := o.begin(ctx)
	if err != nil {
		return 0, err
	}
	n, err := o.f.ReadAt(ctx, p, off)
	// Even the end of the file: its Working copy may have closed under the
	// read.
	if over := o.over(); over != nil {
		return 0, over
	}
	if over := call.over(); over != nil {
		return 0, over
	}
	return n, err // io.EOF stays bare, as io.ReaderAt says
}

// openedReader is opened for an open from Linux that only reads.
type openedReader struct {
	opened
	h *handle
}

// ReadAt implements vfs.File. After a Rollback it goes on reading the
// version it opened, if that's all it has read, as that comes from chunks
// alone. If it has read what this machine wrote, it fails.
func (o *openedReader) ReadAt(ctx context.Context, p []byte, off int64) (int, error) {
	call, err := o.v.begin(ctx, o.e)
	if err != nil {
		return 0, err
	}
	if o.over() == nil {
		n, followed, err := o.h.read(ctx, p, off)
		if over := call.over(); over != nil {
			return 0, over
		}
		if o.over() == nil {
			return n, err // io.EOF stays bare, as io.ReaderAt says
		}
		// As opened's does, this throws the result away.
		if followed {
			o.h.unread()
		}
	}
	if content := o.h.asOpened(); content != nil {
		n, err := content.ReadAt(ctx, p, off)
		if over := call.over(); over != nil {
			return 0, over
		}
		return n, err
	}
	return 0, o.over()
}

// WriteAt implements vfs.File. A write that succeeds as the Volume is
// rolled back is in the Working copy that's recovered. One refused as the
// mount is shut out is logged as the handle does, if it comes through a
// view that has outlived the file's close.
func (o *opened) WriteAt(ctx context.Context, p []byte, off int64) (int, error) {
	call, err := o.begin(ctx)
	if err != nil {
		if h, ok := o.f.(*handle); ok && vfs.IsShutOut(err) && h.late() {
			h.logLateWrite(ctx, err)
		}
		return 0, err
	}
	n, err := o.f.WriteAt(ctx, p, off)
	return n, call.failed(err)
}

// Truncate implements vfs.File.
func (o *opened) Truncate(ctx context.Context, size int64) error {
	call, err := o.begin(ctx)
	if err != nil {
		return err
	}
	return call.failed(o.f.Truncate(ctx, size))
}

// Flush implements vfs.File. After a Rollback it fails if the file has
// changes it didn't commit, as they're going to a Recovered copy. While the
// mount is shut out it fails if the file has changes to commit, which are
// committed once it's let in again.
func (o *opened) Flush(ctx context.Context) error {
	h, ok := o.f.(*handle)
	call := o.v.newOp(o.e)
	if ok && h.unsaved() && !o.e.call.ended() {
		var err error
		if call, err = o.v.begin(ctx, o.e); err != nil {
			return o.v.saveFailed(ctx, o.e, h, fmt.Errorf("saving a file: %w", err))
		}
	}
	var err error
	if !o.e.call.ended() {
		err = o.f.Flush(ctx)
	}
	if !o.e.call.ended() {
		if err = call.cutShort(err); ok {
			err = o.v.saveFailed(ctx, o.e, h, err)
		}
		return err
	}
	if err != nil || ok && h.unsaved() {
		return fmt.Errorf("saving a file: %w", vfs.ErrRolledBack)
	}
	return nil
}

// Close implements vfs.File. After a Rollback there's no Handle to release.
func (o *opened) Close() error {
	err := o.f.Close()
	if o.e.call.ended() {
		return nil
	}
	return err
}

// unsaved reports whether h's file has changes that aren't committed, and
// should be.
func (h *handle) unsaved() bool {
	return h.writable && !h.folder && !h.copy.Abandoned() && h.copy.State().Dirty
}

// openedHandle is opened for a classic open.
type openedHandle struct {
	opened
	h vfs.Handle
}

// SetDelete implements vfs.Handle.
func (o *openedHandle) SetDelete(ctx context.Context, pending bool) (vfs.Entry, error) {
	call, err := o.begin(ctx)
	if err != nil {
		return vfs.Entry{}, err
	}
	en, err := o.h.SetDelete(ctx, pending)
	return o.e.entry(en), call.failed(err)
}

// Rename implements vfs.Handle.
func (o *openedHandle) Rename(ctx context.Context, to []string, replace bool) (vfs.Entry, error) {
	call, err := o.begin(ctx)
	if err != nil {
		return vfs.Entry{}, err
	}
	en, err := o.h.Rename(ctx, to, replace)
	return o.e.entry(en), call.failed(err)
}

// Overwrite implements vfs.Handle.
func (o *openedHandle) Overwrite(ctx context.Context, supersede bool, attributes uint32) (vfs.Entry, error) {
	call, err := o.begin(ctx)
	if err != nil {
		return vfs.Entry{}, err
	}
	en, err := o.h.Overwrite(ctx, supersede, attributes)
	return o.e.entry(en), call.failed(err)
}

// Keep implements vfs.Handle.
func (o *openedHandle) Keep() { o.h.Keep() }

// Cleanup implements vfs.Handle. After a Rollback, deleting through the
// open fails, and otherwise it's as Flush. While the mount is shut out it
// fails if the file has changes to commit, as Flush does. The server released
// the Handle as the Session ended, and removed a file it held Delete pending.
func (o *openedHandle) Cleanup(ctx context.Context, del bool) error {
	h, ok := o.f.(*handle)
	call := o.v.newOp(o.e)
	if ok && !del && h.unsaved() && !o.e.call.ended() {
		var err error
		if call, err = o.v.begin(ctx, o.e); err != nil {
			h.closing()
			return o.v.saveFailed(ctx, o.e, h, fmt.Errorf("saving a file: %w", err))
		}
	}
	if !o.e.call.ended() {
		err := call.cutShort(o.h.Cleanup(ctx, del))
		if err == nil || !o.e.call.ended() {
			if ok {
				err = o.v.saveFailed(ctx, o.e, h, err)
			}
			return err
		}
	}
	if del {
		return o.over()
	}
	return o.Flush(ctx)
}

// readIncarnation reads the Incarnation remembered at path, or returns nil
// if none has been.
func readIncarnation(path string) ([]byte, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("reading the Volume's Incarnation: %w", err)
	}
	text, complete := strings.CutSuffix(string(b), "\n")
	inc, err := hex.DecodeString(text)
	if !complete || err != nil || len(inc) == 0 {
		return nil, fmt.Errorf("%s doesn't hold an Incarnation", path)
	}
	return inc, nil
}

// writeIncarnation remembers inc at path, replacing what's there whole.
func writeIncarnation(path string, inc []byte) error {
	if err := writeWhole(path, []byte(hex.EncodeToString(inc)+"\n")); err != nil {
		return fmt.Errorf("saving the Volume's Incarnation: %w", err)
	}
	return nil
}

// writeWhole writes b to path, replacing what's there whole, so a crash
// leaves one or the other.
func writeWhole(path string, b []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, filepath.Base(path)+"-*.tmp")
	if err != nil {
		return err
	}
	_, err = f.Write(b)
	if err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = os.Rename(f.Name(), path)
	}
	if err != nil {
		_ = os.Remove(f.Name())
	}
	return err
}
