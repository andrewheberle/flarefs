//go:build linux

package gofuse

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/andrewheberle/flarefs/client/internal/vfs"
)

// fakeFS is a tree in memory. It counts lookups, so tests can see the
// kernel's caching and invalidation, and logs the changes made to it.
type fakeFS struct {
	mu       sync.Mutex
	entries  map[uint64]vfs.Entry
	contents map[uint64][]byte
	lookups  map[string]int
	opens    int
	open     int
	nextID   uint64
	log      []string
	writers  []*fakeFile
	// readErr, if set, is what reads fail with.
	readErr error
}

func newFakeFS() *fakeFS {
	t0 := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	return &fakeFS{
		nextID:   100,
		lookups:  map[string]int{},
		contents: map[uint64][]byte{3: bytes.Repeat([]byte("0123456789"), 124)[:1234]},
		entries: map[uint64]vfs.Entry{
			1: {ID: 1, Folder: true, Written: t0, Changed: t0},
			2: {ID: 2, Parent: 1, Name: "Docs", Folder: true, Written: t0, Changed: t0},
			3: {ID: 3, Parent: 1, Name: "Report.docx", Size: 1234, Written: t0, Changed: t0},
			4: {ID: 4, Parent: 2, Name: "readonly.txt", Attributes: vfs.AttributeReadOnly, Written: t0, Changed: t0},
		},
	}
}

func (f *fakeFS) Lookup(_ context.Context, parent uint64, name string) (vfs.Entry, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.lookups[name]++
	for _, e := range f.entries {
		if e.Parent == parent && e.ID != 1 && e.Name == name {
			return e, nil
		}
	}
	return vfs.Entry{}, fmt.Errorf("%s: %w", name, fs.ErrNotExist)
}

func (f *fakeFS) GetInfo(_ context.Context, id uint64) (vfs.Entry, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	e, ok := f.entries[id]
	if !ok {
		return vfs.Entry{}, fs.ErrNotExist
	}
	return e, nil
}

func (f *fakeFS) ReadDir(_ context.Context, folder uint64) ([]vfs.Entry, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []vfs.Entry
	for _, e := range f.entries {
		if e.Parent == folder && e.ID != 1 {
			out = append(out, e)
		}
	}
	slices.SortFunc(out, func(a, b vfs.Entry) int { return int(a.ID) - int(b.ID) })
	return out, nil
}

func (f *fakeFS) OpenRead(_ context.Context, id uint64) (vfs.File, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	e, ok := f.entries[id]
	if !ok {
		return nil, fs.ErrNotExist
	}
	if e.Folder {
		return nil, vfs.ErrIsFolder
	}
	return f.newFile(id, false), nil
}

// fakeFile works on a copy of the content taken when it was opened, which
// Flush saves, if it was written, and logs.
type fakeFile struct {
	fs       *fakeFS
	id       uint64
	writable bool

	mu    sync.Mutex
	buf   []byte
	dirty bool
}

func (f *fakeFS) newFile(id uint64, writable bool) *fakeFile {
	f.opens++
	f.open++
	ff := &fakeFile{fs: f, id: id, writable: writable, buf: slices.Clone(f.contents[id])}
	if writable {
		f.writers = append(f.writers, ff)
	}
	return ff
}

func (f *fakeFile) ReadAt(_ context.Context, p []byte, off int64) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.fs.mu.Lock()
	err := f.fs.readErr
	f.fs.mu.Unlock()
	if err != nil {
		return 0, err
	}
	return bytes.NewReader(f.buf).ReadAt(p, off)
}

func (f *fakeFile) WriteAt(_ context.Context, p []byte, off int64) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.writable {
		return 0, vfs.ErrNotWritable
	}
	if end := int(off) + len(p); end > len(f.buf) {
		f.buf = append(f.buf, make([]byte, end-len(f.buf))...)
	}
	copy(f.buf[off:], p)
	f.dirty = true
	return len(p), nil
}

func (f *fakeFile) Truncate(_ context.Context, size int64) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.writable {
		return vfs.ErrNotWritable
	}
	f.buf = append(f.buf, make([]byte, max(0, int(size)-len(f.buf)))...)[:size]
	f.dirty = true
	return nil
}

func (f *fakeFile) Flush(context.Context) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.dirty {
		return nil
	}
	f.dirty = false
	f.fs.mu.Lock()
	defer f.fs.mu.Unlock()
	f.fs.contents[f.id] = slices.Clone(f.buf)
	e := f.fs.entries[f.id]
	e.Size = uint64(len(f.buf))
	f.fs.entries[f.id] = e
	f.fs.logf("commit %d %q", f.id, f.buf)
	return nil
}

