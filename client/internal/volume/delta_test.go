package volume

import (
	"bytes"
	"encoding/json"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"

	"github.com/andrewheberle/flarefs/client/internal/data"
	flarefsv1 "github.com/andrewheberle/flarefs/client/internal/gen/flarefs/v1"
	"github.com/andrewheberle/flarefs/client/internal/tracing"
	"github.com/andrewheberle/flarefs/client/internal/vfs"
	"github.com/andrewheberle/flarefs/client/internal/work"
	"google.golang.org/protobuf/proto"
)

// takingDeltas has the file system send only what changed, as for a server
// that takes deltas (ADR 0039).
func takingDeltas(o *Options) { o.AcceptsDeltas = func() bool { return true } }

// baseOf is pieces as the extents of a Generation.
func baseOf(pieces []work.Piece) []data.Extent {
	base := make([]data.Extent, len(pieces))
	for i, p := range pieces {
		base[i] = data.Extent{Hash: p.Hash, Offset: p.Offset, Length: p.Length}
	}
	return base
}

// piecesOf lays out pieces with the given names and lengths, one after
// another. The same name is the same content.
func piecesOf(names string, length func(i int) uint32) []work.Piece {
	var pieces []work.Piece
	var off int64
	for i := range len(names) {
		p := work.Piece{Hash: [32]byte{names[i]}, Offset: off, Length: length(i)}
		pieces = append(pieces, p)
		off += int64(p.Length)
	}
	return pieces
}

func TestSplicesOf(t *testing.T) {
	ten := func(int) uint32 { return 10 }
	// at and remove of each splice, and the names it inserts.
	type splice struct {
		at, remove uint32
		insert     string
	}
	tests := []struct {
		name         string
		base, pieces []work.Piece
		want         []splice
		whole        bool
	}{
		{name: "nothing changed", base: piecesOf("abcdef", ten), pieces: piecesOf("abcdef", ten)},
		{name: "one replaced", base: piecesOf("abcdef", ten), pieces: piecesOf("abXdef", ten), want: []splice{{2, 1, "X"}}},
		{name: "the first replaced", base: piecesOf("abcdef", ten), pieces: piecesOf("Xbcdef", ten), want: []splice{{0, 1, "X"}}},
		{name: "two apart", base: piecesOf("abcdef", ten), pieces: piecesOf("aXcdYf", ten), want: []splice{{1, 1, "X"}, {4, 1, "Y"}}},
		{name: "appended", base: piecesOf("abcdef", ten), pieces: piecesOf("abcdefXY", ten), want: []splice{{6, 0, "XY"}}},
		{name: "truncated", base: piecesOf("abcdef", ten), pieces: piecesOf("abcd", ten), want: []splice{{4, 2, ""}}},
		{
			name: "one cut into two",
			base: piecesOf("abcdef", ten),
			pieces: piecesOf("abXYdef", func(i int) uint32 {
				if i == 2 || i == 3 {
					return 5
				}
				return 10
			}),
			want: []splice{{2, 1, "XY"}},
		},
		{
			name: "two joined into one",
			base: piecesOf("abcdef", ten),
			pieces: piecesOf("abXef", func(i int) uint32 {
				if i == 2 {
					return 20
				}
				return 10
			}),
			want: []splice{{2, 2, "X"}},
		},
		{name: "all replaced", base: piecesOf("abcdef", ten), pieces: piecesOf("UVWXYZ", ten), whole: true},
		{name: "every other replaced", base: piecesOf("abcdef", ten), pieces: piecesOf("XbYdZf", ten), whole: true},
		{name: "emptied", base: piecesOf("abcdef", ten), whole: true},
		{name: "from empty", pieces: piecesOf("abcdef", ten), whole: true},
		{name: "empty still", whole: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			splices, ok := splicesOf(baseOf(tt.base), tt.pieces)
			if ok == tt.whole {
				t.Fatalf("splices %v, %v, want the whole list: %v", splices, ok, tt.whole)
			}
			var got []splice
			for _, sp := range splices {
				s := splice{at: sp.GetAt(), remove: sp.GetRemove()}
				for _, e := range sp.GetInsert() {
					s.insert += string(e.GetSha256()[:1])
				}
				got = append(got, s)
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("splices %v, want %v", got, tt.want)
			}
		})
	}
}

