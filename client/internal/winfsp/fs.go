// Package winfsp mounts a vfs.Classic on Windows with WinFsp's native API,
// through go-winfsp without cgo (ADR 0005). It's thin: it translates
// WinFsp's callbacks into vfs calls and back, and holds no state beyond
// open files and folder listings. The translation is platform-neutral, so
// it's tested everywhere; only the binding to WinFsp is Windows-only.
package winfsp

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/andrewheberle/flarefs/client/internal/fserr"
	"github.com/andrewheberle/flarefs/client/internal/logattr"
	"github.com/andrewheberle/flarefs/client/internal/names"
	"github.com/andrewheberle/flarefs/client/internal/tracing"
	"github.com/andrewheberle/flarefs/client/internal/vfs"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"
)

// Windows values the adapter reads and returns, from the Windows SDK and
// WinFsp's headers.
const (
	// CreateOptions' low 24 bits.
	fileDirectoryFile    = 0x00000001
	fileNonDirectoryFile = 0x00000040
	fileDeleteOnClose    = 0x00001000

	// Dispositions, in CreateOptions' high 8 bits.
	fileSupersede   = 0
	fileOverwrite   = 4
	fileOverwriteIf = 5

	// Access rights.
	fileReadData   = 0x0001
	fileWriteData  = 0x0002
	fileAppendData = 0x0004
	fileExecute    = 0x0020
	accessDelete   = 0x00010000

	// Share modes.
	fileShareRead   = 0x1
	fileShareWrite  = 0x2
	fileShareDelete = 0x4

	// Attributes.
	attributeHidden    = 0x02
	attributeDirectory = 0x10
	attributeNormal    = 0x80

	// FspCleanupDelete: the last close at a name marked for deletion, which
	// may be of another file than the one marked (delete.go).
	cleanupDelete = 0x01

	// NTSTATUS values not in fserr.
	statusEndOfFile = 0xC0000011

	// filetimeEpoch is 1970-01-01 as a FILETIME: 100 ns intervals since
	// 1601.
	filetimeEpoch = 116444736000000000
)

// errNoFile is a callback for a file context the adapter doesn't hold.
var errNoFile = errors.New("no such open file")

// Info is what WinFsp's FSP_FSCTL_FILE_INFO carries. Times are FILETIMEs.
type Info struct {
	Attributes     uint32
	AllocationSize uint64
	FileSize       uint64
	CreationTime   uint64
	LastAccessTime uint64
	LastWriteTime  uint64
	ChangeTime     uint64
	IndexNumber    uint64
}

// DirEntry is one name in a folder listing.
type DirEntry struct {
	Name string
	Info Info
}

// FS translates WinFsp's callbacks into calls on a vfs.Classic. Its methods
// take what WinFsp gives a callback, and return errors that Status turns
// into the NTSTATUS to answer with.
type FS struct {
	ctx  context.Context
	fsys vfs.Classic
	log  *slog.Logger
	obs  Observer

	mu    sync.Mutex
	files map[uintptr]*file
	next  uintptr
	// allocs are the open files by ID, with the size allocated to each
	// (#411).
	allocs map[uint64]*allocation
	// marked are the open files and folders marked for deletion on this
	// machine, by ID (delete.go).
	marked map[uint64]*mark

	linger lingering

	replacedRefusals, olderViewRefusals atomic.Uint64
}

// allocation is a file's opens on this machine, and the largest size
// asked to be allocated to it while it's open, rounded up to 4 KiB. As on
// NTFS, it's kept until the last open closes, and other machines don't see
// it.
type allocation struct {
	opens int
	size  uint64
}

// allocator is a file system that counts a size allocated to an open file
// against the Volume's free space (ADR 0037).
type allocator interface {
	Allocate(ctx context.Context, id, size uint64) error
	Deallocate(id uint64)
}

// file is an open file or folder: WinFsp's file context.
type file struct {
	fc     uintptr
	id     uint64
	folder bool
	h      vfs.Handle
	// entry is the file or folder as it was when it was opened.
	entry vfs.Entry
	// writes is set for an open that can write.
	writes bool
	// deleteOnClose is set for an open that marks the file for deletion at
	// its Cleanup.
	deleteOnClose bool

	// The rest, up to mu, is guarded by FS.mu.

	// name is what WinFsp's driver knows the file by, and key is it as the
	// driver compares names.
	name, key string
	// cleaned is set once Cleanup has come.
	cleaned bool
	// detached is set, and gone closed, once the driver has let go of the
	// file's name (attach.go).
	detached bool
	gone     chan struct{}
	// kept is set while the open's Handle is kept after its Cleanup, until
	// the file's last close here (delete.go), and closed once Close has come.
	kept, closed bool

	mu sync.Mutex
	// unsaved is set when the commit at Cleanup failed, or something was
	// written since Cleanup, so Close commits.
	unsaved bool
	// deleted is set once a Cleanup here, this open's or another's since,
	// has set out to delete the file, so nothing written since is to be
	// saved, unless another Session calls the delete off (deletedStill).
	deleted bool
}

