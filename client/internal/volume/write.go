package volume

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"math"
	"slices"
	"sort"
	"strings"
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
	f.noteOpened(h.id)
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
		h.fs.noteOpened(h.id)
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
		h.fs.confirmAttributes(ctx, h.id, h.fs.sendNow)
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
	var gen uint64 // the Generation the Commit made
	err = c.Commit(ctx, f.obs, func(content io.ReaderAt, size int64, pieces []work.Piece, st work.State) (uint64, error) {
		b := body{content: content, size: size, pieces: pieces}
		// The Generation this snapshot is based on, which a conflict is
		// refused on top of.
		base = st.Generation
		if c.Abandoned() {
			return 0, errAbandoned
		}
		var to saved
		var err error
		if !lost {
			to, err = f.saver().save(ctx, save{
				body: b, id: id, handle: handle, base: st.Generation, copy: c,
				times: st.Times, attributes: st.Attributes, doubts: st.Doubts,
			})
			base = to.base
			if err == nil && to.earlier {
				// The times held now went with it, unless some were held
				// since, so they're set again, which changes no content.
				err = f.setTimes(ctx, id, st.Times)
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
			committed, gen = size, to.gen
			f.savedCopy(id, gen, uint64(size), c)
			switch {
			case st.Attributes == nil:
			case to.attributes:
				f.unconfirmed.forget(id)
			case c.State().Attributes == st.Attributes:
				// Not if the file was overwritten again meanwhile: that
				// one's Commit sets its own.
				f.unconfirmed.keep(id, st.Attributes)
			}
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
			where, err := f.saveBeside(ctx, st, false, b, c.Abandoned, c.SetBeside)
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
	if big, ok := errors.AsType[*work.TooLargeError](err); ok {
		// From what's cached: a call could wait for a reconnect, and the
		// program for its error.
		path, perr := f.cachedPath(ctx, id)
		if perr != nil {
			path = c.State().Path
		}
		f.log.WarnContext(ctx, "the file has too many chunks for a Volume: can't save this machine's changes to it, which are kept on this machine. Before the mount stops, make the file smaller or copy it elsewhere, as it can't be read after that",
			tracing.LogPath("file", path), slog.Int("chunks", big.Chunks), slog.Int("max_chunks", big.Max))
	}
	if err != nil {
		return 0, err
	}
	return 0, f.carryOn(ctx, id, gen, c)
}

// carryOn goes on from a save of the Working copy c that landed as the file
// id's Generation gen: so do the opens that share c, and the times held for
// it too late for a Commit, as while another ran, are set. An error is that
// of setting those.
func (f *FS) carryOn(ctx context.Context, id, gen uint64, c *work.Copy) (err error) {
	f.advanced(id, gen, false, c)
	if times, ok := c.TakeTimes(); ok {
		err = f.setTimes(ctx, id, times)
	}
	f.confirmAttributes(ctx, id, f.sendNow)
	return err
}

// setTimes sets those of the file's times that t has, if any.
func (f *FS) setTimes(ctx context.Context, id uint64, t work.Times) error {
	if t.IsZero() {
		return nil
	}
	_, err := f.setInfoCall(ctx, id, vfs.Info{Created: timeOf(t.Created), Written: timeOf(t.Written), Changed: timeOf(t.Changed)})
	return err
}

// takesAttributes reports whether the server applies a Commit's attributes.
func (f *FS) takesAttributes() bool { return f.acceptsAttributes != nil && f.acceptsAttributes() }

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
	got, d, landed, err := f.saver().landed(ctx, id, c, doubts)
	if err != nil {
		f.log.DebugContext(ctx, "checking whether a save whose reply was lost landed", slog.Uint64("id", id), slog.Any("err", err))
		return false, err
	}
	if !landed || got != gen {
		return false, nil
	}
	if !c.Settle(ctx, got, d, func(a *work.Attributes) { f.unconfirmed.keep(id, a) }) {
		return false, nil
	}
	// Settled, c may have nothing unsaved left, which kept the file's
	// extents cached.
	defer f.extents.Closed(id)
	f.log.InfoContext(ctx, "a save whose reply was lost had landed: carrying on from it", slog.Uint64("id", id), slog.Uint64("generation", got))
	// Counted once, now the server's Used space has it.
	f.savedCopy(id, got, uint64(d.Size), c)
	if err := f.carryOn(ctx, id, got, c); err != nil {
		f.log.WarnContext(ctx, "can't set the times held for a save whose reply was lost", slog.Uint64("id", id), slog.Any("err", err))
	}
	return true, nil
}

// saveBeside saves b as a new file beside the file at st.Path, in
// one CreateFile (ADR 0050): a Conflicted copy, or a Recovered copy if
// recovered. It goes in the same folder, or at the root if that has gone,
// and it returns the copy's path. A refusal, or a failure, leaves no file.
// gone, if not nil, says whether the file's changes aren't to be saved
// after all: if so once the content is uploaded, or uploaded again for a
// missing chunk, saveBeside makes no file,
// and returns errAbandoned.
//
// Before each CreateFile, remember is given the copy's path, to save with
// the changes, and a later try starts from st.Beside, the path an earlier
// one saved (#629). A copy keeps its first kind. When the reply is lost,
// the same call goes again once the connection is back. When a path that
// a try used is taken, the copy counts as saved if what's there holds the
// same content, whoever put it there; otherwise, and when any other path
// is taken, it takes the next free name.
func (f *FS) saveBeside(ctx context.Context, st work.State, recovered bool, b body, gone func() bool, remember func(*work.Beside) error) (_ []string, err error) {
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
	s := f.saver()
	// where is the copy's path, t the time in its name, and names how many
	// more names were tried. tried says a try may have created the copy at
	// where, and resent that this try has sent its call there again. They
	// outlast a retry for a missing chunk.
	var where []string
	var t time.Time
	names, tried, resent := 0, false, false
	err = s.withChunks(ctx, 0, b.pieces, func(plan uploadPlan) error {
		// What the Volume lacks is uploaded before the file is made, as
		// CreateFile needs it there, and so that a read of the content that
		// fails, as one past a partial snapshot of content written since can
		// (#370), sends nothing.
		if err := s.uploadChunks(ctx, b.content, plan); err != nil {
			return err
		}
		if gone != nil && gone() {
			return errAbandoned
		}
		switch {
		case where != nil: // the same copy, its chunks uploaded again
		case st.Beside != nil && len(st.Beside.Path) > 0:
			where, tried = slices.Clone(st.Beside.Path), true
			folder = where[:len(where)-1]
			// The next name is the one a try made now would take first.
			t = f.now().Add(-time.Second)
		default:
			// The name has the time to the second, and there can be another
			// copy from the same one, as of another version of the file. This
			// one then takes the next second no copy has.
			t = f.now()
			// A new slice: folder shares the array of the path it's from.
			where = append(slices.Clone(folder), naming(name, f.machine, t))
		}
		for {
			if err := remember(&work.Beside{Path: where, Recovered: recovered}); err != nil {
				return fmt.Errorf("remembering where the changes are saved beside the file: %w", err)
			}
			_, err := f.createFile(ctx, where, st.Times, b)
			c := code(err)
			switch {
			case err == nil:
				return nil
			case (errors.Is(err, session.ErrConnectionLost) || errors.Is(err, session.ErrNoReply)) && !resent:
				// It may have landed. Sent again, once the connection is back,
				// it's refused for the name if it did.
				tried, resent = true, true
				continue
			case (c == flarefsv1.Code_CODE_PATH_NOT_FOUND || c == flarefsv1.Code_CODE_NOT_FOUND) && len(where) > 1:
				// The folder has gone, and with it any copy a try made in it.
				where, folder = where[len(where)-1:], nil
				tried, resent = false, false
				continue
			case c == flarefsv1.Code_CODE_EXISTS:
				if tried {
					same, err := f.holdsAt(ctx, where, b)
					if err != nil {
						return err
					}
					if same {
						return nil
					}
				}
				if names == maxBesideTries {
					return fmt.Errorf("creating %s: %w", tracing.Quote(where[len(where)-1]), err)
				}
				names++
				t = t.Add(time.Second)
				where = append(slices.Clone(folder), naming(name, f.machine, t))
				tried, resent = false, false
				continue
			case c == flarefsv1.Code_CODE_NO_SPACE:
				f.log.WarnContext(ctx, "the Volume is full: can't save this machine's changes beside the file, which are kept for its next save or the next start",
					tracing.LogPath("file", st.Path))
				return fmt.Errorf("creating %s: %w: %w", tracing.Quote(where[len(where)-1]), vfs.ErrNoSpace, err)
			}
			return fmt.Errorf("creating %s: %w", tracing.Quote(where[len(where)-1]), err)
		}
	})
	if err != nil {
		return nil, err
	}
	return where, nil
}

// maxBesideTries is how many more names saveBeside tries, a second apart,
// when the first is taken.
const maxBesideTries = 10

// createFile creates the file at path with the content b, and the times set,
// and records it.
func (f *FS) createFile(ctx context.Context, path []string, times work.Times, b body) (vfs.Entry, error) {
	extents := cachedExtents(b.pieces)
	reply, err := f.callRecording(ctx, &flarefsv1.ClientMessage{Call: &flarefsv1.ClientMessage_CreateFile{CreateFile: &flarefsv1.CreateFile{
		Path: path, Size: uint64(b.size), Extents: extentsOf(b.pieces),
		WrittenNs: nsOf(times.Written), ChangedNs: nsOf(times.Changed), CreatedNs: nsOf(times.Created),
	}}}, func(reply *flarefsv1.Reply) {
		if r := reply.GetCreateFile(); r != nil {
			e := meta.EntryOf(r)
			f.Created(e)
			f.extents.Put(e.ID, data.Content{Generation: e.Generation, Size: b.size, Extents: extents})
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

// holdsAt says whether the file at path holds the content b: whether a copy
// whose reply was lost is there, or another just like it. The content must be of the Generation the file had at the path,
// so a file moved away and changed between the two calls doesn't count.
// What the Lookup found is recorded as its reply arrives, so a push after
// it isn't overwritten (#611).
func (f *FS) holdsAt(ctx context.Context, path []string, b body) (bool, error) {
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
	if e.Folder || e.Size != uint64(b.size) {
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
	return x.GetGeneration() == e.Generation && holds(x, b.size, b.pieces), nil
}

// Recover commits the Working copies a crash left with changes, each as a
// Recovered copy beside its file. They aren't committed to the file itself:
// no application saw them saved, so they may be torn, and the file keeps
// its last complete save. It removes them locally once that's done, and
// removes those with nothing to commit. A failure is logged, and the copy
// kept for the next start. So is one whose Recovered copy lacks chunks that
// are gone from the Volume, for up to keepIncompleteFor. Leftovers sealed under another key than this
// Device's, or not sealed, are kept as they are, unread (ADR 0024). So are
// those with more chunks than a file can have, which are logged at every start,
// and read only at the first, if a save hadn't found that out. Call it once the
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
		f.log.Warn("kept Working copies left by a crash that can't be read: sealed with another key than this Device's, not sealed, or damaged", slog.Int("count", unreadable))
	}
	for _, st := range leftovers {
		failed := func(err error) {
			f.log.Error("can't recover changes left by a crash; will try again at the next start",
				tracing.LogPath("file", st.Path), slog.Any("err", err))
		}
		// First, as the rest reads it whole.
		if lacks, err := f.lacksChunks(ctx, d, st); err != nil {
			failed(err)
			continue
		} else if lacks {
			continue
		}
		if f.holdsLeftover(ctx, d, &st) {
			f.removeLeftover(d, st)
			continue
		}
		if _, err := f.recoverOne(ctx, d, st, "the client stopped before these changes were saved: kept them as a Recovered copy beside the file"); err != nil {
			failed(err)
		}
	}
	return nil
}

// holdsLeftover reports whether the file already holds the content of
// st, a leftover of d with changes, whoever saved it: as when the client
// stopped after a save landed and before it heard so (#605). It's logged if
// so. If the file differs or is gone, or that can't be read, it reports
// false. So it does if st has more chunks than a file can have, and if it's
// this that finds out, it notes that in st.
func (f *FS) holdsLeftover(ctx context.Context, d *work.Dir, st *work.State) bool {
	if !st.Dirty || len(st.Path) == 0 {
		return false
	}
	// The file at the leftover's path must be the one with its ID: after a
	// Rollback, the ID can name another file (ADR 0027).
	if e, err := f.Cache.Resolve(ctx, st.Path); err != nil || e.ID != st.ID {
		return false
	}
	content, err := d.OpenLeftover(ctx, *st)
	if err != nil {
		f.log.Debug("opening changes left by a crash to compare them with their file", tracing.LogPath("file", st.Path), slog.Any("err", err))
		return false
	}
	defer func() { _ = content.Close() }()
	if d.TooLarge(*st, content.Size()) != nil {
		return false
	}
	reply, err := f.call.Call(ctx, &flarefsv1.ClientMessage{Call: &flarefsv1.ClientMessage_GetExtents{GetExtents: &flarefsv1.GetExtents{Id: st.ID}}})
	r := reply.GetGetExtents()
	if err != nil || r == nil || r.GetSize() != uint64(content.Size()) {
		if err != nil && code(err) != flarefsv1.Code_CODE_NOT_FOUND {
			f.log.Debug("comparing changes left by a crash with their file", tracing.LogPath("file", st.Path), slog.Any("err", err))
		}
		return false
	}
	pieces, err := f.chunk(ctx, content, content.Size())
	noteTooLarge(st, content.Size(), err)
	if err != nil || content.Lost() > 0 || !holds(r, content.Size(), pieces) {
		return false
	}
	f.log.Info("the client stopped before it heard that these changes were saved: the file has them, so no Recovered copy was made",
		tracing.LogPath("file", st.Path))
	return true
}

// noteTooLarge notes in st, a leftover of size bytes, that it has too many
// chunks to be saved, if that's what err says.
func noteTooLarge(st *work.State, size int64, err error) {
	if big, ok := errors.AsType[*work.TooLargeError](err); ok {
		st.TooMany = &work.TooMany{Chunks: big.Chunks, Size: size}
	}
}

// errNotCached says a file's path isn't all in the cache.
var errNotCached = errors.New("not in the cache")

// errKept says a leftover can't be recovered, and is kept.
var errKept = errors.New("kept on this machine, as it can't be saved")

// keepTooLarge keeps the leftover st of d, which big says has too many chunks
// to be saved, and logs that, once a run. It returns errKept.
func (f *FS) keepTooLarge(ctx context.Context, d *work.Dir, st work.State, big *work.TooLargeError) error {
	already, err := d.KeepLeftover(ctx, st)
	if err != nil {
		f.log.Warn("can't note that unsaved changes have too many chunks to be saved: the next start reads them again to find out",
			tracing.LogPath("file", st.Path), logattr.Local("err", err))
	}
	if !already {
		f.log.Warn("unsaved changes can't be recovered, as they make a file with too many chunks for a Volume: they're kept on this machine, and take up its disk",
			tracing.LogPath("file", st.Path), slog.Int("chunks", big.Chunks), slog.Int("max_chunks", big.Max))
	}
	return errKept
}

// keepIncompleteFor is how long a leftover saved with zeros for missing chunks is
// kept, for a complete copy if they come back: long enough for the operator to
// repair the Volume from a Backup. Whether they will can't be told, so it ends.
const keepIncompleteFor = 30 * 24 * time.Hour

// lacksChunks reports whether st, a leftover of d, was saved as an
// incomplete Recovered copy, and chunks it lacked are still missing. It reads
// only what was missing, and stops at the first that still is. Such a
// leftover needs nothing more done: it's kept, or if its time is up, removed
// (keepOrGiveUp).
func (f *FS) lacksChunks(ctx context.Context, d *work.Dir, st work.State) (bool, error) {
	if !st.Dirty || st.Incomplete == nil {
		return false, nil
	}
	missing, err := d.StillMissing(ctx, st)
	if err != nil || !missing {
		return false, err
	}
	f.keepOrGiveUp(d, st)
	return true, nil
}

// keepOrGiveUp keeps the leftover st of d, which still lacks chunks, for the next
// start, or removes it if that has been tried for keepIncompleteFor.
func (f *FS) keepOrGiveUp(d *work.Dir, st work.State) {
	until := st.Incomplete.Saved.Add(keepIncompleteFor)
	if f.now().Before(until) {
		f.log.Warn("unsaved changes still lack chunks that are gone from the Volume: kept them on this machine, to save a complete Recovered copy at a later start if the chunks are back",
			tracing.LogPath("file", st.Path), slog.String("missing_bytes", rangesText(st.Incomplete.Missing)), slog.Time("until", until))
		return
	}
	if !f.removeLeftover(d, st) {
		return
	}
	f.log.Warn("unsaved changes still lack chunks that are gone from the Volume, long after an incomplete Recovered copy of them was saved: gave up on a complete one, and removed them from this machine",
		tracing.LogPath("file", st.Path), slog.Time("saved", st.Incomplete.Saved))
}

// removeLeftover removes the leftover st of d, and reports whether it could,
// logging why not.
func (f *FS) removeLeftover(d *work.Dir, st work.State) bool {
	err := d.RemoveLeftover(st)
	if err != nil {
		f.log.Warn("can't remove a leftover Working copy", tracing.LogPath("file", st.Path), logattr.Local("err", err))
	}
	return err == nil
}

// recoverOne saves one leftover of d as a Recovered copy, if it has
// anything to commit, logging why, and removes it. It reports whether it kept
// it instead, which isn't an error: one with too many chunks to be saved, or
// one that waits for chunks gone from the Volume.
func (f *FS) recoverOne(ctx context.Context, d *work.Dir, st work.State, why string) (kept bool, err error) {
	if st.Dirty {
		err := f.recover(ctx, d, st, why)
		if errors.Is(err, errKept) {
			return true, nil
		}
		if err != nil {
			return false, err
		}
	}
	f.removeLeftover(d, st)
	return false, nil
}

// recover saves the leftover st of d beside its file: as a Recovered copy,
// unless an earlier try began it as a Conflicted copy. Where it's saved is
// kept in the leftover's State as it goes, for the next try. It returns
// errKept if it kept the leftover: it has too many chunks to be saved, or
// lacks some that are gone from the Volume. The first time, one that lacks
// some is saved all the same, with zeros in their place.
func (f *FS) recover(ctx context.Context, d *work.Dir, st work.State, why string) error {
	content, err := d.OpenLeftover(ctx, st)
	if err != nil {
		return err
	}
	defer func() { _ = content.Close() }()
	var pieces []work.Piece
	if err = d.TooLarge(st, content.Size()); err == nil {
		pieces, err = f.chunk(ctx, content, content.Size())
		noteTooLarge(&st, content.Size(), err)
	}
	if big, ok := errors.AsType[*work.TooLargeError](err); ok {
		return f.keepTooLarge(ctx, d, st, big)
	}
	if err != nil {
		return err
	}
	// It was all read, so this is all that's missing.
	missing := content.Missing()
	if st.Incomplete != nil {
		if len(missing) > 0 {
			// Others than were missing before.
			f.keepIncomplete(d, &st, st.Incomplete.Saved, missing)
			f.keepOrGiveUp(d, st)
			return errKept
		}
		why = "the chunks these changes lacked are back: saved a complete Recovered copy beside the file"
	}
	where, err := f.saveBeside(ctx, st, true, body{content: content, size: content.Size(), pieces: pieces}, nil, func(b *work.Beside) error {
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
	if len(missing) == 0 {
		return nil
	}
	now := f.now()
	f.log.Warn("the Recovered copy lacks chunks that are gone from the Volume: kept the changes on this machine, to save a complete one at a later start if the chunks are back",
		tracing.LogPath("recovered_copy", where), slog.String("missing_bytes", rangesText(missing)), slog.Time("until", now.Add(keepIncompleteFor)))
	// The complete copy gets a name of its own.
	st.Beside = nil
	f.keepIncomplete(d, &st, now, missing)
	return errKept
}

// maxMissing is the most ranges of missing bytes a leftover's State keeps, and
// maxMissingLogged the most a log line lists.
const (
	maxMissing       = 100
	maxMissingLogged = 10
)

// keepIncomplete notes in st, and saves, that the leftover st of d was saved
// at saved as a Recovered copy that lacks the bytes missing, or others.
func (f *FS) keepIncomplete(d *work.Dir, st *work.State, saved time.Time, missing []work.Range) {
	st.Incomplete = &work.Incomplete{Saved: saved, Missing: missing[:min(len(missing), maxMissing)]}
	if err := d.SaveLeftover(*st); err != nil {
		f.log.Warn("can't note that unsaved changes lack chunks gone from the Volume: the next start tries them again as if it hadn't",
			tracing.LogPath("file", st.Path), logattr.Local("err", err))
	}
}

// rangesText lists ranges for a log line, each as its first and last byte.
func rangesText(ranges []work.Range) string {
	var b strings.Builder
	for i, r := range ranges {
		if i == maxMissingLogged {
			fmt.Fprintf(&b, " and %d more", len(ranges)-i)
			break
		}
		if i > 0 {
			b.WriteString(", ")
		}
		fmt.Fprintf(&b, "%d-%d", r.Start, r.End-1)
	}
	return b.String()
}

// chunk cuts the first size bytes of content into chunks, and tells the
// Observer how long that took. It stops, with a *work.TooLargeError, once
// there are more than a file can have.
func (f *FS) chunk(ctx context.Context, content io.ReaderAt, size int64) (pieces []work.Piece, err error) {
	ctx, span := tracing.Start(ctx, "chunking")
	start := time.Now()
	defer func() {
		if f.obs != nil {
			f.obs.ObserveChunking(ctx, time.Since(start))
		}
		tracing.End(span, &err)
	}()
	pieces, err = work.ChunkWithin(io.NewSectionReader(content, 0, size), size, f.maxChunks())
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
