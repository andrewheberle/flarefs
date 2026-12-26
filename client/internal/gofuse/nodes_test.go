//go:build linux

package gofuse

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"math"
	"math/rand/v2"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/andrewheberle/flarefs/client/internal/vfs"
	"github.com/hanwen/go-fuse/v2/fuse"
)

// versionedFS is a fakeFS whose opens keep to the version of the file that
// they opened. Its contents are one letter each, by Generation: "a", "b".
type versionedFS struct {
	*fakeFS
	// ahead has an open get a version that GetInfo and Lookup don't have
	// yet, as when the push of another Session's save is on its way.
	ahead bool
	// newest is the latest Generation there has been an open of.
	newest atomic.Uint64
	// asked, if set, runs when an open of Generation gen is asked whether it's
	// superseded. The others, if set, run once: when an open is asked for its
	// version's attributes, when an open has its version but hasn't returned,
	// and when a truncation by the file's ID is done.
	asked                             func(gen uint64)
	askedAt, afterOpen, afterTruncate func()
}

// once runs *f, if it's set, the first time.
func once(f *func()) {
	if do := *f; do != nil {
		*f = nil
		do()
	}
}

func (f *versionedFS) Truncate(ctx context.Context, id uint64, size int64) error {
	err := f.fakeFS.Truncate(ctx, id, size)
	once(&f.afterTruncate)
	return err
}

// versionedFile is an open of a versionedFS. Closed, it answers as the real
// one does once its Working copy is dropped: that it's superseded, with the
// size from when it was opened.
type versionedFile struct {
	*fakeFile
	fsys       *versionedFS
	gen        uint64
	openedSize uint64
	closed     atomic.Bool
}

func (f *versionedFile) Close() error {
	f.closed.Store(true)
	return f.fakeFile.Close()
}

