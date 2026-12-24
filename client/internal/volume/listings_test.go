package volume

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/andrewheberle/flarefs/client/internal/data"
	"github.com/andrewheberle/flarefs/client/internal/logattr"
	"github.com/andrewheberle/flarefs/client/internal/session"
	"github.com/andrewheberle/flarefs/client/internal/vfs"
	"github.com/andrewheberle/flarefs/client/internal/work"
)

// keepingVolume is a Volume on s that keeps its folder listings at path
// across restarts, which hasn't said its first Hello.
func keepingVolume(t *testing.T, s *server, path string, logger *slog.Logger) *Volume {
	t.Helper()
	root := t.TempDir()
	store, err := data.OpenStore(t.Context(), filepath.Join(root, "chunks"), 64<<20, s, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(store.Close)
	wd, err := work.OpenDir(filepath.Join(root, "work"))
	if err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(store.SetKey(make([]byte, data.KeyLength)), wd.SetKey(make([]byte, work.KeyLength))); err != nil {
		t.Fatal(err)
	}
	v := NewVolume(s, Options{Chunks: store, Uploader: s, Work: wd, Machine: "test-host", Logger: logger,
		Now: func() time.Time { return testTime }, ListingsFile: path})
	t.Cleanup(v.Close)
	return v
}

// cacheKey is a Device's cache key for the Volume.
func cacheKey(b byte) []byte { return bytes.Repeat([]byte{b}, session.CacheKeyLength) }

// keptCursor is the Cursor the listings are kept with.
var keptCursor = &session.Cursor{Seq: 0x0102030405060708, Incarnation: []byte("one"), Emptied: time.Date(2026, 12, 20, 9, 0, 0, 5, time.UTC)}

// keepListings has a Volume on s walk to a.txt, then keep its listings at
// path, as at an unmount.
func keepListings(t *testing.T, s *server, path string) {
	t.Helper()
	v := keepingVolume(t, s, path, nil)
	if c := v.KeptCursor(); c != nil {
		t.Errorf("KeptCursor() = %+v before any were kept", c)
	}
	v.Hello(hello("one"))
	find(t, v, "Docs", "a.txt")
	if err := v.KeepListings(keptCursor, cacheKey(1)); err != nil {
		t.Fatal(err)
	}
}

// walked returns the calls a walk to a.txt through v makes.
func walked(t *testing.T, s *server, v *Volume) []string {
	t.Helper()
	before := len(s.callKinds())
	find(t, v, "Docs", "a.txt")
	return s.callKinds()[before:]
}

// TestListingsKeptAcrossRestarts checks that the listings a Volume keeps
// at an unmount come back at the next start, with their Cursor, so a path
// walk makes no call (ADR 0048).
func TestListingsKeptAcrossRestarts(t *testing.T) {
	s := newServer()
	path := filepath.Join(t.TempDir(), "listings")
	keepListings(t, s, path)

	v := keepingVolume(t, s, path, nil)
	got := v.KeptCursor()
	if got == nil || got.Seq != keptCursor.Seq || !bytes.Equal(got.Incarnation, keptCursor.Incarnation) || !got.Emptied.Equal(keptCursor.Emptied) {
		t.Fatalf("KeptCursor() = %+v, want %+v", got, keptCursor)
	}
	if err := v.RestoreListings(cacheKey(1)); err != nil {
		t.Fatal(err)
	}
	v.Hello(caughtUp("one"))
	if made := walked(t, s, v); len(made) != 0 {
		t.Errorf("the walk made %v, want no calls", made)
	}
}

// TestKeptListingsThatDontOpen checks that listings kept in a file that
// doesn't open, or opens under another key or with another cursor than it
// was sealed with, are discarded: the caches start empty, and the file
// goes.
func TestKeptListingsThatDontOpen(t *testing.T) {
	tests := []struct {
		name   string
		change func(t *testing.T, b []byte) []byte
		// size, if set, is the size the file is made, with zeros.
		size int64
		key  []byte
		// kept is whether the file's Cursor can be read.
		kept bool
	}{
		{name: "not a kept file", change: func(*testing.T, []byte) []byte { return []byte("/home/me/.cache/flarefs") }},
		{name: "cut short", change: func(_ *testing.T, b []byte) []byte { return b[:len(b)-1] }, kept: true},
		{name: "sealed with another key", key: cacheKey(2), kept: true},
		// Its header isn't read, so no damaged file can take all the
		// memory there is.
		{name: "larger than any kept", size: maxListingsSize + 1},
		{
			name: "a tampered cursor",
			change: func(t *testing.T, b []byte) []byte {
				seq := binary.BigEndian.AppendUint64(nil, keptCursor.Seq)
				i := bytes.Index(b, seq)
				if i < 0 {
					t.Fatal("the cursor isn't in the file")
				}
				b[i+7]-- // an earlier change, so more are replayed
				return b
			},
			kept: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := newServer()
			path := filepath.Join(t.TempDir(), "listings")
			keepListings(t, s, path)
			if tt.change != nil {
				b, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, tt.change(t, b), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if tt.size != 0 {
				if err := os.Truncate(path, tt.size); err != nil {
					t.Fatal(err)
				}
			}
			key := tt.key
			if key == nil {
				key = cacheKey(1)
			}
			var logs bytes.Buffer
			v := keepingVolume(t, s, path, slog.New(logattr.Redacting(slog.NewTextHandler(&logs, nil))))
			if got := v.KeptCursor() != nil; got != tt.kept {
				t.Fatalf("KeptCursor() = %+v", v.KeptCursor())
			}
			if tt.kept {
				if err := v.RestoreListings(key); err == nil {
					t.Fatal("restored them")
				}
			}
			if _, err := os.Stat(path); !errors.Is(err, fs.ErrNotExist) {
				t.Errorf("the file is still there: %v", err)
			}
			if strings.Contains(logs.String(), filepath.Dir(path)) {
				t.Errorf("the log shows the cache folder:\n%s", logs.String())
			}
			v.Hello(hello("one"))
			if made := walked(t, s, v); !slices.Equal(made, []string{"lookup", "read_dir", "read_dir"}) {
				t.Errorf("the walk made %v, want every call", made)
			}
		})
	}
}

// TestNoCursorKeepsNoListings checks that an unmount with no Cursor, as
// after a call that may have changed the Volume got no reply, writes
// nothing.
func TestNoCursorKeepsNoListings(t *testing.T) {
	s := newServer()
	path := filepath.Join(t.TempDir(), "listings")
	v := keepingVolume(t, s, path, nil)
	v.Hello(hello("one"))
	find(t, v, "Docs", "a.txt")
	if err := v.KeepListings(nil, cacheKey(1)); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("wrote %s: %v", path, err)
	}
}

