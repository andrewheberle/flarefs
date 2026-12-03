package volume

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"sync"

	"github.com/andrewheberle/flarefs/client/internal/data"
	flarefsv1 "github.com/andrewheberle/flarefs/client/internal/gen/flarefs/v1"
	"github.com/andrewheberle/flarefs/client/internal/meta"
	"github.com/andrewheberle/flarefs/client/internal/vfs"
)

// OpenWrite implements vfs.FileSystem. The open goes by path (ADR 0010); if
// the path now names another file, the one with this ID is gone from it.
func (f *FS) OpenWrite(ctx context.Context, id uint64, read bool) (vfs.File, error) {
	path, err := f.Path(ctx, id)
	if err != nil {
		return nil, err
	}
	r, err := f.open(ctx, &flarefsv1.Open{
		Path:        path,
		Disposition: flarefsv1.Disposition_DISPOSITION_OPEN,
		Want:        flarefsv1.Want_WANT_FILE,
		Access:      &flarefsv1.Access{Read: read, Write: true},
	})
	if err != nil {
		return nil, fmt.Errorf("opening %d for writing: %w", id, err)
	}
	e := meta.EntryOf(r.GetEntry())
	f.Updated(e)
	h := f.newHandle(e.ID, r.GetHandle(), false)
	if e.ID != id {
		_ = h.Close()
		return nil, fmt.Errorf("opening %d for writing: another file has its name: %w", id, fs.ErrNotExist)
	}
	return h, nil
}

// Create implements vfs.FileSystem.
func (f *FS) Create(ctx context.Context, parent uint64, name string, opts vfs.CreateOptions) (vfs.Entry, vfs.File, error) {
	path, err := f.childPath(ctx, parent, name)
	if err != nil {
		return vfs.Entry{}, nil, err
	}
	disposition := flarefsv1.Disposition_DISPOSITION_OPEN_IF
	if opts.Exclusive {
		disposition = flarefsv1.Disposition_DISPOSITION_CREATE
	}
	r, err := f.open(ctx, &flarefsv1.Open{
		Path:        path,
		Disposition: disposition,
		Want:        flarefsv1.Want_WANT_FILE,
		Attributes:  opts.Attributes,
		Access:      &flarefsv1.Access{Read: opts.Read, Write: true},
	})
	if err != nil {
		return vfs.Entry{}, nil, fmt.Errorf("creating %q: %w", name, err)
	}
	e := meta.EntryOf(r.GetEntry())
	f.Created(e)
	return e, f.newHandle(e.ID, r.GetHandle(), r.GetCreated()), nil
}

// Mkdir implements vfs.FileSystem.
func (f *FS) Mkdir(ctx context.Context, parent uint64, name string) (vfs.Entry, error) {
	path, err := f.childPath(ctx, parent, name)
	if err != nil {
		return vfs.Entry{}, err
	}
	r, err := f.open(ctx, &flarefsv1.Open{
		Path:        path,
		Disposition: flarefsv1.Disposition_DISPOSITION_CREATE,
		Want:        flarefsv1.Want_WANT_FOLDER,
		Access:      &flarefsv1.Access{},
	})
	if err != nil {
		return vfs.Entry{}, fmt.Errorf("creating folder %q: %w", name, err)
	}
	e := meta.EntryOf(r.GetEntry())
	f.Created(e)
	// An open asking for no access registers no Handle; release one if it
	// did all the same.
	if h := r.GetHandle(); h != 0 {
		_ = f.newHandle(e.ID, h, false).Close()
	}
	return e, nil
}

// Unlink implements vfs.FileSystem.
func (f *FS) Unlink(ctx context.Context, parent uint64, name string, folder bool) error {
	_, err := f.call.Call(ctx, &flarefsv1.ClientMessage{Call: &flarefsv1.ClientMessage_Unlink{Unlink: &flarefsv1.Unlink{
		Folder: parent, Name: name, IsFolder: folder,
	}}})
	if err != nil {
		return fmt.Errorf("removing %q: %w", name, err)
	}
	f.Removed(parent, name)
	return nil
}

