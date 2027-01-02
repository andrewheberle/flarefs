package volume

import (
	"context"
	"fmt"
	"math"
	"sync"

	flarefsv1 "github.com/andrewheberle/flarefs/client/internal/gen/flarefs/v1"
	"github.com/andrewheberle/flarefs/client/internal/session"
	"github.com/andrewheberle/flarefs/client/internal/vfs"
	"github.com/andrewheberle/flarefs/client/internal/work"
)

// unlimitedTotal is what an unlimited Volume reports as its size: 1 PiB,
// on Linux and Windows alike (ADR 0037).
const unlimitedTotal = 1 << 50

// space keeps the Volume's size and Used space, as the server last gave
// them, and the growth of this machine's unsaved Working copies past their
// files' committed sizes. Writes that would take the two past the size are
// refused before they reach the Working copy, as Windows can't report a
// save that fails at Cleanup (ADR 0037). The server's check still decides.
//
// A file's growth is set from its Working copy as it is, read under mu,
// after each change to it and each Commit, so a change that fails, or one
// that lands while a Commit settles, is counted as it really is. While a
// change runs, the growth it may add is reserved.
//
// A push, or the changes a reconnect catches up on, that bring a tracked
// file's new size have it counted again from that (resized). The Used space
// arrives just before, so for a moment the free space can be off. After a
// reconnect that can't catch up (ADR 0048), nothing says what another Session
// saved, and the client doesn't ask, so the free space can be off until this
// machine next saves the file or closes it for the last time (#748). So it can
// for a file without a name, deleted while it's open: a push has no entry for
// one, so a size that another Session saves it at never arrives.
type space struct {
	mu    sync.Mutex
	usage session.Usage
	// files are the files with unsaved changes, reservations or
	// allocations, by ID.
	files map[uint64]*growth
	// pending is the sum of what the tracked files count.
	pending uint64
}

// growth is what one file may grow to on this machine, past its committed
// size: the size of its Working copy with unsaved changes, the largest size
// the changes running on it have reserved, and the size allocated to it while
// it's open (#411). It counts as the largest of the three, not their sum, so a
// change that lands while another is still running isn't counted twice, and one
// that fails doesn't release what the other relies on. The reservation is kept
// until the last change running on the file is done, and the allocation until
// it's deallocated.
type growth struct {
	// committed is the file's size at gen, the newest Generation this
	// machine knows the size of. gen is 0 while the file counts whole.
	committed, gen uint64
	// unsaved is whether the Working copy has unsaved changes, and dirty its
	// size then, or 0. The file is tracked even if that's within the
	// committed size, as another Session may shrink the file.
	unsaved bool
	dirty   uint64
	// reserved is the size reserved by the changes running, or 0.
	reserved uint64
	running  int
	// allocated is the size allocated to the file, or 0.
	allocated uint64
	// counted is what the file adds to pending.
	counted uint64
}

// past is what the file adds past its committed size.
func (g *growth) past() uint64 {
	if size := max(g.dirty, g.reserved, g.allocated); size > g.committed {
		return size - g.committed
	}
	return 0
}

// commit sets the file's committed size to size, its size at Generation gen,
// unless a newer one's is known: a push of another Session's save can be
// handled before this machine notes its own earlier one.
func (g *growth) commit(gen, size uint64) {
	if gen >= g.gen {
		g.gen, g.committed = gen, size
	}
}

// viewer returns a Working copy as it is: the Copy's View.
type viewer func() (work.View, bool)

// growthOf returns the viewer of the Working copy that counts as the file
// id's growth: the current one, whichever that is by the time it's asked. A
// change made through one that's an older version's by then goes to a
// Conflicted copy, so it isn't growth of the file.
func (f *FS) growthOf(id uint64) viewer {
	return func() (work.View, bool) {
		if c := f.work.Current(id); c != nil {
			return c.View()
		}
		return work.View{}, false
	}
}

// SetUsage takes the Volume's size and Used space from a Hello or a Usage
// push. It doesn't block. An unlimited Volume tracks no growth, so what was
// tracked is dropped.
func (f *FS) SetUsage(u session.Usage) {
	s := &f.space
	s.mu.Lock()
	defer s.mu.Unlock()
	s.usage = u
	if !u.Limited {
		for _, g := range s.files {
			s.pending -= g.counted
		}
		s.files = nil
	}
}

