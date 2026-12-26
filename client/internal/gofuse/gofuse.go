//go:build linux

// Package gofuse mounts a vfs.FileSystem on Linux with go-fuse's raw API.
// It's thin: it translates FUSE requests into vfs calls and back, and holds
// little state beyond open files and directory listings. FUSE node IDs are
// the Volume's file IDs, whose root is 1, as FUSE's is, but for files that
// are open at more than one version (nodes.go).
package gofuse

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/andrewheberle/flarefs/client/internal/data"
	"github.com/andrewheberle/flarefs/client/internal/fserr"
	"github.com/andrewheberle/flarefs/client/internal/logattr"
	"github.com/andrewheberle/flarefs/client/internal/names"
	"github.com/andrewheberle/flarefs/client/internal/tracing"
	"github.com/andrewheberle/flarefs/client/internal/vfs"
	"github.com/hanwen/go-fuse/v2/fuse"
	"go.opentelemetry.io/otel/trace"
)

// DefaultTimeout is how long the kernel may cache names, attributes and
// "not found" before asking again (milestone 3 grilling, #64). Pushes
// from other Sessions invalidate them sooner.
const DefaultTimeout = time.Second

// notifyQueue bounds the invalidations waiting for the kernel. One that
// doesn't fit is dropped, which costs at most a Timeout of staleness.
const notifyQueue = 1024

// Options configure a mount.
type Options struct {
	// UID and GID own every entry: the mounting user.
	UID, GID uint32
	// Timeout is the kernel's entry, attribute and negative-entry timeout;
	// 0 means DefaultTimeout.
	Timeout time.Duration
	// FsName is shown as the mount's source, for example in mount(8).
	FsName string
	Logger *slog.Logger
	// Debug logs every FUSE request.
	Debug bool
	// Observer, if set, is told how long each request took.
	Observer Observer
}

// Observer is told how long each request took, by its name, such as
// "lookup", and its error, if any.
type Observer interface {
	ObserveOp(ctx context.Context, op string, d time.Duration, err error)
}

// Mount is a mounted Volume.
type Mount struct {
	server *fuse.Server
	raw    *rawFS
}

// New mounts fsys at mountpoint, and serves it until
// Unmount.
func New(mountpoint string, fsys vfs.FileSystem, opts Options) (*Mount, error) {
	if opts.Timeout <= 0 {
		opts.Timeout = DefaultTimeout
	}
	if opts.Logger == nil {
		opts.Logger = slog.New(slog.DiscardHandler)
	}
	if opts.FsName == "" {
		opts.FsName = "flarefs"
	}
	raw := &rawFS{
		RawFileSystem: fuse.NewDefaultRawFileSystem(),
		fsys:          fsys,
		opts:          opts,
		dirs:          map[uint64]*dir{},
		files:         map[uint64]*openFile{},
		notes:         make(chan note, notifyQueue),
		notifierDone:  make(chan struct{}),
	}
	server, err := fuse.NewServer(raw, mountpoint, &fuse.MountOptions{
		FsName: opts.FsName,
		Name:   "flarefs",
		// default_permissions has the kernel check the modes the adapter
		// reports, so a read-only file can't be opened for writing.
		Options:       []string{"default_permissions"},
		DisableXAttrs: true,
		// Locks stay on this machine: the kernel handles them (ADR 0009).
		EnableLocks:        false,
		DisableReadDirPlus: true,
		Debug:              opts.Debug,
	})
	if err != nil {
		return nil, fmt.Errorf("mounting %s: %w", mountpoint, err)
	}
	go server.Serve()
	if err := server.WaitMount(); err != nil {
		_ = server.Unmount()
		return nil, fmt.Errorf("waiting for the mount: %w", err)
	}
	go raw.notifier()
	return &Mount{server: server, raw: raw}, nil
}

// Invalidator tells the kernel about changes made elsewhere. It doesn't
// block.
func (m *Mount) Invalidator() vfs.Invalidator { return m.raw }