func (f *versionedFile) Version() any { return f.gen }
func (f *versionedFile) Superseded(gen uint64) bool {
	if f.fsys.asked != nil {
		f.fsys.asked(f.gen)
	}
	return f.closed.Load() || f.gen < max(gen, f.fsys.newest.Load())
}
func (f *versionedFile) At(e vfs.Entry) vfs.Entry {
	once(&f.fsys.askedAt)
	if f.closed.Load() {
		e.Size = f.openedSize
		return e
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	e.Size = uint64(len(f.buf))
	return e
}

func (f *versionedFS) version(id uint64, file vfs.File, err error) (vfs.File, error) {
	if err != nil {
		return nil, err
	}
	e, _ := f.GetInfo(context.Background(), id)
	ff := file.(*fakeFile)
	if f.ahead {
		e.Generation++
	}
	// The save may have come between the open and GetInfo, so the content
	// has to be this version's.
	ff.buf = letters(e.Generation)
	for {
		newest := f.newest.Load()
		if newest >= e.Generation || f.newest.CompareAndSwap(newest, e.Generation) {
			break
		}
	}
	runtime.Gosched() // others can open it before this open is known
	once(&f.afterOpen)
	return &versionedFile{fakeFile: ff, fsys: f, gen: e.Generation, openedSize: uint64(len(ff.buf))}, nil
}

func (f *versionedFS) OpenRead(ctx context.Context, id uint64) (vfs.File, error) {
	file, err := f.fakeFS.OpenRead(ctx, id)
	return f.version(id, file, err)
}

func (f *versionedFS) OpenWrite(ctx context.Context, id uint64, read bool) (vfs.File, error) {
	file, err := f.fakeFS.OpenWrite(ctx, id, read)
	return f.version(id, file, err)
}

func (f *versionedFS) Create(ctx context.Context, parent uint64, name string, opts vfs.CreateOptions) (vfs.Entry, vfs.File, error) {
	e, file, err := f.fakeFS.Create(ctx, parent, name, opts)
	if err != nil {
		return e, nil, err
	}
	file, err = f.version(e.ID, file, nil)
	return e, file, err
}

// saveElsewhere saves the next version of file 3, as another Session would.
func (f *versionedFS) saveElsewhere() {
	e, _ := f.GetInfo(context.Background(), 3)
	f.setContent(3, letters(e.Generation+1))
}

// letters is the content of a Generation: its letter, 10 times for "a" and
// 10 more for each after it.
func letters(gen uint64) []byte {
	return bytes.Repeat([]byte{'a' + byte(gen%26)}, 10*int(gen+1))
}

// kernel sends the adapter the requests the kernel does.
type kernel struct {
	t    *testing.T
	fsys *versionedFS
	r    *rawFS
}

func newKernel(t *testing.T) *kernel {
	fsys := &versionedFS{fakeFS: newFakeFS()}
	e := fsys.entries[3]
	e.Size = 10
	fsys.entries[3], fsys.contents[3] = e, letters(0)
	return &kernel{t: t, fsys: fsys, r: &rawFS{
		RawFileSystem: fuse.NewDefaultRawFileSystem(),
		fsys:          fsys,
		opts:          Options{Timeout: time.Second, Logger: slog.New(slog.DiscardHandler)},
		dirs:          map[uint64]*dir{},
		files:         map[uint64]*openFile{},
	}}
}

func (k *kernel) lookup() uint64 {
	k.t.Helper()
	var out fuse.EntryOut
	if st := k.r.Lookup(nil, &fuse.InHeader{NodeId: 1}, "Report.docx", &out); st != fuse.OK {
		k.t.Fatalf("Lookup = %v", st)
	}
	if out.Ino != 3 {
		k.t.Errorf("Lookup gives inode number %d, want the file's ID, 3", out.Ino)
	}
	return out.NodeId
}

func (k *kernel) tryOpen(node uint64, flags uint32) (uint64, fuse.Status) {
	var out fuse.OpenOut
	st := k.r.Open(nil, &fuse.OpenIn{InHeader: fuse.InHeader{NodeId: node}, Flags: flags}, &out)
	return out.Fh, st
}

func (k *kernel) open(node uint64) uint64 {
	k.t.Helper()
	fh, st := k.tryOpen(node, syscall.O_RDONLY)
	if st != fuse.OK {
		k.t.Fatalf("Open(%#x) = %v", node, st)
	}
	return fh
}

func (k *kernel) close(node, fh uint64) {
	k.r.Release(nil, &fuse.ReleaseIn{InHeader: fuse.InHeader{NodeId: node}, Fh: fh})
}

// shows describes what an open reads, and the size its node has.
func (k *kernel) shows(node, fh uint64) string {
	k.t.Helper()
	res, st := k.r.Read(nil, &fuse.ReadIn{InHeader: fuse.InHeader{NodeId: node}, Fh: fh, Size: 4096}, make([]byte, 4096))
	if st != fuse.OK {
		k.t.Fatalf("Read = %v", st)
	}
	b, _ := res.Bytes(nil)
	var attr fuse.AttrOut
	if st := k.r.GetAttr(nil, &fuse.GetAttrIn{InHeader: fuse.InHeader{NodeId: node}}, &attr); st != fuse.OK {
		k.t.Fatalf("GetAttr = %v", st)
	}
	if attr.Ino != 3 {
		k.t.Errorf("GetAttr gives inode number %d, want the file's ID, 3", attr.Ino)
	}
	if len(b) == 0 || strings.Trim(string(b), string(b[:1])) != "" {
		return fmt.Sprintf("%q, size %d", b, attr.Size)
	}
	return fmt.Sprintf("%d %c, size %d", len(b), b[0], attr.Size)
}

func (k *kernel) wantShows(what string, node, fh uint64, want string) {
	k.t.Helper()
	if got := k.shows(node, fh); got != want {
		k.t.Errorf("%s shows %s, want %s", what, got, want)
	}
}

const stale = fuse.Status(syscall.ESTALE)

// TestANodeForEachVersion opens a file, has another Session save it, and
// opens it again. The kernel caches one set of pages and one size for each
// node, so the two opens need a node each (ADR 0049, #619).
func TestANodeForEachVersion(t *testing.T) {
	k := newKernel(t)
	first := k.lookup()
	if first != 3 {
		t.Errorf("the file's first node is %#x, want its ID, 3", first)
	}
	a := k.open(first)
	a2 := k.open(k.lookup())
	k.fsys.saveElsewhere()

	// The kernel may have the name cached.
	opens, _ := k.fsys.openCount()
	if _, st := k.tryOpen(first, syscall.O_RDWR); st != stale {
		t.Errorf("opening the older version's node = %v, want ESTALE", st)
	}
	if again, _ := k.fsys.openCount(); again != opens {
		t.Error("the open that's refused opened the file, which can call the server")
	}
	second := k.lookup()
	if second == first {
		t.Fatal("the new version has the older one's node")
	}
	if second == math.MaxUint64 {
		t.Error("the new node has the ID that go-fuse answers for itself, so its requests wouldn't get here")
	}
	b := k.open(second)
	k.wantShows("the first open", first, a, "10 a, size 10")
	k.wantShows("the first version's other open", first, a2, "10 a, size 10")
	k.wantShows("the second open", second, b, "20 b, size 20")
	if again := k.lookup(); again != second {
		t.Errorf("looked up again, the file's node is %#x, want %#x still", again, second)
	}

	k.fsys.saveElsewhere()
	third := k.lookup()
	c := k.open(third)
	k.wantShows("the first open", first, a, "10 a, size 10")
	k.wantShows("the second open", second, b, "20 b, size 20")
	k.wantShows("the third open", third, c, "30 c, size 30")

	// A node isn't used again, as the kernel may still have it cached.
	k.close(first, a)
	k.close(first, a2)
	k.close(third, c)
	if again := k.lookup(); again != third {
		t.Errorf("once the older opens close, the file's node is %#x, want %#x still", again, third)
	}
}

// TestANodeIsKept covers what doesn't give a file another node: a save
// elsewhere while it isn't open, which leaves nothing on the older version.
func TestANodeIsKept(t *testing.T) {
	k := newKernel(t)
	node := k.lookup()
	k.close(node, k.open(node))
	k.fsys.saveElsewhere()
	if again := k.lookup(); again != node {
		t.Errorf("the node of a file that isn't open changed from %#x to %#x", node, again)
	}
	k.wantShows("an open after the save", node, k.open(node), "20 b, size 20")
}

// TestAnOpenIsAheadOfTheMetadata has an open get a version that the
// metadata cache doesn't know of, so only the open itself can tell.
func TestAnOpenIsAheadOfTheMetadata(t *testing.T) {
	k := newKernel(t)
	first := k.lookup()
	a := k.open(first)
	k.fsys.ahead = true
	if _, st := k.tryOpen(first, syscall.O_RDONLY); st != stale {
		t.Errorf("an open that gets a newer version than the node's = %v, want ESTALE", st)
	}
	if _, open := k.fsys.openCount(); open != 1 {
		t.Errorf("%d files are open, want 1: the refused open wasn't closed", open)
	}
	second := k.lookup()
	if second == first {
		t.Fatal("the new version has the older one's node")
	}
	k.open(second)
	k.fsys.ahead = false
	k.wantShows("the first open", first, a, "10 a, size 10")
}

// TestCreateOpensANewVersion has the kernel create a file it thinks is
// missing, which another Session has saved since it was opened here.
func TestCreateOpensANewVersion(t *testing.T) {
	k := newKernel(t)
	first := k.lookup()
	a := k.open(first)
	k.fsys.saveElsewhere()
	var out fuse.CreateOut
	if st := k.r.Create(nil, &fuse.CreateIn{InHeader: fuse.InHeader{NodeId: 1}, Flags: syscall.O_RDWR, Mode: 0o644}, "Report.docx", &out); st != fuse.OK {
		t.Fatalf("Create = %v", st)
	}
	if out.NodeId == first {
		t.Fatal("the new version has the older one's node")
	}
	k.wantShows("the first open", first, a, "10 a, size 10")
	k.wantShows("the created open", out.NodeId, out.Fh, "20 b, size 20")
}

// TestAnOpenTurnsOutOlder has an open get its version just before another
// Session saves the file, and an open of the newer version get ahead of it.
// The newer one keeps the file's node, as this machine can go on to write
// that version, and every open of it has to see that.
func TestAnOpenTurnsOutOlder(t *testing.T) {
	k := newKernel(t)
	node := k.lookup()
	e, err := k.fsys.GetInfo(t.Context(), 3)
	if err != nil {
		t.Fatal(err)
	}
	var older [2]*openFile
	for i := range older {
		f, err := k.fsys.OpenRead(t.Context(), 3)
		if err != nil {
			t.Fatal(err)
		}
		older[i] = &openFile{File: f}
	}
	k.fsys.saveElsewhere()
	newer := k.open(node)

	if k.r.nodes.open(node, older[0]) {
		t.Error("an open of the older version got the newer one's node")
	}
	created := k.r.nodes.create(e, older[1])
	if created == node {
		t.Error("a create that got the older version got the newer one's node")
	}
	if again := k.lookup(); again != node {
		t.Errorf("the file's node went from %#x to %#x, with the newest version open on the first", node, again)
	}
	k.wantShows("the newer open", node, newer, "20 b, size 20")
	fh := k.r.addFile(older[1])
	k.wantShows("the created open", created, fh, "10 a, size 10")
	k.close(created, fh)
	k.r.Forget(created, 1)
	if len(k.r.nodes.made) != 0 {
		t.Errorf("the nodes known are %v, want none", k.r.nodes.made)
	}
}

// TestAnOlderNodeWithoutOpens closes the last open of an older version's
// node. Its version is gone, so a request that still reaches the node is
// answered with ESTALE. What's known of it goes once the kernel has
// forgotten it as often as it was given it.
func TestAnOlderNodeWithoutOpens(t *testing.T) {
	k := newKernel(t)
	a := k.open(k.lookup())
	k.fsys.saveElsewhere()
	second := k.lookup()
	b := k.open(k.lookup())
	k.fsys.saveElsewhere()
	third := k.lookup()

	getattr := func(node uint64) fuse.Status {
		return k.r.GetAttr(nil, &fuse.GetAttrIn{InHeader: fuse.InHeader{NodeId: node}}, &fuse.AttrOut{})
	}
	k.close(3, a)
	if st := getattr(3); st != stale {
		t.Errorf("the attributes of the first node = %v, want ESTALE", st)
	}
	k.r.Forget(second, 1)
	k.wantShows("the second open", second, b, "20 b, size 20")
	k.close(second, b)
	if st := getattr(second); st != stale {
		t.Errorf("the attributes of the second node = %v, want ESTALE", st)
	}
	if len(k.r.nodes.made) != 2 {
		t.Errorf("%d nodes are known, want 2: the kernel still has the second", len(k.r.nodes.made))
	}
	k.r.Forget(second, 1)
	if len(k.r.nodes.made) != 1 || k.r.nodes.made[third] == nil {
		t.Errorf("the nodes known are %v, want only the file's own", k.r.nodes.made)
	}
	k.r.Forget(third, 1)
	k.r.Forget(3, 1)
	if again := k.lookup(); again != third {
		t.Errorf("once the kernel has forgotten them all, the file's node is %#x, want %#x still", again, third)
	}
}

// TestAnOpenClosesAsTheNodeIsLeft has two opens on an older version's node,
// and the one that's asked about it closes just then. The other still has
// that version, so the node is left to it all the same.
func TestAnOpenClosesAsTheNodeIsLeft(t *testing.T) {
	for _, by := range []string{"a lookup", "an open ahead of the metadata"} {
		t.Run(by, func(t *testing.T) {
			k := newKernel(t)
			first := k.lookup()
			a, b := k.open(first), k.open(first)
			closeWhenAsked := func(gen uint64) {
				k.fsys.asked = func(asked uint64) {
					if asked == gen {
						k.fsys.asked = nil
						k.close(first, a)
					}
				}
			}
			if by == "a lookup" {
				k.fsys.saveElsewhere()
				closeWhenAsked(0)
			} else {
				// Asked about itself, as it's not on the others' version.
				k.fsys.ahead = true
				closeWhenAsked(1)
				if _, st := k.tryOpen(first, syscall.O_RDONLY); st != stale {
					t.Fatalf("an open of a newer version = %v, want ESTALE", st)
				}
			}
			second := k.lookup()
			if second == first {
				t.Fatal("the newer version has the node of the older one, which is still open")
			}
			k.wantShows("the open that's left", first, b, "10 a, size 10")
		})
	}
}

// openToWrite opens the node to read and write.
func (k *kernel) openToWrite(node uint64) uint64 {
	k.t.Helper()
	fh, st := k.tryOpen(node, syscall.O_RDWR)
	if st != fuse.OK {
		k.t.Fatalf("Open(%#x) = %v", node, st)
	}
	return fh
}

// resize makes the file size bytes long through an open, as a program's
// writes would.
func (k *kernel) resize(node, fh, size uint64) {
	k.t.Helper()
	in := &fuse.SetAttrIn{SetAttrInCommon: fuse.SetAttrInCommon{InHeader: fuse.InHeader{NodeId: node}, Valid: fuse.FATTR_SIZE | fuse.FATTR_FH, Fh: fh, Size: size}}
	if st := k.r.SetAttr(nil, in, &fuse.AttrOut{}); st != fuse.OK {
		k.t.Fatalf("changing the size through the open = %v", st)
	}
}

// save saves what was written through an open, as its close does.
func (k *kernel) save(node, fh uint64) {
	k.t.Helper()
	if st := k.r.Flush(nil, &fuse.FlushIn{InHeader: fuse.InHeader{NodeId: node}, Fh: fh}); st != fuse.OK {
		k.t.Fatalf("Flush = %v", st)
	}
}

// size asks for the node's size as GetAttr gives it.
func (k *kernel) size(node uint64) (uint64, fuse.Status) {
	var out fuse.AttrOut
	st := k.r.GetAttr(nil, &fuse.GetAttrIn{InHeader: fuse.InHeader{NodeId: node}}, &out)
	return out.Size, st
}

// TestARequestRacesARelease saves a file, and has the release of the open it
// was saved through come while another request asks that open whether it's
// superseded. A program's close doesn't wait for the release, so its next
// step can meet it. The open is closed by the time it answers, so it can't
// have the kernel given the size from when it was opened: programs would read
// the file as cut short, and append at its old end (#726).
func TestARequestRacesARelease(t *testing.T) {
	setattr := func(k *kernel, node uint64, in fuse.SetAttrInCommon) (uint64, fuse.Status) {
		in.NodeId = node
		var out fuse.AttrOut
		st := k.r.SetAttr(nil, &fuse.SetAttrIn{SetAttrInCommon: in}, &out)
		return out.Size, st
	}
	requests := []struct {
		name string
		send func(k *kernel, node uint64) (size uint64, st fuse.Status)
		want uint64
	}{
		{"GetAttr", (*kernel).size, 25},
		{"SetAttr of the times", func(k *kernel, node uint64) (uint64, fuse.Status) {
			return setattr(k, node, fuse.SetAttrInCommon{Valid: fuse.FATTR_MTIME, Mtime: 1})
		}, 25},
		{"SetAttr of the size", func(k *kernel, node uint64) (uint64, fuse.Status) {
			return setattr(k, node, fuse.SetAttrInCommon{Valid: fuse.FATTR_SIZE, Size: 5})
		}, 5},
		{"Open", func(k *kernel, node uint64) (uint64, fuse.Status) {
			if _, st := k.tryOpen(node, syscall.O_RDONLY); st != fuse.OK {
				return 0, st
			}
			return k.size(node)
		}, 25},
	}
	for _, req := range requests {
		for _, another := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, another open left=%t", req.name, another), func(t *testing.T) {
				k := newKernel(t)
				node := k.lookup()
				fh := k.openToWrite(node)
				if another {
					k.open(node)
				}
				k.resize(node, fh, 25)
				k.save(node, fh)
				raced := false
				k.fsys.asked = func(uint64) {
					k.fsys.asked = nil
					raced = true
					k.close(node, fh)
				}
				if size, st := req.send(k, node); st != fuse.OK || size != req.want {
					t.Errorf("%s = %v, size %d; want OK, %d", req.name, st, size, req.want)
				}
				if !raced {
					t.Error("the open wasn't asked, so nothing raced")
				}
			})
		}
	}
}