// TestSplicesMakeTheList checks that the splices between random lists make
// the one from the other, in a message no larger than the whole list.
func TestSplicesMakeTheList(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 1))
	sent := 0
	for range 2000 {
		n := 1 + r.IntN(60)
		base := piecesOf(strings.Repeat("a", n), func(int) uint32 { return uint32(1 + r.IntN(3)) })
		for i := range base {
			base[i].Hash[1] = byte(r.IntN(3)) // some the same as others
		}
		// Change a few runs, to pieces of other lengths, and the end.
		var pieces []work.Piece
		var off int64
		add := func(hash [32]byte, length uint32) {
			pieces = append(pieces, work.Piece{Hash: hash, Offset: off, Length: length})
			off += int64(length)
		}
		for _, p := range base[:n-r.IntN(min(n, 4))] {
			switch {
			case r.IntN(12) > 0:
				add(p.Hash, p.Length)
			case p.Length > 1 && r.IntN(2) == 0:
				add([32]byte{'X'}, 1)
				add([32]byte{'Y'}, p.Length-1)
			case r.IntN(2) == 0:
				add([32]byte{'Z'}, p.Length)
			}
		}
		for range r.IntN(3) {
			add([32]byte{'N'}, 2)
		}
		splices, ok := splicesOf(baseOf(base), pieces)
		if !ok {
			continue
		}
		sent++
		delta := &flarefsv1.Delta{Splices: splices, Extents: uint32(len(pieces))}
		got, ok := applyDelta(extentsOf(base), delta)
		if want := extentsOf(pieces); !ok || !slices.EqualFunc(got, want, func(a, b *flarefsv1.Extent) bool { return proto.Equal(a, b) }) {
			t.Fatalf("splices %v of %v make %v, want %v", splices, base, got, want)
		}
		if d, whole := proto.Size(&flarefsv1.Commit{Delta: delta}), proto.Size(&flarefsv1.Commit{Extents: extentsOf(pieces)}); d > whole {
			t.Fatalf("the delta takes %d bytes, and the whole list %d", d, whole)
		}
	}
	if sent < 500 {
		t.Errorf("only %d of the lists could be sent as splices", sent)
	}
}

// edit opens the file, has change write to it, and commits it.
func edit(t *testing.T, fsys *FS, id uint64, change func(h vfs.File)) {
	t.Helper()
	h, err := fsys.OpenWrite(t.Context(), id, true)
	if err != nil {
		t.Fatal(err)
	}
	change(h)
	if err := h.Flush(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := h.Close(); err != nil {
		t.Fatal(err)
	}
}

// TestDeltaCommits checks which Commits carry only what changed, and that
// each leaves the Generation a Commit of the whole list does.
func TestDeltaCommits(t *testing.T) {
	const size = 8 << 20
	middle := func(h vfs.File) { mustWrite(t, h, "a small change", size/2) }
	tests := []struct {
		name string
		// opts are the file system's, besides the fakes.
		opts []func(*Options)
		// before runs once the file is saved, before the change.
		before func(t *testing.T, s *server, fsys *FS, id uint64)
		change func(h vfs.File)
		// want is whether each Commit of the change carries a delta.
		want []bool
	}{
		{name: "a write in the middle", opts: []func(*Options){takingDeltas}, change: middle, want: []bool{true}},
		{name: "held for its upload", opts: []func(*Options){takingDeltas, holding}, change: middle, want: []bool{true}},
		{name: "two writes apart", opts: []func(*Options){takingDeltas}, change: func(h vfs.File) {
			mustWrite(t, h, "one change", size/8)
			mustWrite(t, h, "another", size-size/8)
		}, want: []bool{true}},
		{name: "an append", opts: []func(*Options){takingDeltas}, change: func(h vfs.File) {
			mustWrite(t, h, "more", size)
		}, want: []bool{true}},
		{name: "a truncation", opts: []func(*Options){takingDeltas}, change: func(h vfs.File) {
			if err := h.Truncate(t.Context(), size/2); err != nil {
				t.Error(err)
			}
		}, want: []bool{true}},
		{name: "two saves of one open", opts: []func(*Options){takingDeltas}, change: func(h vfs.File) {
			middle(h)
			if err := h.Flush(t.Context()); err != nil {
				t.Error(err)
			}
			mustWrite(t, h, "a second change", size/4)
		}, want: []bool{true, true}},
		{name: "a server that doesn't take deltas", change: middle, want: []bool{false}},
		{name: "a server that stops taking them", opts: []func(*Options){takingDeltas}, before: func(_ *testing.T, s *server, _ *FS, _ uint64) {
			s.mu.Lock()
			defer s.mu.Unlock()
			s.ignoreDeltas = true
		}, change: middle, want: []bool{true, false}},
		{name: "emptied", opts: []func(*Options){takingDeltas}, change: func(h vfs.File) {
			if err := h.Truncate(t.Context(), 0); err != nil {
				t.Error(err)
			}
		}, want: []bool{false}},
		{name: "rewritten", opts: []func(*Options){takingDeltas}, change: func(h vfs.File) {
			mustWrite(t, h, string(randomBytes(2, size)), 0)
		}, want: []bool{false}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := newServer()
			fsys := newWriteFS(t, s, t.TempDir(), tt.opts...)
			id := saveNew(t, fsys, "large.pst", randomBytes(1, size))
			if got := s.commitDeltas(); len(got) != 1 || got[0] != nil {
				t.Fatalf("the new file's Commits carried deltas %v, want one whole list", got)
			}
			if tt.before != nil {
				tt.before(t, s, fsys, id)
			}
			edit(t, fsys, id, tt.change)
			var got []bool
			for _, d := range s.commitDeltas()[1:] {
				got = append(got, d != nil)
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("the Commits carried deltas: %v, want %v", got, tt.want)
			}

			// The same change sent whole.
			whole := newServer()
			wfs := newWriteFS(t, whole, t.TempDir())
			wid := saveNew(t, wfs, "large.pst", randomBytes(1, size))
			edit(t, wfs, wid, tt.change)
			content, gen := s.content(id)
			wantContent, wantGen := whole.content(wid)
			if content != wantContent || gen != wantGen {
				t.Errorf("the server has %d bytes at Generation %d, want %d at %d, the same content: %v",
					len(content), gen, len(wantContent), wantGen, content == wantContent)
			}
			if !slices.EqualFunc(s.files[id].extents, whole.files[wid].extents, func(a, b *flarefsv1.Extent) bool { return proto.Equal(a, b) }) {
				t.Error("the Generation's extents aren't those the whole list gives")
			}
		})
	}
}

