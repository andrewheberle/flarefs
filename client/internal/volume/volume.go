// Package volume is the client's vfs.FileSystem: the metadata cache, for
// names and attributes, joined to the content's extents and chunks, and to
// the Working copies of files being written.
package volume

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/andrewheberle/flarefs/client/internal/data"
	flarefsv1 "github.com/andrewheberle/flarefs/client/internal/gen/flarefs/v1"
	"github.com/andrewheberle/flarefs/client/internal/meta"
	"github.com/andrewheberle/flarefs/client/internal/tracing"
	"github.com/andrewheberle/flarefs/client/internal/vfs"
	"github.com/andrewheberle/flarefs/client/internal/work"
)

// Caller makes calls on the Session. Send writes a call and returns at
// once, with a function that waits for its reply; calls made after Send
// returns reach the server after it. Send doesn't wait for a connection
// that's down.
type Caller interface {
	meta.Caller
	Send(ctx context.Context, msg *flarefsv1.ClientMessage) (func(context.Context) (*flarefsv1.Reply, error), error)
}

// Options are what a file system needs besides its Session.
type Options struct {
	// Chunks caches and fetches content.
	Chunks *data.Store
	// Uploader uploads chunks for Commits.
	Uploader data.Uploader
	// Work holds the Working copies.
	Work *work.Dir
	// Machine names this machine in Conflicted copies.
	Machine string
	Logger  *slog.Logger
	// Now is the clock for Conflicted copies' names; nil means time.Now.
	Now func() time.Time
	// Observer, if set, is told how long each Commit, and its chunking,
	// took.
	Observer Observer
	// HoldsCommits, if set, reports whether the server holds a Commit
	// until its chunks are recorded, so a Commit can go alongside its
	// uploads (ADR 0021). The Session's Hello reply says, for each
	// connection.
	HoldsCommits func() bool
	// AcceptsDeltas, if set, reports whether the server takes a Commit that
	// carries only what changed (ADR 0039), as its Hello reply says, for
	// each connection.
	AcceptsDeltas func() bool
	// CheckSignIn, if set, is called at each call while the mount is Signed
	// out (Volume.SignOut), to look for a new sign-in and call
	// Volume.SignIn. With wait set it returns once it has the answer, or
	// ctx ends; otherwise at once.
	CheckSignIn func(ctx context.Context, wait bool)
	// IncarnationFile is where a Volume remembers its Incarnation across
	// restarts (ADR 0027), or empty to remember it only while it runs.
	IncarnationFile string
	// ListingsFile is where a Volume keeps its folder listings across
	// restarts (ADR 0048), or empty to keep none.
	ListingsFile string

	// counts, if set, are the counts to add to: those of the FS this one
	// takes over from.
	counts *counts
}

// Observer is told how long each Commit took, and its error: one wrapping
// work.ErrSavedElsewhere if it went to a Conflicted copy. It is also told
// how long each cut of a file into chunks took, for a Commit or a
// Recovered copy.
type Observer interface {
	ObserveCommit(ctx context.Context, d time.Duration, err error)
	ObserveChunking(ctx context.Context, d time.Duration)
}

// CommitStats counts what Commits have done since the file system was
// made.
type CommitStats struct {
	// Uploaded counts the chunks Commits uploaded, and Reused those the
	// server already had.
	Uploaded, Reused uint64
	// Recovered counts the Recovered copies saved.
	Recovered uint64
}

// counts are what CommitStats reports.
type counts struct {
	uploaded, reused, recovered atomic.Uint64
}

// CommitStats returns the file system's Commit counts.
func (c *counts) CommitStats() CommitStats {
	return CommitStats{Uploaded: c.uploaded.Load(), Reused: c.reused.Load(), Recovered: c.recovered.Load()}
}

