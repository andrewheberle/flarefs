package volume

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"math"
	"slices"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"github.com/andrewheberle/flarefs/client/internal/data"
	flarefsv1 "github.com/andrewheberle/flarefs/client/internal/gen/flarefs/v1"
	"github.com/andrewheberle/flarefs/client/internal/logattr"
	"github.com/andrewheberle/flarefs/client/internal/meta"
	"github.com/andrewheberle/flarefs/client/internal/session"
	"github.com/andrewheberle/flarefs/client/internal/tracing"
	"github.com/andrewheberle/flarefs/client/internal/vfs"
	"github.com/andrewheberle/flarefs/client/internal/work"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"
)

// handle is an open file or folder. A file's writes go to its Working copy,
// shared with every other handle on the same version of the file, and Flush
// commits it.
type handle struct {
	fs *FS
	id uint64
	// reopen is the Open that registers the Handle again after a
	// reconnect, without its path: the open's access and Share mode,
	// opening only what's there. openToSave replaces it, under mu, with its
	// own open.
	reopen   *flarefsv1.Open
	folder   bool
	writable bool
	// copy is the open's Working copy, or nil for a folder. It's the same
	// one throughout, but for an Overwrite that finds the file changed since
	// the open: that comes before the program has the open, and replaces
	// copy under mu. An overwrite of the current version keeps it.
	copy *work.Copy
	// kept is the access and Share mode the kernel keeps for the open, to
	// check this machine's later opens against (keptShareMode). A POSIX
	// open's takes no part.
	kept shareMode
	// cleaning is set as Cleanup begins. The kernel stops counting the
	// open's Share mode once Cleanup returns, whether or not its commit
	// succeeded, so clashesWithOwn stops counting it from here.
	cleaning atomic.Bool

	mu sync.Mutex
	// entry is the file as it was when it was opened, or as it last was in
	// the open's version (noteVersion).
	entry vfs.Entry
	// path is where the application opened the file, or has moved it since,
	// for a Classic open.
	path []string
	// overwrites is the Working copy's Overwrites when the application closed
	// the file (closing).
	overwrites uint64
	// gen is the file's Generation when it was opened, or overwritten: the
	// base for a Working copy that starts empty.
	gen     uint64
	created bool
	content *data.File // the server's content, read before any write
	// followed counts the reads that told the application of what a Working
	// copy had, and content didn't: content isn't the version it has read
	// then. One that turned out not to reach it is taken off (unread).
	followed atomic.Int64
	// stale is set, for an open for writing, once another Session has
	// changed the file's content since it was opened, or its save went to
	// a Conflicted copy: its reads and writes then fail until the file is
	// opened again (#434). This Session's own changes advance gen instead.
	stale bool
	// foreign is the newest Generation learned of from outside this
	// Session's own changes: other Sessions' pushes, or a reconnect.
	foreign uint64
	closed  bool
	// cleaned is set once Cleanup has released the Handle. A view can still
	// write to the file, until Close (openToSave).
	cleaned bool
	// lateLogged is set once a write refused after Cleanup is logged.
	lateLogged bool
	reg        registration
}

// newHandle returns the open file or folder for a Handle h on e, made by
// the Open o, which began in reconnect round opened (beginOpen); kept is
// the Share mode the kernel keeps for it. A file that's empty starts its
// Working copy empty, without fetching the content. An open for writing
// that finds unsaved changes from before e's Generation, with a Commit of
// them in doubt, first finds out whether e's Generation is that Commit's
// (#605).
func (f *FS) newHandle(ctx context.Context, e vfs.Entry, h uint64, empty bool, o *flarefsv1.Open, opened uint64, kept shareMode) *handle {
	fh := f.handleOn(e, h, empty, o, kept)
	if !e.Folder {
		c, behind := f.acquire(e.ID, e.Generation)
		if fh.writable && !empty && c.Unsettled(e.Generation) {
			// Settled here, or by another open meanwhile. If that can't be
			// found out now, the open's next save does.
			_, err := f.settleDoubts(ctx, e.ID, e.Generation, c)
			behind = err == nil && c.Generation() < e.Generation
		}
		fh.copy, fh.stale = c, behind && !empty
	}
	f.addOpen(fh, e, opened)
	return fh
}

// handleOn returns newHandle's open, without its Working copy and not yet
// added to the FS's opens.
func (f *FS) handleOn(e vfs.Entry, h uint64, empty bool, o *flarefsv1.Open, kept shareMode) *handle {
	want := flarefsv1.Want_WANT_FILE
	if e.Folder {
		want = flarefsv1.Want_WANT_FOLDER
	}
	return &handle{
		fs: f, id: e.ID, folder: e.Folder, entry: e, writable: o.GetAccess().GetWrite(), gen: e.Generation, created: empty, kept: kept,
		reopen: &flarefsv1.Open{
			Disposition: flarefsv1.Disposition_DISPOSITION_OPEN, Want: want,
			Access: o.GetAccess(), Share: o.GetShare(), Posix: o.GetPosix(),
		},
		reg: registration{handle: h},
	}
}

// addOpen adds h, a program's open of e that began in reconnect round opened,
// to the FS's opens. Every way a program opens a file comes here, so the next
// save of it by another Session is prefetched (prefetchOpen).
func (f *FS) addOpen(h *handle, e vfs.Entry, opened uint64) {
	if !e.Folder && h.reopen.GetPosix() {
		f.Hold(e)
	}
	f.hmu.Lock()
	defer f.hmu.Unlock()
	f.forgetPrefetch(h.id)
	f.addHandleLocked(h, opened)
}

// acquire returns the Working copy for a new open of the file id at
// Generation gen, which it shares with the opens at that Generation. Those
// of an earlier one keep theirs, so each open reads one version of the file
// throughout (ADR 0043). behind reports that there are unsaved changes based
// on an earlier Generation: the open gets their copy, which is no base for
// its own writes, so it's stale if it can write; they go to a Conflicted
// copy when their open saves. While this Session commits the file, that
// decision waits for the Commit's outcome: the Commit moves the copy on
// before anything here learns of its Generation, unless its answer didn't
// arrive, as when the connection drops once it has landed.
func (f *FS) acquire(id, gen uint64) (c *work.Copy, behind bool) {
	c, behind = f.work.AcquireAt(id, gen)
	if behind && f.committing(id) {
		f.waitCommits(id)
		f.work.Release(c)
		c, behind = f.work.AcquireAt(id, gen)
	}
	f.resettle(id)
	return c, behind
}

// errStale is the error of a read or write through an open for writing
// that another Session's change has made stale.
func (h *handle) errStale() error {
	return fmt.Errorf("file %d: %w", h.id, vfs.ErrChangedElsewhere)
}

// checkStale returns errStale's error if h is an open for writing that's
// stale.
func (h *handle) checkStale() error {
	if !h.writable {
		return nil
	}
	h.mu.Lock()
	stale, known := h.stale, h.content != nil
	h.mu.Unlock()
	if !stale || h.late() && (known || h.copy.HasContent()) {
		return nil
	}
	return h.errStale()
}

// late reports whether the application has closed the file, so that what
// still reads and writes through h is a view of it (ADR 0047). The view keeps
// to the version it shows, and its changes go to a Conflicted copy if the
// file has moved on, so h isn't stale while it has that version.
func (h *handle) late() bool { return h.cleaning.Load() }

// closing notes that the application is closing the file.
func (h *handle) closing() {
	if h.copy != nil && !h.late() {
		n := h.copy.Overwrites()
		h.mu.Lock()
		h.overwrites = n
		h.mu.Unlock()
	}
	h.cleaning.Store(true)
}

// beginCommit and endCommit bracket a Commit of the file id by this
// Session. When the file's last one ends, an open that learned of a newer
// Generation meanwhile, which its Commit didn't make, goes stale.
func (f *FS) beginCommit(id uint64) {
	f.hmu.Lock()
	defer f.hmu.Unlock()
	f.commits[id]++
}

func (f *FS) endCommit(id uint64) {
	f.hmu.Lock()
	if f.commits[id]--; f.commits[id] > 0 {
		f.hmu.Unlock()
		return
	}
	delete(f.commits, id)
	f.commitsDone.Broadcast()
	// Under the same lock as the count, so a Commit starting now, whose
	// Generation a reconnect may record before it lands, waits for this.
	for _, h := range f.handles[id] {
		h.settleForeign()
	}
	f.hmu.Unlock()
	// After f.hmu, as inUse says.
	f.extents.Closed(id)
}

// settleIfIdle settles h as endCommit would, if this Session has no Commit
// of its file under way; one that has will settle it when it ends.
func (f *FS) settleIfIdle(h *handle) {
	f.hmu.Lock()
	defer f.hmu.Unlock()
	if f.commits[h.id] == 0 {
		h.settleForeign()
	}
}

// settleForeign marks h stale if it learned of a Generation newer than its
// own from outside this Session, unless a Commit of its Working copy is in
// doubt (ownMaybe). f.hmu is held, so no Commit of the file starts
// meanwhile.
func (h *handle) settleForeign() {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.writable && h.foreign > h.gen && !h.ownMaybe() {
		h.stale = true
	}
}

// ownMaybe reports whether a newer Generation h learns of may be its own:
// a Commit of its Working copy is in doubt. Its next save finds out, and
// makes a Conflicted copy if it isn't (#605). h.mu is held.
func (h *handle) ownMaybe() bool { return h.copy != nil && h.copy.InDoubt() }

// isStale reports whether h is stale.
func (h *handle) isStale() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.stale
}

// changedElsewhere marks stale the opens for writing of the file id that
// were opened before Generation gen: another Session's, or one that a
// conflicted Commit was refused on top of. With sharing, it marks only those
// that share that Working copy. It returns how many it marked. Unlike a
// push's, the Generation is known not to be this Session's own.
func (f *FS) changedElsewhere(id, gen uint64, sharing *work.Copy) int {
	f.hmu.Lock()
	hs := slices.Clone(f.handles[id])
	f.hmu.Unlock()
	if sharing != nil {
		hs = slices.DeleteFunc(hs, func(h *handle) bool {
			h.mu.Lock()
			defer h.mu.Unlock()
			return h.copy != sharing
		})
	}
	return markStale(hs, gen, false)
}