// TestAnOlderOpenClosesAsItsSizeIsRead closes an open that is on an older
// version once it has said so, before its version's size is read. That size is
// then the one from when it was opened, so what's left decides: the version's
// other open, the file, or nothing if the node was left to that open.
func TestAnOlderOpenClosesAsItsSizeIsRead(t *testing.T) {
	const opened, grown, now = 10, 15, 20
	for _, tt := range []struct {
		name          string
		another, left bool
		size          uint64
		status        fuse.Status
	}{
		{name: "the file is what's left", size: now},
		{name: "the version has another open", another: true, size: grown},
		{name: "the node was left to it", left: true, status: stale},
		{name: "the node was left to both", another: true, left: true, size: grown},
	} {
		t.Run(tt.name, func(t *testing.T) {
			k := newKernel(t)
			node := k.lookup()
			fh := k.open(node)
			if tt.another {
				k.resize(node, k.openToWrite(node), grown)
			}
			k.fsys.saveElsewhere()
			if tt.left && k.lookup() == node {
				t.Fatal("the newer version has the older one's node")
			}
			if size, st := k.size(node); st != fuse.OK || size != opened {
				t.Fatalf("GetAttr before the close = %v, size %d; want OK, %d", st, size, opened)
			}
			k.fsys.askedAt = func() { k.close(node, fh) }
			if size, st := k.size(node); st != tt.status || size != tt.size {
				t.Errorf("GetAttr as the open closes = %v, size %d; want %v, %d", st, size, tt.status, tt.size)
			}
			if k.fsys.askedAt != nil {
				t.Error("the open wasn't asked for its size, so nothing raced")
			}
		})
	}
}

