//go:build windows

package main

import (
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/sys/windows"

	winfsp "github.com/winfsp/go-winfsp"
	"github.com/winfsp/go-winfsp/filetime"

	"github.com/andrewheberle/flarefs/spikes/s3-windows/api"
	"github.com/andrewheberle/flarefs/spikes/s3-windows/trace"
)

// securityDescriptor is the one fixed, permissive descriptor every file and
// folder gets: owned by Everyone, full access for Everyone.
const securityDescriptor = "O:WDG:WDD:P(A;;FA;;;WD)"

// workingCopy is a Session's local copy of an open file's content, shared by
// all of this Session's Handles on the file (glossary: Working copy). It
// exists while at least one Handle on the file is open.
type workingCopy struct {
	id uint64

	mu      sync.Mutex
	refs    int       // open Handles; guarded by spikeFS.wcMu, not mu
	loaded  bool      // data holds the content (fetched, or known without fetching)
	data    []byte    // content, valid when loaded
	dirty   bool      // changed since the last Commit
	deleted bool      // removed from the Volume; nothing more to Commit
	entry   api.Entry // latest metadata, with local size and times while dirty

	// explicit holds times an application set explicitly while the file was
	// open. A Commit stamps "written" and "changed" with the server's clock,
	// so these are re-applied after each Commit, keeping them as given.
	explicit api.MetaRequest
}

// size is the file's current size from this Session's point of view.
func (wc *workingCopy) size() int64 {
	if wc.loaded {
		return int64(len(wc.data))
	}
	return wc.entry.Size
}

// touchLocal records a local change for the overlay. The server stamps the
// real times when the change is committed.
func (wc *workingCopy) touchLocal() {
	now := time.Now().UnixNano()
	wc.dirty = true
	wc.entry.Written, wc.entry.Changed = now, now
	wc.entry.Size = int64(len(wc.data))
}

// handle is one open of a file or folder (glossary: Handle).
type handle struct {
	path string
	id   uint64
	dir  bool

	// server is the Handle's ID on the server, or 0 when the open skipped
	// the server or its Handle has been released.
	server  uint64
	cleaned bool // Cleanup has run; a Close without it means the kernel refused the open

	dirEntry api.Entry    // folders only
	wc       *workingCopy // files only

	wrote        bool // this Handle changed the content; guarded by wc.mu
	commitFailed bool // a Commit at cleanup failed: retry at Close; guarded by wc.mu

	dirBuf winfsp.DirBuffer // directory listing buffer, folders only
}

// spikeFS implements the go-winfsp callbacks on top of the spike server.
type spikeFS struct {
	client      *api.Client
	trace       *trace.Tracer
	volume      api.VolumeInfo
	sd          *windows.SECURITY_DESCRIPTOR
	recoveryDir string

	nextHandle atomic.Uintptr
	handles    sync.Map // uintptr -> *handle

	wcMu  sync.Mutex
	wcs   map[uint64]*workingCopy // stable ID -> Working copy
	local map[uint64]*localFile   // stable ID -> this Session's opens; guarded by wcMu

	marksMu sync.Mutex
	marks   []string // recent mark nonces, so a repeated lookup marks once
}

// localFile counts this Session's opens of a file or folder that haven't been
// cleaned up, and remembers whether this Session marked it delete pending.
// WinFsp never reports an undelete, so when the last open is cleaned up
// without deleting, the mark is cleared on the server.
type localFile struct {
	opens  int
	marked bool
}

func newSpikeFS(client *api.Client, tracer *trace.Tracer, vol api.VolumeInfo, recoveryDir string) (*spikeFS, error) {
	sd, err := windows.SecurityDescriptorFromString(securityDescriptor)
	if err != nil {
		return nil, fmt.Errorf("security descriptor: %w", err)
	}
	if err := loadOperationContext(); err != nil {
		return nil, err
	}
	return &spikeFS{
		client: client, trace: tracer, volume: vol, sd: sd, recoveryDir: recoveryDir,
		wcs: map[uint64]*workingCopy{}, local: map[uint64]*localFile{},
	}, nil
}

// --- tracing and errors -----------------------------------------------------

// begin starts tracing a callback.
func (f *spikeFS) begin(op, path string) *trace.Op { return f.trace.Begin(op, path) }

// end records the callback's result. It takes a pointer so it can be
// deferred against a named error return.
func end(op *trace.Op, errp *error) {
	*errp = toStatus(*errp)
	op.End(statusString(*errp))
}