// Observer is told how long each callback took, by its name, such as
// "Cleanup", and its error, if any.
type Observer interface {
	ObserveOp(ctx context.Context, op string, d time.Duration, err error)
}

// NewFS returns the translation onto fsys. Calls are made with ctx, which
// ends at unmount. obs, if not nil, is told how long each callback took.
func NewFS(ctx context.Context, fsys vfs.Classic, logger *slog.Logger, obs Observer) *FS {
	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}
	return &FS{ctx: ctx, fsys: fsys, log: logger, obs: obs, files: map[uintptr]*file{}, allocs: map[uint64]*allocation{},
		marked: map[uint64]*mark{}}
}

// end ends a callback's span, recording *err, and tells the Observer how
// long the callback took.
func (f *FS) end(ctx context.Context, span trace.Span, op string, start time.Time, err *error) {
	tracing.End(span, err)
	if f.obs != nil {
		f.obs.ObserveOp(ctx, op, time.Since(start), *err)
	}
}

// Status returns the NTSTATUS for an error from one of FS's methods. A
// read at the end of a file gives STATUS_END_OF_FILE.
func Status(err error) uint32 {
	switch {
	case err == nil:
		return fserr.StatusSuccess
	case errors.Is(err, io.EOF):
		return statusEndOfFile
	case errors.Is(err, errNoFile):
		return fserr.StatusInvalidHandle
	}
	return fserr.Of(err).NTStatus
}

// SecurityByName returns the attributes of the file or folder at name.
// WinFsp asks it before every open, so it's answered from the metadata
// cache when it can be (ADR 0010).
func (f *FS) SecurityByName(name string) (_ uint32, err error) {
	ctx, span := tracing.Start(f.ctx, "GetSecurityByName")
	defer f.end(ctx, span, "GetSecurityByName", time.Now(), &err)
	tracing.SetName(span, name)
	path := split(name)
	if err := checkNames(path); err != nil {
		return 0, err
	}
	e, err := f.fsys.Resolve(ctx, path)
	if err != nil {
		return 0, err
	}
	return infoOf(e).Attributes, nil
}

// Open opens an existing file or folder, with the access WinFsp granted
// and the Share mode the request asked for, and returns the file context.
// An overwrite or supersede asks for write or delete access, as the
// server counts them and the kernel checks them, saying which of it WinFsp
// didn't grant, and waits for Overwrite to empty the file: WinFsp
// sends that only once its kernel has checked this machine's own opens.
// The kernel also refuses to overwrite a hidden file for a request that
// doesn't ask for a hidden one, as NTFS does, and goes by what Open
// returns. So for an overwrite or supersede, a dotfile is returned as
// hidden only if it's stored so: Overwrite returns it as hidden again.
func (f *FS) Open(name string, createOptions, grantedAccess, shareAccess uint32) (_ uintptr, _ Info, err error) {
	ctx, span := tracing.Start(f.ctx, "Open")
	defer f.end(ctx, span, "Open", time.Now(), &err)
	tracing.SetName(span, name)
	if err := checkNames(split(name)); err != nil {
		return 0, Info{}, err
	}
	req := vfs.OpenRequest{
		Path:        split(name),
		Disposition: vfs.DispositionOpen,
		Want:        wantOf(createOptions),
		Access:      accessOf(grantedAccess),
		Share:       shareOf(shareAccess),
	}
	describe := infoOf
	switch createOptions >> 24 {
	case fileOverwrite, fileOverwriteIf:
		req.Implied.Write = !req.Access.Write
		req.Access.Write = true
		describe = storedInfoOf
	case fileSupersede:
		req.Implied.Delete = !req.Access.Delete
		req.Access.Delete = true
		describe = storedInfoOf
	}
	return f.open(ctx, req, createOptions, describe)
}

