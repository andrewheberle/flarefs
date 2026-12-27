package volume

import (
	"testing"

	flarefsv1 "github.com/andrewheberle/flarefs/client/internal/gen/flarefs/v1"
	"github.com/andrewheberle/flarefs/client/internal/vfs"
)

// lastOpen returns the last Open the server got.
func (s *server) lastOpen() *flarefsv1.Open {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.opens[len(s.opens)-1]
}

// readWhole reads all of a small file through h.
func readWhole(t *testing.T, h vfs.File) string {
	t.Helper()
	buf := make([]byte, 64)
	n, _ := h.ReadAt(t.Context(), buf, 0)
	return string(buf[:n])
}

// TestOpenBringsExtents checks that the first read or write through an open
// makes no GetExtents, as the Open's reply had the file's extents (#512).
func TestOpenBringsExtents(t *testing.T) {
	readOnly := vfs.OpenRequest{Path: aPath, Disposition: vfs.DispositionOpen, Want: vfs.WantFile,
		Access: vfs.Access{Read: true}, Share: vfs.Access{Read: true, Write: true}}
	tests := []struct {
		name string
		use  func(t *testing.T, fsys *FS)
	}{
		{"a write through a POSIX open", func(t *testing.T, fsys *FS) {
			h, err := fsys.OpenWrite(t.Context(), 3, true)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = h.Close() }()
			mustWrite(t, h, "O", 0)
			if got := readWhole(t, h); got != "Original" {
				t.Errorf("read %q", got)
			}
		}},
		{"a create that finds a file", func(t *testing.T, fsys *FS) {
			_, h, err := fsys.Create(t.Context(), 2, "a.txt", vfs.CreateOptions{Read: true})
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = h.Close() }()
			if got := readWhole(t, h); got != "original" {
				t.Errorf("read %q", got)
			}
		}},
		{"a read through a classic open", func(t *testing.T, fsys *FS) {
			_, h := mustOpen(t, fsys, readOnly)
			defer func() { _ = h.Close() }()
			if got := readWhole(t, h); got != "original" {
				t.Errorf("read %q", got)
			}
		}},
		{"a read through a classic open of a file the cache knows", func(t *testing.T, fsys *FS) {
			if _, err := fsys.Resolve(t.Context(), aPath); err != nil {
				t.Fatal(err)
			}
			_, h := mustOpen(t, fsys, readOnly)
			defer func() { _ = h.Close() }()
			if got := readWhole(t, h); got != "original" {
				t.Errorf("read %q", got)
			}
		}},
	}
	for _, tt := range tests {
		for _, older := range []bool{false, true} {
			name, want := tt.name, 0
			if older {
				// It's asked for when it's needed.
				name, want = name+", from an older server", 1
			}
			t.Run(name, func(t *testing.T) {
				s := newServer()
				s.noOpenExtents = older
				fsys := newWriteFS(t, s, t.TempDir())
				tt.use(t, fsys)
				if got := countOf(s.callKinds(), "get_extents"); got != want {
					t.Errorf("%d GetExtents, want %d", got, want)
				}
			})
		}
	}
}

// TestOpenAsksForExtentsSince checks which opens ask for the file's extents,
// and since which Generation.
func TestOpenAsksForExtentsSince(t *testing.T) {
	open := func(d vfs.Disposition, want vfs.Want, a vfs.Access) vfs.OpenRequest {
		return vfs.OpenRequest{Path: aPath, Disposition: d, Want: want, Access: a, Share: vfs.Access{Read: true}}
	}
	readWrite := vfs.Access{Read: true, Write: true}
	since := func(gen uint64) *uint64 { return &gen }
	tests := []struct {
		name string
		// read is whether the file was read here before.
		read bool
		req  vfs.OpenRequest
		want *uint64
	}{
		{"nothing held", false, open(vfs.DispositionOpen, vfs.WantFile, readWrite), since(0)},
		{"the extents held", true, open(vfs.DispositionOpen, vfs.WantFile, readWrite), since(1)},
		{"to read, whatever it is", true, open(vfs.DispositionOpenIf, vfs.WantAny, vfs.Access{Read: true}), since(1)},
		{"to delete", true, open(vfs.DispositionOpen, vfs.WantFile, vfs.Access{Delete: true}), nil},
		{"to overwrite", true, open(vfs.DispositionOverwriteIf, vfs.WantFile, readWrite), nil},
		{"to supersede", true, open(vfs.DispositionSupersede, vfs.WantFile, readWrite), nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := newServer()
			fsys := newWriteFS(t, s, t.TempDir())
			if tt.read {
				r, err := fsys.OpenRead(t.Context(), 3)
				if err != nil {
					t.Fatal(err)
				}
				_ = r.Close()
			}
			_, h := mustOpen(t, fsys, tt.req)
			defer func() { _ = h.Close() }()
			got := s.lastOpen().ExtentsSince
			if (got == nil) != (tt.want == nil) || got != nil && *got != *tt.want {
				t.Errorf("the Open asked for extents since %v, want %v", got, tt.want)
			}
		})
	}
}

// TestOpenBringsWhatChangedSince checks that an open of a file another
// Session saved reads the new content without a GetExtents, before the push
// of the save arrives and after it.
func TestOpenBringsWhatChangedSince(t *testing.T) {
	for _, pushed := range []bool{false, true} {
		name := "before the push"
		if pushed {
			name = "after the push"
		}
		t.Run(name, func(t *testing.T) {
			s := newServer()
			fsys := newWriteFS(t, s, t.TempDir())
			r, err := fsys.OpenRead(t.Context(), 3)
			if err != nil {
				t.Fatal(err)
			}
			_ = r.Close()
			s.commitElsewhere(3, []byte("theirs"))
			if pushed {
				fsys.Apply([]*flarefsv1.Change{s.contentChange(3)})
			}
			asked := countOf(s.callKinds(), "get_extents")
			h, err := fsys.OpenWrite(t.Context(), 3, true)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = h.Close() }()
			if got := readWhole(t, h); got != "theirs" {
				t.Errorf("read %q, want the other Session's save", got)
			}
			if got := countOf(s.callKinds(), "get_extents") - asked; got != 0 {
				t.Errorf("%d GetExtents, want none", got)
			}
		})
	}
}

// TestReconnectAsksForNoExtents checks that registering a Handle again after
// a reconnect doesn't ask for the extents: the open has read what it needs.
func TestReconnectAsksForNoExtents(t *testing.T) {
	s := newServer()
	fsys := newWriteFS(t, s, t.TempDir())
	h, err := fsys.OpenWrite(t.Context(), 3, true)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = h.Close() }()
	if s.lastOpen().ExtentsSince == nil {
		t.Fatal("the program's open didn't ask for the extents")
	}
	fsys.Reconnected(false)
	if _, err := h.(*handle).registered(t.Context()); err != nil {
		t.Fatal(err)
	}
	s.mu.Lock()
	n := len(s.opens)
	s.mu.Unlock()
	if n != 2 || s.lastOpen().ExtentsSince != nil {
		t.Errorf("%d Opens, the last asking for extents since %v: want 2, and not asking", n, s.lastOpen().ExtentsSince)
	}
}