// TestWholeListWithoutABase checks that a Commit carries the whole list when
// the extents of the Generation it's based on aren't known.
func TestWholeListWithoutABase(t *testing.T) {
	const size = 8 << 20
	s := newServer()
	fsys := newWriteFS(t, s, t.TempDir(), takingDeltas)
	id := saveNew(t, fsys, "large.pst", randomBytes(1, size))

	t.Run("dropped since the open", func(t *testing.T) {
		n := len(s.commitDeltas())
		edit(t, fsys, id, func(h vfs.File) {
			mustWrite(t, h, "a small change", size/2)
			fsys.extents.Reset() // as a reconnect that can't catch up does
		})
		if got := s.commitDeltas()[n:]; len(got) != 1 || got[0] != nil {
			t.Errorf("deltas %v, want one whole list", got)
		}
	})
	t.Run("overwritten at the open", func(t *testing.T) {
		n := len(s.commitDeltas())
		h, err := fsys.OpenWrite(t.Context(), id, false)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = h.Close() }()
		// Content the old Generation's extents would match.
		mustWrite(t, h, string(randomBytes(1, size)), 0)
		if err := h.Flush(t.Context()); err != nil {
			t.Fatal(err)
		}
		if got := s.commitDeltas()[n:]; len(got) != 1 {
			t.Errorf("%d Commits, want one", len(got))
		}
		if got, _ := s.content(id); got != string(randomBytes(1, size)) {
			t.Error("the server's content differs")
		}
	})
	t.Run("another Generation's extents cached", func(t *testing.T) {
		c, ok := fsys.extents.Peek(id)
		if !ok {
			t.Fatal("the extents aren't cached")
		}
		if d := fsys.deltaOf(id, c.Generation, nil); d != nil {
			t.Errorf("a delta %v to no pieces, want none", d)
		}
		pieces := make([]work.Piece, len(c.Extents))
		for i, e := range c.Extents {
			pieces[i] = work.Piece{Hash: e.Hash, Offset: e.Offset, Length: e.Length}
		}
		if d := fsys.deltaOf(id, c.Generation, pieces); d == nil || len(d.GetSplices()) != 0 {
			t.Errorf("delta %v of the same content, want one with no splices", d)
		}
		if d := fsys.deltaOf(id, c.Generation+1, pieces); d != nil {
			t.Errorf("delta %v from another Generation, want none", d)
		}
	})
}

