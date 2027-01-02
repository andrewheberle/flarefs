//go:build linux

package gofuse

import (
	"context"
	"log/slog"
	"math"
	"syscall"
	"time"

	"github.com/andrewheberle/flarefs/client/internal/names"
	"github.com/andrewheberle/flarefs/client/internal/tracing"
	"github.com/andrewheberle/flarefs/client/internal/vfs"
	"github.com/hanwen/go-fuse/v2/fuse"
)

func (r *rawFS) Open(cancel <-chan struct{}, in *fuse.OpenIn, out *fuse.OpenOut) fuse.Status {
	ctx, o := r.begin(ctxOf(cancel), "open")
	defer o.end()
	id := r.nodes.file(in.NodeId)
	open, older := r.nodes.state(in.NodeId)
	if open != nil && !older {
		// Found out before it's opened, which can call the server.
		if e, err := r.fsys.GetInfo(ctx, id); err == nil {
			_, older = r.nodes.older(in.NodeId, e)
		}
	}
	if older {
		return errOlder
	}
	var f vfs.File
	var err error
	switch in.Flags & syscall.O_ACCMODE {
	case syscall.O_RDONLY:
		// Reading registers no Handle (ADR 0006), so it makes no call.
		f, err = r.fsys.OpenRead(ctx, id)
	case syscall.O_WRONLY:
		f, err = r.fsys.OpenWrite(ctx, id, false)
	default:
		f, err = r.fsys.OpenWrite(ctx, id, true)
	}
	if err != nil {
		return o.fail(err)
	}
	of := &openFile{File: f, id: id}
	ok := r.nodes.open(in.NodeId, of)
	if ok {
		// Another Session may have saved the file since it was opened, and a
		// lookup before the node had this open given it the newer version's
		// size. One from now on gives the file another node.
		if e, err := r.fsys.GetInfo(ctx, id); err == nil && superseded(f, e.Generation) {
			r.nodes.close(of)
			ok = false
		}
	}
	if !ok {
		// It's not on the version that the node is, or is about to be.
		if err := f.Close(); err != nil {
			o.record(err)
			r.opts.Logger.Warn("closing a file", slog.Any("err", err))
		}
		return errOlder
	}
	out.Fh = r.addFile(of)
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
	ctx, o := r.begin(ctxOf(cancel), "create")
	defer o.end()
	tracing.SetName(o.span, name)
	if names.TooLong(name) {
		return o.fail(vfs.ErrNameTooLong)
	}
	opts := vfs.CreateOptions{
		Exclusive: in.Flags&syscall.O_EXCL != 0,
		Read:      in.Flags&syscall.O_ACCMODE == syscall.O_RDWR,
	}
	if in.Mode&0o200 == 0 {
		opts.Attributes = vfs.AttributeReadOnly
	}
	e, f, err := r.fsys.Create(ctx, in.NodeId, name, opts)
	if err != nil {
		return o.fail(err)
	}
	of := &openFile{File: f, id: e.ID}
	r.entryOut(&out.EntryOut, e, r.nodes.create(e, of))
	out.Fh = r.addFile(of)
	out.OpenFlags = 0
	return fuse.OK
}

func (r *rawFS) Mkdir(cancel <-chan struct{}, in *fuse.MkdirIn, name string, out *fuse.EntryOut) fuse.Status {
	ctx, o := r.begin(ctxOf(cancel), "mkdir")
	defer o.end()
	tracing.SetName(o.span, name)
	if names.TooLong(name) {
		return o.fail(vfs.ErrNameTooLong)
	}
	e, err := r.fsys.Mkdir(ctx, in.NodeId, name)
	if err != nil {
		return o.fail(err)
	}
	r.entryOut(out, e, r.nodes.lookup(e))
	return fuse.OK
}

func (r *rawFS) Unlink(cancel <-chan struct{}, header *fuse.InHeader, name string) fuse.Status {
	ctx, o := r.begin(ctxOf(cancel), "unlink")
	defer o.end()
	tracing.SetName(o.span, name)
	if names.TooLong(name) {
		return o.fail(vfs.ErrNameTooLong)
	}
	return o.fail(r.fsys.Unlink(ctx, header.NodeId, name, false))
}

func (r *rawFS) Rmdir(cancel <-chan struct{}, header *fuse.InHeader, name string) fuse.Status {
	ctx, o := r.begin(ctxOf(cancel), "rmdir")
	defer o.end()
	tracing.SetName(o.span, name)
	if names.TooLong(name) {
		return o.fail(vfs.ErrNameTooLong)
	}
	return o.fail(r.fsys.Unlink(ctx, header.NodeId, name, true))
}

func (r *rawFS) Rename(cancel <-chan struct{}, in *fuse.RenameIn, oldName, newName string) fuse.Status {
	ctx, o := r.begin(ctxOf(cancel), "rename")
	defer o.end()
	tracing.SetName(o.span, oldName)
	tracing.SetTarget(o.span, newName)
	// RENAME_NOREPLACE and RENAME_EXCHANGE have no call. EINVAL is what a
	// file system without them returns, and tools such as mv then make a
	// plain rename.
	if names.TooLong(oldName) || names.TooLong(newName) {
		return o.fail(vfs.ErrNameTooLong)
	}
	if in.Flags != 0 {
		return fuse.EINVAL
	}
	_, err := r.fsys.Rename(ctx, in.NodeId, oldName, in.Newdir, newName)
	return o.fail(err)
}