// TestKeptListingsWaitForTimesSentAhead keeps the listings while a change
// of a file's times, recorded ahead of its reply, is unanswered. Once the
// Session is closed it never will be, so what was recorded can't be relied
// on, and the file's folder isn't kept.
func TestKeptListingsWaitForTimesSentAhead(t *testing.T) {
	s := newServer()
	path := filepath.Join(t.TempDir(), "listings")
	v := keepingVolume(t, s, path, nil)
	v.Hello(hello("one"))
	a := find(t, v, "Docs", "a.txt")
	hold := make(chan struct{})
	s.mu.Lock()
	s.holdReplies, s.replyErr = hold, session.ErrClosed
	s.mu.Unlock()
	written := time.Unix(2_000, 0)
	if _, err := v.SetInfo(t.Context(), a.ID, vfs.Info{Written: &written}); err != nil {
		t.Fatal(err)
	}
	// The Session closes, and the reply never comes.
	time.AfterFunc(50*time.Millisecond, func() { close(hold) })
	if err := v.KeepListings(keptCursor, cacheKey(1)); err != nil {
		t.Fatal(err)
	}

	next := keepingVolume(t, s, path, nil)
	if err := next.RestoreListings(cacheKey(1)); err != nil {
		t.Fatal(err)
	}
	next.Hello(caughtUp("one"))
	if made := walked(t, s, next); !slices.Equal(made, []string{"read_dir"}) {
		t.Errorf("the walk made %v, want a listing of Docs", made)
	}
}
