//go:build linux

package gofuse

import (
	"context"
	"math"
	"syscall"

	"github.com/andrewheberle/flarefs/client/internal/tracing"
	"github.com/andrewheberle/flarefs/client/internal/vfs"
	"github.com/hanwen/go-fuse/v2/fuse"
)

func (r *rawFS) Open(cancel <-chan struct{}, in *fuse.OpenIn, out *fuse.OpenOut) fuse.Status {
	ctx, span := tracing.Start(ctxOf(cancel), "open")
	defer span.End()
	var f vfs.File
	var err error
	switch in.Flags & syscall.O_ACCMODE {
	case syscall.O_RDONLY:
		// Reading registers no Handle (ADR 0006), so it makes no call.
		f, err = r.fsys.OpenRead(ctx, in.NodeId)
	case syscall.O_WRONLY:
		f, err = r.fsys.OpenWrite(ctx, in.NodeId, false)
	default:
		f, err = r.fsys.OpenWrite(ctx, in.NodeId, true)
	}
	if err != nil {
		return r.traced(span, "open", err)
	}
	out.Fh = r.addFile(f)
	// Without FOPEN_KEEP_CACHE the kernel drops its cached pages for the
	// file at each open, so an open always sees the current content
	// (close-to-open consistency).
	out.OpenFlags = 0
	return fuse.OK
}

// Create opens a name the kernel thinks is missing, with O_CREAT. Another
// Session may have created it meanwhile: without O_EXCL that file is
// opened.
func (r *rawFS) Create(cancel <-chan struct{}, in *fuse.CreateIn, name string, out *fuse.CreateOut) fuse.Status {
	ctx, span := tracing.Start(ctxOf(cancel), "create")
	defer span.End()
	tracing.SetName(span, name)
	opts := vfs.CreateOptions{
		Exclusive: in.Flags&syscall.O_EXCL != 0,
		Read:      in.Flags&syscall.O_ACCMODE == syscall.O_RDWR,
	}
	if in.Mode&0o200 == 0 {
		opts.Attributes = vfs.AttributeReadOnly
	}
	e, f, err := r.fsys.Create(ctx, in.NodeId, name, opts)
	if err != nil {
		return r.traced(span, "create", err)
	}
	r.entryOut(&out.EntryOut, e)
	out.Fh = r.addFile(f)
	out.OpenFlags = 0
	return fuse.OK
}

func (r *rawFS) Mkdir(cancel <-chan struct{}, in *fuse.MkdirIn, name string, out *fuse.EntryOut) fuse.Status {
	ctx, span := tracing.Start(ctxOf(cancel), "mkdir")
	defer span.End()
	tracing.SetName(span, name)
	e, err := r.fsys.Mkdir(ctx, in.NodeId, name)
	if err != nil {
		return r.traced(span, "mkdir", err)
	}
	r.entryOut(out, e)
	return fuse.OK
}

func (r *rawFS) Unlink(cancel <-chan struct{}, header *fuse.InHeader, name string) fuse.Status {
	ctx, span := tracing.Start(ctxOf(cancel), "unlink")
	defer span.End()
	tracing.SetName(span, name)
	return r.traced(span, "unlink", r.fsys.Unlink(ctx, header.NodeId, name, false))
}

func (r *rawFS) Rmdir(cancel <-chan struct{}, header *fuse.InHeader, name string) fuse.Status {
	ctx, span := tracing.Start(ctxOf(cancel), "rmdir")
	defer span.End()
	tracing.SetName(span, name)
	return r.traced(span, "rmdir", r.fsys.Unlink(ctx, header.NodeId, name, true))
}

func (r *rawFS) Rename(cancel <-chan struct{}, in *fuse.RenameIn, oldName, newName string) fuse.Status {
	ctx, span := tracing.Start(ctxOf(cancel), "rename")
	defer span.End()
	tracing.SetName(span, oldName)
	tracing.SetTarget(span, newName)
	// RENAME_NOREPLACE and RENAME_EXCHANGE have no call. EINVAL is what a
	// file system without them returns, and tools such as mv then make a
	// plain rename.
	if in.Flags != 0 {
		return fuse.EINVAL
	}
	_, err := r.fsys.Rename(ctx, in.NodeId, oldName, in.Newdir, newName)
	return r.traced(span, "rename", err)
}