// Space returns the Volume's size and free space: the size less the Used
// space and this machine's unsaved growth, never below 0. An unlimited
// Volume reports 1 PiB.
func (f *FS) Space() vfs.Space {
	s := &f.space
	s.mu.Lock()
	defer s.mu.Unlock()
	total := uint64(unlimitedTotal)
	if s.usage.Limited {
		total = s.usage.Size
	}
	used := s.usage.Used + s.pending
	if used < s.usage.Used || used >= total {
		return vfs.Space{Total: total}
	}
	return vfs.Space{Total: total, Free: total - used}
}

// reserve reserves the growth taking the file id's Working copy to size
// bytes may add, refusing with vfs.ErrNoSpace if that would take the
// Volume's Used space and this machine's unsaved growth past its size.
// committed returns the file's entry from the server, asked for only when the
// file isn't tracked yet. Call done once the change is made or has failed:
// it releases the reservation and sets the file's growth from view. A
// shrink, or any change on an unlimited Volume, is always allowed, and an
// unlimited Volume tracks nothing, so it asks nothing.
func (f *FS) reserve(ctx context.Context, id uint64, size int64, view viewer, committed func(context.Context) (vfs.Entry, error)) (done func(), err error) {
	s := &f.space
	s.mu.Lock()
	defer s.mu.Unlock()
	g, err := f.awaitGrowthLocked(ctx, id, committed)
	if err != nil {
		return nil, err
	}
	if g == nil {
		return func() {}, nil
	}
	was := g.reserved
	g.reserved = max(was, uint64(max(size, 0)))
	if !s.fitsLocked(g) {
		g.reserved = was
		return nil, fmt.Errorf("growing file %d to %d bytes: %w", id, size, vfs.ErrNoSpace)
	}
	g.running++
	s.trackLocked(id, g)
	s.recountLocked(g)
	return func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		g.running--
		if s.files[id] != g {
			return // dropped meanwhile, with what it counted
		}
		if g.running == 0 {
			g.reserved = 0
		}
		s.settleLocked(id, g, view)
	}, nil
}

// awaitGrowthLocked is growthLocked for a caller that doesn't have the file's
// entry. If the file isn't tracked, it gets it from committed, with s.mu
// released meanwhile. It returns nil for an unlimited Volume, which tracks
// nothing. s.mu is held, and is again when it returns.
func (f *FS) awaitGrowthLocked(ctx context.Context, id uint64, committed func(context.Context) (vfs.Entry, error)) (*growth, error) {
	s := &f.space
	if !s.usage.Limited {
		return nil, nil
	}
	if g := s.files[id]; g != nil {
		return g, nil
	}
	s.mu.Unlock()
	e, err := committed(ctx)
	s.mu.Lock()
	if err != nil || !s.usage.Limited {
		return nil, err
	}
	return f.growthLocked(id, e), nil
}

// growthLocked returns the file id's growth or, if it isn't tracked, a new
// one that counts from e, its entry from the server. The caller got e before
// it took s.mu, so the cache may have a newer one by now, whose push found
// nothing tracked to count again (resized). s.mu is held.
func (f *FS) growthLocked(id uint64, e vfs.Entry) *growth {
	if g := f.space.files[id]; g != nil {
		return g
	}
	g := &growth{gen: e.Generation, committed: e.Size}
	if now, ok := f.CachedInfo(id); ok && now.Generation > e.Generation {
		g.commit(now.Generation, now.Size)
	}
	return g
}

// fitsLocked reports whether the Volume has room for what the file now adds,
// before that's counted. s.mu is held.
func (s *space) fitsLocked(g *growth) bool {
	c := g.past()
	return c <= g.counted || s.usage.Used+s.pending+(c-g.counted) <= s.usage.Size
}

// resized counts again the tracked files whose new sizes the changes bring,
// from a push or a reconnect's catch-up (#748). It's called once the cache has
// the changes, so that a file tracked meanwhile finds them there
// (growthLocked). It counts from the sizes last noted, not from the Working
// copies: the Dir's lock can be held while the disk is asked, and this runs on
// the Session's reading goroutine.
func (f *FS) resized(changes []*flarefsv1.Change) {
	s := &f.space
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, c := range changes {
		id, e := c.GetId(), c.GetEntry()
		g := s.files[id]
		if g == nil || e == nil || e.GetGeneration() <= g.gen {
			continue
		}
		g.commit(e.GetGeneration(), e.GetSize())
		s.recountLocked(g)
	}
}