// toStatus turns client errors into the NTSTATUS Windows should see. Errors
// that are already an NTSTATUS pass through unchanged.
func toStatus(err error) error {
	if err == nil {
		return nil
	}
	var status windows.NTStatus
	if errors.As(err, &status) {
		return status
	}
	var netErr *api.NetworkError
	if errors.As(err, &netErr) {
		return windows.STATUS_UNEXPECTED_NETWORK_ERROR
	}
	var apiErr *api.Error
	if errors.As(err, &apiErr) {
		switch apiErr.Code {
		case api.CodeNameNotFound:
			return windows.STATUS_OBJECT_NAME_NOT_FOUND
		case api.CodePathNotFound:
			return windows.STATUS_OBJECT_PATH_NOT_FOUND
		case api.CodeNotADirectory:
			return windows.STATUS_NOT_A_DIRECTORY
		case api.CodeNameCollision:
			return windows.STATUS_OBJECT_NAME_COLLISION
		case api.CodeDirNotEmpty:
			return windows.STATUS_DIRECTORY_NOT_EMPTY
		case api.CodeAccessDenied:
			return windows.STATUS_ACCESS_DENIED
		case api.CodeInvalid:
			return windows.STATUS_INVALID_PARAMETER
		case api.CodeIsADirectory:
			return windows.STATUS_FILE_IS_A_DIRECTORY
		case api.CodeSharingViolation:
			return windows.STATUS_SHARING_VIOLATION
		case api.CodeDeletePending:
			return windows.STATUS_DELETE_PENDING
		}
	}
	return windows.STATUS_IO_DEVICE_ERROR
}

func statusString(err error) string {
	if err == nil {
		return "0x00000000"
	}
	var status windows.NTStatus
	if errors.As(err, &status) {
		return fmt.Sprintf("0x%08X", uint32(status))
	}
	return err.Error()
}

// --- helpers -----------------------------------------------------------------

func ftime(ns int64) uint64 { return filetime.Timestamp(time.Unix(0, ns)) }

// unixNs converts a Windows FILETIME to Unix nanoseconds.
func unixNs(ft uint64) int64 { return (int64(ft) - 116444736000000000) * 100 }

// fillInfo copies an entry into WinFsp's file information block.
func fillInfo(e api.Entry, info *winfsp.FSP_FSCTL_FILE_INFO) {
	attrs := e.Attributes
	if !e.Dir && attrs == 0 {
		attrs = api.AttrNormal
	}
	info.FileAttributes = attrs
	info.ReparseTag = 0
	info.FileSize = uint64(e.Size)
	info.AllocationSize = (info.FileSize + 4095) / 4096 * 4096
	info.CreationTime = ftime(e.Created)
	info.LastAccessTime = ftime(e.Accessed)
	info.LastWriteTime = ftime(e.Written)
	info.ChangeTime = ftime(e.Changed)
	info.IndexNumber = e.ID // the stable ID is the Windows file ID
	info.HardLinks = 0
	info.EaSize = 0
}

func (f *spikeFS) load(file uintptr) (*handle, error) {
	h, ok := f.handles.Load(file)
	if !ok {
		return nil, windows.STATUS_INVALID_HANDLE
	}
	return h.(*handle), nil
}

func (f *spikeFS) pathOf(file uintptr) string {
	if h, err := f.load(file); err == nil {
		return h.path
	}
	return ""
}

// newHandle stores an open and returns its WinFsp file context.
func (f *spikeFS) newHandle(h *handle) uintptr {
	f.wcMu.Lock()
	lf := f.local[h.id]
	if lf == nil {
		lf = &localFile{}
		f.local[h.id] = lf
	}
	lf.opens++
	f.wcMu.Unlock()
	file := f.nextHandle.Add(1)
	f.handles.Store(file, h)
	return file
}

// cleanedUp records that one of this Session's opens of id was cleaned up.
// It reports whether this Session had marked the file delete pending and
// that was its last open, which means the mark should be cleared.
func (f *spikeFS) cleanedUp(id uint64, deleted bool) (unmark bool) {
	f.wcMu.Lock()
	defer f.wcMu.Unlock()
	lf := f.local[id]
	if lf == nil {
		return false
	}
	lf.opens--
	if deleted {
		lf.marked = false
	}
	if lf.opens <= 0 {
		delete(f.local, id)
		return lf.marked
	}
	return false
}

// releaseServer releases an open's Handle on the server, if it has one.
func (f *spikeFS) releaseServer(op *trace.Op, h *handle) {
	if h.server == 0 {
		return
	}
	if err := f.client.Release(op, h.server); err != nil {
		log.Printf("releasing handle %d on %s: %v", h.server, h.path, err)
	}
	h.server = 0
}

