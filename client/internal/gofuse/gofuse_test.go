//go:build linux

package gofuse

import (
	"context"
	"errors"
	"fmt"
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

// fakeFS is a fixed tree, counting lookups so tests can see the kernel's
// caching and invalidation.
type fakeFS struct {
	mu      sync.Mutex
	entries map[uint64]vfs.Entry
	lookups map[string]int
}

func newFakeFS() *fakeFS {
	t0 := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	return &fakeFS{
		lookups: map[string]int{},
		entries: map[uint64]vfs.Entry{
			1: {ID: 1, Folder: true, Written: t0, Changed: t0},
			2: {ID: 2, Parent: 1, Name: "Docs", Folder: true, Written: t0, Changed: t0},
			3: {ID: 3, Parent: 1, Name: "Report.docx", Size: 1234, Written: t0, Changed: t0},
			4: {ID: 4, Parent: 2, Name: "readonly.txt", Size: 1, Attributes: vfs.AttributeReadOnly, Written: t0, Changed: t0},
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

func (f *fakeFS) lookupCount(name string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.lookups[name]
}

// mount mounts fsys in a temporary folder, or skips the test where FUSE
// isn't available.
func mount(t *testing.T, fsys vfs.FileSystem, timeout time.Duration) (string, *Mount) {
	t.Helper()
	if _, err := os.Stat("/dev/fuse"); err != nil {
		t.Skip("no /dev/fuse")
	}
	if _, err := exec.LookPath("fusermount3"); err != nil {
		if _, err := exec.LookPath("fusermount"); err != nil {
			t.Skip("no fusermount")
		}
	}
	dir := t.TempDir()
	m, err := New(dir, fsys, Options{UID: uint32(os.Getuid()), GID: uint32(os.Getgid()), Timeout: timeout})
	if err != nil {
		t.Skipf("can't mount here: %v", err)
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
	dir, _ := mount(t, newFakeFS(), time.Minute)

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
		{"read-only mount", func(t *testing.T) {
			err := os.WriteFile(filepath.Join(dir, "new.txt"), []byte("x"), 0o644)
			if !errors.Is(err, syscall.EROFS) {
				t.Errorf("err = %v, want EROFS", err)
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