// saved notes that the file id's size at Generation gen is committed, and
// sets its growth from view: a Commit has landed, or the file was replaced.
func (f *FS) saved(id, gen, committed uint64, view viewer) {
	s := &f.space
	s.mu.Lock()
	defer s.mu.Unlock()
	f.savedLocked(id, gen, committed, view)
}

// savedCopy is saved after a Commit of the Working copy c. Only the current
// Working copy's changes count, so c's don't if it's an older version's by
// now, even with none current. If another is current, its growth isn't
// counted from what c saved.
func (f *FS) savedCopy(id, gen, committed uint64, c *work.Copy) {
	s := &f.space
	s.mu.Lock()
	defer s.mu.Unlock()
	if current := f.work.Current(id); current == nil || current == c {
		f.savedLocked(id, gen, committed, f.growthOf(id))
		return
	}
	f.resettleLocked(id)
}

// resettle sets the file id's growth from its current Working copy, if it's
// tracked, once another may have become current, or an earlier version's
// changes were saved elsewhere: those may have been counted while that was
// current. A reservation is kept.
func (f *FS) resettle(id uint64) {
	s := &f.space
	s.mu.Lock()
	defer s.mu.Unlock()
	f.resettleLocked(id)
}

// resettleLocked is resettle, with s.mu held.
func (f *FS) resettleLocked(id uint64) {
	if g := f.space.files[id]; g != nil {
		f.space.settleLocked(id, g, f.growthOf(id))
	}
}

// savedLocked is saved, with s.mu held.
func (f *FS) savedLocked(id, gen, committed uint64, view viewer) {
	s := &f.space
	if !s.usage.Limited {
		return
	}
	g := f.growthLocked(id, vfs.Entry{Generation: gen, Size: committed})
	g.commit(gen, committed)
	s.trackLocked(id, g)
	s.settleLocked(id, g, view)
}

// countWhole counts the file id's Working copy, as view gives it, and what's
// allocated to it whole, until its committed size is known.
func (f *FS) countWhole(id uint64, view viewer) {
	s := &f.space
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.usage.Limited {
		return
	}
	g := s.files[id]
	if g == nil {
		g = &growth{}
	}
	g.gen, g.committed = 0, 0
	s.trackLocked(id, g)
	s.settleLocked(id, g, view)
}

// dropped stops counting the file id's unsaved changes: the file was deleted,
// so they won't be saved. A size allocated to it stays until Deallocate, and
// still counts only past the committed size, as the server keeps the file in
// the Used space until its last Handle in any Session closes (ADR 0037), or
// for good if another Session calls the deletion off while it's Delete
// pending. Once the server has removed it, the free space can read too high by
// up to that size, until Deallocate. A file with nothing allocated is no
// longer tracked, so its next change asks for its committed size again.
func (f *FS) dropped(id uint64) {
	s := &f.space
	s.mu.Lock()
	defer s.mu.Unlock()
	s.droppedLocked(id)
}

// droppedLocked is dropped, with s.mu held.
func (s *space) droppedLocked(id uint64) {
	g := s.files[id]
	if g == nil {
		return
	}
	s.pending -= g.counted
	delete(s.files, id)
	if g.allocated > 0 {
		kept := &growth{gen: g.gen, committed: g.committed, allocated: g.allocated}
		s.trackLocked(id, kept)
		s.recountLocked(kept)
	}
}

// Allocate allocates size bytes to the file id while it's open, as Windows
// asks at create or with SetFileSize (#411), refusing with vfs.ErrNoSpace
// if what that adds past its committed size would take the Volume's Used
// space and this machine's unsaved growth past its size. The largest size
// allocated is kept until Deallocate. An unlimited Volume allocates
// nothing, so it asks nothing. A size that no file can have is refused with
// vfs.ErrTooLarge, unless this machine deleted the file, as then it's never
// saved.
func (f *FS) Allocate(ctx context.Context, id, size uint64) error {
	err := work.CheckSize(int64(min(size, math.MaxInt64)), f.maxChunks())
	if err != nil && !f.goneHere(id) {
		return fmt.Errorf("allocating %d bytes to file %d: %w", size, id, err)
	}
	s := &f.space
	s.mu.Lock()
	defer s.mu.Unlock()
	g, err := f.awaitGrowthLocked(ctx, id, func(ctx context.Context) (vfs.Entry, error) { return f.Cache.GetInfo(ctx, id) })
	if err != nil {
		return fmt.Errorf("allocating %d bytes to file %d: %w", size, id, err)
	}
	if g == nil || size <= g.allocated {
		return nil
	}
	was := g.allocated
	g.allocated = size
	if !s.fitsLocked(g) {
		g.allocated = was
		return fmt.Errorf("allocating %d bytes to file %d: %w", size, id, vfs.ErrNoSpace)
	}
	s.trackLocked(id, g)
	s.recountLocked(g)
	return nil
}