// Rename implements vfs.FileSystem.
func (f *FS) Rename(ctx context.Context, parent uint64, name string, newParent uint64, newName string) (vfs.Entry, error) {
	reply, err := f.call.Call(ctx, &flarefsv1.ClientMessage{Call: &flarefsv1.ClientMessage_PosixRename{PosixRename: &flarefsv1.PosixRename{
		Folder: parent, Name: name, ToFolder: newParent, ToName: newName,
	}}})
	if err != nil {
		return vfs.Entry{}, fmt.Errorf("renaming %q to %q: %w", name, newName, err)
	}
	r := reply.GetPosixRename()
	if r == nil {
		return vfs.Entry{}, errors.New("the server answered PosixRename with something else")
	}
	e := meta.EntryOf(r)
	f.Moved(parent, name, e)
	return e, nil
}

// SetInfo implements vfs.FileSystem.
func (f *FS) SetInfo(ctx context.Context, id uint64, info vfs.Info) (vfs.Entry, error) {
	msg := &flarefsv1.SetInfo{Id: id, Attributes: info.Attributes}
	if info.Written != nil {
		ns := info.Written.UnixNano()
		msg.WrittenNs = &ns
	}
	if info.Changed != nil {
		ns := info.Changed.UnixNano()
		msg.ChangedNs = &ns
	}
	reply, err := f.call.Call(ctx, &flarefsv1.ClientMessage{Call: &flarefsv1.ClientMessage_SetInfo{SetInfo: msg}})
	if err != nil {
		return vfs.Entry{}, fmt.Errorf("changing the attributes of %d: %w", id, err)
	}
	r := reply.GetSetInfo()
	if r == nil {
		return vfs.Entry{}, errors.New("the server answered SetInfo with something else")
	}
	e := meta.EntryOf(r)
	f.Updated(e)
	return e, nil
}

// open makes a POSIX Open call. Linux has no Share modes: its opens share
// read, write and delete (ADR 0007).
func (f *FS) open(ctx context.Context, o *flarefsv1.Open) (*flarefsv1.OpenResult, error) {
	o.Posix = true
	reply, err := f.call.Call(ctx, &flarefsv1.ClientMessage{Call: &flarefsv1.ClientMessage_Open{Open: o}})
	if err != nil {
		return nil, err
	}
	r := reply.GetOpen()
	if r == nil || r.GetEntry() == nil {
		return nil, errors.New("the server answered Open with something else")
	}
	return r, nil
}

// childPath is the path of name in the folder parent.
func (f *FS) childPath(ctx context.Context, parent uint64, name string) ([]string, error) {
	path, err := f.Path(ctx, parent)
	if err != nil {
		return nil, fmt.Errorf("finding folder %d: %w", parent, err)
	}
	return append(path, name), nil
}

// handle is a file opened with a Handle. It reads the content current when
// it's first read, and Close releases the Handle.
type handle struct {
	fs     *FS
	id     uint64
	handle uint64

	mu      sync.Mutex
	content *data.File
	closed  bool
}

// newHandle returns the open file for a Handle. A file just created is
// empty, so it needs no GetExtents to read.
func (f *FS) newHandle(id, h uint64, created bool) *handle {
	fh := &handle{fs: f, id: id, handle: h}
	if created {
		fh.content = data.NewFile(f.chunks, data.Content{})
	}
	return fh
}

// ReadAt implements vfs.File.
func (h *handle) ReadAt(ctx context.Context, p []byte, off int64) (int, error) {
	h.mu.Lock()
	content := h.content
	h.mu.Unlock()
	if content == nil {
		c, err := h.fs.extents.Get(ctx, h.id)
		if err != nil {
			return 0, err
		}
		content = data.NewFile(h.fs.chunks, c)
		h.mu.Lock()
		if h.content == nil {
			h.content = content
		} else {
			content = h.content
		}
		h.mu.Unlock()
	}
	return content.ReadAt(ctx, p, off)
}

// Close implements vfs.File: it releases the Handle.
func (h *handle) Close() error {
	h.mu.Lock()
	closed := h.closed
	h.closed = true
	h.mu.Unlock()
	if closed || h.handle == 0 {
		return nil
	}
	_, err := h.fs.call.Call(context.Background(), &flarefsv1.ClientMessage{Call: &flarefsv1.ClientMessage_Release{Release: &flarefsv1.Release{Handle: h.handle}}})
	if err != nil {
		return fmt.Errorf("releasing the Handle on %d: %w", h.id, err)
	}
	return nil
}