// markStale marks stale those of hs that are opens for writing at a
// Generation before gen, and returns how many. With mayBeOwn, gen may be
// this Session's own, so it only notes it for those whose Working copy has a
// Commit in doubt (ownMaybe).
func markStale(hs []*handle, gen uint64, mayBeOwn bool) int {
	marked := 0
	for _, h := range hs {
		h.mu.Lock()
		if h.writable && gen > h.foreign {
			h.foreign = gen
		}
		if h.writable && !h.stale && gen > h.gen && (!mayBeOwn || !h.ownMaybe()) {
			h.stale = true
			marked++
		}
		h.mu.Unlock()
	}
	return marked
}

// advanced records that this Session moved the file id's content on to
// gen, through an open that shares the Working copy c, so the others that
// share it don't take that for another Session's change. Those that don't
// are reading an earlier version, and stay on it. With empty, the content is
// now empty.
func (f *FS) advanced(id, gen uint64, empty bool, c *work.Copy) {
	c.Advance(gen)
	f.hmu.Lock()
	hs := slices.Clone(f.handles[id])
	f.hmu.Unlock()
	for _, h := range hs {
		h.mu.Lock()
		switch {
		case h.copy != c:
		case h.stale || gen <= h.gen:
		case h.foreign > gen:
			// Another Session's change came after this one.
			h.stale = true
		default:
			h.gen, h.created, h.content = gen, empty, nil
		}
		h.mu.Unlock()
	}
}

// ReadAt implements vfs.File: the Working copy if there's one, and the
// server's content otherwise.
func (h *handle) ReadAt(ctx context.Context, p []byte, off int64) (int, error) {
	n, _, err := h.read(ctx, p, off)
	return n, err
}

// read is ReadAt. followed is whether it counted in h.followed.
func (h *handle) read(ctx context.Context, p []byte, off int64) (n int, followed bool, err error) {
	if h.folder {
		return 0, false, vfs.ErrIsFolder
	}
	if err := h.checkStale(); err != nil {
		return 0, false, err
	}
	if h.copy.HasContent() {
		n, err := h.copy.ReadAt(ctx, p, off)
		if !errors.Is(err, work.ErrNoContent) {
			// The end of the file tells of the Working copy too, if content
			// goes on past it.
			if n > 0 || errors.Is(err, io.EOF) && !h.endsBy(off) {
				h.followed.Add(1)
				followed = true
			}
			return n, followed, err // io.EOF stays bare, as io.ReaderAt says
		}
	}
	content, err := h.serverContent(ctx)
	if err != nil {
		return 0, false, err
	}
	n, err = content.ReadAt(ctx, p, off)
	return n, false, err
}

// endsBy reports whether the server's content is known to end by off.
func (h *handle) endsBy(off int64) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.content != nil && h.content.Size() <= off
}

// unread takes back a read that counted in h.followed, as its result was
// thrown away. Counting, rather than marking, leaves the others' alone.
func (h *handle) unread() { h.followed.Add(-1) }

var _ vfs.Versioned = (*handle)(nil)

// Version implements vfs.Versioned: opens of one version share a Working
// copy.
func (h *handle) Version() any { return h.copy }

// Superseded implements vfs.Versioned.
func (h *handle) Superseded(gen uint64) bool {
	if h.folder || !h.fs.work.Behind(h.copy, gen) {
		return false
	}
	// It may be this Session's own Commit, whose answer hasn't arrived, as
	// when the connection drops once it has landed: a reconnect can learn of
	// its Generation before the Working copy goes on to it.
	h.fs.waitCommits(h.id)
	return h.fs.work.Behind(h.copy, gen)
}

// noteVersion notes e, the file as this Session last knew it, if that's in
// the open's version.
func (h *handle) noteVersion(e vfs.Entry) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.copy != nil && e.Generation == h.copy.Generation() {
		h.entry = e
	}
}

// At implements vfs.Versioned. The size is that of what's read, and the
// times are the version's last, as far as they're known (noteVersion), or
// those of what's still to be saved. If the file was overwritten here since
// the application closed it, a view still shows what was there before.
func (h *handle) At(e vfs.Entry) vfs.Entry {
	h.mu.Lock()
	entry, content, created, overwrites := h.entry, h.content, h.created, h.overwrites
	h.mu.Unlock()
	e.Size, e.Written, e.Changed = entry.Size, entry.Written, entry.Changed
	switch v, ok := h.copy.View(); {
	case ok && h.late() && v.Overwrites != overwrites:
	case ok && v.Dirty:
		return withUnsaved(e, v)
	case ok:
		e.Size = uint64(v.Size)
	case content != nil:
		e.Size = uint64(content.Size())
	case created:
		e.Size = 0
	}
	return e
}

// asOpened returns the server's content if it's all that has been read through
// h: the version it opened, which needs nothing of this Session's. It
// returns nil if h has read, or gone on to, what this machine wrote.
func (h *handle) asOpened() *data.File {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.followed.Load() > 0 {
		return nil
	}
	return h.content
}

// serverContent returns the server's content, fetching its extents the
// first time. A file just created is empty, so it needs no call.
func (h *handle) serverContent(ctx context.Context) (*data.File, error) {
	h.mu.Lock()
	content, created, gen := h.content, h.created, h.gen
	h.mu.Unlock()
	if content != nil {
		return content, nil
	}
	c := data.Content{Generation: gen}
	if !created {
		var err error
		if c, err = h.fs.extents.Get(ctx, h.id); err != nil {
			return nil, err
		}
	}
	content = data.NewFile(h.fs.chunks, c)
	// Both locks, so that no push comes between the two changes.
	h.fs.hmu.Lock()
	defer h.fs.hmu.Unlock()
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.content != nil {
		return h.content, nil // a read at the same time got it first
	}
	h.content = content
	if c.Generation > gen {
		// Another Session saved the file since the open, or its push is still
		// on its way. The open goes on to read that version, as if opened
		// since, so the next save is prefetched too.
		h.fs.forgetPrefetch(h.id)
	}
	return content, nil
}

// newest is the newest Generation of the file that h is known to have opened,
// or to read.
func (h *handle) newest() uint64 {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.content != nil {
		return max(h.gen, h.content.Content().Generation)
	}
	return h.gen
}

// WriteAt implements vfs.File. A write that fails after the application has
// closed the file is logged, once: it came through a view, and a program
// that doesn't flush the view isn't told (ADR 0047). One to a file that this
// machine has replaced since is dropped, and succeeds, as on a local disk.
func (h *handle) WriteAt(ctx context.Context, p []byte, off int64) (int, error) {
	n, err := h.writeAt(ctx, p, off)
	if err != nil && h.late() {
		// Asked after the write, as the file can be replaced during it.
		if h.copy != nil && h.copy.Gone() {
			return len(p), nil
		}
		h.logLateWrite(ctx, err)
	}
	return n, err
}

// logLateWrite logs that a late write failed with err, the first time it's
// called.
func (h *handle) logLateWrite(ctx context.Context, err error) {
	h.mu.Lock()
	log := !h.lateLogged
	h.lateLogged = true
	path := h.path
	h.mu.Unlock()
	if !log {
		return
	}
	h.fs.log.WarnContext(ctx, "can't keep what a program wrote through its view of a file after closing it: that's lost",
		slog.Uint64("id", h.id), tracing.LogPath("file", path), logattr.Local("err", err))
}

func (h *handle) writeAt(ctx context.Context, p []byte, off int64) (int, error) {
	if err := h.canWrite(); err != nil {
		return 0, err
	}
	if h.late() {
		return h.writeLate(ctx, p, off)
	}
	if err := h.fill(ctx, false); err != nil {
		return 0, err
	}
	end := off + int64(len(p))
	if v, ok := h.copy.View(); ok && v.Size > end {
		end = v.Size
	}
	done, err := h.reserve(ctx, end)
	if err != nil {
		return 0, err
	}
	defer done()
	return h.copy.WriteAt(ctx, p, off)
}

// writeLate is writeAt for a view that has outlived the file's close. It
// doesn't extend the file (winfsp.FS.Write).
func (h *handle) writeLate(ctx context.Context, p []byte, off int64) (int, error) {
	if h.copy.Abandoned() {
		// A program here replaced the file, so WriteAt drops this. Or one
		// deleted it, and another Session has called that off since: what the
		// view showed besides this went with the delete.
		return 0, fmt.Errorf("file %d: the version in view was deleted here: %w", h.id, fs.ErrNotExist)
	}
	h.mu.Lock()
	overwrites := h.overwrites
	h.mu.Unlock()
	h.leaveIfMovedOn(ctx)
	if err := h.fill(ctx, false); err != nil {
		return 0, err
	}
	n, err := h.copy.WriteLateAt(ctx, p, off, overwrites)
	if errors.Is(err, work.ErrOverwritten) {
		return n, h.errStale()
	}
	return n, err
}

// leaveIfMovedOn leaves the Working copy to the opens of its version if
// another Session has saved or deleted the file since, as the file's next
// open would: a late write is about to change it, and mustn't reach a newer
// version, nor count as its growth.
func (h *handle) leaveIfMovedOn(ctx context.Context) {
	moved := func() uint64 {
		e, err := h.fs.Cache.GetInfo(ctx, h.id)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			return math.MaxUint64
		case err != nil || e.Generation <= h.copy.Generation() && !h.copy.Unsettled(e.Generation):
			return 0 // if that isn't known, the save finds out
		}
		return e.Generation
	}
	gen := moved()
	if gen > 0 && h.fs.committing(h.id) {
		// It may be this Session's own Commit's Generation, which the
		// Working copy hasn't gone on to yet, as when the connection drops
		// once it has landed.
		h.fs.waitCommits(h.id)
		gen = moved()
	}
	if gen > 0 && gen < math.MaxUint64 && h.copy.InDoubt() {
		// It may be its own Commit's, whose reply was lost. If it isn't, or
		// that can't be found out now, the save does: through the file, which
		// refuses it if another Session moved the file on.
		_, _ = h.fs.settleDoubts(ctx, h.id, gen, h.copy)
		return
	}
	h.fs.work.LeaveCopy(h.copy, gen)
	h.fs.resettle(h.id)
}

// older reports whether the Working copy is an older version's.
func (h *handle) older() bool { return h.fs.work.Current(h.id) != h.copy }