// FS is the file system of one Incarnation of a Volume: everything in it is
// known by IDs that only that Incarnation gave. Volume serves the current
// one.
type FS struct {
	*meta.Cache
	call    Caller
	extents *data.ExtentCache
	chunks  *data.Store
	upload  data.Uploader
	work    *work.Dir
	machine string
	log     *slog.Logger
	now     func() time.Time
	obs     Observer
	// times are the SetInfos sent without waiting for their replies, and
	// timesAnswered waits for those replies, each of which may undo what
	// was recorded ahead of it.
	times         sentTimes
	timesAnswered sync.WaitGroup
	// holdsCommits is Options.HoldsCommits.
	holdsCommits func() bool
	// acceptsDeltas is Options.AcceptsDeltas.
	acceptsDeltas func() bool

	*counts

	// space is the Volume's size and Used space, and this machine's
	// unsaved growth (ADR 0037).
	space space

	// handles are the open files and folders, by ID.
	hmu     sync.Mutex
	handles map[uint64][]*handle
	// commits counts this Session's Commits under way, by file ID, so a
	// new open doesn't take the Working copy's Generation, which one is
	// moving on, for another Session's change.
	commits     map[uint64]int
	commitsDone *sync.Cond // on hmu, when a file's last Commit ends
	// opening counts the Opens under way whose handles aren't added yet,
	// and pushedDuring keeps, by file ID, the newest Generation other
	// Sessions' pushes gave meanwhile, so addHandle catches a push that
	// came between an Open's reply and its handle being added.
	opening      int
	pushedDuring map[uint64]uint64
	// reading counts, by file ID, the opens to read under way whose
	// handles aren't added yet, so that the extents cache keeps the list
	// they fetch (inUse).
	reading map[uint64]int
	// soleHolder are the files this Session marked Delete pending while it
	// held every Handle on them, by ID, so that the server removes them at
	// its last release here. They're forgotten as the last handle to them
	// here goes, at a SetDelete that unmarks them, and at a reconnect that
	// doesn't resume the Session.
	soleHolder map[uint64]bool

	// refreshes tracks the refreshes of open files' extents that pushes
	// started, for tests to wait for.
	refreshes sync.WaitGroup

	// holdersLogged limits how often a refused open logs who holds a file.
	holdersLogged holdersLogged

	// The reconnect round registering Handles again, and how to stop it.
	rmu         sync.Mutex
	round       uint64
	cancelRound context.CancelFunc
	// roundCtx is the latest round's, which a newer round cancels.
	roundCtx context.Context
	// offered is the server Handles the latest resume offered, from
	// ResumeHandles, under rmu; Reconnected clears it.
	offered map[uint64]bool
}

var _ vfs.FileSystem = (*FS)(nil)