// TestDeltaIsTraced checks that a Commit's span says whether it carried a
// delta.
func TestDeltaIsTraced(t *testing.T) {
	const size = 8 << 20
	s := newServer()
	fsys := newWriteFS(t, s, t.TempDir(), takingDeltas)
	var out bytes.Buffer
	shutdown, err := tracing.Setup(t.Context(), tracing.Options{File: "-", Stdout: &out})
	if err != nil {
		t.Fatal(err)
	}
	id := saveNew(t, fsys, "large.pst", randomBytes(1, size))
	edit(t, fsys, id, func(h vfs.File) { mustWrite(t, h, "a small change", size/2) })
	if err := shutdown(t.Context()); err != nil {
		t.Fatal(err)
	}
	var got []any
	for line := range strings.Lines(out.String()) {
		var span struct {
			Name       string
			Attributes []map[string]any
		}
		if err := json.Unmarshal([]byte(line), &span); err != nil {
			t.Fatalf("decoding %q: %v", line, err)
		}
		for _, a := range span.Attributes {
			if v, ok := a["flarefs.delta"]; ok && span.Name == "commit" {
				got = append(got, v)
			}
		}
	}
	if !slices.Equal(got, []any{false, true}) {
		t.Errorf("the Commits' spans say delta: %v, want false, then true", got)
	}
}

// fillExtents fills the extents cache past its limit with the lists of
// other files, which drops the list of every file that isn't in use (inUse).
// They take at least 48 bytes an extent, and it stores twice the limit's
// worth, to be sure.
func fillExtents(fsys *FS) {
	const perList = 100_000
	extents := make([]data.Extent, perList)
	for i := range 2 * data.ExtentCacheLimit / (48 * perList) {
		fsys.extents.Put(1<<40+uint64(i), data.Content{Generation: 1, Extents: extents})
	}
}

// TestDeltaWithTheExtentCacheFull checks that a small save to a large file
// still sends only what changed when the extents cache is full: if the file
// was open as it filled, its list stays, and if it wasn't, the open brings
// it again (#703, #512).
func TestDeltaWithTheExtentCacheFull(t *testing.T) {
	const size = 8 << 20
	tests := []struct {
		name string
		// open is whether the file is open as the cache fills.
		open bool
	}{
		{"open as it fills", true},
		{"closed as it fills", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := newServer()
			fsys := newWriteFS(t, s, t.TempDir(), takingDeltas)
			id := saveNew(t, fsys, "large.pst", randomBytes(1, size))
			if !tt.open {
				fillExtents(fsys)
				if _, ok := fsys.extents.Peek(id); ok {
					t.Fatal("the closed file's list stayed with the cache full")
				}
			}
			n, asked := len(s.commitDeltas()), countOf(s.callKinds(), "get_extents")
			edit(t, fsys, id, func(h vfs.File) {
				mustWrite(t, h, "a small change", size/2)
				if tt.open {
					fillExtents(fsys)
				}
			})
			if got := s.commitDeltas()[n:]; len(got) != 1 || got[0] == nil {
				t.Errorf("Commits with deltas %v, want one delta", got)
			}
			if got := countOf(s.callKinds(), "get_extents") - asked; got != 0 {
				t.Errorf("the edit made %d GetExtents, want none", got)
			}
			want := randomBytes(1, size)
			copy(want[size/2:], "a small change")
			if got, _ := s.content(id); got != string(want) {
				t.Error("the server's content differs")
			}
			if _, ok := fsys.extents.Peek(id); !ok {
				t.Error("the list saved isn't cached")
			}
			// Closed, the list can go once room is needed.
			fillExtents(fsys)
			if _, ok := fsys.extents.Peek(id); ok {
				t.Error("the closed file's list stayed with the cache full")
			}
		})
	}
}

// TestOpenFilesListsStayUntilClosed checks that a file's list stays while
// it's open, even as it's opened with the cache past its limit on other open
// files' lists, and goes once it's closed and room is needed, without a
// save or a read in between (#703).
func TestOpenFilesListsStayUntilClosed(t *testing.T) {
	tests := []struct {
		name string
		// crowd is whether another open file's list alone takes the cache
		// past its limit before the open.
		crowd bool
	}{
		{"with room", false},
		{"with other open files' lists past the limit", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := newServer()
			fsys := newWriteFS(t, s, t.TempDir())
			id := saveNew(t, fsys, "report.docx", randomBytes(1, 1<<20))
			fillExtents(fsys)
			if tt.crowd {
				other := saveNew(t, fsys, "large.pst", randomBytes(2, 1<<10))
				oh, err := fsys.OpenRead(t.Context(), other)
				if err != nil {
					t.Fatal(err)
				}
				defer func() { _ = oh.Close() }()
				// As a very large file's list would be.
				fsys.extents.Put(other, data.Content{Generation: 1, Extents: make([]data.Extent, data.ExtentCacheLimit/48+1)})
			}
			h, err := fsys.OpenRead(t.Context(), id)
			if err != nil {
				t.Fatal(err)
			}
			fillExtents(fsys)
			if _, ok := fsys.extents.Peek(id); !ok {
				t.Fatal("the open file's list went")
			}
			fillExtents(fsys)
			if err := h.Close(); err != nil {
				t.Fatal(err)
			}
			fillExtents(fsys)
			if _, ok := fsys.extents.Peek(id); ok {
				t.Error("the closed file's list stayed with the cache full")
			}
		})
	}
}