// reserve reserves the growth of the file that taking the Working copy to
// size bytes may add, as FS.reserve does. An older version's is no growth of
// the file: its changes go to a Conflicted copy, whose room the server
// checks.
func (h *handle) reserve(ctx context.Context, size int64) (done func(), err error) {
	if h.older() {
		return func() {}, nil
	}
	return h.fs.reserve(ctx, h.id, size, h.fs.growthOf(h.id), h.committed)
}

// committed is the file's entry as the server has it, whose size its
// Working copy's growth is counted from (ADR 0037).
func (h *handle) committed(ctx context.Context) (vfs.Entry, error) {
	return h.fs.Cache.GetInfo(ctx, h.id)
}

// Truncate implements vfs.File. Truncating to zero starts the Working copy
// empty, without fetching the content it replaces, and that counts as a
// write of the file's content, if it had any, as cutting it would.
func (h *handle) Truncate(ctx context.Context, size int64) error {
	if err := h.canWrite(); err != nil {
		return err
	}
	emptied := size == 0 && !h.copy.HasContent()
	if err := h.fill(ctx, size == 0); err != nil {
		return err
	}
	done, err := h.reserve(ctx, size)
	if err != nil {
		return err
	}
	defer done()
	if err := h.copy.Truncate(ctx, size); err != nil {
		return err
	}
	if emptied {
		if e, err := h.committed(ctx); err == nil && e.Size > 0 {
			h.copy.Touch()
		}
	}
	return nil
}

func (h *handle) canWrite() error {
	switch {
	case h.folder:
		return vfs.ErrIsFolder
	case !h.writable:
		return vfs.ErrNotWritable
	}
	return h.checkStale()
}

// fill gives the Working copy content if it has none yet: the server's
// content, or nothing if empty is set. The server's content isn't fetched:
// the Working copy is sparse, and reads what hasn't been written from the
// content's chunks (#371). It's fetched whole only if it can't be sparse.
func (h *handle) fill(ctx context.Context, empty bool) (err error) {
	if h.copy.HasContent() {
		return nil
	}
	h.mu.Lock()
	created, gen, content := h.created, h.gen, h.content
	st := work.State{Generation: gen, Path: h.path}
	h.mu.Unlock()
	if h.late() && content != nil && content.Content().Generation == h.copy.Generation() {
		// The view's version, whatever has become of the file. The Commit
		// gives it the path the file has by then, if it's still there.
		return h.fillWith(ctx, st, content.Content())
	}
	if path, err := h.fs.Path(ctx, h.id); err == nil {
		st.Path = path
	}
	if !created {
		// The application read the Generation it opened, so writes go on
		// that one only: if another Session has moved the file on since,
		// they'd mix its content with what the application cached (#434).
		e, err := h.fs.Cache.GetInfo(ctx, h.id)
		if err != nil {
			return err
		}
		if err := h.sameGeneration(e.Generation); err != nil {
			return err
		}
	}
	if empty || created {
		return h.copy.Fill(st, nil)
	}
	c, err := h.fs.extents.Get(ctx, h.id)
	if err != nil {
		return err
	}
	if err := h.sameGeneration(c.Generation); err != nil {
		return err
	}
	return h.fillWith(ctx, st, c)
}

// fillWith gives the Working copy the server's content c.
func (h *handle) fillWith(ctx context.Context, st work.State, c data.Content) (err error) {
	ctx, span := tracing.Start(ctx, "fill")
	defer tracing.End(span, &err)
	tracing.SetID(span, h.id)
	st.Generation = c.Generation
	if span.IsRecording() {
		span.SetAttributes(attribute.Int64("flarefs.bytes", c.Size))
	}
	// The extents become the Working copy's base, so even its first Commit
	// cuts only what changed (#370).
	pieces := make([]work.Piece, len(c.Extents))
	for i, e := range c.Extents {
		pieces[i] = work.Piece{Hash: e.Hash, Offset: e.Offset, Length: e.Length}
	}
	err = h.copy.FillSparse(ctx, st, pieces, c.Size)
	if !errors.Is(err, work.ErrNotSparse) {
		if err == nil && span.IsRecording() {
			span.SetAttributes(attribute.Bool("flarefs.sparse", true))
		}
		return err
	}
	if span.IsRecording() {
		span.SetAttributes(attribute.Bool("flarefs.sparse", false))
	}
	src := data.NewFile(h.fs.chunks, c)
	return h.copy.FillFrom(st, pieces, func(w io.Writer) error {
		_, err := io.Copy(w, io.NewSectionReader(readerAt{ctx, src}, 0, c.Size))
		return err // Fill wraps it
	})
}

// sameGeneration checks that gen, the file's Generation as this Session
// knows it, is no later than the one h was opened at, or its own last
// Commit's, and marks h stale if not.
func (h *handle) sameGeneration(gen uint64) error {
	h.mu.Lock()
	stale := gen > h.gen
	if stale {
		h.stale = true
	}
	h.mu.Unlock()
	if stale {
		return h.errStale()
	}
	return nil
}

// Flush implements vfs.File: it commits the Working copy if it's dirty
// (ADR 0009). After a reconnect it waits for the Handle to be registered
// again; if that failed, the changes go to a Conflicted copy. An open
// that can't write commits nothing, even if another has written. Neither
// does one of a file this machine has deleted. A save that goes to a
// Conflicted copy fails with vfs.ErrChangedElsewhere, and so do this
// Session's opens for writing of the file from then on (#434). After
// Cleanup has released the Handle, what was written since goes through one
// opened for it (openToSave).
func (h *handle) Flush(ctx context.Context) error {
	if !h.writable || h.folder || h.copy.Abandoned() {
		return nil
	}
	st := h.copy.State()
	if !st.Dirty {
		return nil
	}
	h.mu.Lock()
	cleaned := h.cleaned
	h.mu.Unlock()
	if cleaned {
		h.leaveIfMovedOn(ctx)
		if !h.copy.State().Dirty {
			// A save whose reply was lost had landed (settleDoubts).
			return nil
		}
		if h.older() {
			// The server would refuse to save it on top of a newer version,
			// or has no file to save it to.
			_, err := h.fs.commit(ctx, h.copy, h.id, 0, true)
			if errors.Is(err, errConflicted) {
				return fmt.Errorf("%w: %w", vfs.ErrChangedElsewhere, err)
			}
			return err
		}
		if err := h.openToSave(ctx); err != nil {
			return err
		}
		defer h.releaseAtCleanup(ctx, func() { h.fs.StaleIfDeletePending(h.id) })
	}
	var err error
	for prev := uint64(0); ; {
		id, rerr := h.registered(ctx)
		lost := errors.Is(rerr, errLost)
		if h.copy.Abandoned() {
			return nil
		}
		if rerr != nil && !lost {
			return rerr
		}
		_, err = h.fs.commit(ctx, h.copy, h.id, id, lost)
		// A reconnect during the Commit, after it took the Handle's ID,
		// registered the Handle again under a new one, or lost it: commit
		// again through that.
		if code(err) != flarefsv1.Code_CODE_NO_HANDLE || id == prev {
			break
		}
		prev = id
		if again, rerr := h.registered(ctx); rerr == nil && again == id {
			break
		}
	}
	if errors.Is(err, errConflicted) {
		// commit marked this open, and the others it shared the Working
		// copy with, stale.
		return fmt.Errorf("%w: %w", vfs.ErrChangedElsewhere, err)
	}
	if err == nil && h.isStale() {
		// Another flush of the same changes went to a Conflicted copy
		// first, leaving none for this one to commit.
		return h.errStale()
	}
	return err
}

// Close implements vfs.File: it lets go of the Working copy and releases
// the Handle, unless Cleanup has, without waiting for the reply (see
// FS.releaseLater). A Release that fails is logged rather than returned.
func (h *handle) Close() error {
	h.mu.Lock()
	closed := h.closed
	h.closed = true
	reg := h.reg
	h.mu.Unlock()
	if closed {
		return nil
	}
	h.fs.dropHandle(h)
	if h.copy != nil {
		h.fs.work.Release(h.copy)
		if h.copy.Gone() {
			h.fs.dropped(h.id)
		}
		if h.reopen.GetPosix() {
			h.fs.Unhold(h.id)
		}
	}
	// A Handle being registered again is released by the round that
	// registers it; a lost one, or one not yet registered, isn't held.
	if reg.state != registered || reg.handle == 0 {
		return nil
	}
	// Without waiting for the reply, as at Cleanup. Another Session may
	// have marked the file, so this release removes it; the server says
	// nothing to this Session when it does. So the file's entry is dropped
	// once the Release is sent, for the next lookup to reach the server
	// after it, and again once it's answered.
	stale := func() { h.fs.StaleIfDeletePending(h.id) }
	h.fs.releaseLater(context.Background(), h.id, reg.handle, stale)
	stale()
	return nil
}

// release releases a Handle.
func (f *FS) release(ctx context.Context, handle uint64) error {
	_, err := f.call.Call(ctx, &flarefsv1.ClientMessage{Call: &flarefsv1.ClientMessage_Release{Release: &flarefsv1.Release{Handle: handle}}})
	if err != nil {
		return fmt.Errorf("releasing Handle %d: %w", handle, err)
	}
	return nil
}

// releaseLater releases a Handle on the file with the ID id without waiting
// for the reply, which would cost a round trip on every close (#125). The
// Release is written before it returns, so this Session's later calls
// reach the server after it. afterReply, if not nil, is called once the
// server has answered. A Release that fails is logged. While the connection is down
// it isn't sent: the server released the Session's Handles as it ended the
// Session, and the reconnect doesn't register this one again.
func (f *FS) releaseLater(ctx context.Context, id, handle uint64, afterReply func()) {
	ctx = context.WithoutCancel(ctx)
	wait, err := f.call.Send(ctx, &flarefsv1.ClientMessage{Call: &flarefsv1.ClientMessage_Release{Release: &flarefsv1.Release{Handle: handle}}})
	if err != nil {
		f.logRelease(ctx, id, handle, err)
		f.releaseAfterReconnect(ctx, handle, err, afterReply)
		return
	}
	go func() {
		_, err := wait(ctx)
		if afterReply != nil {
			afterReply()
		}
		if err != nil {
			f.logRelease(ctx, id, handle, err)
			f.releaseAfterReconnect(ctx, handle, err, afterReply)
		}
	}()
}