// SetAttr maps chmod to the read-only attribute: a file without the owner's
// write bit is read-only, and other mode bits are ignored, as are a
// folder's. chown to anyone but the mounting user is refused, and atime
// isn't kept. A size change truncates or extends the file.
func (r *rawFS) SetAttr(cancel <-chan struct{}, in *fuse.SetAttrIn, out *fuse.AttrOut) fuse.Status {
	ctx, span := tracing.Start(ctxOf(cancel), "setattr")
	defer span.End()
	e, err := r.fsys.GetInfo(ctx, in.NodeId)
	if err != nil {
		return r.traced(span, "setattr", err)
	}
	if uid, ok := in.GetUID(); ok && uid != r.opts.UID {
		return fuse.EPERM
	}
	if gid, ok := in.GetGID(); ok && gid != r.opts.GID {
		return fuse.EPERM
	}
	if size, ok := in.GetSize(); ok && size != e.Size {
		if e, err = r.truncate(ctx, in, size); err != nil {
			return r.traced(span, "truncate", err)
		}
	}
	var info vfs.Info
	changed := false
	if mode, ok := in.GetMode(); ok && !e.Folder {
		attrs := e.Attributes &^ vfs.AttributeReadOnly
		if mode&0o200 == 0 {
			attrs |= vfs.AttributeReadOnly
		}
		if attrs != e.Attributes {
			info.Attributes = &attrs
			changed = true
		}
	}
	if t, ok := in.GetMTime(); ok {
		info.Written = &t
		changed = true
	}
	if t, ok := in.GetCTime(); ok {
		info.Changed = &t
		changed = true
	}
	if changed {
		if e, err = r.fsys.SetInfo(ctx, in.NodeId, info); err != nil {
			return r.traced(span, "setattr", err)
		}
	}
	out.SetTimeout(r.opts.Timeout)
	r.fill(&out.Attr, e)
	return fuse.OK
}

// truncate changes a file's size: through the open file if the kernel
// names one, as for ftruncate and open with O_TRUNC, which commits at its
// close, or else through a Handle of its own, committed at once.
func (r *rawFS) truncate(ctx context.Context, in *fuse.SetAttrIn, size uint64) (vfs.Entry, error) {
	if size > math.MaxInt64 {
		return vfs.Entry{}, syscall.EFBIG
	}
	var err error
	if fh, ok := in.GetFh(); ok {
		f, found := r.file(fh)
		if !found {
			return vfs.Entry{}, syscall.EBADF
		}
		err = f.Truncate(ctx, int64(size))
	} else {
		err = r.fsys.Truncate(ctx, in.NodeId, int64(size))
	}
	if err != nil {
		return vfs.Entry{}, err
	}
	return r.fsys.GetInfo(ctx, in.NodeId)
}

func (r *rawFS) Write(cancel <-chan struct{}, in *fuse.WriteIn, data []byte) (uint32, fuse.Status) {
	ctx, span := tracing.Start(ctxOf(cancel), "write")
	defer span.End()
	f, ok := r.file(in.Fh)
	if !ok {
		return 0, fuse.EBADF
	}
	n, err := f.WriteAt(ctx, data, int64(in.Offset))
	if err != nil {
		return uint32(n), r.traced(span, "write", err)
	}
	return uint32(n), fuse.OK
}

// Flush comes at each close of a file: a dirty Working copy is committed
// then, and close returns the result (ADR 0009). A signal to the closing
// process doesn't stop a Commit half way.
func (r *rawFS) Flush(_ <-chan struct{}, in *fuse.FlushIn) fuse.Status {
	ctx, span := tracing.Start(context.Background(), "flush")
	defer span.End()
	f, ok := r.file(in.Fh)
	if !ok {
		return fuse.EBADF
	}
	return r.traced(span, "flush", f.Flush(ctx))
}

func (r *rawFS) Fsync(_ <-chan struct{}, in *fuse.FsyncIn) fuse.Status {
	ctx, span := tracing.Start(context.Background(), "fsync")
	defer span.End()
	f, ok := r.file(in.Fh)
	if !ok {
		return fuse.EBADF
	}
	return r.traced(span, "fsync", f.Flush(ctx))
}

// file returns the open file with the file handle.
func (r *rawFS) file(fh uint64) (vfs.File, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	f, ok := r.files[fh]
	return f, ok
}

// Links and special files have no place in a Volume, whose names follow
// Windows rules (ADR 0011).

func (r *rawFS) Symlink(<-chan struct{}, *fuse.InHeader, string, string, *fuse.EntryOut) fuse.Status {
	return fuse.EPERM
}

func (r *rawFS) Link(<-chan struct{}, *fuse.LinkIn, string, *fuse.EntryOut) fuse.Status {
	return fuse.EPERM
}

func (r *rawFS) Mknod(<-chan struct{}, *fuse.MknodIn, string, *fuse.EntryOut) fuse.Status {
	return fuse.EPERM
}

// entryOut describes a new entry to the kernel.
func (r *rawFS) entryOut(out *fuse.EntryOut, e vfs.Entry) {
	out.NodeId = e.ID
	out.SetEntryTimeout(r.opts.Timeout)
	out.SetAttrTimeout(r.opts.Timeout)
	r.fill(&out.Attr, e)
}

// addFile keeps an open file, returning its file handle.
func (r *rawFS) addFile(f vfs.File) uint64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.nextFh++
	r.files[r.nextFh] = f
	return r.nextFh
}