func (f *fakeFile) Close() error {
	f.fs.mu.Lock()
	defer f.fs.mu.Unlock()
	f.fs.open--
	f.fs.writers = slices.DeleteFunc(f.fs.writers, func(w *fakeFile) bool { return w == f })
	return nil
}

// setContent replaces a file's content, as a commit elsewhere would.
func (f *fakeFS) setContent(id uint64, b []byte) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.contents[id] = b
	e := f.entries[id]
	e.Size = uint64(len(b))
	e.Generation++
	f.entries[id] = e
}

func (f *fakeFS) openCount() (opens, open int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.opens, f.open
}

func (f *fakeFS) lookupCount(name string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.lookups[name]
}

// cantMount skips a test that can't mount here, giving the reason. In CI,
// where a skip wouldn't show, it fails the test.
func cantMount(t *testing.T, reason string) {
	t.Helper()
	if os.Getenv("CI") != "" {
		t.Fatalf("can't mount here: %s", reason)
	}
	t.Skipf("can't mount here: %s", reason)
}

// mount mounts fsys in a temporary folder. Where FUSE isn't available, it
// skips the test, or fails it in CI.
func mount(t *testing.T, fsys vfs.FileSystem, timeout time.Duration) (string, *Mount) {
	t.Helper()
	if _, err := os.Stat("/dev/fuse"); err != nil {
		cantMount(t, "no /dev/fuse")
	}
	if _, err := exec.LookPath("fusermount3"); err != nil {
		if _, err := exec.LookPath("fusermount"); err != nil {
			cantMount(t, "no fusermount")
		}
	}
	dir := t.TempDir()
	m, err := New(dir, fsys, Options{UID: uint32(os.Getuid()), GID: uint32(os.Getgid()), Timeout: timeout})
	if err != nil {
		cantMount(t, err.Error())
	}
	t.Cleanup(func() {
		if err := m.Unmount(); err != nil {
			t.Errorf("Unmount: %v", err)
		}
		m.Wait()
	})
	return dir, m
}

func TestMount(t *testing.T) {
	f := newFakeFS()
	dir, _ := mount(t, f, time.Minute)

	tests := []struct {
		name  string
		check func(t *testing.T)
	}{
		{"stat a file", func(t *testing.T) {
			fi, err := os.Stat(filepath.Join(dir, "Report.docx"))
			if err != nil {
				t.Fatal(err)
			}
			if fi.Size() != 1234 || fi.Mode() != 0o644 || !fi.ModTime().Equal(time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)) {
				t.Errorf("got size %d, mode %v, time %v", fi.Size(), fi.Mode(), fi.ModTime())
			}
			st, ok := fi.Sys().(*syscall.Stat_t)
			if !ok || st.Ino != 3 || st.Uid != uint32(os.Getuid()) {
				t.Errorf("stat = %+v", fi.Sys())
			}
		}},
		{"stat a folder", func(t *testing.T) {
			fi, err := os.Stat(filepath.Join(dir, "Docs"))
			if err != nil || fi.Mode() != fs.ModeDir|0o755 {
				t.Fatalf("got %v, %v", fi, err)
			}
		}},
		{"read-only file", func(t *testing.T) {
			fi, err := os.Stat(filepath.Join(dir, "Docs", "readonly.txt"))
			if err != nil || fi.Mode() != 0o444 {
				t.Fatalf("got %v, %v", fi, err)
			}
		}},
		{"list the root", func(t *testing.T) {
			entries, err := os.ReadDir(dir)
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, e := range entries {
				got = append(got, fmt.Sprintf("%s:%v", e.Name(), e.IsDir()))
			}
			if want := []string{"Docs:true", "Report.docx:false"}; !slices.Equal(got, want) {
				t.Errorf("ReadDir = %v, want %v", got, want)
			}
		}},
		{"not found", func(t *testing.T) {
			if _, err := os.Stat(filepath.Join(dir, "Thumbs.db")); !errors.Is(err, fs.ErrNotExist) {
				t.Errorf("err = %v", err)
			}
		}},
		{"read a file", func(t *testing.T) {
			got, err := os.ReadFile(filepath.Join(dir, "Report.docx"))
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(got, f.contents[3]) {
				t.Errorf("read %d bytes that differ from the content", len(got))
			}
		}},
		{"read at an offset", func(t *testing.T) {
			file, err := os.Open(filepath.Join(dir, "Report.docx"))
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = file.Close() }()
			p := make([]byte, 10)
			n, err := file.ReadAt(p, 1230)
			if n != 4 || string(p[:n]) != "0123" || !errors.Is(err, io.EOF) {
				t.Errorf("got %q, %v", p[:n], err)
			}
		}},
		{"empty file", func(t *testing.T) {
			got, err := os.ReadFile(filepath.Join(dir, "Docs", "readonly.txt"))
			if err != nil || len(got) != 0 {
				t.Errorf("got %q, %v", got, err)
			}
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, tt.check)
	}
}

