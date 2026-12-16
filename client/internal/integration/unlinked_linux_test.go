//go:build integration && linux

package integration

import (
	"bytes"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// TestUnlinkedFileStaysUsable checks that a file whose name has gone works
// through its open file descriptors until they're closed (#402).
func TestUnlinkedFileStaysUsable(t *testing.T) {
	m := startMount(t, "")
	remove := func(t *testing.T, path string) {
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
	}
	tests := []struct {
		name string
		// flag opens the file, which has content already unless it's
		// O_CREATE.
		flag int
		// lose takes the file's name.
		lose func(t *testing.T, path string)
		// now is what the name reads afterwards, or empty if it's gone.
		now string
	}{
		{"created", os.O_CREATE | os.O_EXCL | os.O_RDWR, remove, ""},
		{"opened for writing", os.O_RDWR, remove, ""},
		{"opened for reading", os.O_RDONLY, remove, ""},
		{"its folder removed too", os.O_RDWR, func(t *testing.T, path string) {
			remove(t, path)
			remove(t, filepath.Dir(path))
		}, ""},
		{"replaced by a rename", os.O_RDWR, func(t *testing.T, path string) {
			if err := writeFile(path+".new", []byte("another file")); err != nil {
				t.Fatal(err)
			}
			if err := os.Rename(path+".new", path); err != nil {
				t.Fatal(err)
			}
		}, "another file"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := m.path(filepath.Base(t.Name()))
			if err := os.Mkdir(dir, 0o755); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(dir, "scratch.bin")
			want := []byte("hello, world")
			if tt.flag&os.O_CREATE == 0 {
				if err := writeFile(path, want); err != nil {
					t.Fatal(err)
				}
			}
			f, err := os.OpenFile(path, tt.flag, 0o644)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = f.Close() }()
			if tt.flag&os.O_CREATE != 0 {
				if _, err := f.Write(want); err != nil {
					t.Fatal(err)
				}
			}
			tt.lose(t, path)

			check := func(when string, want []byte) {
				t.Helper()
				fi, err := f.Stat()
				if err != nil {
					t.Fatalf("fstat %s: %v", when, err)
				}
				if fi.Size() != int64(len(want)) {
					t.Errorf("fstat %s: size %d, want %d", when, fi.Size(), len(want))
				}
				if n := fi.Sys().(*syscall.Stat_t).Nlink; n != 0 {
					t.Errorf("fstat %s: %d links, want 0", when, n)
				}
				got, err := io.ReadAll(io.NewSectionReader(f, 0, 1<<20))
				if err != nil || !bytes.Equal(got, want) {
					t.Errorf("read %s = %q, %v, want %q", when, got, err, want)
				}
			}
			check("once its name has gone", want)
			if tt.flag&os.O_RDWR != 0 {
				if _, err := f.WriteAt([]byte("HELLO"), 0); err != nil {
					t.Fatal(err)
				}
				check("after a write", []byte("HELLO, world"))
				if err := f.Truncate(5); err != nil {
					t.Fatal(err)
				}
				check("after a truncate", []byte("HELLO"))
				if err := f.Sync(); err != nil {
					t.Fatal(err)
				}
				check("after a sync", []byte("HELLO"))
			}
			if err := f.Close(); err != nil {
				t.Errorf("close: %v", err)
			}
			b, err := os.ReadFile(path)
			if tt.now == "" && !errors.Is(err, fs.ErrNotExist) {
				t.Errorf("its name now reads %q, %v, want it gone", b, err)
			}
			if tt.now != "" && (err != nil || string(b) != tt.now) {
				t.Errorf("its name now reads %q, %v, want %q", b, err, tt.now)
			}
		})
	}
}

// TestUnlinkedFileIsntBroughtBack checks that changes to a file unlinked on
// this machine aren't saved beside where it was, whether the connection drops
// or the client crashes while it's still open (#402).
func TestUnlinkedFileIsntBroughtBack(t *testing.T) {
	cache := t.TempDir()
	a := startMount(t, cache)
	b := startMount(t, "")
	dir := "unlinked-scratch"
	if err := os.Mkdir(a.path(dir), 0o755); err != nil {
		t.Fatal(err)
	}
	// scratch returns an open file with unsaved changes and no name.
	scratch := func(m *mount, name string) *os.File {
		t.Helper()
		path := filepath.Join(m.path(dir), name)
		if err := writeFile(path, []byte("the first save")); err != nil {
			t.Fatal(err)
		}
		f, err := os.OpenFile(path, os.O_RDWR, 0)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.WriteAt([]byte("CHANGED"), 0); err != nil {
			t.Fatal(err)
		}
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
		return f
	}
	empty := func(when string) {
		t.Helper()
		entries, err := os.ReadDir(b.path(dir))
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range entries {
			t.Errorf("%s, the folder has %q", when, e.Name())
		}
	}

	f := scratch(a, "dropped.bin")
	env.proxy.cut()
	eventually(t, 15*time.Second, "a reconnects", func() bool {
		return strings.Contains(a.logText(), "msg=reconnected")
	})
	if _, err := f.WriteAt([]byte("AGAIN"), 0); err != nil {
		t.Errorf("write after the reconnect: %v", err)
	}
	if err := f.Sync(); err != nil {
		t.Errorf("sync after the reconnect: %v", err)
	}
	if err := f.Close(); err != nil {
		t.Errorf("close after the reconnect: %v", err)
	}
	// A save that follows reaches b after anything the close sent.
	settle := func(m *mount, name string) {
		t.Helper()
		if err := writeFile(m.path(name), []byte(name)); err != nil {
			t.Fatal(err)
		}
		eventually(t, 10*time.Second, "b sees "+name, func() bool { return contentIs(b.path(name), []byte(name)) })
	}
	settle(a, "unlinked-after-drop.txt")
	empty("after a dropped connection")

	g := scratch(a, "crashed.bin")
	a.kill()
	_ = g.Close()
	a = startMount(t, cache)
	// Recovery runs in the background: wait until it has removed what the
	// crash left.
	eventually(t, 10*time.Second, "the leftover Working copy goes", func() bool {
		left, err := filepath.Glob(filepath.Join(cache, "work", volume, "*.json"))
		return err == nil && len(left) == 0
	})
	settle(a, "unlinked-after-crash.txt")
	empty("after a crash")
}
