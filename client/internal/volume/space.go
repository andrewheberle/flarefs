package volume

import (
	"context"
	"fmt"
	"sync"

	"github.com/andrewheberle/flarefs/client/internal/session"
	"github.com/andrewheberle/flarefs/client/internal/vfs"
)

// unlimitedTotal is what an unlimited Volume reports as its size: 1 PiB,
// on Linux and Windows alike (ADR 0037).
const unlimitedTotal = 1 << 50

// space keeps the Volume's size and Used space, as the server last gave
// them, and the growth of this machine's unsaved Working copies past their
// files' committed sizes. Writes that would take the two past the size are
// refused before they reach the Working copy, as Windows can't report a
// save that fails at Cleanup (ADR 0037). The server's check still decides.
type space struct {
	mu    sync.Mutex
	usage session.Usage
	// files are the files with unsaved growth tracked, by ID.
	files map[uint64]*growth
	// pending is the sum of the files' growth.
	pending uint64
}

// growth is one file's unsaved growth past its committed size.
type growth struct {
	committed, bytes uint64
}

// SetUsage takes the Volume's size and Used space from a Hello or a Usage
// push. It doesn't block.
func (f *FS) SetUsage(u session.Usage) {
	f.space.mu.Lock()
	defer f.space.mu.Unlock()
	f.space.usage = u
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

// grow takes the file id's Working copy to size bytes, refusing with
// vfs.ErrNoSpace if that would take the Volume's Used space and this
// machine's unsaved growth past its size. committed returns the file's
// committed size, asked for only when the file has no growth tracked yet.
// A shrink, or growth on an unlimited Volume, is always allowed, and an
// unlimited Volume tracks no growth, so it asks nothing. With exact unset,
// as for a write, the growth tracked never shrinks, so writes racing on one
// file can't undercount it.
func (f *FS) grow(ctx context.Context, id uint64, size int64, exact bool, committed func(context.Context) (uint64, error)) error {
	s := &f.space
	s.mu.Lock()
	g, limited := s.files[id], s.usage.Limited
	s.mu.Unlock()
	if !limited {
		return nil
	}
	if g == nil {
		c, err := committed(ctx)
		if err != nil {
			return err
		}
		g = &growth{committed: c}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if have := s.files[id]; have != nil {
		g = have // another write tracked it meanwhile
	}
	want := uint64(0)
	if size > 0 && uint64(size) > g.committed {
		want = uint64(size) - g.committed
	}
	if !exact {
		want = max(want, g.bytes)
	}
	if want > g.bytes && s.usage.Limited {
		more := want - g.bytes
		if s.usage.Used+s.pending+more > s.usage.Size {
			return fmt.Errorf("growing file %d to %d bytes: %w", id, size, vfs.ErrNoSpace)
		}
	}
	s.setLocked(id, g, want)
	return nil
}

// saved notes that the file id's committed size is now committed, with
// size bytes still in its Working copy, after a Commit or when its
// Working copy is dropped.
func (f *FS) saved(id, committed uint64, size int64) {
	s := &f.space
	s.mu.Lock()
	defer s.mu.Unlock()
	g := s.files[id]
	if g == nil {
		g = &growth{}
	}
	g.committed = committed
	want := uint64(0)
	if size > 0 && uint64(size) > committed {
		want = uint64(size) - committed
	}
	s.setLocked(id, g, want)
}

// setLocked sets the file's growth to bytes, keeping pending the sum, and
// stops tracking a file with none. s.mu is held.
func (s *space) setLocked(id uint64, g *growth, bytes uint64) {
	s.pending = s.pending - g.bytes + bytes
	g.bytes = bytes
	if bytes == 0 {
		delete(s.files, id)
		return
	}
	if s.files == nil {
		s.files = map[uint64]*growth{}
	}
	s.files[id] = g
}