// goneHere reports whether this machine deleted the file id, which a program
// still has open for writing.
func (f *FS) goneHere(id uint64) bool {
	if f.work == nil {
		return false
	}
	c := f.work.Current(id)
	return c != nil && c.Gone()
}

// Deallocate releases the size allocated to the file id: its last open on
// this machine has closed.
func (f *FS) Deallocate(id uint64) {
	s := &f.space
	s.mu.Lock()
	defer s.mu.Unlock()
	g := s.files[id]
	if g == nil || g.allocated == 0 {
		return
	}
	g.allocated = 0
	s.recountLocked(g)
	s.untrackIdleLocked(id, g)
}

// keptAfterConflict counts the file id's Working copy after a conflicted
// save: its changes went to a Conflicted copy, which the server counts,
// but writes made during the Commit are kept in it, or go to the Working copy
// that has taken its place. Those count against the file's size as it now is
// or, if that can't be read, the whole copy does, until its next save settles
// it.
func (f *FS) keptAfterConflict(ctx context.Context, id uint64, view viewer) {
	if f.droppedIfSaved(id, view) {
		f.recommit(ctx, id)
		return
	}
	// Counted whole while the size is read: the file may have shrunk.
	f.countWhole(id, view)
	if e, err := f.Cache.GetInfo(ctx, id); err == nil {
		f.saved(id, e.Generation, e.Size, view)
	}
}

// droppedIfSaved is dropped after a conflicted save, unless the file's Working
// copy has unsaved changes or one is being written to it, whose growth it
// leaves counted. It reports whether it did. The file has another Session's
// size by now, so a size allocated to it counts whole until that's known.
func (f *FS) droppedIfSaved(id uint64, view viewer) bool {
	s := &f.space
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := view()
	g := s.files[id]
	if s.usage.Limited && (ok && v.Dirty || g != nil && g.running > 0) {
		return false
	}
	s.droppedLocked(id)
	if g := s.files[id]; g != nil {
		g.gen, g.committed = 0, 0
		s.recountLocked(g)
	}
	return true
}

// recommit counts a size kept allocated to the file id after droppedIfSaved
// against the file's size as it now is, rather than whole: the file wasn't
// emptied, as its save conflicted. If that can't be read, it stays counted
// whole.
func (f *FS) recommit(ctx context.Context, id uint64) {
	s := &f.space
	s.mu.Lock()
	g := s.files[id]
	s.mu.Unlock()
	if g == nil || g.allocated == 0 {
		return
	}
	e, err := f.Cache.GetInfo(ctx, id)
	if err != nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.files[id] != g {
		return // changed meanwhile
	}
	g.commit(e.Generation, e.Size)
	s.recountLocked(g)
	s.untrackIdleLocked(id, g)
}

// trackLocked tracks the file's growth as g. s.mu is held.
func (s *space) trackLocked(id uint64, g *growth) {
	if s.files == nil {
		s.files = map[uint64]*growth{}
	}
	s.files[id] = g
}

// settleLocked sets what the file's unsaved changes count for from its Working
// copy, as view gives it: its size if it's dirty, or none. A file with nothing
// left to count is no longer tracked. s.mu is held.
func (s *space) settleLocked(id uint64, g *growth, view viewer) {
	g.unsaved, g.dirty = false, 0
	if v, ok := view(); ok && v.Dirty {
		g.unsaved, g.dirty = true, uint64(max(v.Size, 0))
	}
	s.recountLocked(g)
	s.untrackIdleLocked(id, g)
}

// untrackIdleLocked stops tracking a file with no unsaved changes, no change
// running and nothing allocated. s.mu is held.
func (s *space) untrackIdleLocked(id uint64, g *growth) {
	if !g.unsaved && g.running == 0 && g.allocated == 0 {
		delete(s.files, id)
	}
}

// recountLocked sets what the file adds to pending. s.mu is held.
func (s *space) recountLocked(g *growth) {
	c := g.past()
	s.pending = s.pending - g.counted + c
	g.counted = c
}