// Create creates a file or folder that doesn't exist, and returns the file
// context. A file is allocated allocationSize bytes while it's open, and
// isn't created if the Volume hasn't the room.
func (f *FS) Create(name string, createOptions, grantedAccess, attributes, shareAccess uint32, allocationSize uint64) (_ uintptr, _ Info, err error) {
	ctx, span := tracing.Start(f.ctx, "Create")
	defer f.end(ctx, span, "Create", time.Now(), &err)
	tracing.SetName(span, name)
	want := vfs.WantFile
	if createOptions&fileDirectoryFile != 0 {
		want = vfs.WantFolder
		allocationSize = 0
	}
	path := split(name)
	if err := checkNames(path); err != nil {
		return 0, Info{}, err
	}
	if err := f.roomFor(allocationSize, 0); err != nil {
		return 0, Info{}, err
	}
	if want == vfs.WantFile {
		if err := f.checkVacant(ctx, path); err != nil {
			return 0, Info{}, err
		}
	}
	var created vfs.Entry
	if len(path) > 0 {
		created.Name = path[len(path)-1]
	}
	fc, info, err := f.open(ctx, vfs.OpenRequest{
		Path:        path,
		Disposition: vfs.DispositionCreate,
		Want:        want,
		Access:      accessOf(grantedAccess),
		Share:       shareOf(shareAccess),
		Attributes:  attributesToStore(attributes, created),
	}, createOptions, infoOf)
	if err != nil {
		return 0, Info{}, err
	}
	return fc, f.allocateAfterOpen(ctx, fc, info, allocationSize), nil
}

// roomFor refuses an allocation the Volume's free space can't hold, before
// a create or overwrite it comes with is made. held is what the file
// already has allocated, which the free space already leaves out.
func (f *FS) roomFor(allocationSize, held uint64) error {
	if size := roundUp(allocationSize); size > held && size-held > f.Space().Free {
		return fmt.Errorf("allocating %d bytes: %w", size, vfs.ErrNoSpace)
	}
	return nil
}

// allocateAfterOpen allocates allocationSize bytes to the file just
// opened, created or overwritten, and returns its info with them. roomFor
// has found the room, so a refusal here is another change taking it
// meanwhile: the open stands, as it's made, without the allocation.
func (f *FS) allocateAfterOpen(ctx context.Context, fc uintptr, info Info, allocationSize uint64) Info {
	if allocationSize == 0 {
		return f.withAllocation(info)
	}
	fl, err := f.file(fc)
	if err == nil {
		err = f.allocate(ctx, fl.id, allocationSize)
	}
	if err != nil {
		f.log.DebugContext(ctx, "allocating to a file", slog.Uint64("id", info.IndexNumber), slog.Any("err", err))
	}
	return f.withAllocation(info)
}

// open makes req, and returns its file context and what describe makes of
// the entry. It refuses a file whose name the driver still has attached to
// another, or an open that could show an older version's view (attach.go).
func (f *FS) open(ctx context.Context, req vfs.OpenRequest, createOptions uint32, describe func(vfs.Entry) Info) (uintptr, Info, error) {
	e, h, err := f.fsys.Open(ctx, req)
	if err != nil {
		return 0, Info{}, err
	}
	key := nameKey(req.Path)
	f.mu.Lock()
	defer f.mu.Unlock()
	if !e.Folder {
		var mayMap vfs.Handle
		if mappable(req.Access, createOptions) {
			mayMap = h
		}
		if err := f.awaitDetachedLocked(ctx, req.Path, key, e.ID, mayMap); err != nil {
			f.mu.Unlock()
			if err := h.Close(); err != nil {
				f.log.DebugContext(ctx, "releasing a Handle", slog.Uint64("id", e.ID), slog.Any("err", err))
			}
			f.mu.Lock()
			return 0, Info{}, err
		}
	}
	f.next++
	f.files[f.next] = &file{fc: f.next, id: e.ID, folder: e.Folder, h: h, entry: e, writes: req.Access.Write,
		deleteOnClose: createOptions&fileDeleteOnClose != 0,
		name:          winPath(req.Path), key: key, gone: make(chan struct{})}
	if !e.Folder {
		a := f.allocs[e.ID]
		if a == nil {
			a = &allocation{}
			f.allocs[e.ID] = a
		}
		a.opens++
	}
	return f.next, f.withAllocationLocked(describe(e)), nil
}

