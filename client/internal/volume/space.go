package volume

import (
	"context"
	"fmt"
	"sync"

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
type space struct {
	mu    sync.Mutex
	usage session.Usage
	// files are the files with growth or reservations, by ID.
	files map[uint64]*growth
	// pending is the sum of what the tracked files count.
	pending uint64
}

// growth is one file's unsaved growth past its committed size, the
// largest growth the changes running on it have reserved, and the size
// allocated to it while it's open (#411). It counts as the largest of the
// three, not their sum, so a change that lands while another is still
// running isn't counted twice, and one that fails doesn't release what the
// other relies on. The reservation is kept until the last change running
// on the file is done, and the allocation until it's deallocated.
type growth struct {
	committed, bytes, need uint64
	running                int
	// allocated is the size allocated to the file, or 0.
	allocated uint64
	// counted is what the file adds to pending.
	counted uint64
}

// allocation is what the file's allocated size adds past its committed
// size.
func (g *growth) allocation() uint64 {
	if g.allocated > g.committed {
		return g.allocated - g.committed
	}
	return 0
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
// committed returns the file's committed size, asked for only when the
// file isn't tracked yet. Call done once the change is made or has failed:
// it releases the reservation and sets the file's growth from view. A
// shrink, or any change on an unlimited Volume, is always allowed, and an
// unlimited Volume tracks nothing, so it asks nothing.
func (f *FS) reserve(ctx context.Context, id uint64, size int64, view viewer, committed func(context.Context) (uint64, error)) (done func(), err error) {
	s := &f.space
	s.mu.Lock()
	g, limited := s.files[id], s.usage.Limited
	s.mu.Unlock()
	if !limited {
		return func() {}, nil
	}
	if g == nil {
		c, err := committed(ctx)
		if err != nil {
			return nil, err
		}
		g = &growth{committed: c}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if have := s.files[id]; have != nil {
		g = have // tracked meanwhile
	}
	need := uint64(0)
	if size > 0 && uint64(size) > g.committed {
		need = uint64(size) - g.committed
	}
	need = max(need, g.need)
	if c := max(g.bytes, need); c > g.counted && s.usage.Limited && s.usage.Used+s.pending+(c-g.counted) > s.usage.Size {
		return nil, fmt.Errorf("growing file %d to %d bytes: %w", id, size, vfs.ErrNoSpace)
	}
	g.need = need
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
			g.need = 0
		}
		s.settleLocked(id, g, view)
	}, nil
}

// saved notes that the file id's committed size is now committed, and sets
// its growth from view: a Commit has landed, or the file was replaced.
func (f *FS) saved(id, committed uint64, view viewer) {
	s := &f.space
	s.mu.Lock()
	defer s.mu.Unlock()
	s.savedLocked(id, committed, view)
}

// savedCopy is saved after a Commit of the Working copy c. It does nothing if
// another has become current since, as for a newer version another Session
// saved: that one's growth isn't counted from what c saved.
func (f *FS) savedCopy(id, committed uint64, c *work.Copy) {
	s := &f.space
	s.mu.Lock()
	defer s.mu.Unlock()
	if current := f.work.Current(id); current == nil || current == c {
		s.savedLocked(id, committed, c.View)
	}
}

// savedLocked is saved, with s.mu held.
func (s *space) savedLocked(id, committed uint64, view viewer) {
	if !s.usage.Limited {
		return
	}
	g := s.files[id]
	if g == nil {
		g = &growth{}
	}
	g.committed = committed
	s.trackLocked(id, g)
	s.settleLocked(id, g, view)
}

// dropped stops counting the file id's growth: its Working copy was
// discarded, or its committed size is no longer known. Its next change
// asks for its committed size again. A size allocated to it stays, counted
// whole until then: the file was emptied or deleted.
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
		kept := &growth{allocated: g.allocated}
		s.trackLocked(id, kept)
		s.recountLocked(kept)
	}
}

// Allocate allocates size bytes to the file id while it's open, as Windows
// asks at create or with SetFileSize (#411), refusing with vfs.ErrNoSpace
// if what that adds past its committed size would take the Volume's Used
// space and this machine's unsaved growth past its size. The largest size
// allocated is kept until Deallocate. An unlimited Volume allocates
// nothing, so it asks nothing.
func (f *FS) Allocate(ctx context.Context, id, size uint64) error {
	s := &f.space
	s.mu.Lock()
	g, limited := s.files[id], s.usage.Limited
	s.mu.Unlock()
	if !limited {
		return nil
	}
	if g == nil {
		e, err := f.Cache.GetInfo(ctx, id)
		if err != nil {
			return fmt.Errorf("allocating %d bytes to file %d: %w", size, id, err)
		}
		g = &growth{committed: e.Size}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.usage.Limited {
		return nil
	}
	if have := s.files[id]; have != nil {
		g = have // tracked meanwhile
	}
	if size <= g.allocated {
		return nil
	}
	was := g.allocated
	g.allocated = size
	if c := max(g.bytes, g.need, g.allocation()); c > g.counted && s.usage.Used+s.pending+(c-g.counted) > s.usage.Size {
		g.allocated = was
		return fmt.Errorf("allocating %d bytes to file %d: %w", size, id, vfs.ErrNoSpace)
	}
	s.trackLocked(id, g)
	s.recountLocked(g)
	return nil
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
	f.saved(id, 0, view)
	if e, err := f.Cache.GetInfo(ctx, id); err == nil {
		f.saved(id, e.Size, view)
	}
}

// droppedIfSaved is dropped, unless the file's Working copy has unsaved
// changes or one is being written to it, whose growth it leaves counted. It
// reports whether it did.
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
	return true
}

// recommit counts a size kept allocated to the file id after dropped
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
	g.committed = e.Size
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

// settleLocked sets the file's growth from its Working copy as view gives
// it: its size past the committed size if it's dirty, or none. A file that
// counts nothing, with no change running and nothing allocated, is no
// longer tracked. s.mu is
// held.
func (s *space) settleLocked(id uint64, g *growth, view viewer) {
	g.bytes = 0
	if v, ok := view(); ok && v.Dirty && v.Size > 0 && uint64(v.Size) > g.committed {
		g.bytes = uint64(v.Size) - g.committed
	}
	s.recountLocked(g)
	s.untrackIdleLocked(id, g)
}

// untrackIdleLocked stops tracking a file that counts nothing, with no
// change running and nothing allocated. s.mu is held.
func (s *space) untrackIdleLocked(id uint64, g *growth) {
	if g.counted == 0 && g.running == 0 && g.allocated == 0 {
		delete(s.files, id)
	}
}

// recountLocked sets what the file adds to pending: the largest of its
// growth, its reservation and its allocation. s.mu is held.
func (s *space) recountLocked(g *growth) {
	c := max(g.bytes, g.need, g.allocation())
	s.pending = s.pending - g.counted + c
	g.counted = c
}