// TestALookupDuringAnOpen has another Session save the file, and the kernel
// look it up, while an open is getting the version from before. The lookup
// may have given the node the newer version's size, so the open can't have
// the node with the older one.
func TestALookupDuringAnOpen(t *testing.T) {
	k := newKernel(t)
	node := k.lookup()
	var looked uint64
	k.fsys.afterOpen = func() {
		k.fsys.saveElsewhere()
		looked = k.lookup()
	}
	if fh, st := k.tryOpen(node, syscall.O_RDONLY); st == fuse.OK && looked == node {
		t.Errorf("the open got the node that the lookup gave the newer version's size: it shows %s", k.shows(node, fh))
	}
	again := k.lookup()
	k.wantShows("the open tried again", again, k.open(again), "20 b, size 20")
	if _, open := k.fsys.openCount(); open != 1 {
		t.Errorf("%d files are open, want 1", open)
	}
}

// TestTruncateByNameIsntRepeated changes a file's size by its name as another
// Session saves it, and the last open of the older version closes. The change
// has been made, to the newer version, so it isn't answered with ESTALE: the
// kernel would make it again.
func TestTruncateByNameIsntRepeated(t *testing.T) {
	k := newKernel(t)
	node := k.lookup()
	a := k.open(node)
	k.fsys.afterTruncate = func() {
		k.fsys.saveElsewhere()
		if k.lookup() == node {
			t.Error("the newer version has the older one's node")
		}
		k.close(node, a)
	}
	in := &fuse.SetAttrIn{SetAttrInCommon: fuse.SetAttrInCommon{InHeader: fuse.InHeader{NodeId: node}, Valid: fuse.FATTR_SIZE, Size: 5}}
	if st := k.r.SetAttr(nil, in, &fuse.AttrOut{}); st != fuse.OK {
		t.Errorf("a size change that was made = %v, want OK", st)
	}
}

