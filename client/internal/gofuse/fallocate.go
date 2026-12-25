//go:build linux

package gofuse

import (
	"context"
	"math"
	"syscall"

	"github.com/andrewheberle/flarefs/client/internal/vfs"
	"github.com/hanwen/go-fuse/v2/fuse"
)

// fallocKeepSize is FALLOC_FL_KEEP_SIZE: reserve the range without
// changing the file's size.
const fallocKeepSize = 0x01

// allocator is a file system that counts space allocated to an open file
// against the Volume's free space (ADR 0037).
type allocator interface {
	Allocate(ctx context.Context, id, size uint64) error
	Deallocate(id uint64)
}

// allocation is a file's opens on this machine, and whether space has been
// allocated to it, which is kept until the last of them closes, as on
// Windows (#411).
type allocation struct {
	opens     int
	allocated bool
}

// Fallocate reserves space for an open file, for fallocate and
// posix_fallocate (#459).
//
//   - A plain range that ends past the end of the file makes it that long, as
//     ftruncate does, with the same check against the Volume's size.
//   - A plain range that ends inside the file does nothing. POSIX has
//     posix_fallocate update the change time, but that would cost a request
//     and a row written each time, which a program that reserves space again
//     and again, as a database may, would pay for.
//   - FALLOC_FL_KEEP_SIZE allocates the space up to the range's end to the
//     file until its last close on this machine (ADR 0037), without
//     changing it or sending anything to the server.
//
// Neither a range inside the file nor FALLOC_FL_KEEP_SIZE calls the server,
// but for one exception: the file's attributes have left the metadata
// cache, as after a reconnect that couldn't catch up. Reading its size then
// lists its folder. If that fails, so does the call, having changed nothing,
// so it can be tried again.
//
// Every other mode, such as punching a hole, is refused with EOPNOTSUPP.
// Never ENOSYS: the kernel would then send no mode again.
func (r *rawFS) Fallocate(cancel <-chan struct{}, in *fuse.FallocateIn) fuse.Status {
	ctx, o := r.begin(ctxOf(cancel), "fallocate")
	defer o.end()
	if in.Mode&^fallocKeepSize != 0 {
		return fuse.Status(syscall.EOPNOTSUPP)
	}
	end := in.Offset + in.Length
	if end < in.Offset || end > math.MaxInt64 {
		return o.fail(syscall.EFBIG)
	}
	f, ok := r.file(in.Fh)
	if !ok {
		return fuse.EBADF
	}
	if in.Mode&fallocKeepSize != 0 {
		return o.fail(r.allocate(ctx, f.id, end))
	}
	e, err := r.fsys.GetInfo(ctx, r.nodes.file(in.NodeId))
	if err != nil {
		return o.fail(err)
	}
	if v, ok := f.File.(vfs.Versioned); ok {
		e = v.At(e) // the size of the open's version
	}
	if end <= e.Size {
		return fuse.OK
	}
	// No write can make the file longer between reading its size and this:
	// the kernel holds the node's lock for a plain fallocate, as for a
	// write, and the opens that share the open's Working copy are all on
	// its node (nodes.go). A write through a mapping doesn't change the size.
	err = f.Truncate(ctx, int64(end))
	// Set after the Truncate, as Write does: a flush beginning in between,
	// as at the close of a dup of the descriptor, would clear it without
	// committing the change. Set even if it failed, as it may have changed
	// the Working copy, and a flush with nothing to commit sends nothing.
	f.unflushed.Store(true)
	return o.fail(err)
}

// allocate allocates size bytes to the open file id, until its last close
// here. A file system that knows the Volume's free space counts them, and
// may refuse them.
func (r *rawFS) allocate(ctx context.Context, id, size uint64) error {
	al, ok := r.fsys.(allocator)
	if !ok {
		return nil
	}
	if err := al.Allocate(ctx, id, size); err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if a := r.allocs[id]; a != nil {
		a.allocated = true
	} else {
		al.Deallocate(id) // its last open closed meanwhile
	}
	return nil
}

// closedLocked counts the close of an open of the file id, and releases
// the space allocated to it at the last. r.mu is held, so that an
// allocation can't come between.
func (r *rawFS) closedLocked(id uint64) {
	a := r.allocs[id]
	if a == nil {
		return
	}
	if a.opens--; a.opens > 0 {
		return
	}
	delete(r.allocs, id)
	if al, ok := r.fsys.(allocator); ok && a.allocated {
		al.Deallocate(id)
	}
}