// Unmount unmounts the Volume. It fails while files on it are in use.
func (m *Mount) Unmount() error {
	if err := m.server.Unmount(); err != nil {
		return fmt.Errorf("unmounting: %w", err)
	}
	return nil
}

// Wait waits until the Volume is unmounted, by Unmount or from outside, as
// by fusermount -u.
func (m *Mount) Wait() {
	m.server.Wait()
	m.raw.notesMu.Lock()
	if !m.raw.notesClosed {
		m.raw.notesClosed = true
		close(m.raw.notes)
	}
	m.raw.notesMu.Unlock()
	<-m.raw.notifierDone
}

// rawFS answers FUSE requests from a vfs.FileSystem. Requests it doesn't
// implement get ENOSYS from the embedded default.
type rawFS struct {
	fuse.RawFileSystem
	fsys vfs.FileSystem
	opts Options

	server *fuse.Server

	mu     sync.Mutex
	dirs   map[uint64]*dir
	files  map[uint64]*openFile
	nextFh uint64
	// allocs has the files open here, by ID, as an open of each version
	// has a node of its own (nodes.go).
	allocs map[uint64]*allocation

	nodes nodes

	notesMu     sync.RWMutex
	notes       chan note
	notesClosed bool
	// dropContent is set for the notifier to drop every open file's pages.
	dropContent  atomic.Bool
	notifierDone chan struct{}
}

// openFile is a file the kernel has open.
type openFile struct {
	vfs.File
	// id is the file's ID.
	id uint64
	// node is the node it's an open of, set as it's added there.
	node uint64
	// unflushed is set while a write has come since the last flush began.
	// Release then has something to commit: the kernel sends a flush at
	// each close, so such a write came through a mapping that outlived
	// the close (ADR 0047).
	unflushed atomic.Bool
}

// note is an invalidation waiting to be sent to the kernel.
type note struct {
	entry  bool
	parent uint64
	name   string
	id     uint64
	// attrs is set for an inode's attributes alone.
	attrs bool
	// drop is set for a note that only wakes the notifier.
	drop bool
}

func (r *rawFS) Init(s *fuse.Server) { r.server = s }

func (r *rawFS) String() string { return "flarefs" }

func (r *rawFS) Lookup(cancel <-chan struct{}, header *fuse.InHeader, name string, out *fuse.EntryOut) fuse.Status {
	ctx, o := r.begin(ctxOf(cancel), "lookup")
	defer o.end()
	tracing.SetName(o.span, name)
	if names.TooLong(name) {
		return o.fail(vfs.ErrNameTooLong)
	}
	e, err := r.fsys.Lookup(ctx, header.NodeId, name)
	if err != nil {
		st := o.fail(err)
		if st == fuse.ENOENT {
			// Node ID 0 with a timeout has the kernel cache "not found".
			out.NodeId = 0
			out.SetEntryTimeout(r.opts.Timeout)
			return fuse.OK
		}
		return st
	}
	r.entryOut(out, e, r.nodes.lookup(e))
	return fuse.OK
}

func (r *rawFS) GetAttr(cancel <-chan struct{}, in *fuse.GetAttrIn, out *fuse.AttrOut) fuse.Status {
	ctx, o := r.begin(ctxOf(cancel), "getattr")
	defer o.end()
	e, err := r.fsys.GetInfo(ctx, r.nodes.file(in.NodeId))
	if err != nil {
		return o.fail(err)
	}
	open, older := r.nodes.older(in.NodeId, e)
	if older && open == nil {
		return errOlder
	}
	return r.attrOut(out, e, open, older)
}

// errOlder answers a request for a file that reached an older version's node.
// The kernel looks the name up again, and gets the file's node.
const errOlder = fuse.Status(syscall.ESTALE)

// attrOut answers with a node's attributes, given e, its file as it is now,
// and what nodes.older says of it: an open's version has a size and times of
// its own.
func (r *rawFS) attrOut(out *fuse.AttrOut, e vfs.Entry, open *openFile, older bool) fuse.Status {
	if older && open != nil {
		if v, ok := open.File.(vfs.Versioned); ok {
			e = v.At(e)
		}
	}
	out.SetTimeout(r.opts.Timeout)
	r.fill(&out.Attr, e)
	return fuse.OK
}