// TestTruncateThroughAnOlderOpen changes the size of an older version by the
// file's name, which is for the newer one, and through its open, to the size
// it has, and to the one the file has by now. The open decides on both, and
// the newer version's times are left alone.
func TestTruncateThroughAnOlderOpen(t *testing.T) {
	k := newKernel(t)
	first := k.lookup()
	fh, st := k.tryOpen(first, syscall.O_RDWR)
	if st != fuse.OK {
		t.Fatal(st)
	}
	k.fsys.saveElsewhere()
	in := &fuse.SetAttrIn{SetAttrInCommon: fuse.SetAttrInCommon{InHeader: fuse.InHeader{NodeId: first}, Valid: fuse.FATTR_SIZE, Size: 20}}
	k.fsys.takeLog()
	if st := k.r.SetAttr(nil, in, &fuse.AttrOut{}); st != stale {
		t.Errorf("changing the size by name = %v, want ESTALE", st)
	}
	if log := k.fsys.takeLog(); len(log) != 0 {
		t.Errorf("changing the size by name through the older node did %q", log)
	}
	in.Valid |= fuse.FATTR_FH
	in.Fh = fh
	for _, size := range []uint64{10, 20} {
		in.Size = size
		var out fuse.AttrOut
		if st := k.r.SetAttr(nil, in, &out); st != fuse.OK || out.Size != size {
			t.Errorf("changing the size through the open = %v, size %d; want OK, %d", st, out.Size, size)
		}
		if log := k.fsys.takeLog(); len(log) != 0 {
			t.Errorf("changing the size to %d through the older open did %q to the file", size, log)
		}
	}
	f, _ := k.r.file(fh)
	if got := string(f.File.(*versionedFile).buf); got != "aaaaaaaaaa"+strings.Repeat("\x00", 10) {
		t.Errorf("the older version is %q, want it extended", got)
	}
}