// TestUnsavedFilesListStaysUntilSaved checks that the list of a file with
// unsaved changes stays with nothing open, so that the next open asks only
// for what changed, and goes once the changes are saved, the file is closed
// and room is needed (#954).
func TestUnsavedFilesListStaysUntilSaved(t *testing.T) {
	const size = 1 << 20
	s := newServer()
	fsys := newWriteFS(t, s, t.TempDir())
	id := saveNew(t, fsys, "report.docx", randomBytes(1, size))
	_, gen := s.content(id)

	left := losing(fsys, s, lose{"commit", false, errPastReconnect})
	h, err := fsys.OpenWrite(t.Context(), id, true)
	if err != nil {
		t.Fatal(err)
	}
	mustWrite(t, h, "a small change", size/2)
	if err := h.Flush(t.Context()); err == nil {
		t.Fatal("the save succeeded, though its Commit never reached the server")
	}
	if l := left(); len(l) != 0 {
		t.Fatalf("not lost: %v", l)
	}
	if err := h.Close(); err != nil {
		t.Fatal(err)
	}
	// Only the unsaved changes can keep the list now.
	fsys.hmu.Lock()
	handles, reading, commits := len(fsys.handles[id]), fsys.reading[id], fsys.commits[id]
	fsys.hmu.Unlock()
	if handles != 0 || reading != 0 || commits != 0 {
		t.Fatalf("%d handles, %d opens and %d Commits under way after the close, want none", handles, reading, commits)
	}
	if !fsys.work.Unsaved(id) {
		t.Fatal("the closed file has no unsaved changes, though its save failed")
	}

	fillExtents(fsys)
	if _, ok := fsys.extents.Peek(id); !ok {
		t.Error("the list of the file with unsaved changes went")
	}

	asked := countOf(s.callKinds(), "get_extents")
	h, err = fsys.OpenWrite(t.Context(), id, true)
	if err != nil {
		t.Fatal(err)
	}
	if o := s.lastOpen(); o.ExtentsSince == nil || o.GetExtentsSince() != gen {
		t.Errorf("the open asked for the extents since %d (set: %v), want those since Generation %d", o.GetExtentsSince(), o.ExtentsSince != nil, gen)
	}
	if got := countOf(s.callKinds(), "get_extents") - asked; got != 0 {
		t.Errorf("the open made %d GetExtents, want none", got)
	}
	if err := h.Flush(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := h.Close(); err != nil {
		t.Fatal(err)
	}
	want := randomBytes(1, size)
	copy(want[size/2:], "a small change")
	if got, _ := s.content(id); got != string(want) {
		t.Error("the server's content differs")
	}

	if _, ok := fsys.extents.Peek(id); !ok {
		t.Error("the list saved isn't cached")
	}
	fillExtents(fsys)
	if _, ok := fsys.extents.Peek(id); ok {
		t.Error("the saved and closed file's list stayed with the cache full")
	}
}

// TestDroppedListGivesTheRightContent checks that a file whose list the
// extents cache dropped reads, takes another Session's change, and saves
// as one whose list it kept (#703).
func TestDroppedListGivesTheRightContent(t *testing.T) {
	const size = 2 << 20
	s := newServer()
	fsys := newWriteFS(t, s, t.TempDir(), takingDeltas)
	id := saveNew(t, fsys, "report.docx", randomBytes(1, size))
	read := func(want []byte) {
		t.Helper()
		h, err := fsys.OpenRead(t.Context(), id)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = h.Close() }()
		if got := readAll(t, h); got != string(want) {
			t.Errorf("read %d bytes, want %d, the same: %v", len(got), len(want), got == string(want))
		}
	}

	fillExtents(fsys)
	read(randomBytes(1, size))

	fillExtents(fsys)
	s.commitElsewhere(id, randomBytes(2, size))
	pushContent(s, fsys, id)
	fsys.refreshes.Wait()
	read(randomBytes(2, size))

	fillExtents(fsys)
	edit(t, fsys, id, func(h vfs.File) { mustWrite(t, h, "a small change", 10) })
	want := randomBytes(2, size)
	copy(want[10:], "a small change")
	if got, _ := s.content(id); got != string(want) {
		t.Error("the server's content differs")
	}
	fillExtents(fsys)
	read(want)
}