// logRelease logs a Release sent by releaseLater that failed: at debug
// level if the connection went, as the server releases a Session's Handles
// as it ends the Session.
func (f *FS) logRelease(ctx context.Context, id, handle uint64, err error) {
	level := slog.LevelWarn
	if errors.Is(err, session.ErrDisconnected) || errors.Is(err, session.ErrConnectionLost) || errors.Is(err, session.ErrClosed) {
		level = slog.LevelDebug
	}
	f.log.Log(ctx, level, "releasing a Handle", slog.Uint64("id", id), slog.Uint64("handle", handle), slog.Any("err", err))
}

// releaseRetry is how long releaseAfterReconnect waits between tries.
var releaseRetry = 2 * time.Second

// releaseAfterReconnect sends a Release again, in the background, until it
// reaches the server, if err says it didn't because the connection went: a
// resumed Session keeps its Handles (ADR 0040). A call fails at once once
// the reconnect timeout has passed, though the Session goes on reconnecting
// and can still be resumed, so it tries again every releaseRetry until the
// server answers or the Session ends. If the Session wasn't resumed, the
// server has released the Handle, and refuses this; it's safe, as the
// server never reuses a Handle's ID, and releases only the Session's own.
// afterReply, if not nil, is called once the server has answered, as the
// Release may have changed what a lookup since the reconnect cached.
func (f *FS) releaseAfterReconnect(ctx context.Context, handle uint64, err error, afterReply func()) {
	if !disconnected(err) {
		return
	}
	ctx = context.WithoutCancel(ctx)
	go func() {
		for {
			err := f.release(ctx, handle)
			if !disconnected(err) {
				if afterReply != nil {
					afterReply()
				}
				if err != nil {
					f.log.Debug("releasing a Handle once reconnected", slog.Uint64("handle", handle), slog.Any("err", err))
				}
				return
			}
			time.Sleep(releaseRetry)
		}
	}()
}

// disconnected reports whether err says a call didn't reach the server, or
// its reply didn't come back, because the connection went.
func disconnected(err error) bool {
	return errors.Is(err, session.ErrDisconnected) || errors.Is(err, session.ErrConnectionLost)
}

// errConflicted says a Working copy's changes went to a Conflicted copy.
var errConflicted = fmt.Errorf("committed as a Conflicted copy: %w", work.ErrSavedElsewhere)

// errAbandoned says this machine deleted the file, so its changes aren't to
// be saved.
var errAbandoned = errors.New("the file was deleted on this machine")