// TestNodesUnderLoad has many threads look up, open, create and close a file
// while another Session saves it. Whatever the order, a node's opens are all on
// one version. None of the newest version's are on a node that was left, as
// what this machine writes through one open must reach the others. Nothing's
// left behind.
func TestNodesUnderLoad(t *testing.T) {
	k := newKernel(t)
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			for i := range 500 {
				if rand.IntN(20) == 0 {
					k.fsys.saveElsewhere()
				}
				var node, fh uint64
				var st fuse.Status
				if rand.IntN(4) == 0 {
					var out fuse.CreateOut
					st = k.r.Create(nil, &fuse.CreateIn{InHeader: fuse.InHeader{NodeId: 1}, Flags: syscall.O_RDWR, Mode: 0o644}, "Report.docx", &out)
					node, fh = out.NodeId, out.Fh
				} else {
					node = k.lookup()
					fh, st = k.tryOpen(node, syscall.O_RDONLY)
				}
				if st == fuse.OK {
					f, _ := k.r.file(fh)
					k.r.nodes.mu.Lock()
					for _, o := range k.r.nodes.opens[node] {
						if !sameVersion(o.File, f.File) {
							t.Errorf("round %d: node %#x has opens of two versions", i, node)
						}
					}
					newest, _ := k.fsys.GetInfo(t.Context(), 3)
					for left := range k.r.nodes.left {
						for _, o := range k.r.nodes.opens[left] {
							if o.File.(*versionedFile).gen == newest.Generation {
								t.Errorf("round %d: node %#x was left with opens of the newest version", i, left)
							}
						}
					}
					k.r.nodes.mu.Unlock()
					k.close(node, fh)
				} else if st != stale {
					t.Errorf("opening it = %v", st)
				}
				k.r.Forget(node, 1)
			}
		})
	}
	wg.Wait()
	if n := &k.r.nodes; len(n.opens) != 0 || len(n.made) > 1 || len(n.left) > 1 {
		t.Errorf("left behind: %d nodes with opens, %d made, %d of older versions", len(n.opens), len(n.made), len(n.left))
	}
	if _, open := k.fsys.openCount(); open != 0 {
		t.Errorf("%d files were left open", open)
	}
}