// SetAttr maps chmod to the read-only attribute: a file without the owner's
// write bit is read-only, and other mode bits are ignored, as are a
// folder's. chown to anyone but the mounting user is refused, and atime
// isn't kept. A size change truncates or extends the file.
func (r *rawFS) SetAttr(cancel <-chan struct{}, in *fuse.SetAttrIn, out *fuse.AttrOut) fuse.Status {
	ctx, o := r.begin(ctxOf(cancel), "setattr")
	defer o.end()
	id := r.nodes.file(in.NodeId)
	e, err := r.fsys.GetInfo(ctx, id)
	if err != nil {
		return o.fail(err)
	}
	if uid, ok := in.GetUID(); ok && uid != r.opts.UID {
		return fuse.EPERM
	}
	if gid, ok := in.GetGID(); ok && gid != r.opts.GID {
		return fuse.EPERM
	}
	// A size change sets the times even when the size is the same, as
	// open with O_TRUNC and ftruncate do on Linux (#407). One that changes
	// the size sets them through the Working copy, as a write would.
	size, sized := in.GetSize()
	same := sized && size == e.Size && !e.Folder
	if sized {
		if _, older := r.nodes.older(in.NodeId, e); older {
			if _, ok := in.GetFh(); !ok {
				return errOlder
			}
			same = false // e is another version than the open's, which decides
		}
	}
	if sized && !same {
		if e, err = r.truncate(ctx, in, id, size); err != nil {
			return o.fail(err)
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
	} else if same {
		if e, err = r.touch(ctx, id); err != nil {
			return o.fail(err)
		}
	}
	if t, ok := in.GetCTime(); ok {
		info.Changed = &t
		changed = true
	}
	if changed {
		if e, err = r.fsys.SetInfo(ctx, id, info); err != nil {
			return o.fail(err)
		}
	}
	// Never ESTALE, by now: the kernel would make the change again.
	e, _ = r.nodes.attributes(in.NodeId, e)
	return r.attrOut(out, e)
}

// toucher is a file system that can set a file's times as a change to
// its content that leaves it as it is would, rather than as times set by
// hand, which win over later writes.
type toucher interface {
	Touch(ctx context.Context, id uint64) (vfs.Entry, error)
}

// touch sets id's written and change times to now, for a size change that
// leaves its size as it is (#407).
func (r *rawFS) touch(ctx context.Context, id uint64) (vfs.Entry, error) {
	if t, ok := r.fsys.(toucher); ok {
		return t.Touch(ctx, id)
	}
	now := time.Now()
	return r.fsys.SetInfo(ctx, id, vfs.Info{Written: &now, Changed: &now})
}

// truncate changes a file's size: through the open file if the kernel
// names one, as for ftruncate and open with O_TRUNC, which commits at its
// close, or else through a Handle of its own, committed at once.
func (r *rawFS) truncate(ctx context.Context, in *fuse.SetAttrIn, id, size uint64) (vfs.Entry, error) {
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
		// Set after the Truncate, as Write does: a flush beginning in
		// between would clear it without committing the change.
		f.unflushed.Store(true)
	} else {
		err = r.fsys.Truncate(ctx, id, int64(size))
	}
	if err != nil {
		return vfs.Entry{}, err
	}
	return r.fsys.GetInfo(ctx, id)
}

func (r *rawFS) Write(cancel <-chan struct{}, in *fuse.WriteIn, data []byte) (uint32, fuse.Status) {
	ctx, o := r.begin(ctxOf(cancel), "write")
	defer o.end()
	f, ok := r.file(in.Fh)
	if !ok {
		return 0, fuse.EBADF
	}
	if in.WriteFlags&fuse.WRITE_CACHE != 0 {
		ctx = vfs.WithMapped(ctx)
	}
	n, err := f.WriteAt(ctx, data, int64(in.Offset))
	if n > 0 {
		// Set after the write, not before: a flush beginning in between
		// would clear it without committing the write.
		f.unflushed.Store(true)
	}
	if err != nil {
		return uint32(n), o.fail(err)
	}
	return uint32(n), fuse.OK
}

// Flush comes at each close of a file: a dirty Working copy is committed
// then, and close returns the result (ADR 0009). A signal to the closing
// process doesn't stop a Commit half way.
func (r *rawFS) Flush(_ <-chan struct{}, in *fuse.FlushIn) fuse.Status {
	ctx, o := r.begin(context.Background(), "flush")
	defer o.end()
	f, ok := r.file(in.Fh)
	if !ok {
		return fuse.EBADF
	}
	return o.fail(f.flush(ctx))
}

func (r *rawFS) Fsync(_ <-chan struct{}, in *fuse.FsyncIn) fuse.Status {
	ctx, o := r.begin(context.Background(), "fsync")
	defer o.end()
	f, ok := r.file(in.Fh)
	if !ok {
		return fuse.EBADF
	}
	return o.fail(f.flush(ctx))
}

// flush commits what's been written to the file. Even if it fails, only a
// later write gives Release something to commit: the application has been
// told, and may have acted on it.
func (f *openFile) flush(ctx context.Context) error {
	f.unflushed.Store(false)
	return f.Flush(ctx)
}

// file returns the open file with the file handle.
func (r *rawFS) file(fh uint64) (*openFile, bool) {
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

// entryOut describes a new entry to the kernel, which has the node ID node.
func (r *rawFS) entryOut(out *fuse.EntryOut, e vfs.Entry, node uint64) {
	out.NodeId = node
	out.SetEntryTimeout(r.opts.Timeout)
	out.SetAttrTimeout(r.opts.Timeout)
	r.fill(&out.Attr, e)
}

// addFile keeps an open file, returning its file handle.
func (r *rawFS) addFile(f *openFile) uint64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.allocs == nil {
		r.allocs = map[uint64]*allocation{}
	}
	a := r.allocs[f.id]
	if a == nil {
		a = &allocation{}
		r.allocs[f.id] = a
	}
	a.opens++
	r.nextFh++
	r.files[r.nextFh] = f
	return r.nextFh
}