// New returns the file system, calling c for metadata, extents and
// Commits.
func New(c Caller, opts Options) *FS {
	if opts.Logger == nil {
		opts.Logger = slog.New(slog.DiscardHandler)
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if opts.counts == nil {
		opts.counts = &counts{}
	}
	f := &FS{
		counts: opts.counts,

		Cache:   meta.New(c),
		call:    c,
		extents: data.NewExtentCache(c, opts.Logger),
		chunks:  opts.Chunks,
		upload:  opts.Uploader,
		work:    opts.Work,
		machine: opts.Machine,
		log:     opts.Logger,
		now:     opts.Now,
		obs:     opts.Observer,
		handles: map[uint64][]*handle{},
		commits: map[uint64]int{},

		pushedDuring: map[uint64]uint64{},
		reading:      map[uint64]int{},
		soleHolder:   map[uint64]bool{},

		holdsCommits:  opts.HoldsCommits,
		acceptsDeltas: opts.AcceptsDeltas,
	}
	f.commitsDone = sync.NewCond(&f.hmu)
	f.extents.SetOpen(f.inUse)
	if f.work != nil && f.chunks != nil {
		f.work.SetSources(f.source, f.log)
	}
	return f
}

// Lookup implements vfs.FileSystem, with the size of a file being written.
func (f *FS) Lookup(ctx context.Context, parent uint64, name string) (vfs.Entry, error) {
	return f.current(func() (vfs.Entry, error) { return f.Cache.Lookup(ctx, parent, name) })
}

// GetInfo implements vfs.FileSystem, with the size of a file being written.
func (f *FS) GetInfo(ctx context.Context, id uint64) (vfs.Entry, error) {
	return f.current(func() (vfs.Entry, error) { return f.Cache.GetInfo(ctx, id) })
}

// ReadDir implements vfs.FileSystem, with the sizes of files being written.
func (f *FS) ReadDir(ctx context.Context, folder uint64) ([]vfs.Entry, error) {
	out, dropped, err := f.readDir(ctx, folder)
	if dropped {
		out, _, err = f.readDir(ctx, folder) // once, as current does
	}
	return out, err
}

// readDir is one try at ReadDir. dropped is whether overlay said so of an
// entry.
func (f *FS) readDir(ctx context.Context, folder uint64) (out []vfs.Entry, dropped bool, err error) {
	entries, err := f.Cache.ReadDir(ctx, folder)
	if err != nil {
		return nil, false, err
	}
	out = make([]vfs.Entry, len(entries))
	for i, e := range entries {
		var d bool
		out[i], d = f.overlay(e)
		dropped = dropped || d
	}
	return out, dropped, nil
}

// current returns the entry that read gets from the cache, as overlay has it.
// If the cache drops the entry meanwhile, it's read again, as what dropped it
// may be a save whose reply was lost. That's done once, so that a stream of
// changes can't keep it going.
func (f *FS) current(read func() (vfs.Entry, error)) (vfs.Entry, error) {
	e, err := read()
	if err != nil {
		return e, err
	}
	now, dropped := f.overlay(e)
	if !dropped {
		return now, nil
	}
	if e, err = read(); err != nil {
		return e, err
	}
	return f.withWorkingCopy(e), nil
}

// withWorkingCopy is overlay for an entry that's to be shown even if the
// cache has dropped it, such as one from the server's reply.
func (f *FS) withWorkingCopy(e vfs.Entry) vfs.Entry {
	e, _ = f.overlay(e)
	return e
}

// overlay gives a file with uncommitted writes its Working copy's size and
// written time, which the kernel would otherwise see shrink back to the
// server's until the Commit, and the times held for the Commit. A write
// changes the file's change time too, as the Commit will (#407).
//
// A Commit can finish between the caller's reading of e and overlay's of the
// Working copy, and leave nothing uncommitted. e is then from before it, so
// overlay goes on from what the cache has now. The Commit records what it
// saved there before the Working copy is clean, so the cache has to be read
// after the Working copy (#817). dropped is set if the cache no longer has
// the file's entry, and nothing is uncommitted: e may be from before a save.
func (f *FS) overlay(e vfs.Entry) (_ vfs.Entry, dropped bool) {
	if e.Folder {
		return e, false
	}
	v, unsaved := f.unsaved(e.ID)
	now, ok := f.CachedInfo(e.ID)
	if ok && now.Generation >= e.Generation {
		// Where the caller found the file stays.
		now.Parent, now.Name = e.Parent, e.Name
		e = now
	}
	if unsaved {
		return withUnsaved(e, v), false
	}
	return e, !ok
}

// unsaved returns the View of the file's Working copy, if it has uncommitted
// writes.
func (f *FS) unsaved(id uint64) (_ work.View, ok bool) {
	c := f.work.Peek(id)
	if c == nil {
		return work.View{}, false
	}
	defer f.work.Release(c)
	// View, unlike State and Stat, doesn't wait for a write fetching a
	// chunk of a sparse Copy (#380).
	v, ok := c.View()
	return v, ok && v.Dirty
}

// withUnsaved returns e with the size and times of the Working copy that v is
// the View of, which has unsaved changes.
func withUnsaved(e vfs.Entry, v work.View) vfs.Entry {
	e.Size = uint64(v.Size)
	if !v.Written.IsZero() {
		e.Written = v.Written
		if e.Changed.Before(v.Written) {
			e.Changed = v.Written
		}
	}
	if t := v.Times.Created; !t.IsZero() {
		e.Created = t
	}
	if t := v.Times.Written; !t.IsZero() {
		e.Written = t
	}
	if t := v.Times.Changed; !t.IsZero() {
		e.Changed = t
	}
	return e
}

// OpenRead implements vfs.FileSystem. It registers no Handle (ADR 0006), so
// it refuses a file Delete pending itself, as the server refuses every other
// open of one, and calls the server only for the file's chunk list, unless
// this machine has the content. It shares the Working copy with the opens of the same
// Generation, so it sees what this machine's programs write, as on a local
// file system, and keeps to that version once another Session saves the
// file (ADR 0043).
func (f *FS) OpenRead(ctx context.Context, id uint64) (vfs.File, error) {
	h, err := f.openRead(ctx, id)
	if err != nil {
		return nil, err
	}
	return h, nil
}

func (f *FS) openRead(ctx context.Context, id uint64) (*handle, error) {
	// The server's entry, which Hold keeps, so not GetInfo's overlay.
	e, err := f.Cache.GetInfo(ctx, id)
	if err != nil {
		return nil, err
	}
	if e.DeletePending {
		return nil, fmt.Errorf("opening %d: %w", id, vfs.ErrDeletePending)
	}
	if e.Folder {
		return nil, fmt.Errorf("opening %d: %w", id, vfs.ErrIsFolder)
	}
	f.beginRead(id)
	defer f.endRead(id)
	c, content, err := f.versionToRead(ctx, e)
	if err != nil {
		return nil, err
	}
	if content != nil {
		e.Generation, e.Size = content.Content().Generation, uint64(content.Size())
	}
	h := f.handleOn(e, 0, false, &flarefsv1.Open{Access: &flarefsv1.Access{Read: true}, Posix: true}, shareMode{})
	h.copy, h.content = c, content
	f.addOpen(h, e, 0)
	return h, nil
}

// versionToRead returns the Working copy for an open to read the file e,
// held as acquire's is, and the server's content of the same version, or nil
// if the Working copy has content. The open reads that version, whenever it
// first reads. The two have to match: once a program here writes the Working
// copy, the open goes on to read that.
func (f *FS) versionToRead(ctx context.Context, e vfs.Entry) (*work.Copy, *data.File, error) {
	c, _ := f.acquire(e.ID, e.Generation)
	for !c.HasContent() {
		content, err := f.extents.Get(ctx, e.ID)
		if err != nil {
			f.work.Release(c)
			return nil, nil, err
		}
		if content.Generation > c.Generation() {
			// The push of another Session's change is still on its way.
			f.work.Release(c)
			c, _ = f.acquire(e.ID, content.Generation)
		}
		switch {
		case c.HasContent(): // written here meanwhile
		case content.Generation == c.Generation():
			return c, data.NewFile(f.chunks, content), nil
		default:
			// Another open here has a newer version than was fetched.
			f.extents.Apply([]*flarefsv1.Change{{Id: e.ID, Kind: flarefsv1.ChangeKind_CHANGE_KIND_CONTENT}})
		}
	}
	return c, nil, nil
}

// Truncate implements vfs.FileSystem. If the file is open for writing, it
// truncates the shared Working copy, which that open file commits when
// it's closed: the kernel truncates for open with O_TRUNC this way, just
// after the open. Otherwise it truncates through a Handle of its own, and
// commits at once.
func (f *FS) Truncate(ctx context.Context, id uint64, size int64) error {
	f.hmu.Lock()
	var w *handle
	for _, h := range f.handles[id] {
		// A stale open fails, but this truncation never read the file.
		if h.writable && !h.isStale() {
			w = h
		}
	}
	f.hmu.Unlock()
	if w != nil {
		return w.Truncate(ctx, size)
	}
	h, err := f.OpenWrite(ctx, id, false)
	if err != nil {
		return err
	}
	err = h.Truncate(ctx, size)
	if err == nil {
		err = h.Flush(ctx)
	}
	return errors.Join(err, h.Close())
}

// Apply hands a push to both caches, and fails this Session's opens for
// writing of a file whose content another Session has changed since they
// were opened (#434). Pushes carry only other Sessions' changes. It
// doesn't block.
func (f *FS) Apply(changes []*flarefsv1.Change) {
	f.noteVersions(changes)
	held := f.heldBefore(changes)
	f.extents.Apply(changes)
	f.Cache.Apply(changes)
	f.prefetchOpen(changes, held)
	for _, c := range changes {
		if c.GetKind() != flarefsv1.ChangeKind_CHANGE_KIND_CONTENT || c.GetEntry() == nil {
			continue
		}
		id, gen := c.GetId(), c.GetEntry().GetGeneration()
		// Noted and read under one lock with addHandle's check, so an open
		// added meanwhile is marked by one or the other.
		f.hmu.Lock()
		if f.opening > 0 && gen > f.pushedDuring[id] {
			f.pushedDuring[id] = gen
		}
		hs := slices.Clone(f.handles[id])
		f.hmu.Unlock()
		// A Generation may be this Session's own, from a Commit whose reply
		// was lost and that landed after it gave up waiting.
		if markStale(hs, gen, true) > 0 {
			f.log.Warn("another machine changed a file open for writing here: its reads and writes fail until it's opened again",
				slog.Uint64("id", c.GetId()))
		}
	}
}

// prefetchLimit is the most bytes of new chunks a push of another Session's
// change to a file open here fetches ahead of a read (#508). Past it, or
// past readahead's queue (data.ReadaheadQueue), the rest are fetched when
// they're read.
const prefetchLimit = 8 << 20

// refreshTimeout bounds a refresh's GetExtents call.
const refreshTimeout = 30 * time.Second

// prefetchOpen starts, for each file open here whose content changes say
// another Session changed, unless to empty, a refresh of its extents in the background,
// asking only for what changed (ADR 0039), and prefetches the new chunks,
// up to prefetchLimit, through readahead's places, so they queue behind
// reads. A read of the file again then makes no call, and finds the chunks
// cached or on their way, as the server pushes no extents: it doesn't know
// who has a file open to read (ADR 0006).
// held is the content each change found cached, from heldBefore.
func (f *FS) prefetchOpen(changes []*flarefsv1.Change, held []data.Content) {
	if f.chunks == nil {
		return
	}
	for i, c := range changes {
		if c.GetKind() != flarefsv1.ChangeKind_CHANGE_KIND_CONTENT {
			continue
		}
		if e := c.GetEntry(); e != nil && e.GetSize() == 0 {
			// Nothing to prefetch, as when Windows truncates a file it
			// overwrites, a push before the one of the content written.
			continue
		}
		id := c.GetId()
		f.hmu.Lock()
		open := len(f.handles[id]) > 0
		f.hmu.Unlock()
		if !open {
			continue
		}
		before := held[i]
		f.refreshes.Go(func() {
			// Apply has no context: a push isn't any call's.
			ctx, cancel := context.WithTimeout(context.Background(), refreshTimeout)
			defer cancel()
			f.refresh(ctx, id, before)
		})
	}
}

// heldBefore returns, for each change, the content of the file it's about
// as cached before the push is applied: what the push's new chunks are new
// to, though a read may bring them before its refresh runs.
func (f *FS) heldBefore(changes []*flarefsv1.Change) []data.Content {
	held := make([]data.Content, len(changes))
	for i, c := range changes {
		if c.GetKind() == flarefsv1.ChangeKind_CHANGE_KIND_CONTENT {
			held[i] = f.extents.Held(c.GetId())
		}
	}
	return held
}

// refresh is prefetchOpen's work for the file id, whose content before the
// push was before.
func (f *FS) refresh(ctx context.Context, id uint64, before data.Content) {
	ctx, span := tracing.Start(ctx, "refresh pushed extents")
	tracing.SetID(span, id)
	var err error
	defer tracing.End(span, &err)
	var fresh []data.Extent
	if _, fresh, err = f.extents.Refresh(ctx, id, before); err != nil {
		f.log.DebugContext(ctx, "refreshing the extents of a file another Session changed", slog.Uint64("id", id), slog.Any("err", err))
		return
	}
	for _, e := range toPrefetch(fresh, f.chunks.Has) {
		f.chunks.Prefetch(ctx, e)
	}
}

// toPrefetch returns the first of the new extents whose chunks aren't
// cached, up to prefetchLimit bytes.
func toPrefetch(fresh []data.Extent, cached func([32]byte) bool) []data.Extent {
	var out []data.Extent
	var n int64
	for _, e := range fresh {
		if cached(e.Hash) {
			continue
		}
		if n += int64(e.Length); n > prefetchLimit {
			break
		}
		out = append(out, e)
	}
	return out
}

// CatchUp brings both caches up to date with the changes made while the
// Session was disconnected (ADR 0048). Unlike Apply, it fails no open for
// writing: a change may be this Session's own, whose reply was lost. A
// Handle a resume kept can't have had another writer (ADR 0043), and
// registering one again finds whether it did. It doesn't block.
func (f *FS) CatchUp(changes []*flarefsv1.Change) {
	f.noteVersions(changes)
	f.extents.Apply(changes)
	f.Cache.Apply(changes)
}

// noteVersions has the opens of the files whose content changes are about to
// replace note what's known of them now, which is what their version has from
// then on (handle.At).
func (f *FS) noteVersions(changes []*flarefsv1.Change) {
	for _, c := range changes {
		if c.GetKind() != flarefsv1.ChangeKind_CHANGE_KIND_CONTENT {
			continue
		}
		e, ok := f.Known(c.GetId())
		if !ok {
			continue
		}
		f.hmu.Lock()
		hs := slices.Clone(f.handles[c.GetId()])
		f.hmu.Unlock()
		for _, h := range hs {
			h.noteVersion(e)
		}
	}
}

// Reset clears both caches, for a reconnect that couldn't catch up.
func (f *FS) Reset() {
	f.extents.Reset()
	f.Cache.Reset()
}

// addHandle and dropHandle keep track of the open handles. addHandle marks
// an open for writing stale if a push of another Session's change, newer
// than its Generation, came before it was added.
// It registers the handle again if a reconnect came while its Open was
// under way (fenceLateOpen): opened is the reconnect round beginOpen gave.
func (f *FS) addHandle(h *handle, opened uint64) {
	f.hmu.Lock()
	defer f.hmu.Unlock()
	f.handles[h.id] = append(f.handles[h.id], h)
	if gen, ok := f.pushedDuring[h.id]; ok {
		markStale([]*handle{h}, gen, true)
	}
	f.fenceLateOpen(h, opened)
}

// markSoleHolder records that this Session holds every Handle on the file
// id, which a SetDelete has just marked Delete pending.
func (f *FS) markSoleHolder(id uint64) {
	f.hmu.Lock()
	defer f.hmu.Unlock()
	f.soleHolder[id] = true
}

// forgetSoleHolder forgets markSoleHolder's record of the file id.
func (f *FS) forgetSoleHolder(id uint64) {
	f.hmu.Lock()
	defer f.hmu.Unlock()
	delete(f.soleHolder, id)
}

// beginOpen notes an Open under way whose handle isn't added yet, from
// before its call is sent, and returns the reconnect round it began in;
// endOpen ends it, once the handle is added or the Open failed.
func (f *FS) beginOpen() uint64 {
	f.hmu.Lock()
	defer f.hmu.Unlock()
	f.opening++
	f.rmu.Lock()
	defer f.rmu.Unlock()
	return f.round
}

func (f *FS) endOpen() {
	f.hmu.Lock()
	defer f.hmu.Unlock()
	if f.opening--; f.opening == 0 {
		clear(f.pushedDuring)
	}
}

// waitCommits waits until this Session has no Commit of the file id under
// way.
func (f *FS) waitCommits(id uint64) {
	f.hmu.Lock()
	defer f.hmu.Unlock()
	for f.commits[id] > 0 {
		f.commitsDone.Wait()
	}
}

// committing reports whether this Session has a Commit of the file id
// under way.
func (f *FS) committing(id uint64) bool {
	f.hmu.Lock()
	defer f.hmu.Unlock()
	return f.commits[id] > 0
}

// inUse reports whether the file id is open here: it has a handle, an open
// to read under way, a Commit under way, or a Working copy with unsaved
// changes, which its next writer commits. The extents cache keeps such a file's list, from which a Commit
// sends only what changed (#703).
//
// The cache asks with its lock held, so the order is the extents cache's
// lock, then f.hmu, then the Working copies' Dir's: nothing may call
// f.extents while holding f.hmu or the Dir's lock. Where the answer may
// change from true to false, as when the last handle is dropped, an open
// to read ends, the last Commit ends, or a save in doubt is settled,
// f.extents.Closed is told, after f.hmu is released.
func (f *FS) inUse(id uint64) bool {
	f.hmu.Lock()
	open := len(f.handles[id]) > 0 || f.reading[id] > 0 || f.commits[id] > 0
	f.hmu.Unlock()
	return open || f.work != nil && f.work.Unsaved(id)
}

// beginRead notes an open to read the file id under way, until endRead,
// once its handle is added or it failed.
func (f *FS) beginRead(id uint64) {
	f.hmu.Lock()
	defer f.hmu.Unlock()
	f.reading[id]++
}

func (f *FS) endRead(id uint64) {
	f.hmu.Lock()
	if f.reading[id]--; f.reading[id] == 0 {
		delete(f.reading, id)
	}
	f.hmu.Unlock()
	// After f.hmu, as inUse says.
	f.extents.Closed(id)
}

// dropHandle forgets h, and reports whether releasing its Handle removes its
// file: this Session marked the file Delete pending while it held every
// Handle on it, h is the last handle to it here, and no Open under way could
// add another (#509). It's decided as h is dropped, so that of two handles
// dropped at once, one is the last.
func (f *FS) dropHandle(h *handle) (removes bool) {
	f.hmu.Lock()
	hs := slices.DeleteFunc(f.handles[h.id], func(x *handle) bool { return x == h })
	last := len(hs) == 0
	if last {
		removes = f.soleHolder[h.id] && f.opening == 0
		delete(f.handles, h.id)
		delete(f.soleHolder, h.id)
	} else {
		f.handles[h.id] = hs
	}
	f.hmu.Unlock()
	if last {
		f.extents.Closed(h.id)
	}
	return removes
}
