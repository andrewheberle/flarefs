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
	// pending is the sum of the files' growth and reservations, including
	// those of changes still running on files no longer tracked.
	pending uint64
}

// growth is one file's unsaved growth past its committed size, and what
// the changes running on it have reserved. Reservations are kept until the
// last change running on the file is done, so one that fails can't release
// what an overlapping one relies on.
type growth struct {
	committed, bytes, reserved uint64
	running                    int
}

// viewer returns a Working copy as it is: the Copy's View.
type viewer func() (work.View, bool)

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
			s.pending -= g.bytes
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

// limited says whether the Volume has a size, so growth is tracked.
func (f *FS) limited() bool {
	f.space.mu.Lock()
	defer f.space.mu.Unlock()
	return f.space.usage.Limited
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
	more := uint64(0)
	if have := g.bytes + g.reserved; need > have {
		more = need - have
	}
	if more > 0 && s.usage.Limited && s.usage.Used+s.pending+more > s.usage.Size {
		return nil, fmt.Errorf("growing file %d to %d bytes: %w", id, size, vfs.ErrNoSpace)
	}
	g.reserved += more
	g.running++
	s.pending += more
	s.trackLocked(id, g)
	return func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		g.running--
		if g.running == 0 {
			s.pending -= g.reserved
			g.reserved = 0
		}
		if s.files[id] == g {
			s.settleLocked(id, g, view)
		}
	}, nil
}

// saved notes that the file id's committed size is now committed, and sets
// its growth from view: a Commit has landed, or the file was replaced.
func (f *FS) saved(id, committed uint64, view viewer) {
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
	g.committed = committed
	s.trackLocked(id, g)
	s.settleLocked(id, g, view)
}

// dropped stops counting the file id's growth: its Working copy was
// discarded, or its committed size is no longer known. Its next change
// asks for its committed size again.
func (f *FS) dropped(id uint64) {
	s := &f.space
	s.mu.Lock()
	defer s.mu.Unlock()
	if g := s.files[id]; g != nil {
		// A change still running releases its own reservation.
		s.pending -= g.bytes
		delete(s.files, id)
	}
}

// keptAfterConflict counts the file id's Working copy after a conflicted
// save: its changes went to a Conflicted copy, which the server counts,
// but writes made during the Commit are kept in it. Those count against the
// file's size as it now is or, if that can't be read, the whole copy does,
// until its next save settles it.
func (f *FS) keptAfterConflict(ctx context.Context, id uint64, view viewer) {
	if v, ok := view(); !ok || !v.Dirty || !f.limited() {
		f.dropped(id)
		return
	}
	committed := uint64(0)
	if e, err := f.Cache.GetInfo(ctx, id); err == nil {
		committed = e.Size
	}
	f.saved(id, committed, view)
}

// trackLocked tracks the file's growth as g. s.mu is held.
func (s *space) trackLocked(id uint64, g *growth) {
	if s.files == nil {
		s.files = map[uint64]*growth{}
	}
	s.files[id] = g
}

// settleLocked sets the file's growth from its Working copy as view gives
// it: its size past the committed size if it's dirty, or none. A file with
// neither growth nor reservations is no longer tracked. s.mu is held.
func (s *space) settleLocked(id uint64, g *growth, view viewer) {
	bytes := uint64(0)
	if v, ok := view(); ok && v.Dirty && v.Size > 0 && uint64(v.Size) > g.committed {
		bytes = uint64(v.Size) - g.committed
	}
	s.pending = s.pending - g.bytes + bytes
	g.bytes = bytes
	if bytes == 0 && g.reserved == 0 && g.running == 0 {
		delete(s.files, id)
	}
}