// allocate allocates size bytes, rounded up to 4 KiB, to the open file id,
// keeping the largest size asked for. A file system that knows the
// Volume's free space counts it, and may refuse it.
func (f *FS) allocate(ctx context.Context, id, size uint64) error {
	size = roundUp(size)
	f.mu.Lock()
	a := f.allocs[id]
	asked := a != nil && size > a.size
	f.mu.Unlock()
	if !asked {
		return nil
	}
	if al, ok := f.fsys.(allocator); ok {
		if err := al.Allocate(ctx, id, size); err != nil {
			return err
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if a := f.allocs[id]; a != nil {
		a.size = max(a.size, size)
	} else if al, ok := f.fsys.(allocator); ok {
		al.Deallocate(id) // closed meanwhile
	}
	return nil
}

// allocated is the size allocated to the open file id, or 0.
func (f *FS) allocated(id uint64) uint64 {
	f.mu.Lock()
	defer f.mu.Unlock()
	if a := f.allocs[id]; a != nil {
		return a.size
	}
	return 0
}

// withAllocation raises info's AllocationSize to the size allocated to the
// file while it's open.
func (f *FS) withAllocation(info Info) Info {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.withAllocationLocked(info)
}

// withAllocationLocked is withAllocation, with f.mu held.
func (f *FS) withAllocationLocked(info Info) Info {
	if a := f.allocs[info.IndexNumber]; a != nil && info.Attributes&attributeDirectory == 0 {
		info.AllocationSize = max(info.AllocationSize, a.size)
	}
	return info
}

// file returns the open file for a file context.
func (f *FS) file(fc uintptr) (*file, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	fl := f.files[fc]
	if fl == nil {
		return nil, errNoFile
	}
	return fl, nil
}

// Overwrite empties a file opened to overwrite or supersede it. A
// supersede replaces its attributes; an overwrite adds to them. The file
// is allocated allocationSize bytes while it's open, and isn't emptied if
// the Volume hasn't the room.
func (f *FS) Overwrite(fc uintptr, attributes uint32, replace bool, allocationSize uint64) (_ Info, err error) {
	ctx, span := tracing.Start(f.ctx, "Overwrite")
	defer f.end(ctx, span, "Overwrite", time.Now(), &err)
	fl, err := f.file(fc)
	if err != nil {
		return Info{}, err
	}
	tracing.SetID(span, fl.id)
	var old vfs.Entry
	if !replace || attributes&attributeHidden != 0 {
		if old, err = f.fsys.GetInfo(ctx, fl.id); err != nil {
			return Info{}, err
		}
	}
	attributes = attributesToStore(attributes, old)
	if !replace {
		attributes |= old.Attributes
	}
	if err := f.roomFor(allocationSize, f.allocated(fl.id)); err != nil {
		return Info{}, err
	}
	e, err := fl.h.Overwrite(ctx, replace, attributes)
	if err != nil {
		return Info{}, err
	}
	return f.allocateAfterOpen(ctx, fc, infoOf(e), allocationSize), nil
}

// Cleanup is the application's last close of a file context. It commits
// what was written, and releases the Handle, or deletes the file or folder
// instead if it's marked for deletion and this is its last close here. An
// open that marked it and isn't the last is kept until then (delete.go).
// WinFsp can't be told if it fails, so a failure is logged, and Close tries
// the commit again.
func (f *FS) Cleanup(fc uintptr, name string, flags uint32) {
	ctx, span := tracing.Start(f.ctx, "Cleanup")
	var err error
	defer f.end(ctx, span, "Cleanup", time.Now(), &err)
	tracing.SetName(span, name)
	fl, err := f.file(fc)
	if err != nil {
		return
	}
	tracing.SetID(span, fl.id)
	f.mu.Lock()
	fl.cleaned = true
	if flags&cleanupDelete != 0 {
		// Whichever file was marked, as the driver lets go of the name.
		// Before the file is deleted, so a create that follows finds the
		// name free.
		f.deletedLocked(fl)
	}
	m, last := f.cleanupMarkedLocked(fl)
	kept := fl.kept
	f.mu.Unlock()
	if kept {
		err = f.keep(ctx, fl, m)
		return
	}
	var del bool
	var delErr error
	if last {
		del, delErr = f.finishMarked(ctx, fl, m)
	}
	err = errors.Join(delErr, f.cleanUp(ctx, fl, name, del))
}

// Close lets go of a file context, once nothing uses it any more, neither a
// handle nor a view. Windows can put it off long after that, so it's
// prompted (lingering). A commit that failed at Cleanup is tried once more,
// and writes made since through a view that outlived the close are
// committed (ADR 0047). No application is left to tell if that fails, so
// it's logged, and the changes stay in the Working copy, for the next save
// or the next start. An open kept for a delete is closed once that's done.
func (f *FS) Close(fc uintptr) {
	ctx, span := tracing.Start(f.ctx, "Close")
	var err error
	defer f.end(ctx, span, "Close", time.Now(), &err)
	// TEMPORARY, for #694: widens the gap ADR 0006 accepts, by holding up the
	// Close of an open that never had a Cleanup, which is one WinFsp's kernel
	// refused.
	f.mu.Lock()
	refused := f.files[fc] != nil && !f.files[fc].cleaned
	f.mu.Unlock()
	if refused {
		time.Sleep(50 * time.Millisecond)
	}
	f.mu.Lock()
	fl := f.files[fc]
	delete(f.files, fc)
	var deallocate, kept, cleaned bool
	if fl != nil {
		detachLocked(fl)
		if a := f.allocs[fl.id]; a != nil && !fl.folder {
			if a.opens--; a.opens == 0 {
				delete(f.allocs, fl.id)
				deallocate = a.size > 0
			}
		}
		fl.closed = true
		kept, cleaned = fl.kept, fl.cleaned
	}
	f.mu.Unlock()
	if fl == nil {
		return
	}
	// Once the file is gone from f.files, so that hurry can't add it to
	// those that linger afterwards.
	defer f.closing(fc)()
	if al, ok := f.fsys.(allocator); ok && deallocate {
		al.Deallocate(fl.id)
	}
	if kept {
		return
	}
	err = f.finalClose(ctx, fl)
	if !cleaned {
		f.closeMarked(ctx, fl.id)
	}
}

// finalClose commits what fl has left to save, and lets go of its Handle.
func (f *FS) finalClose(ctx context.Context, fl *file) (err error) {
	fl.mu.Lock()
	unsaved := fl.unsaved
	fl.mu.Unlock()
	if unsaved {
		// The commit has logged a full Volume and a Conflicted copy, which
		// holds the changes. Any other error may come after the server took
		// the changes, from saving the Working copy's state, so the message
		// doesn't say they're unsaved. It may also name a file in the cache
		// folder.
		if err = fl.h.Flush(ctx); err != nil && !errors.Is(err, vfs.ErrNoSpace) && !errors.Is(err, vfs.ErrChangedElsewhere) {
			f.log.ErrorContext(ctx, "committing a file's changes at its final close: any not committed are kept on this machine, for its next save or the next start",
				slog.Uint64("id", fl.id), logattr.Local("err", err))
		}
	}
	if err := fl.h.Close(); err != nil {
		f.log.DebugContext(ctx, "releasing a Handle", slog.Uint64("id", fl.id), slog.Any("err", err))
	}
	return err
}

// Read reads at off. Reading at or past the end gives io.EOF.
func (f *FS) Read(fc uintptr, buf []byte, off uint64) (_ int, err error) {
	ctx, span := tracing.Start(f.ctx, "Read")
	defer f.end(ctx, span, "Read", time.Now(), &err)
	fl, err := f.file(fc)
	if err != nil {
		return 0, err
	}
	tracing.SetID(span, fl.id)
	if span.IsRecording() {
		span.SetAttributes(attribute.Int64("flarefs.offset", int64(off)), attribute.Int("flarefs.length", len(buf)))
	}
	n, err := fl.h.ReadAt(ctx, buf, int64(off))
	if n > 0 && errors.Is(err, io.EOF) {
		err = nil
	}
	return n, err
}

// Write writes at off, or at the end with toEnd set. A constrained write,
// from paging I/O, doesn't extend the file: it's cut to the size of the
// version the open is on, which is the one a view shows, whatever another
// Session has made of the file since (ADR 0047).
func (f *FS) Write(fc uintptr, buf []byte, off uint64, toEnd, constrained bool) (_ int, _ Info, err error) {
	ctx, span := tracing.Start(f.ctx, "Write")
	defer f.end(ctx, span, "Write", time.Now(), &err)
	fl, err := f.file(fc)
	if err != nil {
		return 0, Info{}, err
	}
	tracing.SetID(span, fl.id)
	if toEnd {
		e, err := f.fsys.GetInfo(ctx, fl.id)
		if err != nil {
			return 0, Info{}, err
		}
		off = e.Size
	}
	if constrained {
		size, err := f.sizeOf(ctx, fl)
		if err != nil {
			return 0, Info{}, err
		}
		buf = buf[:min(uint64(len(buf)), size-min(size, off))]
		if len(buf) == 0 || f.deletedStill(ctx, fc, fl) {
			// Past the end, or of a file deleted here, which is dropped as
			// on a local disk.
			info, err := f.infoAfterWrite(ctx, fl)
			return len(buf), info, err
		}
	}
	if span.IsRecording() {
		span.SetAttributes(attribute.Int64("flarefs.offset", int64(off)), attribute.Int("flarefs.length", len(buf)))
	}
	n, err := fl.h.WriteAt(ctx, buf, int64(off))
	if n > 0 {
		// Cleanup clears it, so by Close it's set only by a write since.
		fl.mu.Lock()
		fl.unsaved = !fl.deleted
		fl.mu.Unlock()
	}
	if err != nil {
		return n, Info{}, err
	}
	info, err := f.infoAfterWrite(ctx, fl)
	return n, info, err
}

// sizeOf returns the size of the version of the file that fl is on.
func (f *FS) sizeOf(ctx context.Context, fl *file) (uint64, error) {
	if v, ok := fl.h.(vfs.Versioned); ok {
		return v.At(fl.entry).Size, nil
	}
	e, err := f.fsys.GetInfo(ctx, fl.id)
	return e.Size, err
}

// infoAfterWrite is info, but for a file that has gone, which a view can
// still write to, it's as in the version fl is on.
func (f *FS) infoAfterWrite(ctx context.Context, fl *file) (Info, error) {
	info, err := f.info(ctx, fl)
	if v, ok := fl.h.(vfs.Versioned); ok && errors.Is(err, fs.ErrNotExist) {
		return f.withAllocation(infoOf(v.At(fl.entry))), nil
	}
	return info, err
}

// Flush commits what's been written to the file (ADR 0009). A flush of the
// whole volume, file context 0, has nothing to do: each file commits at
// its Cleanup.
func (f *FS) Flush(fc uintptr) (_ Info, err error) {
	ctx, span := tracing.Start(f.ctx, "Flush")
	defer f.end(ctx, span, "Flush", time.Now(), &err)
	if fc == 0 {
		return Info{}, nil
	}
	fl, err := f.file(fc)
	if err != nil {
		return Info{}, err
	}
	tracing.SetID(span, fl.id)
	if err := fl.h.Flush(ctx); err != nil {
		return Info{}, err
	}
	return f.info(ctx, fl)
}

// GetFileInfo returns the file's or folder's attributes, with the size of
// what's been written to it on this machine.
func (f *FS) GetFileInfo(fc uintptr) (_ Info, err error) {
	ctx, span := tracing.Start(f.ctx, "GetFileInfo")
	defer f.end(ctx, span, "GetFileInfo", time.Now(), &err)
	fl, err := f.file(fc)
	if err != nil {
		return Info{}, err
	}
	tracing.SetID(span, fl.id)
	return f.info(ctx, fl)
}

func (f *FS) info(ctx context.Context, fl *file) (Info, error) {
	e, err := f.fsys.GetInfo(ctx, fl.id)
	if err != nil {
		return Info{}, err
	}
	return f.withAllocation(infoOf(e)), nil
}

// SetBasicInfo changes attributes and times: attributes if it isn't nil,
// and each time that's set. WinFsp gives 0 for a time left as it is, and
// -1 or -2 for stopping or resuming automatic updates, which FlareFS
// doesn't make. A last write time set here is set again after the commit
// at Cleanup.
func (f *FS) SetBasicInfo(fc uintptr, attributes *uint32, created, written, changed uint64) (_ Info, err error) {
	ctx, span := tracing.Start(f.ctx, "SetBasicInfo")
	defer f.end(ctx, span, "SetBasicInfo", time.Now(), &err)
	fl, err := f.file(fc)
	if err != nil {
		return Info{}, err
	}
	tracing.SetID(span, fl.id)
	var info vfs.Info
	var set []string // for the trace: what the application set
	if attributes != nil {
		var old vfs.Entry
		if *attributes&attributeHidden != 0 {
			if old, err = f.fsys.GetInfo(ctx, fl.id); err != nil {
				return Info{}, err
			}
		}
		a := attributesToStore(*attributes, old)
		info.Attributes = &a
		set = append(set, "attributes")
	}
	if t, ok := timeOf(created); ok {
		info.Created = &t
		set = append(set, "created")
	}
	if t, ok := timeOf(written); ok {
		info.Written = &t
		set = append(set, "written")
	}
	if t, ok := timeOf(changed); ok {
		info.Changed = &t
		set = append(set, "changed")
	}
	if span.IsRecording() {
		span.SetAttributes(attribute.StringSlice("flarefs.set", set))
	}
	if info != (vfs.Info{}) {
		if _, err := f.fsys.SetInfo(ctx, fl.id, info); err != nil {
			return Info{}, err
		}
	}
	return f.info(ctx, fl)
}

// spacer is a file system that knows the Volume's size and free space
// (ADR 0037).
type spacer interface {
	Space() vfs.Space
}

// unlimitedSpace is what a file system that doesn't know the Volume's size
// reports: 1 PiB, all of it free.
const unlimitedSpace = 1 << 50

// Space returns the Volume's size and free space, for GetVolumeInfo.
func (f *FS) Space() vfs.Space {
	if s, ok := f.fsys.(spacer); ok {
		return s.Space()
	}
	return vfs.Space{Total: unlimitedSpace, Free: unlimitedSpace}
}

// SetFileSize sets the file's size or, with allocation set, its allocation
// size, which truncates a file that's longer, and is otherwise allocated
// while the file is open, refused if the Volume hasn't the room. A smaller
// allocation leaves a larger one in place.
func (f *FS) SetFileSize(fc uintptr, size uint64, allocation bool) (_ Info, err error) {
	ctx, span := tracing.Start(f.ctx, "SetFileSize")
	defer f.end(ctx, span, "SetFileSize", time.Now(), &err)
	fl, err := f.file(fc)
	if err != nil {
		return Info{}, err
	}
	tracing.SetID(span, fl.id)
	if allocation {
		e, err := f.fsys.GetInfo(ctx, fl.id)
		if err != nil {
			return Info{}, err
		}
		if size >= e.Size {
			if err := f.allocate(ctx, fl.id, size); err != nil {
				return Info{}, err
			}
			return f.withAllocation(infoOf(e)), nil
		}
	}
	if err := fl.h.Truncate(ctx, int64(size)); err != nil {
		return Info{}, err
	}
	return f.info(ctx, fl)
}

// SetDelete marks the file or folder Delete pending, or unmarks it (a
// classic delete, ADR 0007). It's removed once no Session has it open.
func (f *FS) SetDelete(fc uintptr, del bool) (err error) {
	ctx, span := tracing.Start(f.ctx, "SetDelete")
	defer f.end(ctx, span, "SetDelete", time.Now(), &err)
	fl, err := f.file(fc)
	if err != nil {
		return err
	}
	tracing.SetID(span, fl.id)
	if _, err = fl.h.SetDelete(ctx, del); err != nil {
		return err
	}
	if !del {
		f.unmark(ctx, fl.id)
		return nil
	}
	f.mu.Lock()
	f.markLocked(fl).accepted = true
	f.mu.Unlock()
	return nil
}

// Rename moves the file or folder to target, replacing a file there if
// replace is set (a classic rename, ADR 0007).
func (f *FS) Rename(fc uintptr, target string, replace bool) (err error) {
	ctx, span := tracing.Start(f.ctx, "Rename")
	defer f.end(ctx, span, "Rename", time.Now(), &err)
	tracing.SetTarget(span, target)
	fl, err := f.file(fc)
	if err != nil {
		return err
	}
	tracing.SetID(span, fl.id)
	if err := checkNames(split(target)); err != nil {
		return err
	}
	if _, err = fl.h.Rename(ctx, split(target), replace); err != nil {
		return err
	}
	f.renamed(fl, split(target))
	return nil
}

// ReadDir lists a folder, with "." and ".." first in any but the root.
func (f *FS) ReadDir(fc uintptr) (_ []DirEntry, err error) {
	ctx, span := tracing.Start(f.ctx, "ReadDir")
	defer f.end(ctx, span, "ReadDir", time.Now(), &err)
	fl, err := f.file(fc)
	if err != nil {
		return nil, err
	}
	tracing.SetID(span, fl.id)
	if !fl.folder {
		return nil, fmt.Errorf("listing %d: %w", fl.id, vfs.ErrNotFolder)
	}
	entries, err := f.fsys.ReadDir(ctx, fl.id)
	if err != nil {
		return nil, err
	}
	out := make([]DirEntry, 0, len(entries)+2)
	if fl.id != vfs.RootID {
		self, err := f.fsys.GetInfo(ctx, fl.id)
		if err != nil {
			return nil, err
		}
		parent, err := f.fsys.GetInfo(ctx, self.Parent)
		if err != nil {
			return nil, err
		}
		// Each has the attributes of the folder it stands for, so "." is
		// hidden in a dot folder, as it is in a hidden folder on NTFS.
		out = append(out, DirEntry{".", infoOf(self)}, DirEntry{"..", infoOf(parent)})
	}
	for _, e := range entries {
		out = append(out, DirEntry{e.Name, f.withAllocation(infoOf(e))})
	}
	return out, nil
}

// split turns WinFsp's `\Docs\a.txt` into the names from the root down.
// checkNames returns vfs.ErrNameTooLong if a name on path is longer than a
// Volume allows, which NTFS refuses with STATUS_OBJECT_NAME_INVALID (#404).
// WinFsp leaves MaxComponentLength at its default of 255 too, so this
// catches only what reaches the file system.
func checkNames(path []string) error {
	for _, n := range path {
		if names.TooLong(n) {
			return vfs.ErrNameTooLong
		}
	}
	return nil
}

func split(name string) []string {
	name = strings.Trim(name, `\`)
	if name == "" {
		return nil
	}
	return strings.Split(name, `\`)
}

// accessOf is the part of an access mask that Share modes check.
func accessOf(mask uint32) vfs.Access {
	return vfs.Access{
		Read:   mask&(fileReadData|fileExecute) != 0,
		Write:  mask&(fileWriteData|fileAppendData) != 0,
		Delete: mask&accessDelete != 0,
	}
}

func shareOf(share uint32) vfs.Access {
	return vfs.Access{
		Read:   share&fileShareRead != 0,
		Write:  share&fileShareWrite != 0,
		Delete: share&fileShareDelete != 0,
	}
}

func wantOf(createOptions uint32) vfs.Want {
	switch {
	case createOptions&fileDirectoryFile != 0:
		return vfs.WantFolder
	case createOptions&fileNonDirectoryFile != 0:
		return vfs.WantFile
	}
	return vfs.WantAny
}

// dotfile reports whether name is one Linux hides by convention, which
// Windows is told is hidden, as Samba does.
func dotfile(name string) bool {
	return strings.HasPrefix(name, ".")
}

// attributesToStore returns what to store of the attributes an application
// gives e. Applications read a file's attributes, change one and write them
// all back, so a dotfile's hidden attribute is dropped unless it's stored
// already: it comes from the name, and would outlast a rename.
func attributesToStore(attributes uint32, e vfs.Entry) uint32 {
	attributes &^= attributeDirectory | attributeNormal
	if dotfile(e.Name) && e.Attributes&attributeHidden == 0 {
		attributes &^= attributeHidden
	}
	return attributes
}

// infoOf describes an entry as WinFsp wants it, with a dotfile hidden.
func infoOf(e vfs.Entry) Info {
	if dotfile(e.Name) {
		e.Attributes |= attributeHidden
	}
	return storedInfoOf(e)
}

// storedInfoOf describes an entry with only the attributes it's stored
// with. A file with no attributes is FILE_ATTRIBUTE_NORMAL, as on NTFS, and
// the ID is the index number.
func storedInfoOf(e vfs.Entry) Info {
	attrs := e.Attributes
	switch {
	case e.Folder:
		attrs |= attributeDirectory
	case attrs == 0:
		attrs = attributeNormal
	}
	size := e.Size
	if e.Folder {
		size = 0
	}
	written := filetime(e.Written)
	return Info{
		Attributes:     attrs,
		AllocationSize: roundUp(size),
		FileSize:       size,
		CreationTime:   filetime(e.Created),
		LastAccessTime: written,
		LastWriteTime:  written,
		ChangeTime:     filetime(e.Changed),
		IndexNumber:    e.ID,
	}
}

// roundUp rounds a size up to a whole 4 KiB cluster, as allocation sizes
// are.
func roundUp(size uint64) uint64 {
	return (size + 4095) &^ 4095
}

// filetime converts a time to a FILETIME; the zero time is 0.
func filetime(t time.Time) uint64 {
	if t.IsZero() {
		return 0
	}
	return uint64(t.UnixNano()/100 + filetimeEpoch)
}

// timeOf converts a FILETIME from SetBasicInfo. 0 leaves the time as it
// is, and -1 and -2 stop and resume automatic updates.
func timeOf(ft uint64) (time.Time, bool) {
	if ft == 0 || ft == ^uint64(0) || ft == ^uint64(1) {
		return time.Time{}, false
	}
	return time.Unix(0, (int64(ft)-filetimeEpoch)*100), true
}