// Forget comes once the kernel has let go of a node, which it had from
// lookups replies.
func (r *rawFS) Forget(node, lookups uint64) { r.nodes.forget(node, lookups) }

func (r *rawFS) OpenDir(cancel <-chan struct{}, in *fuse.OpenIn, out *fuse.OpenOut) fuse.Status {
	ctx, o := r.begin(ctxOf(cancel), "opendir")
	defer o.end()
	entries, err := r.fsys.ReadDir(ctx, in.NodeId)
	if err != nil {
		return o.fail(err)
	}
	r.mu.Lock()
	r.nextFh++
	out.Fh = r.nextFh
	r.dirs[out.Fh] = &dir{entries: entries}
	r.mu.Unlock()
	return fuse.OK
}

// dir is an open folder: the listing its reads page through.
type dir struct {
	entries []vfs.Entry
}

// ReadDir pages through a listing of the folder taken at its read from
// offset 0, which starts each pass, so rewinddir shows the folder as it is
// now (#403); other reads keep to the listing their pass started from, so
// one pass is consistent. The kernel can't tell the first pass from one
// after rewinddir, so the first lists again too: the listing OpenDir took
// is in the metadata cache, so that usually makes no call.
func (r *rawFS) ReadDir(cancel <-chan struct{}, in *fuse.ReadIn, out *fuse.DirEntryList) fuse.Status {
	r.mu.Lock()
	d, ok := r.dirs[in.Fh]
	again := ok && in.Offset == 0
	r.mu.Unlock()
	if !ok {
		return fuse.EBADF
	}
	if again {
		ctx, o := r.begin(ctxOf(cancel), "readdir")
		entries, err := r.fsys.ReadDir(ctx, in.NodeId)
		if err != nil {
			st := o.fail(err)
			o.end()
			return st
		}
		o.end()
		r.mu.Lock()
		d.entries = entries
		r.mu.Unlock()
	}
	r.mu.Lock()
	entries := d.entries
	r.mu.Unlock()
	// Offsets count from 1 after "." and "..", which come first.
	all := make([]fuse.DirEntry, 0, len(entries)+2)
	all = append(all,
		fuse.DirEntry{Name: ".", Mode: syscall.S_IFDIR, Ino: in.NodeId},
		fuse.DirEntry{Name: "..", Mode: syscall.S_IFDIR},
	)
	for _, e := range entries {
		all = append(all, fuse.DirEntry{Name: e.Name, Mode: r.mode(e) &^ 0o7777, Ino: e.ID})
	}
	for i := in.Offset; i < uint64(len(all)); i++ {
		d := all[i]
		d.Off = i + 1
		if !out.AddDirEntry(d) {
			break
		}
	}
	return fuse.OK
}

func (r *rawFS) ReleaseDir(in *fuse.ReleaseIn) {
	r.mu.Lock()
	delete(r.dirs, in.Fh)
	r.mu.Unlock()
}

func (r *rawFS) Read(cancel <-chan struct{}, in *fuse.ReadIn, buf []byte) (fuse.ReadResult, fuse.Status) {
	ctx, o := r.begin(ctxOf(cancel), "read")
	defer o.end()
	r.mu.Lock()
	f, ok := r.files[in.Fh]
	r.mu.Unlock()
	if !ok {
		return nil, fuse.EBADF
	}
	n, err := f.ReadAt(ctx, buf[:min(len(buf), int(in.Size))], int64(in.Offset))
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, o.fail(err)
	}
	return fuse.ReadResultData(buf[:n]), fuse.OK
}