func TestNotFoundIsCachedUntilInvalidated(t *testing.T) {
	f := newFakeFS()
	dir, m := mount(t, f, time.Minute)
	path := filepath.Join(dir, "Thumbs.db")
	for range 3 {
		if _, err := os.Stat(path); !errors.Is(err, fs.ErrNotExist) {
			t.Fatal(err)
		}
	}
	if n := f.lookupCount("Thumbs.db"); n != 1 {
		t.Fatalf("%d lookups, want 1: the kernel should cache not found", n)
	}

	// Another Session creates it: the push invalidates the kernel's entry.
	f.mu.Lock()
	f.entries[9] = vfs.Entry{ID: 9, Parent: 1, Name: "Thumbs.db", Size: 9}
	f.mu.Unlock()
	m.Invalidator().InvalidateEntry(1, "Thumbs.db")
	deadline := time.Now().Add(5 * time.Second)
	for {
		fi, err := os.Stat(path)
		if err == nil && fi.Size() == 9 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("still %v, %v after the invalidation", fi, err)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestReopenSeesNewContent(t *testing.T) {
	f := newFakeFS()
	dir, m := mount(t, f, time.Minute)
	path := filepath.Join(dir, "Report.docx")
	if _, err := os.ReadFile(path); err != nil {
		t.Fatal(err)
	}
	// The kernel releases a file after close returns, so wait for it.
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		opens, open := f.openCount()
		if opens == 1 && open == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("%d opens, %d still open, want 1 and 0", opens, open)
		}
	}

	// Another Session commits new content: the push invalidates the inode.
	f.setContent(3, []byte("new content"))
	m.Invalidator().InvalidateInode(3)
	deadline := time.Now().Add(5 * time.Second)
	for {
		got, err := os.ReadFile(path)
		if err == nil && string(got) == "new content" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("still %q, %v after the invalidation", got, err)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// TestDropContent checks that a file open as DropContent is called is read
// from the FileSystem again, not from the kernel's cache.
func TestDropContent(t *testing.T) {
	f := newFakeFS()
	dir, m := mount(t, f, time.Minute)
	file, err := os.Open(filepath.Join(dir, "Report.docx"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = file.Close() }()
	got := make([]byte, 10)
	if _, err := file.ReadAt(got, 0); err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	f.readErr = vfs.ErrSignedOut
	f.mu.Unlock()
	if _, err := file.ReadAt(got, 0); err != nil {
		t.Fatalf("the kernel didn't cache the content: %v", err)
	}

	m.Invalidator().(vfs.ContentDropper).DropContent()
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		// Some kernels make any failure to fill their cache EIO.
		if _, err := file.ReadAt(got, 0); errors.Is(err, fs.ErrPermission) || errors.Is(err, syscall.EIO) {
			break
		} else if time.Now().After(deadline) {
			t.Fatalf("reading after DropContent = %v, want it refused", err)
		}
	}
}

// add puts e in the tree, as another Session's create would.
func (f *fakeFS) add(e vfs.Entry) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.entries[e.ID] = e
}

// remove takes id out of the tree, as another Session's delete would.
func (f *fakeFS) remove(id uint64) {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.entries, id)
}

func TestRewindListsTheFolderAgain(t *testing.T) {
	tests := []struct {
		name string
		// readFirst is whether a whole pass is read before the change.
		readFirst bool
	}{
		// As stress-ng's dir stressor does.
		{"rewinddir straight after opendir", false},
		{"rewinddir after a pass", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFakeFS()
			dir, _ := mount(t, f, time.Minute)
			d, err := os.Open(filepath.Join(dir, "Docs"))
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = d.Close() }()
			if tt.readFirst {
				if names, err := d.Readdirnames(-1); err != nil || !slices.Equal(names, []string{"readonly.txt"}) {
					t.Fatalf("first listing = %q, %v", names, err)
				}
			}
			f.add(vfs.Entry{ID: 50, Parent: 2, Name: "new.txt"})
			f.remove(4)
			// rewinddir
			if _, err := d.Seek(0, io.SeekStart); err != nil {
				t.Fatal(err)
			}
			names, err := d.Readdirnames(-1)
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(names, []string{"new.txt"}) {
				t.Errorf("listing after rewinddir = %q, want the folder as it is now: [new.txt]", names)
			}
		})
	}
}