// acquire returns this Session's Working copy for a file, creating it from
// e if no Handle has the file open. An existing Working copy is reused as
// it is, even if the server has a newer Commit: one copy per file per
// Session, refreshed only once all its Handles have closed.
func (f *spikeFS) acquire(e api.Entry) *workingCopy {
	f.wcMu.Lock()
	defer f.wcMu.Unlock()
	if wc, ok := f.wcs[e.ID]; ok {
		wc.refs++
		return wc
	}
	wc := &workingCopy{id: e.ID, entry: e, refs: 1}
	f.wcs[e.ID] = wc
	return wc
}

// release drops one Handle's reference, reporting whether it was the last.
func (f *spikeFS) release(wc *workingCopy) (last bool) {
	f.wcMu.Lock()
	defer f.wcMu.Unlock()
	wc.refs--
	if wc.refs <= 0 {
		delete(f.wcs, wc.id)
		return true
	}
	return false
}

// overlay shows the Working copy's size and times for files this Session
// has open, so listings and file information reflect uncommitted changes.
func (f *spikeFS) overlay(e api.Entry) api.Entry {
	if e.Dir {
		return e
	}
	f.wcMu.Lock()
	wc, ok := f.wcs[e.ID]
	f.wcMu.Unlock()
	if !ok {
		return e
	}
	wc.mu.Lock()
	defer wc.mu.Unlock()
	e.Size = wc.size()
	if wc.dirty {
		e.Written, e.Changed = wc.entry.Written, wc.entry.Changed
	}
	return e
}

// fileInfo is the current information for an open Handle.
func (f *spikeFS) fileInfo(h *handle) api.Entry {
	if h.dir {
		return h.dirEntry
	}
	h.wc.mu.Lock()
	defer h.wc.mu.Unlock()
	e := h.wc.entry
	e.Size = h.wc.size()
	return e
}

// ensureLoaded fetches the content if the Working copy doesn't have it yet.
// The caller holds wc.mu.
func (f *spikeFS) ensureLoaded(op *trace.Op, wc *workingCopy) error {
	if wc.loaded {
		return nil
	}
	data, err := f.client.Content(op, wc.id)
	if err != nil {
		return err
	}
	wc.data, wc.loaded = data, true
	return nil
}

// commit sends a dirty Working copy's content to the Volume. The caller holds
// wc.mu.
func (f *spikeFS) commit(op *trace.Op, wc *workingCopy) error {
	if !wc.dirty || wc.deleted {
		return nil
	}
	e, err := f.client.Commit(op, wc.id, wc.data)
	if err != nil {
		return err
	}
	if wc.explicit.Created != nil || wc.explicit.Accessed != nil || wc.explicit.Written != nil || wc.explicit.Changed != nil {
		// Keep explicitly set times as given, rather than the Commit's stamp.
		times := api.MetaRequest{Created: wc.explicit.Created, Accessed: wc.explicit.Accessed, Written: wc.explicit.Written, Changed: wc.explicit.Changed}
		if e2, err := f.client.SetMeta(op, wc.id, times); err == nil {
			e = e2
		}
	}
	wc.entry = e
	wc.dirty = false
	return nil
}