// Release comes once nothing uses the open any more, neither a file
// descriptor nor a mapping. Writes through a mapping that outlived the
// close came after its Flush, so they're committed here, while the Handle
// is still held (ADR 0047). No application is left to tell if that fails,
// so it's logged.
func (r *rawFS) Release(_ <-chan struct{}, in *fuse.ReleaseIn) {
	ctx, o := r.begin(context.Background(), "release")
	defer o.end()
	r.mu.Lock()
	f, ok := r.files[in.Fh]
	delete(r.files, in.Fh)
	if ok {
		r.closedLocked(f.id)
	}
	r.mu.Unlock()
	id := r.nodes.file(in.NodeId)
	if ok {
		r.nodes.close(f)
		if f.unflushed.Load() {
			if err := f.Flush(ctx); err != nil {
				o.record(err)
				// The commit has logged a full Volume, a Signed out mount
				// and a Conflicted copy, which holds the changes. Any
				// other error may come after the server took the changes,
				// from saving the Working copy's state, so the message
				// doesn't say they're unsaved. It may also name a file in
				// the cache folder.
				if !errors.Is(err, vfs.ErrNoSpace) && !errors.Is(err, vfs.ErrChangedElsewhere) && !errors.Is(err, vfs.ErrSignedOut) {
					r.opts.Logger.Error("committing changes made through a mapping after the file was closed: any not committed are kept on this machine, for the file's next save or the next start",
						slog.Uint64("id", id), logattr.Local("err", err))
				}
			}
		}
		if err := f.Close(); err != nil {
			o.record(err)
			r.opts.Logger.Warn("closing a file", slog.Any("err", err))
		}
	}
}

// spacer is a file system that knows the Volume's size and free space
// (ADR 0037).
type spacer interface {
	Space() vfs.Space
}

// statBlock is the block size StatFs reports, which its counts are in.
const statBlock = 4096

// StatFs reports the block size, the longest name (ADR 0011), and the
// Volume's size and free space, in whole blocks, if the file system knows
// them.
func (r *rawFS) StatFs(_ <-chan struct{}, _ *fuse.InHeader, out *fuse.StatfsOut) fuse.Status {
	out.Bsize = statBlock
	out.Frsize = statBlock
	out.NameLen = 255
	if s, ok := r.fsys.(spacer); ok {
		space := s.Space()
		out.Blocks = space.Total / statBlock
		out.Bfree = space.Free / statBlock
		out.Bavail = out.Bfree
	}
	return fuse.OK
}

// InvalidateEntry implements vfs.Invalidator.
func (r *rawFS) InvalidateEntry(parent uint64, name string) {
	r.queue(note{entry: true, parent: parent, name: name})
}

// InvalidateInode implements vfs.Invalidator.
func (r *rawFS) InvalidateInode(id uint64) {
	r.queue(note{id: id})
}

// InvalidateAttributes implements vfs.Invalidator. The kernel keeps the
// pages it has cached.
func (r *rawFS) InvalidateAttributes(id uint64) {
	r.queue(note{id: id, attrs: true})
}

// DropContent implements vfs.ContentDropper. Pages a program has mapped go
// too, so it takes a SIGBUS if the FileSystem then refuses to read them.
func (r *rawFS) DropContent() {
	r.dropContent.Store(true)
	// To wake the notifier. If the queue is full, it's awake.
	r.queue(note{drop: true})
}

func (r *rawFS) queue(n note) {
	r.notesMu.RLock()
	defer r.notesMu.RUnlock()
	if r.notesClosed {
		return // the mount has ended
	}
	select {
	case r.notes <- n:
	default:
		r.opts.Logger.Debug("dropped a kernel invalidation: the queue is full")
	}
}

// notifier sends invalidations to the kernel on its own goroutine: a
// notification can wait on a kernel lock held by a request that is itself
// waiting on the Session, so sending one from the Session's goroutine could
// deadlock.
func (r *rawFS) notifier() {
	defer close(r.notifierDone)
	for n := range r.notes {
		if r.dropContent.Swap(false) {
			r.dropPages()
		}
		if n.drop {
			continue
		}
		var st fuse.Status
		if n.entry {
			st = r.server.EntryNotify(n.parent, n.name)
		} else {
			// An offset below zero leaves the page cache alone.
			off := int64(0)
			if n.attrs {
				off = -1
			}
			// An older version's node has nothing to forget.
			st = r.server.InodeNotify(r.nodes.node(n.id), off, 0)
		}
		// ENOENT means the kernel had nothing cached for it.
		if st != fuse.OK && st != fuse.ENOENT {
			r.opts.Logger.Debug("kernel invalidation failed", slog.String("status", st.String()))
		}
	}
}