// commit commits a dirty Working copy through the Handle. If another
// Session committed the file first, or the Handle was lost in a reconnect,
// the changes go to a Conflicted copy beside it, the Working copy is
// dropped unless it was written during the Commit, and it returns
// errConflicted. If this machine deletes the file meanwhile, a Commit that
// fails returns nil, and nothing is saved beside the file; one already under
// way may still reach the file, which has no name.
func (f *FS) commit(ctx context.Context, c *work.Copy, id, handle uint64, lost bool) (base uint64, err error) {
	f.beginCommit(id)
	defer f.endCommit(id)
	ctx, span := tracing.Start(ctx, "commit")
	start := time.Now()
	defer func() {
		if f.obs != nil {
			f.obs.ObserveCommit(ctx, time.Since(start), err)
		}
		// The changes are saved: a Conflicted copy isn't a failure.
		traced := err
		if errors.Is(traced, errConflicted) {
			span.SetAttributes(attribute.Bool("flarefs.conflicted", true))
			traced = nil
		}
		tracing.End(span, &traced)
	}()
	tracing.SetID(span, id)
	// Only the current Working copy counts as growth of the file. It may not
	// be current once its changes are saved elsewhere.
	counted := f.work.Current(id) == c
	committed := int64(-1)
	var gen uint64   // the Generation the Commit made
	var set settings // what the Commit sets, zero if there was none to make
	err = c.Commit(ctx, f.obs, func(content io.ReaderAt, size int64, pieces []work.Piece, st work.State) (uint64, error) {
		set = settingsOf(st)
		// The Generation this snapshot is based on, which a conflict is
		// refused on top of.
		base = st.Generation
		if c.Abandoned() {
			return 0, errAbandoned
		}
		var e vfs.Entry
		var err error
		if !lost {
			e, err = f.commitPieces(ctx, c, id, handle, st.Generation, set, content, size, pieces, nil)
			if code(err) == flarefsv1.Code_CODE_STALE_GENERATION && len(st.Doubts) > 0 {
				e, base, err = f.commitOnOwn(ctx, c, id, handle, base, err, st, set, content, size, pieces)
			}
		}
		if code(err) == flarefsv1.Code_CODE_NO_SPACE {
			if path, err := f.Path(ctx, id); err == nil {
				st.Path = path
			}
			f.log.WarnContext(ctx, "the Volume is full: can't save this machine's changes to the file, which are kept for its next save or the next start",
				tracing.LogPath("file", st.Path))
			return 0, fmt.Errorf("%w: %w", vfs.ErrNoSpace, err)
		}
		if err == nil && !lost {
			// Settled as soon as the server has it, so the Usage push
			// that follows counts it once (ADR 0037).
			committed, gen = size, e.Generation
			f.savedCopy(id, gen, uint64(size), c)
		}
		if lost || code(err) == flarefsv1.Code_CODE_STALE_GENERATION {
			path, err := f.Path(ctx, id)
			gone := errors.Is(err, fs.ErrNotExist)
			if err == nil {
				st.Path = path
			}
			if c.Abandoned() {
				return 0, errAbandoned
			}
			where, err := f.saveBeside(ctx, st, false, content, size, pieces, c.Abandoned, c.SetBeside)
			if err != nil {
				return 0, err
			}
			msg := "another machine changed the file first: saved this machine's changes as a Conflicted copy"
			switch {
			case lost && !counted && gone:
				msg = "another machine deleted the file first: saved this machine's changes as a Conflicted copy"
			case lost && counted:
				msg = "the file couldn't be opened again to save it, after a reconnect or for writes made after its close: saved this machine's changes as a Conflicted copy"
			}
			f.log.WarnContext(ctx, msg, tracing.LogPath("file", st.Path), tracing.LogPath("conflicted_copy", where))
			// The changes are saved, in the Conflicted copy, but not in the
			// file, which the application must be told. So are the opens of
			// the Generation the Commit was based on, which shared the
			// Working copy; one opened since, at a later Generation, carries
			// on. Marked before the Working copy is let go, so a flush of the
			// same changes waiting on it finds its open stale.
			//
			// Without the server's word that there's a newer Generation, only
			// the opens that share the Working copy are on what was saved.
			var sharing *work.Copy
			if lost {
				sharing = c
			}
			f.changedElsewhere(id, base+1, sharing)
			return 0, errConflicted
		}
		if err != nil {
			return 0, err
		}
		return gen, nil
	})
	if errors.Is(err, errConflicted) {
		// The refusal says the file has a newer Generation: drop what's
		// cached of it now, rather than wait for the push.
		f.Apply([]*flarefsv1.Change{{Id: id, Kind: flarefsv1.ChangeKind_CHANGE_KIND_CONTENT}})
		// Its changes are saved in the Conflicted copy, which the server
		// counts. Writes made during the Commit are kept in the Working
		// copy: count them against the file's size as it now is.
		if counted {
			f.keptAfterConflict(ctx, id, f.growthOf(id))
		} else {
			f.resettle(id)
		}
		// Attributes set on the file while the Commit ran are the file's, not
		// the Conflicted copy's.
		if a := c.TakeAttributes(); a != nil {
			if _, err := f.setInfoCall(ctx, id, vfs.Info{Attributes: a}); err != nil {
				f.log.WarnContext(ctx, "can't set the attributes held for a file whose changes went to a Conflicted copy", slog.Uint64("id", id), slog.Any("err", err))
			}
		}
		return base, errConflicted
	}
	if committed >= 0 {
		// Settled again now the Working copy says whether anything
		// written during the Commit is still unsaved, even if saving its
		// state failed.
		f.savedCopy(id, gen, uint64(committed), c)
	}
	if err != nil && c.Abandoned() {
		// This machine deleted the file during the Commit, so however it
		// failed, there's nothing left to save.
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	// This Session's own Commit: its other opens of the file go on.
	f.advanced(id, gen, false, c)
	// Held while another Commit ran, too late for it, or attributes that the
	// server may not have applied.
	left := takeSettings(c)
	if left.attributes == nil && set.attributes != nil && !*set.applied {
		left.attributes = set.attributes
	}
	if !left.isZero() {
		if _, err := f.setInfoCall(ctx, id, left.info()); err != nil {
			return 0, err
		}
	}
	return 0, nil
}

// settings are what a Commit sets besides the content: the times held for it,
// and the attributes an overwrite left for it, or nil.
type settings struct {
	times      work.Times
	attributes *uint32
	// applied is set to true once the server's answer shows it gave the file
	// the attributes. It may not have: a Commit can wait for a reconnect, and
	// reach an older server than the one its overwrite was made on.
	applied *bool
}

func settingsOf(st work.State) settings {
	return settings{times: st.Times, attributes: st.Attributes, applied: new(bool)}
}

// info is s as a SetInfo takes it.
func (s settings) info() vfs.Info {
	return vfs.Info{Attributes: s.attributes, Created: timeOf(s.times.Created), Written: timeOf(s.times.Written), Changed: timeOf(s.times.Changed)}
}

// answered notes whether e, the file as a Commit's answer has it, has the
// attributes. The server sets archive with any Commit.
func (s settings) answered(e vfs.Entry) {
	if s.attributes != nil {
		*s.applied = (e.Attributes^*s.attributes)&settableAttributes&^archive == 0
	}
}

func (s settings) isZero() bool { return s.times.IsZero() && s.attributes == nil }

// takeSettings returns what c still holds for a Commit though it's clean, as
// it was held while the last one ran, too late for it.
func takeSettings(c *work.Copy) settings {
	times, _ := c.TakeTimes()
	return settings{times: times, attributes: c.TakeAttributes()}
}

// takesAttributes reports whether the server applies a Commit's attributes.
func (f *FS) takesAttributes() bool { return f.acceptsAttributes != nil && f.acceptsAttributes() }

// commitPieces uploads what the server lacks, and commits, with the settings
// given. A chunk that went missing meanwhile is uploaded, and the
// Commit tried again once. A plan, if not nil, is what to upload instead
// of planning it. c is the Working copy the pieces are of, which goes on to
// the new Generation as the server's answer is recorded (commitCall).
func (f *FS) commitPieces(ctx context.Context, c *work.Copy, id, handle, base uint64, set settings, content io.ReaderAt, size int64, pieces []work.Piece, planned *uploadPlan) (vfs.Entry, error) {
	var plan uploadPlan
	var err error
	if planned != nil {
		plan = *planned
	} else if plan, err = f.planUploads(ctx, id, pieces, false); err != nil {
		return vfs.Entry{}, err
	}
	// Counted once: a retry checks the same chunks again.
	f.reused.Add(uint64(plan.reused))
	e, err := f.uploadAndCommit(ctx, c, id, handle, base, set, content, size, pieces, plan)
	if code(err) == flarefsv1.Code_CODE_MISSING_CHUNK {
		// A chunk seen in the Volume has gone from it, such as after garbage
		// collection condemned it: ask about every chunk, trusting neither
		// the chunk cache nor the file's cached extents, and upload what's
		// missing (ADR 0022).
		if plan, err = f.planUploads(ctx, id, pieces, true); err != nil {
			return vfs.Entry{}, err
		}
		e, err = f.uploadAndCommit(ctx, c, id, handle, base, set, content, size, pieces, plan)
	}
	return e, err
}

// uploadAndCommit uploads plan's chunks and commits pieces. When there are
// chunks to upload and the server holds Commits, the Commit goes alongside
// the uploads, marked await_chunks and listing them, and the server holds it
// until they're recorded (ADR 0021). It refuses the Commit at once if
// another chunk is missing, such as one the chunk cache wrongly said it had
// (ADR 0022). Otherwise the Commit goes after the uploads.
func (f *FS) uploadAndCommit(ctx context.Context, c *work.Copy, id, handle, base uint64, set settings, content io.ReaderAt, size int64, pieces []work.Piece, plan uploadPlan) (vfs.Entry, error) {
	if len(plan.upload) == 0 || f.holdsCommits == nil || !f.holdsCommits() {
		if err := f.uploadChunks(ctx, content, plan); err != nil {
			return vfs.Entry{}, err
		}
		e, err := f.commitCall(ctx, c, id, handle, base, set, size, pieces, nil)
		if errors.Is(err, session.ErrConnectionLost) {
			// The connection dropped before the Commit's reply arrived.
			return f.afterLostReply(ctx, c, id, handle, base, set, size, pieces, nil)
		}
		return e, inDoubt(base, err)
	}
	trace.SpanFromContext(ctx).SetAttributes(attribute.Bool("flarefs.alongside", true))
	uploaded := make(chan error, 1)
	go func() { uploaded <- f.uploadChunks(ctx, content, plan) }()
	e, err := f.commitCall(ctx, c, id, handle, base, set, size, pieces, plan.upload)
	// Wait for both, and believe the Commit's reply over the uploads': an
	// upload that reported failure may still have recorded its chunk, for
	// instance when its response was lost, and the Commit can land on it.
	upErr := <-uploaded
	if err == nil {
		return e, nil
	}
	if errors.Is(err, session.ErrConnectionLost) {
		// The connection dropped before the Commit's reply arrived.
		return f.afterLostReply(ctx, c, id, handle, base, set, size, pieces, upErr)
	}
	if upErr != nil && code(err) == flarefsv1.Code_CODE_MISSING_CHUNK {
		// Refused for the chunk that failed to upload.
		return vfs.Entry{}, upErr
	}
	return vfs.Entry{}, inDoubt(base, err)
}

// inDoubt returns err, a Commit's on top of base, as a work.InDoubtError
// if it says the Commit was sent and whether it landed isn't known: its
// connection dropped, or no reply came within the reply timeout. The
// Working copy then remembers what it sent, for the next save or open to
// find out (#605). One that failed with session.ErrDisconnected wasn't
// sent.
func inDoubt(base uint64, err error) error {
	if errors.Is(err, session.ErrConnectionLost) || errors.Is(err, session.ErrNoReply) {
		return &work.InDoubtError{Base: base, Err: err}
	}
	return err
}

// afterLostReply finishes a Commit whose connection dropped before its
// reply arrived, once any uploads alongside it have finished, upErr being
// their error. The server drops a held Commit with its connection, but one
// that landed just before may have lost only its reply, even if an upload
// reported failure after storing its chunk; a Commit the server didn't
// hold may have landed too. So if the file has moved on from base to
// exactly this content, the Commit landed. Otherwise it returns upErr if
// an upload failed, or commits again; after a reconnect, the old Handle is
// refused with CODE_NO_HANDLE, and Flush commits through the Handle
// registered in its place. If the check fails, or the Commit sent again
// loses its reply too, the Commit is in doubt (inDoubt).
func (f *FS) afterLostReply(ctx context.Context, c *work.Copy, id, handle, base uint64, set settings, size int64, pieces []work.Piece, upErr error) (vfs.Entry, error) {
	gen, _, landed, err := f.landed(ctx, c, id, []work.Doubt{{Base: base, Size: size, Pieces: pieces}})
	if err != nil {
		return vfs.Entry{}, &work.InDoubtError{Base: base, Err: err}
	}
	if !landed {
		if upErr != nil {
			return vfs.Entry{}, upErr
		}
		e, err := f.commitCall(ctx, c, id, handle, base, set, size, pieces, nil)
		return e, inDoubt(base, err)
	}
	return vfs.Entry{ID: id, Generation: gen, Size: uint64(size)}, nil
}

// landed asks for the file's extents, and whether it holds what one of
// the Commits sent, on top of its base: if so, that one landed, and the
// file's Generation is this Session's own. It returns the file's
// Generation, and the Commit that landed, which goes in the caches as
// callRecording's does. c, the Working copy the Commits are of, goes on to
// that Generation first, as in commitCall. An answer that says one landed
// counts even if the connection failed as it came: asked again, the file may
// have another Session's content by then.
func (f *FS) landed(ctx context.Context, c *work.Copy, id uint64, sent []work.Doubt) (gen uint64, which work.Doubt, landed bool, err error) {
	match := func(r *flarefsv1.GetExtentsResult) (work.Doubt, bool) {
		for _, d := range sent {
			if r.GetGeneration() > d.Base && holds(r, d.Size, d.Pieces) {
				return d, true
			}
		}
		return work.Doubt{}, false
	}
	type found struct {
		gen uint64
		d   work.Doubt
	}
	var recorded atomic.Pointer[found] // as in commitCall
	reply, err := f.callRecording(ctx, &flarefsv1.ClientMessage{Call: &flarefsv1.ClientMessage_GetExtents{GetExtents: &flarefsv1.GetExtents{Id: id}}}, func(reply *flarefsv1.Reply) {
		r := reply.GetGetExtents()
		if r == nil {
			return
		}
		if d, ok := match(r); ok {
			c.Advance(r.GetGeneration())
			// The Commit's reply, with its entry, is lost, so drop the
			// cached one. A file without a name can't be asked for again, so
			// it keeps the times it was shown with unsaved (#817).
			f.Apply([]*flarefsv1.Change{{Id: id, Kind: flarefsv1.ChangeKind_CHANGE_KIND_CONTENT}})
			f.Amend(id, func(e *vfs.Entry) {
				if v, ok := c.View(); ok && v.Dirty {
					*e = withUnsaved(*e, v)
				}
				e.Generation, e.Size = r.GetGeneration(), uint64(d.Size)
			})
			f.extents.Put(id, data.Content{Generation: r.GetGeneration(), Size: d.Size, Extents: cachedExtents(d.Pieces)})
			recorded.Store(&found{r.GetGeneration(), d})
		}
	})
	if l := recorded.Load(); l != nil {
		return l.gen, l.d, true, nil
	}
	if err != nil {
		return 0, work.Doubt{}, false, fmt.Errorf("checking whether the Commit of %d landed: %w", id, err)
	}
	r := reply.GetGetExtents()
	if r == nil {
		return 0, work.Doubt{}, false, errors.New("the server answered GetExtents with something else")
	}
	return r.GetGeneration(), work.Doubt{}, false, nil
}

// commitOnOwn is commitPieces again, for a Commit on top of base that was
// refused as stale while earlier Commits of the changes are in doubt: the
// file may have moved on through one of them (#605). If the file holds what
// one of them sent, its Generation is this Session's own, and the content is
// committed on top of it, or if it's that content, is saved already. It
// returns the base the content went on, or base and refused, the refusal,
// if none landed: another Session changed the file.
func (f *FS) commitOnOwn(ctx context.Context, c *work.Copy, id, handle, base uint64, refused error, st work.State, set settings, content io.ReaderAt, size int64, pieces []work.Piece) (vfs.Entry, uint64, error) {
	gen, d, landed, err := f.landed(ctx, c, id, st.Doubts)
	if err != nil {
		return vfs.Entry{}, base, err
	}
	if !landed {
		return vfs.Entry{}, base, refused
	}
	f.log.InfoContext(ctx, "a save whose reply was lost had landed: carrying on from it", slog.Uint64("id", id), slog.Uint64("generation", gen))
	if size != d.Size || !samePieces(pieces, d.Pieces) {
		e, err := f.commitPieces(ctx, c, id, handle, gen, set, content, size, pieces, nil)
		return e, gen, err
	}
	// Nothing was written since: the save landed. The times and attributes
	// held now went with it, unless some were held since, so they're set
	// again, which changes no content.
	if !set.isZero() {
		if _, err := f.setInfoCall(ctx, id, set.info()); err != nil {
			return vfs.Entry{}, gen, err
		}
		*set.applied = true
	}
	return vfs.Entry{ID: id, Generation: gen, Size: uint64(size)}, gen, nil
}

// settleDoubts finds out, if the Working copy c has Commits in doubt,
// whether the file, at Generation gen as this Session last heard, holds
// what one of them sent. If it does, that Generation is this Session's own:
// c goes on to it, with the opens that share it, and settleDoubts reports
// true. A check that fails is logged and returned, and settles nothing: the
// next save finds out. So it does if the file has moved on from gen, or c was
// changed by something else meanwhile, though c can be on the Generation the
// Commit made by then (landed).
func (f *FS) settleDoubts(ctx context.Context, id, gen uint64, c *work.Copy) (bool, error) {
	doubts := c.State().Doubts
	if len(doubts) == 0 {
		return false, nil
	}
	got, d, landed, err := f.landed(ctx, c, id, doubts)
	if err != nil {
		f.log.DebugContext(ctx, "checking whether a save whose reply was lost landed", slog.Uint64("id", id), slog.Any("err", err))
		return false, err
	}
	if !landed || got != gen || !c.Settle(ctx, got, d) {
		return false, nil
	}
	// Settled, c may have nothing unsaved left, which kept the file's
	// extents cached.
	defer f.extents.Closed(id)
	f.log.InfoContext(ctx, "a save whose reply was lost had landed: carrying on from it", slog.Uint64("id", id), slog.Uint64("generation", got))
	// Counted once, now the server's Used space has it.
	f.savedCopy(id, got, uint64(d.Size), c)
	f.advanced(id, got, false, c)
	// Times held since its snapshot, and any attributes, with nothing
	// written since, which no Commit will carry now, as a Commit's are
	// (FS.commit).
	if set := takeSettings(c); !set.isZero() {
		if _, err := f.setInfoCall(ctx, id, set.info()); err != nil {
			f.log.WarnContext(ctx, "can't set the times or attributes held for a save whose reply was lost", slog.Uint64("id", id), slog.Any("err", err))
		}
	}
	return true, nil
}

// samePieces says whether a and b are the same content.
func samePieces(a, b []work.Piece) bool {
	return slices.EqualFunc(a, b, func(x, y work.Piece) bool {
		return x.Hash == y.Hash && x.Length == y.Length && x.Offset == y.Offset
	})
}

// cachedExtents returns pieces as the extent cache has them.
func cachedExtents(pieces []work.Piece) []data.Extent {
	extents := make([]data.Extent, len(pieces))
	for i, p := range pieces {
		extents[i] = data.Extent{Hash: p.Hash, Offset: p.Offset, Length: p.Length}
	}
	return extents
}

// holds says whether r's content is pieces, of size bytes.
func holds(r *flarefsv1.GetExtentsResult, size int64, pieces []work.Piece) bool {
	if r.GetSize() != uint64(size) || len(r.GetExtents()) != len(pieces) {
		return false
	}
	for i, e := range r.GetExtents() {
		if e.GetLength() != pieces[i].Length || !bytes.Equal(e.GetSha256(), pieces[i].Hash[:]) {
			return false
		}
	}
	return true
}

// commitCall makes the Commit, and records the new content. The server
// sets the written and change times it isn't given to now. With chunks
// uploading alongside it, the Commit is marked await_chunks and lists them,
// and the server holds it until they're recorded. It carries only what
// changed since base if it can (deltaOf).
//
// c, the Working copy the pieces are of, goes on to the new Generation before
// the caches have it. An open made from then on, though the save hasn't
// returned, so shares c, and isn't taken for one of another Session's version
// (#685). Once that's recorded, the Commit has landed, even if the connection
// fails before the call returns: trying it again on top of base would make a
// Conflicted copy.
func (f *FS) commitCall(ctx context.Context, c *work.Copy, id, handle, base uint64, set settings, size int64, pieces, uploading []work.Piece) (vfs.Entry, error) {
	var hashes [][]byte
	if len(uploading) > 0 {
		hashes = make([][]byte, len(uploading))
		for i, p := range uploading {
			hashes[i] = p.Hash[:]
		}
	}
	extents := cachedExtents(pieces)
	// Set on another goroutine, which can still be recording the answer when
	// a call whose connection failed returns.
	var recorded atomic.Pointer[vfs.Entry]
	record := func(reply *flarefsv1.Reply) {
		if r := reply.GetCommit(); r != nil {
			e := meta.EntryOf(r)
			c.Advance(e.Generation)
			f.Saved(e)
			f.extents.Put(id, data.Content{Generation: e.Generation, Size: size, Extents: extents})
			recorded.Store(&e)
		}
	}
	send := func(delta *flarefsv1.Delta) (*flarefsv1.Reply, error) {
		cm := &flarefsv1.Commit{
			Id: id, Handle: handle, BaseGeneration: base, Size: uint64(size), Delta: delta,
			CreatedNs: nsOf(set.times.Created), WrittenNs: nsOf(set.times.Written), ChangedNs: nsOf(set.times.Changed),
			AwaitChunks: len(uploading) > 0, Uploading: hashes,
		}
		if delta == nil {
			cm.Extents = extentsOf(pieces)
		}
		if f.takesAttributes() {
			cm.Attributes = set.attributes
		}
		trace.SpanFromContext(ctx).SetAttributes(attribute.Bool("flarefs.delta", delta != nil))
		return f.callRecording(ctx, &flarefsv1.ClientMessage{Call: &flarefsv1.ClientMessage_Commit{Commit: cm}}, record)
	}
	delta := f.deltaOf(id, base, pieces)
	reply, err := send(delta)
	if delta != nil && code(err) == flarefsv1.Code_CODE_INVALID_ARGUMENT {
		// Such as by an older server, reached by a reconnect since it was
		// asked: it sees a Commit of no extents, whose size is wrong.
		f.log.WarnContext(ctx, "the server refused a Commit of only what changed: sending the whole list", slog.Uint64("id", id), slog.Any("err", err))
		reply, err = send(nil)
	}
	if err != nil {
		if e := recorded.Load(); e != nil {
			f.log.DebugContext(ctx, "a save's connection failed as its answer came: it landed", slog.Uint64("id", id), slog.Any("err", err))
			set.answered(*e)
			return *e, nil
		}
		return vfs.Entry{}, fmt.Errorf("committing %d: %w", id, err)
	}
	r := reply.GetCommit()
	if r == nil {
		return vfs.Entry{}, errors.New("the server answered Commit with something else")
	}
	e := meta.EntryOf(r)
	set.answered(e)
	return e, nil
}

// askAbove is the most a Commit uploads of chunks it hasn't seen in the
// Volume without first asking which the Volume lacks. A small edit's new
// chunks then cost no MissingChunks round trip. If the Volume has one
// already, its PUT stores nothing, wasting only the upload; with seen
// chunks skipped, that's rare (#136, ADR 0013).
const askAbove = 1 << 20

// uploadPlan is which of a Commit's chunks to upload, and how it decided.
type uploadPlan struct {
	upload []work.Piece
	// reused is how many of the distinct chunks needn't be uploaded.
	reused int
	// distinct and unseen count the chunks, and those not seen in the
	// Volume; asked says the Volume was asked which it lacks.
	distinct, unseen int
	asked            bool
}

// planUploads decides which chunks of pieces to upload: those the Volume
// may lack. A chunk in the chunk cache, which holds this Volume's chunks,
// or in the file's cached extents has been seen in the Volume, and is
// skipped. Unseen chunks totalling up to askAbove are uploaded straight
// away; above that, the Volume is asked which it lacks first. With askAll,
// every chunk is asked about.
func (f *FS) planUploads(ctx context.Context, id uint64, pieces []work.Piece, askAll bool) (uploadPlan, error) {
	inExtents := map[[32]byte]bool{}
	if c, ok := f.extents.Peek(id); ok && !askAll {
		for _, e := range c.Extents {
			inExtents[e.Hash] = true
		}
	}
	distinct := map[[32]byte]bool{}
	var unseen []work.Piece
	var unseenBytes int64
	for _, p := range pieces {
		if distinct[p.Hash] {
			continue
		}
		distinct[p.Hash] = true
		if !askAll && (inExtents[p.Hash] || (f.chunks != nil && f.chunks.Has(p.Hash))) {
			continue
		}
		unseen = append(unseen, p)
		unseenBytes += int64(p.Length)
	}
	plan := uploadPlan{upload: unseen, distinct: len(distinct), unseen: len(unseen)}
	plan.asked = len(unseen) > 0 && (askAll || unseenBytes > askAbove)
	if plan.asked {
		var err error
		if plan.upload, err = f.missingOf(ctx, unseen); err != nil {
			return uploadPlan{}, err
		}
		f.noteSeen(unseen, plan.upload)
	}
	plan.reused = max(len(distinct)-len(plan.upload), 0)
	return plan, nil
}

// noteSeen notes that the Volume has those of the chunks asked about that
// aren't missing, so a Commit needn't ask again about one that's cached.
func (f *FS) noteSeen(asked, missing []work.Piece) {
	if f.chunks == nil {
		return
	}
	lacks := make(map[[32]byte]bool, len(missing))
	for _, p := range missing {
		lacks[p.Hash] = true
	}
	for _, p := range asked {
		if !lacks[p.Hash] {
			f.chunks.Seen(p.Hash)
		}
	}
}

// uploadChunks uploads plan's chunks, up to data.BulkTransfers at once.
// Each chunk uploaded goes into the chunk cache too, so reading it back
// needs no download.
func (f *FS) uploadChunks(ctx context.Context, content io.ReaderAt, plan uploadPlan) (err error) {
	ctx, span := tracing.Start(ctx, "upload missing chunks")
	defer tracing.End(span, &err)
	if span.IsRecording() {
		span.SetAttributes(attribute.Int("flarefs.chunks", plan.distinct), attribute.Int("flarefs.unseen", plan.unseen),
			attribute.Bool("flarefs.asked", plan.asked), attribute.Int("flarefs.missing", len(plan.upload)))
	}

	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	slots := make(chan struct{}, data.BulkTransfers)
	var wg sync.WaitGroup
	for _, p := range plan.upload {
		select {
		case slots <- struct{}{}:
		case <-ctx.Done():
		}
		if ctx.Err() != nil {
			break
		}
		wg.Go(func() {
			defer func() { <-slots }()
			b := make([]byte, p.Length)
			if _, err := content.ReadAt(b, p.Offset); err != nil {
				cancel(fmt.Errorf("reading a chunk to upload: %w", err))
				return
			}
			if err := f.upload.Upload(ctx, p.Hash, b); err != nil {
				cancel(err)
				return
			}
			f.uploaded.Add(1)
			if err := f.chunks.Put(p.Hash, b); err != nil {
				f.log.DebugContext(ctx, "caching an uploaded chunk", logattr.Local("err", err))
			}
		})
	}
	wg.Wait()
	return context.Cause(ctx)
}

// missingOf asks which of pieces' chunks the Volume lacks, and returns
// those pieces.
func (f *FS) missingOf(ctx context.Context, pieces []work.Piece) ([]work.Piece, error) {
	byHash := make(map[[32]byte]work.Piece, len(pieces))
	hashes := make([][]byte, len(pieces))
	for i, p := range pieces {
		byHash[p.Hash] = p
		hashes[i] = p.Hash[:]
	}
	reply, err := f.call.Call(ctx, &flarefsv1.ClientMessage{Call: &flarefsv1.ClientMessage_MissingChunks{MissingChunks: &flarefsv1.MissingChunks{Hashes: hashes}}})
	if err != nil {
		return nil, fmt.Errorf("asking which chunks are missing: %w", err)
	}
	missing := reply.GetMissingChunks().GetMissing()
	out := make([]work.Piece, 0, len(missing))
	for _, m := range missing {
		var h [32]byte
		if copy(h[:], m) != 32 {
			return nil, errors.New("the server listed a missing chunk with a bad hash")
		}
		p, ok := byHash[h]
		if !ok {
			return nil, errors.New("the server listed a missing chunk that wasn't asked about")
		}
		out = append(out, p)
	}
	return out, nil
}

// saveBeside saves content as a new file beside the file at st.Path, in
// one CreateFile (ADR 0050): a Conflicted copy, or a Recovered copy if
// recovered. It goes in the same folder, or at the root if that has gone,
// and it returns the copy's path. A refusal, or a failure, leaves no file.
// gone, if not nil, says whether the file's changes aren't to be saved
// after all: if so once the content is uploaded, saveBeside makes no file,
// and returns errAbandoned.
//
// Before each CreateFile, remember is given the copy's path, to save with
// the changes, and a later try starts from st.Beside, the path an earlier
// one saved (#629). A copy keeps its first kind. When the reply is lost,
// the same call goes again once the connection is back. When a path that
// a try used is taken, the copy counts as saved if what's there holds the
// same content, whoever put it there; otherwise, and when any other path
// is taken, it takes the next free name.
func (f *FS) saveBeside(ctx context.Context, st work.State, recovered bool, content io.ReaderAt, size int64, pieces []work.Piece, gone func() bool, remember func(*work.Beside) error) (_ []string, err error) {
	ctx, span := tracing.Start(ctx, "save beside")
	defer tracing.End(span, &err)
	var folder []string
	name := fmt.Sprintf("file %d", st.ID)
	if n := len(st.Path); n > 0 {
		folder, name = st.Path[:n-1], st.Path[n-1]
	}
	if st.Beside != nil {
		recovered = st.Beside.Recovered
	}
	naming := work.ConflictName
	if recovered {
		naming = work.RecoveredName
	}
	// What the Volume lacks is uploaded before the file is made, as
	// CreateFile needs it there, and so that a read of the content that
	// fails, as one past a partial snapshot of content written since can
	// (#370), sends nothing.
	plan, err := f.planUploads(ctx, 0, pieces, false)
	if err != nil {
		return nil, err
	}
	f.reused.Add(uint64(plan.reused))
	if err := f.uploadChunks(ctx, content, plan); err != nil {
		return nil, err
	}
	if gone != nil && gone() {
		return nil, errAbandoned
	}
	// The name has the time to the second, and there can be another copy
	// from the same one, as of another version of the file. This one then
	// takes the next second no copy has.
	t := f.now()
	// A new slice: folder shares the array of the path it's from.
	where := append(slices.Clone(folder), naming(name, f.machine, t))
	// tried says a try may have created the copy at where, and resent that
	// this try has sent its call there again.
	tried, resent, reuploaded := false, false, false
	if st.Beside != nil && len(st.Beside.Path) > 0 {
		where, tried = slices.Clone(st.Beside.Path), true
		folder = where[:len(where)-1]
		// The next name is the one a try made now would take first.
		t = t.Add(-time.Second)
	}
	for names := 0; ; {
		if err := remember(&work.Beside{Path: where, Recovered: recovered}); err != nil {
			return nil, fmt.Errorf("remembering where the changes are saved beside the file: %w", err)
		}
		_, err := f.createFile(ctx, where, st.Times, size, pieces)
		c := code(err)
		switch {
		case err == nil:
			return where, nil
		case (errors.Is(err, session.ErrConnectionLost) || errors.Is(err, session.ErrNoReply)) && !resent:
			// It may have landed. Sent again, once the connection is back,
			// it's refused for the name if it did.
			tried, resent = true, true
			continue
		case c == flarefsv1.Code_CODE_MISSING_CHUNK && !reuploaded:
			// A chunk seen in the Volume has gone from it, such as after
			// garbage collection condemned it: ask about every chunk, and
			// upload what's missing (ADR 0022).
			reuploaded = true
			if plan, err = f.planUploads(ctx, 0, pieces, true); err != nil {
				return nil, err
			}
			f.reused.Add(uint64(plan.reused))
			if err := f.uploadChunks(ctx, content, plan); err != nil {
				return nil, err
			}
			continue
		case (c == flarefsv1.Code_CODE_PATH_NOT_FOUND || c == flarefsv1.Code_CODE_NOT_FOUND) && len(where) > 1:
			// The folder has gone, and with it any copy a try made in it.
			where, folder = where[len(where)-1:], nil
			tried, resent = false, false
			continue
		case c == flarefsv1.Code_CODE_EXISTS:
			if tried {
				same, err := f.holdsAt(ctx, where, size, pieces)
				if err != nil {
					return nil, err
				}
				if same {
					return where, nil
				}
			}
			if names == maxBesideTries {
				return nil, fmt.Errorf("creating %s: %w", tracing.Quote(where[len(where)-1]), err)
			}
			names++
			t = t.Add(time.Second)
			where = append(slices.Clone(folder), naming(name, f.machine, t))
			tried, resent = false, false
			continue
		case c == flarefsv1.Code_CODE_NO_SPACE:
			f.log.WarnContext(ctx, "the Volume is full: can't save this machine's changes beside the file, which are kept for its next save or the next start",
				tracing.LogPath("file", st.Path))
			return nil, fmt.Errorf("creating %s: %w: %w", tracing.Quote(where[len(where)-1]), vfs.ErrNoSpace, err)
		}
		return nil, fmt.Errorf("creating %s: %w", tracing.Quote(where[len(where)-1]), err)
	}
}

// maxBesideTries is how many more names saveBeside tries, a second apart,
// when the first is taken.
const maxBesideTries = 10

// createFile creates the file at path with the content pieces, of size
// bytes, and the times set, and records it.
func (f *FS) createFile(ctx context.Context, path []string, times work.Times, size int64, pieces []work.Piece) (vfs.Entry, error) {
	extents := cachedExtents(pieces)
	reply, err := f.callRecording(ctx, &flarefsv1.ClientMessage{Call: &flarefsv1.ClientMessage_CreateFile{CreateFile: &flarefsv1.CreateFile{
		Path: path, Size: uint64(size), Extents: extentsOf(pieces),
		WrittenNs: nsOf(times.Written), ChangedNs: nsOf(times.Changed), CreatedNs: nsOf(times.Created),
	}}}, func(reply *flarefsv1.Reply) {
		if r := reply.GetCreateFile(); r != nil {
			e := meta.EntryOf(r)
			f.Created(e)
			f.extents.Put(e.ID, data.Content{Generation: e.Generation, Size: size, Extents: extents})
		}
	})
	if err != nil {
		return vfs.Entry{}, err
	}
	r := reply.GetCreateFile()
	if r == nil {
		return vfs.Entry{}, errors.New("the server answered CreateFile with something else")
	}
	return meta.EntryOf(r), nil
}

// holdsAt says whether the file at path holds the content pieces, of size
// bytes: whether a copy whose reply was lost is there, or another just
// like it. The content must be of the Generation the file had at the path,
// so a file moved away and changed between the two calls doesn't count.
// What the Lookup found is recorded as its reply arrives, so a push after
// it isn't overwritten (#611).
func (f *FS) holdsAt(ctx context.Context, path []string, size int64, pieces []work.Piece) (bool, error) {
	reply, err := f.callRecording(ctx, &flarefsv1.ClientMessage{Call: &flarefsv1.ClientMessage_Lookup{Lookup: &flarefsv1.Lookup{Path: path}}}, func(reply *flarefsv1.Reply) {
		if r := reply.GetLookup().GetEntry(); r != nil {
			f.Created(meta.EntryOf(r))
		}
	})
	if c := code(err); c == flarefsv1.Code_CODE_NOT_FOUND || c == flarefsv1.Code_CODE_PATH_NOT_FOUND {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("looking at what's at %s: %w", tracing.Quote(path[len(path)-1]), err)
	}
	r := reply.GetLookup().GetEntry()
	if r == nil {
		return false, errors.New("the server answered Lookup with something else")
	}
	e := meta.EntryOf(r)
	if e.Folder || e.Size != uint64(size) {
		return false, nil
	}
	reply, err = f.call.Call(ctx, &flarefsv1.ClientMessage{Call: &flarefsv1.ClientMessage_GetExtents{GetExtents: &flarefsv1.GetExtents{Id: e.ID}}})
	if code(err) == flarefsv1.Code_CODE_NOT_FOUND {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("looking at what's at %s: %w", tracing.Quote(path[len(path)-1]), err)
	}
	x := reply.GetGetExtents()
	if x == nil {
		return false, errors.New("the server answered GetExtents with something else")
	}
	return x.GetGeneration() == e.Generation && holds(x, size, pieces), nil
}

// Recover commits the Working copies a crash left with changes, each as a
// Recovered copy beside its file. They aren't committed to the file itself:
// no application saw them saved, so they may be torn, and the file keeps
// its last complete save. It removes them locally once that's done, and
// removes those with nothing to commit. A failure is logged, and the copy
// kept for the next start. Leftovers sealed under another key than this
// Device's are kept as they are, unread (ADR 0024). Call it once the
// Working copies have the key.
func (f *FS) Recover(ctx context.Context) error {
	return f.recoverCrashed(ctx, f.work)
}

// recoverCrashed is Recover for the leftovers in d.
func (f *FS) recoverCrashed(ctx context.Context, d *work.Dir) error {
	// A sparse one reads what wasn't written from the Volume's chunks.
	d.SetSources(f.source, f.log)
	leftovers, unreadable, err := d.Leftovers(ctx)
	if err != nil {
		return err
	}
	if unreadable > 0 {
		f.log.Warn("kept Working copies left by a crash that can't be read: sealed with another key than this Device's, or damaged", slog.Int("count", unreadable))
	}
	for _, st := range leftovers {
		if f.holdsLeftover(ctx, d, st) {
			if err := d.RemoveLeftover(st); err != nil {
				f.log.Warn("can't remove a leftover Working copy", tracing.LogPath("file", st.Path), slog.Any("err", err))
			}
			continue
		}
		if err := f.recoverOne(ctx, d, st, "the client stopped before these changes were saved: kept them as a Recovered copy beside the file"); err != nil {
			f.log.Error("can't recover changes left by a crash; will try again at the next start",
				tracing.LogPath("file", st.Path), slog.Any("err", err))
		}
	}
	return nil
}

// holdsLeftover reports whether the file already holds the content of
// st, a leftover of d with changes, whoever saved it: as when the client
// stopped after a save landed and before it heard so (#605). It's logged if
// so. If the file differs or is gone, or that can't be read, it reports
// false.
func (f *FS) holdsLeftover(ctx context.Context, d *work.Dir, st work.State) bool {
	if !st.Dirty || len(st.Path) == 0 {
		return false
	}
	// The file at the leftover's path must be the one with its ID: after a
	// Rollback, the ID can name another file (ADR 0027).
	if e, err := f.Cache.Resolve(ctx, st.Path); err != nil || e.ID != st.ID {
		return false
	}
	content, err := d.OpenLeftover(ctx, st)
	if err != nil {
		f.log.Debug("opening changes left by a crash to compare them with their file", tracing.LogPath("file", st.Path), slog.Any("err", err))
		return false
	}
	defer func() { _ = content.Close() }()
	reply, err := f.call.Call(ctx, &flarefsv1.ClientMessage{Call: &flarefsv1.ClientMessage_GetExtents{GetExtents: &flarefsv1.GetExtents{Id: st.ID}}})
	r := reply.GetGetExtents()
	if err != nil || r == nil || r.GetSize() != uint64(content.Size()) {
		if err != nil && code(err) != flarefsv1.Code_CODE_NOT_FOUND {
			f.log.Debug("comparing changes left by a crash with their file", tracing.LogPath("file", st.Path), slog.Any("err", err))
		}
		return false
	}
	pieces, err := f.chunk(ctx, content, content.Size())
	if err != nil || content.Lost() > 0 || !holds(r, content.Size(), pieces) {
		return false
	}
	f.log.Info("the client stopped before it heard that these changes were saved: the file has them, so no Recovered copy was made",
		tracing.LogPath("file", st.Path))
	return true
}

// recoverOne saves one leftover of d as a Recovered copy, if it has
// anything to commit, logging why, and removes it.
func (f *FS) recoverOne(ctx context.Context, d *work.Dir, st work.State, why string) error {
	if st.Dirty {
		if err := f.recover(ctx, d, st, why); err != nil {
			return err
		}
	}
	if err := d.RemoveLeftover(st); err != nil {
		f.log.Warn("can't remove a leftover Working copy", tracing.LogPath("file", st.Path), slog.Any("err", err))
	}
	return nil
}

// recover saves the leftover st of d beside its file: as a Recovered copy,
// unless an earlier try began it as a Conflicted copy. Where it's saved is
// kept in the leftover's State as it goes, for the next try.
func (f *FS) recover(ctx context.Context, d *work.Dir, st work.State, why string) error {
	content, err := d.OpenLeftover(ctx, st)
	if err != nil {
		return err
	}
	defer func() { _ = content.Close() }()
	pieces, err := f.chunk(ctx, content, content.Size())
	if err != nil {
		return err
	}
	where, err := f.saveBeside(ctx, st, true, content, content.Size(), pieces, nil, func(b *work.Beside) error {
		st.Beside = b
		return d.SaveLeftover(st)
	})
	if err != nil {
		return err
	}
	f.recovered.Add(1)
	f.log.Warn(why,
		tracing.LogPath("file", st.Path), tracing.LogPath("recovered_copy", where))
	if lost := content.Lost(); lost > 0 {
		f.log.Warn("part of these changes couldn't be read, torn by the crash or with chunks gone from the Volume: the Recovered copy has zeros in their place, or ends early where the last was torn",
			tracing.LogPath("recovered_copy", where), slog.Int("blocks_lost", lost), slog.Int("block_size", 4096))
	}
	return nil
}

// chunk cuts the first size bytes of content into chunks, and tells the
// Observer how long that took.
func (f *FS) chunk(ctx context.Context, content io.ReaderAt, size int64) (pieces []work.Piece, err error) {
	ctx, span := tracing.Start(ctx, "chunking")
	start := time.Now()
	defer func() {
		if f.obs != nil {
			f.obs.ObserveChunking(ctx, time.Since(start))
		}
		tracing.End(span, &err)
	}()
	pieces, err = work.Chunk(io.NewSectionReader(content, 0, size))
	if span.IsRecording() {
		span.SetAttributes(attribute.Int64("flarefs.bytes", size), attribute.Int("flarefs.pieces", len(pieces)))
	}
	return pieces, err
}

// code returns err's refusal code, or CODE_UNSPECIFIED.
func code(err error) flarefsv1.Code {
	var r *session.RefusalError
	if errors.As(err, &r) {
		return r.Code
	}
	return flarefsv1.Code_CODE_UNSPECIFIED
}

// source is what a sparse Working copy reads its blocks never written from:
// content of size bytes in pieces, through the chunk cache (#371).
func (f *FS) source(pieces []work.Piece, size int64, use work.SourceUse) work.Source {
	c := data.Content{Size: size, Extents: make([]data.Extent, len(pieces))}
	for i, p := range pieces {
		c.Extents[i] = data.Extent{Hash: p.Hash, Offset: p.Offset, Length: p.Length}
	}
	s := &chunkSource{content: c, lost: map[[32]byte]time.Time{}, seen: map[[32]byte]bool{}, ttl: lostFor}
	switch use {
	case work.ForCommit:
		s.f = data.NewExactFile(f.chunks, c)
	case work.ForRecovery:
		s.f, s.ttl = data.NewFile(f.chunks, c), -1
	default:
		s.f = data.NewFile(f.chunks, c)
	}
	return s
}

// chunkSource reads a Generation's content for a sparse Working copy, and
// says when a chunk it needs is gone from the Volume, or is corrupt. It
// remembers those for lostFor, so a recovery reading the blocks around one
// asks the Volume for it once, not once a block, while a Working copy kept
// open asks again later, as the chunk may be restored meanwhile.
type chunkSource struct {
	f       *data.File
	content data.Content

	mu   sync.Mutex
	lost map[[32]byte]time.Time // when each was found lost
	// seen, for a recovery, holds the chunks it has read, which it can't
	// then take for lost.
	seen map[[32]byte]bool
	// ttl is how long a lost chunk stays so: lostFor, or for good if
	// negative, for a recovery.
	ttl time.Duration
	// beforeProbe, if not nil, is called after a read finds a chunk lost
	// and before the chunks are probed: a test's way to restore them.
	beforeProbe func()
}

// lostFor is how long a chunkSource takes a chunk it found lost to stay so.
const lostFor = time.Minute

func (s *chunkSource) ReadAt(ctx context.Context, p []byte, off int64) (int, error) {
	extents := s.covering(off, int64(len(p)))
	s.mu.Lock()
	for _, e := range extents {
		if at, ok := s.lost[e.Hash]; ok && (s.ttl < 0 || time.Since(at) < s.ttl) {
			s.mu.Unlock()
			return 0, fmt.Errorf("the chunk at %d: %w", e.Offset, work.ErrLostChunk)
		}
	}
	s.mu.Unlock()
	n, err := s.f.ReadAt(ctx, p, off)
	if err == nil {
		s.read(extents)
	}
	if !lostChunk(err) {
		return n, err
	}
	if s.beforeProbe != nil {
		s.beforeProbe()
	}
	// Which of the chunks is lost: each is read once, at most.
	found := false
	for _, e := range extents {
		if _, err := s.f.ReadAt(ctx, make([]byte, 1), e.Offset); lostChunk(err) {
			s.mu.Lock()
			wasRead := s.seen[e.Hash]
			if !wasRead {
				s.lost[e.Hash] = time.Now()
			}
			s.mu.Unlock()
			if wasRead {
				// A recovery read its bytes before, so it can't read zeros
				// now: it fails, to be tried again at the next start.
				return 0, fmt.Errorf("the chunk at %d: %w", e.Offset, errGoneSinceRead)
			}
			found = true
		}
	}
	if !found {
		// Each is there again, restored since the read: read them, rather
		// than say they're lost while recording none of them, which would
		// let a recovery read zeros now and the chunks' bytes later.
		n, err := s.f.ReadAt(ctx, p, off)
		if err == nil {
			s.read(extents)
		}
		return n, err
	}
	return n, fmt.Errorf("%w: %w", work.ErrLostChunk, err)
}

// errGoneSinceRead says a chunk a recovery read is gone from the Volume
// now, so the recovery can't read the same bytes again.
var errGoneSinceRead = errors.New("a chunk the recovery read before is gone from the Volume")

// read notes, for a recovery's source, that extents were read whole or in
// part: a chunk read once must read the same until the recovery ends.
func (s *chunkSource) read(extents []data.Extent) {
	if s.ttl >= 0 {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, e := range extents {
		s.seen[e.Hash] = true
	}
}

func (s *chunkSource) Prefetch(ctx context.Context, off, n int64) { s.f.Prefetch(ctx, off, n) }

// covering returns the extents holding the n bytes at off.
func (s *chunkSource) covering(off, n int64) []data.Extent {
	es := s.content.Extents
	i := sort.Search(len(es), func(i int) bool { return es[i].Offset+int64(es[i].Length) > off })
	j := i
	for j < len(es) && es[j].Offset < off+n {
		j++
	}
	return es[i:j]
}

// lostChunk says whether err is a chunk gone from the Volume, or corrupt.
func lostChunk(err error) bool {
	return errors.Is(err, data.ErrNoChunk) || errors.Is(err, data.ErrCorruptChunk) || errors.Is(err, data.ErrChunkMismatch)
}

// readerAt adapts a data.File to io.ReaderAt with a fixed context.
type readerAt struct {
	ctx context.Context
	f   *data.File
}

func (r readerAt) ReadAt(p []byte, off int64) (int, error) { return r.f.ReadAt(r.ctx, p, off) }