// saveRecovery writes content that couldn't be committed to the recovery
// folder, so it isn't lost, and records where it went.
func (f *spikeFS) saveRecovery(path string, wc *workingCopy) {
	op := f.begin("Recovery", path)
	name := strings.Trim(strings.NewReplacer(`\`, "_", "/", "_", ":", "_").Replace(path), "_")
	if name == "" {
		name = fmt.Sprintf("id%d", wc.id)
	}
	ext := filepath.Ext(name)
	target := filepath.Join(f.recoveryDir, fmt.Sprintf("%s.%s%s", name, time.Now().Format("20060102-150405.000"), ext))
	err := os.MkdirAll(f.recoveryDir, 0o755)
	if err == nil {
		err = os.WriteFile(target, wc.data, 0o644)
	}
	if err != nil {
		log.Printf("COMMIT FAILED for %s and the recovery copy failed too: %v", path, err)
		op.End("recovery failed: " + err.Error())
		return
	}
	log.Printf("COMMIT FAILED for %s; content saved to %s", path, target)
	op.End("saved to " + target)
	wc.dirty = false
}

// --- volume -----------------------------------------------------------------

func (f *spikeFS) GetVolumeInfo(ref *winfsp.FileSystemRef, info *winfsp.FSP_FSCTL_VOLUME_INFO) (err error) {
	op := f.begin("GetVolumeInfo", "")
	defer end(op, &err)
	info.TotalSize = f.volume.TotalSize
	info.FreeSize = f.volume.FreeSize
	label, err := windows.UTF16FromString(f.volume.Label)
	if err != nil {
		return err
	}
	n := copy(info.VolumeLabel[:], label[:len(label)-1]) // drop the trailing NUL
	info.VolumeLabelLength = uint16(2 * n)
	return nil
}

func (f *spikeFS) SetVolumeLabel(ref *winfsp.FileSystemRef, label string, info *winfsp.FSP_FSCTL_VOLUME_INFO) (err error) {
	op := f.begin("SetVolumeLabel", label)
	defer end(op, &err)
	return windows.STATUS_ACCESS_DENIED
}

// --- lookup, open and create ------------------------------------------------

// mark handles a lookup under api.MarkFolder (#15): it records the action
// named in the path as a trace mark, once per nonce. Such lookups aren't
// traced themselves, and always find nothing.
func (f *spikeFS) mark(name string) (reserved bool) {
	reserved, nonce, action := api.ParseMarkPath(name)
	if !reserved || nonce == "" {
		return reserved
	}
	f.marksMu.Lock()
	defer f.marksMu.Unlock()
	for _, n := range f.marks {
		if n == nonce {
			return true
		}
	}
	f.marks = append(f.marks, nonce)
	if len(f.marks) > 64 {
		f.marks = f.marks[1:]
	}
	f.trace.Mark(action)
	log.Printf("MARK %q", action)
	return true
}

func (f *spikeFS) GetSecurityByName(ref *winfsp.FileSystemRef, name string, flags winfsp.GetSecurityByNameFlags) (attrs uint32, sd *windows.SECURITY_DESCRIPTOR, err error) {
	if f.mark(name) {
		return 0, nil, windows.STATUS_OBJECT_NAME_NOT_FOUND
	}
	op := f.begin("GetSecurityByName", name)
	defer end(op, &err)
	e, err := f.client.Stat(op, name)
	if err != nil {
		return 0, nil, err
	}
	var info winfsp.FSP_FSCTL_FILE_INFO
	fillInfo(f.overlay(e), &info)
	if flags&winfsp.GetSecurityByName != 0 {
		sd = f.sd
	}
	return info.FileAttributes, sd, nil
}

// Open opens an existing file or folder. Unless the open can't conflict with
// anything (api.SkipsServer), it registers a Handle with the server, which
// checks it against other Sessions' Handles and may refuse it with a Sharing
// violation. WinFsp's kernel checks this Session's own opens afterwards.
func (f *spikeFS) Open(ref *winfsp.FileSystemRef, name string, createOptions, grantedAccess uint32, info *winfsp.FSP_FSCTL_FILE_INFO) (file uintptr, err error) {
	op := f.begin("Open", name)
	defer end(op, &err)
	share, err := requestShareMode()
	if err != nil {
		return 0, err
	}
	disposition := createOptions >> 24
	var e api.Entry
	var server uint64
	if api.SkipsServer(api.CheckedAccess(grantedAccess, disposition), share) {
		if e, err = f.client.Stat(op, name); err != nil {
			return 0, err
		}
		if createOptions&windows.FILE_DIRECTORY_FILE != 0 && !e.Dir {
			return 0, windows.STATUS_NOT_A_DIRECTORY
		}
		if createOptions&windows.FILE_NON_DIRECTORY_FILE != 0 && e.Dir {
			return 0, windows.STATUS_FILE_IS_A_DIRECTORY
		}
	} else {
		req := api.OpenRequest{Path: name, Access: grantedAccess, Share: share, Disposition: disposition}
		switch {
		case createOptions&windows.FILE_DIRECTORY_FILE != 0:
			req.Kind = "dir"
		case createOptions&windows.FILE_NON_DIRECTORY_FILE != 0:
			req.Kind = "file"
		}
		o, err := f.client.Open(op, req)
		if err != nil {
			return 0, err
		}
		e, server = o.Entry, o.Handle
	}
	h := &handle{path: name, id: e.ID, dir: e.Dir, server: server}
	if e.Dir {
		h.dirEntry = e
	} else {
		h.wc = f.acquire(e)
	}
	fillInfo(f.fileInfo(h), info)
	return f.newHandle(h), nil
}

// Create makes a new file or folder on the server straight away, so other
// Sessions see it (for example Office's hidden owner file).
func (f *spikeFS) Create(ref *winfsp.FileSystemRef, name string, createOptions, grantedAccess, fileAttributes uint32, securityDescriptor *windows.SECURITY_DESCRIPTOR, allocationSize uint64, info *winfsp.FSP_FSCTL_FILE_INFO) (file uintptr, err error) {
	op := f.begin("Create", name)
	defer end(op, &err)
	share, err := requestShareMode()
	if err != nil {
		return 0, err
	}
	dir := createOptions&windows.FILE_DIRECTORY_FILE != 0
	o, err := f.client.Create(op, api.CreateRequest{
		Path: name, Dir: dir, Attributes: fileAttributes,
		Register: !api.SkipsServer(grantedAccess, share), Access: grantedAccess, Share: share,
	})
	if err != nil {
		return 0, err
	}
	e := o.Entry
	h := &handle{path: name, id: e.ID, dir: dir, server: o.Handle}
	if dir {
		h.dirEntry = e
	} else {
		h.wc = f.acquire(e)
		h.wc.mu.Lock()
		h.wc.loaded = true // a new file is empty: nothing to fetch
		h.wc.mu.Unlock()
	}
	fillInfo(f.fileInfo(h), info)
	return f.newHandle(h), nil
}

// Overwrite empties a file opened to be overwritten or superseded. Its old
// content is never fetched.
func (f *spikeFS) Overwrite(ref *winfsp.FileSystemRef, file uintptr, attributes uint32, replaceAttributes bool, allocationSize uint64, info *winfsp.FSP_FSCTL_FILE_INFO) (err error) {
	op := f.begin("Overwrite", f.pathOf(file))
	defer end(op, &err)
	h, err := f.load(file)
	if err != nil {
		return err
	}
	if h.dir {
		return windows.STATUS_FILE_IS_A_DIRECTORY
	}
	wc := h.wc
	wc.mu.Lock()
	defer wc.mu.Unlock()

	attrs := attributes | api.AttrArchive
	if !replaceAttributes {
		attrs |= wc.entry.Attributes
	}
	e, err := f.client.SetMeta(op, h.id, api.MetaRequest{Attributes: &attrs})
	if err != nil {
		return err
	}
	wc.entry = e
	wc.data, wc.loaded = nil, true
	h.wrote = true
	wc.touchLocal()
	e = wc.entry
	e.Size = 0
	fillInfo(e, info)
	return nil
}

// Cleanup runs when an application closes its handle. A Handle that wrote
// commits here, then the open's Handle is released on the server; a delete
// (delete pending, or delete-on-close) deletes here.
func (f *spikeFS) Cleanup(ref *winfsp.FileSystemRef, file uintptr, name string, cleanupFlags uint32) {
	op := f.begin("Cleanup", name)
	var err error
	defer end(op, &err)
	h, lerr := f.load(file)
	if lerr != nil {
		err = lerr
		return
	}
	h.cleaned = true

	if cleanupFlags&winfsp.FspCleanupDelete != 0 {
		// The server drops this Session's Handles on the file, and removes
		// it once other Sessions' Handles on it are released.
		if err = f.client.Delete(op, h.id); err == nil {
			h.server = 0
		} else {
			f.releaseServer(op, h)
		}
		f.cleanedUp(h.id, true)
		if h.wc != nil {
			h.wc.mu.Lock()
			h.wc.deleted, h.wc.dirty = true, false
			h.wc.mu.Unlock()
		}
		return
	}
	defer func() {
		if f.cleanedUp(h.id, false) {
			if uerr := f.client.Unmark(op, h.id); uerr != nil {
				log.Printf("clearing the delete mark on %s: %v", name, uerr)
			}
		}
	}()
	if h.dir {
		f.releaseServer(op, h)
		return
	}

	wc := h.wc
	wc.mu.Lock()
	defer func() {
		wc.mu.Unlock()
		if !h.commitFailed {
			f.releaseServer(op, h)
		}
	}()
	// As on NTFS, closing a handle that wrote updates its times, unless that
	// same handle set them explicitly; WinFsp says which through these flags.
	// When it asks for an update, stop re-applying an explicit time.
	if cleanupFlags&winfsp.FspCleanupSetLastWriteTime != 0 {
		wc.explicit.Written = nil
	}
	if cleanupFlags&winfsp.FspCleanupSetChangeTime != 0 {
		wc.explicit.Changed = nil
	}
	if cleanupFlags&winfsp.FspCleanupSetLastAccessTime != 0 {
		wc.explicit.Accessed = nil
	}
	if h.wrote && wc.dirty {
		if err = f.commit(op, wc); err != nil {
			// Cleanup can't report failure, so the application believes its
			// save worked. Retry at Close.
			h.commitFailed = true
			log.Printf("commit at cleanup failed for %s (will retry at close): %v", name, err)
		}
	}
}

// Close releases a Handle. It retries a Commit that failed at cleanup, and
// commits anything still changed when the last Handle closes (writes can
// arrive after cleanup, for example through a memory-mapped view).
func (f *spikeFS) Close(ref *winfsp.FileSystemRef, file uintptr) {
	op := f.begin("Close", f.pathOf(file))
	var err error
	defer end(op, &err)
	v, ok := f.handles.LoadAndDelete(file)
	if !ok {
		return
	}
	h := v.(*handle)
	h.dirBuf.Delete()
	if !h.cleaned {
		// Close with no Cleanup: WinFsp's kernel refused the open after our
		// callback succeeded, for example on this Session's own Share modes.
		f.cleanedUp(h.id, false)
	}
	defer f.releaseServer(op, h)
	if h.dir {
		return
	}

	wc := h.wc
	f.wcMu.Lock()
	last := wc.refs <= 1
	f.wcMu.Unlock()
	wc.mu.Lock()
	needsCommit := h.commitFailed || (last && wc.dirty)
	if needsCommit && wc.dirty && !wc.deleted {
		if err = f.commit(op, wc); err != nil {
			f.saveRecovery(h.path, wc)
		}
	}
	wc.mu.Unlock()
	f.release(wc)
}

// --- content and metadata ---------------------------------------------------

func (f *spikeFS) Read(ref *winfsp.FileSystemRef, file uintptr, buf []byte, offset uint64) (n int, err error) {
	op := f.begin("Read", f.pathOf(file))
	defer end(op, &err)
	h, err := f.load(file)
	if err != nil {
		return 0, err
	}
	if h.dir {
		return 0, windows.STATUS_INVALID_DEVICE_REQUEST
	}
	wc := h.wc
	wc.mu.Lock()
	defer wc.mu.Unlock()
	if err := f.ensureLoaded(op, wc); err != nil {
		return 0, err
	}
	if offset >= uint64(len(wc.data)) {
		return 0, windows.STATUS_END_OF_FILE
	}
	return copy(buf, wc.data[offset:]), nil
}

func (f *spikeFS) Write(ref *winfsp.FileSystemRef, file uintptr, buf []byte, offset uint64, writeToEndOfFile, constrainedIo bool, info *winfsp.FSP_FSCTL_FILE_INFO) (n int, err error) {
	op := f.begin("Write", f.pathOf(file))
	defer end(op, &err)
	h, err := f.load(file)
	if err != nil {
		return 0, err
	}
	if h.dir {
		return 0, windows.STATUS_INVALID_DEVICE_REQUEST
	}
	wc := h.wc
	wc.mu.Lock()
	defer wc.mu.Unlock()
	if err := f.ensureLoaded(op, wc); err != nil {
		return 0, err
	}

	size := uint64(len(wc.data))
	if constrainedIo {
		// Paging I/O: never extend the file.
		if offset >= size {
			fillInfo(f.entryLocked(wc), info)
			return 0, nil
		}
		if offset+uint64(len(buf)) > size {
			buf = buf[:size-offset]
		}
	} else if writeToEndOfFile {
		offset = size
	}
	if end := offset + uint64(len(buf)); end > size {
		grown := make([]byte, end)
		copy(grown, wc.data)
		wc.data = grown
	}
	copy(wc.data[offset:], buf)
	h.wrote = true
	wc.touchLocal()
	fillInfo(f.entryLocked(wc), info)
	return len(buf), nil
}

// entryLocked is the Working copy's current information. The caller holds
// wc.mu.
func (f *spikeFS) entryLocked(wc *workingCopy) api.Entry {
	e := wc.entry
	e.Size = wc.size()
	return e
}

func (f *spikeFS) Flush(ref *winfsp.FileSystemRef, file uintptr, info *winfsp.FSP_FSCTL_FILE_INFO) (err error) {
	op := f.begin("Flush", f.pathOf(file))
	defer end(op, &err)
	if file == 0 {
		// Flush of the whole volume: commit every changed file in this
		// Session, reporting the first failure.
		f.wcMu.Lock()
		all := make([]*workingCopy, 0, len(f.wcs))
		for _, wc := range f.wcs {
			all = append(all, wc)
		}
		f.wcMu.Unlock()
		for _, wc := range all {
			wc.mu.Lock()
			cerr := f.commit(op, wc)
			wc.mu.Unlock()
			if cerr != nil && err == nil {
				err = cerr
			}
		}
		return err
	}
	h, err := f.load(file)
	if err != nil {
		return err
	}
	if h.dir {
		fillInfo(h.dirEntry, info)
		return nil
	}
	wc := h.wc
	wc.mu.Lock()
	defer wc.mu.Unlock()
	if err := f.commit(op, wc); err != nil {
		return err // a flush can report failure, unlike cleanup
	}
	fillInfo(f.entryLocked(wc), info)
	return nil
}

func (f *spikeFS) GetFileInfo(ref *winfsp.FileSystemRef, file uintptr, info *winfsp.FSP_FSCTL_FILE_INFO) (err error) {
	op := f.begin("GetFileInfo", f.pathOf(file))
	defer end(op, &err)
	h, err := f.load(file)
	if err != nil {
		return err
	}
	fillInfo(f.fileInfo(h), info)
	return nil
}

// SetBasicInfo sends attribute and time changes to the server straight away.
// Times set here are kept as given, including across later Commits.
func (f *spikeFS) SetBasicInfo(ref *winfsp.FileSystemRef, file uintptr, flags winfsp.SetBasicInfoFlags, attributes uint32, creationTime, lastAccessTime, lastWriteTime, changeTime uint64, info *winfsp.FSP_FSCTL_FILE_INFO) (err error) {
	op := f.begin("SetBasicInfo", f.pathOf(file))
	defer end(op, &err)
	h, err := f.load(file)
	if err != nil {
		return err
	}

	var req api.MetaRequest
	if flags&winfsp.SetBasicInfoAttributes != 0 {
		a := attributes &^ api.AttrNormal // NORMAL alone means "no attributes"
		req.Attributes = &a
	}
	// 0 means "leave alone"; all-ones values are Windows' "stop/resume
	// automatic updates" markers, which the spike doesn't model.
	explicit := func(ft uint64) *int64 {
		if ft == 0 || ft >= 0xFFFFFFFFFFFFFFFE {
			return nil
		}
		ns := unixNs(ft)
		return &ns
	}
	req.Created = explicit(creationTime)
	req.Accessed = explicit(lastAccessTime)
	req.Written = explicit(lastWriteTime)
	req.Changed = explicit(changeTime)

	e, err := f.client.SetMeta(op, h.id, req)
	if err != nil {
		return err
	}
	if h.dir {
		h.dirEntry = e
		fillInfo(e, info)
		return nil
	}
	wc := h.wc
	wc.mu.Lock()
	defer wc.mu.Unlock()
	if req.Created != nil {
		wc.explicit.Created = req.Created
	}
	if req.Accessed != nil {
		wc.explicit.Accessed = req.Accessed
	}
	if req.Written != nil {
		wc.explicit.Written = req.Written
	}
	if req.Changed != nil {
		wc.explicit.Changed = req.Changed
	}
	dirtyTimes := wc.entry
	wc.entry = e
	if wc.dirty {
		// Keep showing local times that weren't explicitly set.
		if req.Written == nil {
			wc.entry.Written = dirtyTimes.Written
		}
		if req.Changed == nil {
			wc.entry.Changed = dirtyTimes.Changed
		}
	}
	fillInfo(f.entryLocked(wc), info)
	return nil
}

// SetFileSize truncates or extends a file. Truncating to zero never fetches
// the old content.
func (f *spikeFS) SetFileSize(ref *winfsp.FileSystemRef, file uintptr, newSize uint64, setAllocationSize bool, info *winfsp.FSP_FSCTL_FILE_INFO) (err error) {
	op := f.begin("SetFileSize", f.pathOf(file))
	defer end(op, &err)
	h, err := f.load(file)
	if err != nil {
		return err
	}
	if h.dir {
		return windows.STATUS_INVALID_DEVICE_REQUEST
	}
	wc := h.wc
	wc.mu.Lock()
	defer wc.mu.Unlock()

	size := uint64(wc.size())
	if setAllocationSize && newSize >= size {
		// Growing the allocation doesn't change the content.
		fillInfo(f.entryLocked(wc), info)
		return nil
	}
	if newSize == size {
		fillInfo(f.entryLocked(wc), info)
		return nil
	}
	if newSize == 0 {
		wc.data, wc.loaded = nil, true
	} else {
		if err := f.ensureLoaded(op, wc); err != nil {
			return err
		}
		if newSize < uint64(len(wc.data)) {
			wc.data = wc.data[:newSize]
		} else {
			grown := make([]byte, newSize)
			copy(grown, wc.data)
			wc.data = grown
		}
	}
	h.wrote = true
	wc.touchLocal()
	fillInfo(f.entryLocked(wc), info)
	return nil
}

// CanDelete runs when an application marks a file for deletion. The server
// refuses a folder that isn't empty, and otherwise marks the file delete
// pending, so other Sessions' opens of it fail as they would on NTFS. The
// Share mode side was checked when this open was made: marking needs delete
// access.
func (f *spikeFS) CanDelete(ref *winfsp.FileSystemRef, file uintptr, name string) (err error) {
	op := f.begin("CanDelete", name)
	defer end(op, &err)
	h, err := f.load(file)
	if err != nil {
		return err
	}
	if err := f.client.MarkDelete(op, h.id); err != nil {
		return err
	}
	f.wcMu.Lock()
	if lf := f.local[h.id]; lf != nil {
		lf.marked = true
	}
	f.wcMu.Unlock()
	return nil
}

// Rename moves or renames on the server straight away, keeping the stable
// ID, so this Session's Handles and Working copy stay attached. The server
// refuses it if another Session has the target file, or anything inside a
// folder being renamed, open.
func (f *spikeFS) Rename(ref *winfsp.FileSystemRef, file uintptr, source, target string, replaceIfExist bool) (err error) {
	op := f.begin("Rename", source+" -> "+target)
	defer end(op, &err)
	h, err := f.load(file)
	if err != nil {
		return err
	}
	e, err := f.client.Rename(op, source, target, replaceIfExist)
	if err != nil {
		return err
	}
	h.path = target
	if h.dir {
		h.dirEntry = e
	} else {
		h.wc.mu.Lock()
		h.wc.entry.Name = e.Name
		h.wc.mu.Unlock()
	}
	return nil
}

// --- security ---------------------------------------------------------------

func (f *spikeFS) GetSecurity(ref *winfsp.FileSystemRef, file uintptr) (sd *windows.SECURITY_DESCRIPTOR, err error) {
	op := f.begin("GetSecurity", f.pathOf(file))
	defer end(op, &err)
	if _, err := f.load(file); err != nil {
		return nil, err
	}
	return f.sd, nil
}

// SetSecurity accepts and ignores changes: every file keeps the one fixed
// descriptor. Refusing would break applications, such as Office, that copy
// a document's security onto the new file when saving.
func (f *spikeFS) SetSecurity(ref *winfsp.FileSystemRef, file uintptr, info windows.SECURITY_INFORMATION, desc *windows.SECURITY_DESCRIPTOR) (err error) {
	op := f.begin("SetSecurity", f.pathOf(file))
	defer end(op, &err)
	_, err = f.load(file)
	return err
}

// --- directories ------------------------------------------------------------

func (f *spikeFS) GetOrNewDirBuffer(ref *winfsp.FileSystemRef, file uintptr) (*winfsp.DirBuffer, error) {
	h, err := f.load(file)
	if err != nil {
		return nil, err
	}
	return &h.dirBuf, nil
}

// ReadDirectory lists a folder from the server, showing Working copy sizes
// and times for files this Session has open. WinFsp calls it only when its
// directory buffer needs refilling, then filters and pages from the buffer.
func (f *spikeFS) ReadDirectory(ref *winfsp.FileSystemRef, file uintptr, pattern string, fill func(string, *winfsp.FSP_FSCTL_FILE_INFO) (bool, error)) (err error) {
	op := f.begin("ReadDirectory", f.pathOf(file))
	defer end(op, &err)
	h, err := f.load(file)
	if err != nil {
		return err
	}
	if !h.dir {
		return windows.STATUS_NOT_A_DIRECTORY
	}
	entries, err := f.client.List(op, h.id)
	if err != nil {
		return err
	}
	var info winfsp.FSP_FSCTL_FILE_INFO
	if len(api.SplitPath(h.path)) > 0 {
		// Like NTFS, non-root folders list "." and "..".
		fillInfo(h.dirEntry, &info)
		for _, dot := range []string{".", ".."} {
			if ok, err := fill(dot, &info); err != nil || !ok {
				return err
			}
		}
	}
	for _, e := range entries {
		fillInfo(f.overlay(e), &info)
		if ok, err := fill(e.Name, &info); err != nil || !ok {
			return err
		}
	}
	return nil
}

// Compile-time checks that every callback is wired up.
var (
	_ winfsp.BehaviourBase              = (*spikeFS)(nil)
	_ winfsp.BehaviourGetVolumeInfo     = (*spikeFS)(nil)
	_ winfsp.BehaviourSetVolumeLabel    = (*spikeFS)(nil)
	_ winfsp.BehaviourGetSecurityByName = (*spikeFS)(nil)
	_ winfsp.BehaviourCreate            = (*spikeFS)(nil)
	_ winfsp.BehaviourOverwrite         = (*spikeFS)(nil)
	_ winfsp.BehaviourCleanup           = (*spikeFS)(nil)
	_ winfsp.BehaviourRead              = (*spikeFS)(nil)
	_ winfsp.BehaviourWrite             = (*spikeFS)(nil)
	_ winfsp.BehaviourFlush             = (*spikeFS)(nil)
	_ winfsp.BehaviourGetFileInfo       = (*spikeFS)(nil)
	_ winfsp.BehaviourSetBasicInfo      = (*spikeFS)(nil)
	_ winfsp.BehaviourSetFileSize       = (*spikeFS)(nil)
	_ winfsp.BehaviourCanDelete         = (*spikeFS)(nil)
	_ winfsp.BehaviourRename            = (*spikeFS)(nil)
	_ winfsp.BehaviourGetSecurity       = (*spikeFS)(nil)
	_ winfsp.BehaviourSetSecurity       = (*spikeFS)(nil)
	_ winfsp.BehaviourReadDirectory     = (*spikeFS)(nil)
)