// dropPages has the kernel forget the cached pages of every open file, each
// version of one included.
func (r *rawFS) dropPages() {
	r.mu.Lock()
	open := map[uint64]bool{}
	for _, f := range r.files {
		open[f.node] = true
	}
	r.mu.Unlock()
	for node := range open {
		if st := r.server.InodeNotify(node, 0, 0); st != fuse.OK && st != fuse.ENOENT {
			r.opts.Logger.Warn("can't have the kernel forget what it has cached of an open file", slog.String("status", st.String()))
		}
	}
}

// fill describes e to the kernel.
func (r *rawFS) fill(a *fuse.Attr, e vfs.Entry) {
	a.Ino = e.ID
	a.Size = e.Size
	a.Blocks = (e.Size + 511) / 512
	a.Blksize = 4096
	a.Mode = r.mode(e)
	// 1 tells tools such as find that the link count says nothing about
	// subfolders.
	a.Nlink = 1
	if e.Name == "" && e.ID != vfs.RootID {
		a.Nlink = 0 // its name has gone, but it's still open
	}
	a.Uid = r.opts.UID
	a.Gid = r.opts.GID
	a.SetTimes(&e.Written, &e.Written, &e.Changed)
}

// mode is 0755 for folders and 0644 for files, or 0444 for a read-only file.
func (r *rawFS) mode(e vfs.Entry) uint32 {
	switch {
	case e.Folder:
		return syscall.S_IFDIR | 0o755
	case e.Attributes&vfs.AttributeReadOnly != 0:
		return syscall.S_IFREG | 0o444
	default:
		return syscall.S_IFREG | 0o644
	}
}

// op is one FUSE request being answered: traced, and timed for the
// Observer.
type op struct {
	r     *rawFS
	ctx   context.Context
	span  trace.Span
	name  string
	start time.Time
	err   error
}

// begin starts answering the request named name.
func (r *rawFS) begin(ctx context.Context, name string) (context.Context, op) {
	ctx, span := tracing.Start(ctx, name)
	return ctx, op{r: r, ctx: ctx, span: span, name: name, start: time.Now()}
}

// record records err as the request's error.
func (o *op) record(err error) {
	o.err = err
	tracing.Record(o.span, err)
}

// fail records err, and maps it to a status as rawFS.status does.
func (o *op) fail(err error) fuse.Status {
	o.record(err)
	return o.r.status(o.name, err)
}

// end ends the request's span, and tells the Observer how long it took.
func (o *op) end() {
	o.span.End()
	if obs := o.r.opts.Observer; obs != nil {
		obs.ObserveOp(o.ctx, o.name, time.Since(o.start), o.err)
	}
}

// status maps err to a FUSE status, logging what isn't a plain refusal.
func (r *rawFS) status(op string, err error) fuse.Status {
	if errors.Is(err, context.Canceled) {
		return fuse.EINTR
	}
	var errno syscall.Errno
	if errors.As(err, &errno) {
		return fuse.Status(errno)
	}
	st := fserr.Of(err)
	// The Store has already logged a chunk the server holds corrupt, with
	// the read's context.
	if st.Errno == syscall.EIO && !errors.Is(err, data.ErrCorruptChunk) {
		r.opts.Logger.Warn(op+" failed", slog.Any("err", err))
	}
	return fuse.Status(st.Errno)
}

// ctxOf returns the context for a request, ignoring its cancel channel:
// the client doesn't honour FUSE_INTERRUPT, as libfuse doesn't by default.
// The kernel interrupts a request when the calling thread takes a signal,
// and Go's runtime signals its own threads to preempt goroutines, so Go
// programs are interrupted often. Answering EINTR then has the caller
// retry, repeating the request and its server calls. A fatal signal makes
// the kernel abandon the request itself, and a call the server never
// answers still ends with the Session's reply timeout.
func ctxOf(<-chan struct{}) context.Context {
	return context.Background()
}
