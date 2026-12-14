package work

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"slices"
	"testing"
)

// cleanCopy returns a Copy of file 1 holding content, at Generation 3, and
// clean.
func cleanCopy(t *testing.T, content []byte) *Copy {
	t.Helper()
	return cleanCopyFrom(t, content, nil)
}

// cleanCopyFrom is cleanCopy, filled from pieces.
func cleanCopyFrom(t *testing.T, content []byte, pieces []Piece) *Copy {
	t.Helper()
	d, err := openKeyed(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	// Windows can't remove the folder while the copy is open.
	t.Cleanup(d.Close)
	c := d.Acquire(1)
	if err := c.FillFrom(State{Generation: 3}, pieces, func(w io.Writer) error {
		_, err := w.Write(content)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return c
}

// chunkOf returns Chunk's pieces of b.
func chunkOf(t *testing.T, b []byte) []Piece {
	t.Helper()
	pieces, err := Chunk(bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	return pieces
}

// model is what a Copy should hold, changed alongside it.
type model struct {
	t *testing.T
	c *Copy
	b []byte
}

func (m *model) write(p []byte, off int64) {
	m.t.Helper()
	if _, err := m.c.WriteAt(p, off); err != nil {
		m.t.Fatal(err)
	}
	if end := off + int64(len(p)); end > int64(len(m.b)) {
		m.b = append(m.b, make([]byte, end-int64(len(m.b)))...)
	}
	copy(m.b[off:], p)
}

func (m *model) truncate(size int64) {
	m.t.Helper()
	if err := m.c.Truncate(size); err != nil {
		m.t.Fatal(err)
	}
	if size > int64(len(m.b)) {
		m.b = append(m.b, make([]byte, size-int64(len(m.b)))...)
	}
	m.b = m.b[:size]
}

// commit commits the Copy, checking the pieces are those a full cut of
// the model gives, and that the snapshot holds the model's bytes. It
// returns the partial snapshot the Commit read, or nil if it read a full
// one, with how many bytes of content it held before the checks read it
// all.
func (m *model) commit() (*partial, int64) {
	m.t.Helper()
	var part *partial
	var copied int64
	err := m.c.Commit(m.t.Context(), nil, func(content io.ReaderAt, size int64, pieces []Piece, st State) (uint64, error) {
		// The model as of now: a test may write once the snapshot is taken.
		want, err := Chunk(bytes.NewReader(m.b))
		if err != nil {
			return 0, err
		}
		if p, ok := content.(*partial); ok {
			part, copied = p, p.copied
		}
		if size != int64(len(m.b)) {
			m.t.Errorf("committing %d bytes, want %d", size, len(m.b))
		}
		if !slices.Equal(pieces, want) {
			m.t.Errorf("%d pieces differ from a full cut's %d", len(pieces), len(want))
		}
		for _, p := range pieces {
			b := make([]byte, p.Length)
			if _, err := content.ReadAt(b, p.Offset); err != nil && !errors.Is(err, io.EOF) {
				return 0, err
			}
			if sha256.Sum256(b) != p.Hash {
				m.t.Errorf("the snapshot's bytes at %d don't match the piece", p.Offset)
			}
		}
		return st.Generation + 1, nil
	})
	if err != nil {
		m.t.Fatal(err)
	}
	return part, copied
}

// TestCommitsCutWhatChanged applies random writes, truncations and
// appends to a Copy, and checks each Commit's pieces are those a full cut
// gives (#370).
func TestCommitsCutWhatChanged(t *testing.T) {
	var commits, partials int
	for seed := range uint64(12) {
		t.Run(fmt.Sprint(seed), func(t *testing.T) {
			r := rand.New(rand.NewPCG(seed, 370))
			b := randomBytes(1<<20+r.IntN(3<<20), seed)
			// Half start from the content's extents, as a fill does.
			var pieces []Piece
			if seed%2 == 1 {
				pieces = chunkOf(t, b)
			}
			m := &model{t: t, c: cleanCopyFrom(t, b, pieces), b: slices.Clone(b)}
			bytesOf := func(n int64) []byte { return randomBytes(int(n), r.Uint64()) }
			for range 8 {
				for range 1 + r.IntN(4) {
					size := int64(len(m.b))
					switch r.IntN(7) {
					case 0, 1:
						m.write(bytesOf(1+r.Int64N(64<<10)), r.Int64N(size+1))
					case 2:
						m.write(bytesOf(1+r.Int64N(512)), r.Int64N(4096))
					case 3:
						m.write(bytesOf(1+r.Int64N(64<<10)), size)
					case 4:
						m.write(bytesOf(1+r.Int64N(4096)), size+r.Int64N(256<<10))
					case 5:
						m.truncate(size - r.Int64N(min(size, 256<<10)))
					case 6:
						m.truncate(size + r.Int64N(256<<10))
					}
				}
				commits++
				if part, _ := m.commit(); part != nil {
					partials++
				}
			}
		})
	}
	// Some Commits cut the whole file, as after shrinking past a write.
	if partials < commits/3 {
		t.Errorf("%d of %d Commits cut only what changed", partials, commits)
	}
}

// TestCommitsCutAll checks when a Commit cuts the whole file, rather than
// only what changed, after a first Commit following a write at 1 MiB.
func TestCommitsCutAll(t *testing.T) {
	// Large enough that the snapshot of a small change, with the room it
	// leaves the chunker to read ahead, is well under half of it.
	const size = 16 << 20
	tests := []struct {
		name   string
		change func(m *model)
		whole  bool
	}{
		{"a small write", func(m *model) { m.write(randomBytes(4096, 7), 2<<20) }, false},
		{"several small writes", func(m *model) {
			m.write(randomBytes(100, 7), 10)
			m.write(randomBytes(4096, 8), 2<<20)
		}, false},
		{"an append", func(m *model) { m.write(randomBytes(4096, 7), size) }, false},
		{"a truncation that grows", func(m *model) { m.truncate(size + 100) }, false},
		{"a truncation past nothing written", func(m *model) { m.truncate(3 << 20) }, false},
		{"a truncation past a write", func(m *model) {
			m.write(randomBytes(4096, 7), 3<<20)
			m.truncate(3<<20 + 100)
		}, true},
		{"more than half written", func(m *model) { m.write(randomBytes(size/2+1, 7), 0) }, true},
		{"after the content was replaced", func(m *model) {
			m.c.Discard()
			if err := m.c.Fill(State{Generation: 3}, func(w io.Writer) error {
				_, err := w.Write(m.b)
				return err
			}); err != nil {
				m.t.Fatal(err)
			}
			m.write(randomBytes(4096, 7), 2<<20)
		}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b := randomBytes(size, 1)
			m := &model{t: t, c: cleanCopy(t, b), b: slices.Clone(b)}
			m.write(randomBytes(4096, 2), 1<<20)
			if part, _ := m.commit(); part != nil {
				t.Fatal("the first Commit cut only what changed")
			}
			tt.change(m)
			part, copied := m.commit()
			if (part == nil) != tt.whole {
				t.Fatalf("cut the whole file: %v, want %v", part == nil, tt.whole)
			}
			if part != nil && copied > size/2 {
				t.Errorf("the snapshot copied %d bytes of %d", copied, size)
			}
		})
	}
}

// lateResync returns content where a Commit cutting a change at its start
// reads far past the change to find the old cuts again: random bytes,
// then a long run of zeros, which have cuts only every ChunkMax, from
// wherever the last cut before them fell.
func lateResync() []byte {
	b := randomBytes(1<<20, 1)
	b = append(b, make([]byte, 12<<20)...)
	return append(b, randomBytes(1<<20, 2)...)
}

// TestCommitReadsPastTheSnapshot checks a Commit whose cut reads past the
// partial snapshot copies more of the Copy, or if that was written since
// the snapshot, cuts the whole file from a new snapshot.
func TestCommitReadsPastTheSnapshot(t *testing.T) {
	tests := []struct {
		name  string
		write bool
	}{
		{"unchanged", false},
		{"written since the snapshot", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b := lateResync()
			m := &model{t: t, c: cleanCopy(t, b), b: slices.Clone(b)}
			m.write(randomBytes(4096, 3), 0)
			m.commit()
			// Moves the last cut before the zeros, and so every cut in them.
			m.write(randomBytes(512<<10, 4), 512<<10)
			if tt.write {
				m.c.afterSnapshot = func() {
					m.c.afterSnapshot = nil
					m.write(randomBytes(4096, 5), 10<<20)
				}
			}
			part, _ := m.commit()
			switch {
			case tt.write && part != nil:
				t.Error("cut only what changed, though the Copy was written past the snapshot")
			case !tt.write && part == nil:
				t.Error("cut the whole file")
			case !tt.write && part.extra == 0:
				t.Error("found the old cuts within the snapshot: the test needs content that resynchronises later")
			}
		})
	}
}

// TestSnapshotReadPastAWrite checks a read of a partial snapshot, past
// what it holds, of bytes written since it was taken fails, rather than
// reading content the snapshot wasn't taken of.
func TestSnapshotReadPastAWrite(t *testing.T) {
	const size = 8 << 20
	b := randomBytes(size, 1)
	m := &model{t: t, c: cleanCopy(t, b), b: slices.Clone(b)}
	m.write(randomBytes(4096, 2), 0)
	m.commit()
	m.write(randomBytes(4096, 3), 0)
	var readErr error
	err := m.c.Commit(t.Context(), nil, func(content io.ReaderAt, _ int64, _ []Piece, st State) (uint64, error) {
		if _, ok := content.(*partial); !ok {
			t.Fatal("cut the whole file")
		}
		m.write(randomBytes(4096, 4), size-4096)
		_, readErr = content.ReadAt(make([]byte, 4096), size-4096)
		return st.Generation + 1, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if !errors.Is(readErr, errMoved) {
		t.Errorf("reading past a write: %v, want errMoved", readErr)
	}
}

func TestFits(t *testing.T) {
	const size = 3 * ChunkTarget
	whole := func(lengths ...uint32) []Piece {
		var pieces []Piece
		var off int64
		for _, n := range lengths {
			pieces = append(pieces, Piece{Offset: off, Length: n})
			off += int64(n)
		}
		return pieces
	}
	tests := []struct {
		name   string
		pieces []Piece
		want   bool
	}{
		{"Chunk's sizes", whole(ChunkTarget, ChunkTarget, ChunkTarget), true},
		{"a short last piece", whole(ChunkTarget, 2*ChunkTarget-100, 100), true},
		{"none", nil, false},
		{"short of the end", whole(ChunkTarget, ChunkTarget), false},
		{"past the end", whole(ChunkTarget, ChunkTarget, ChunkTarget, 1), false},
		{"a gap", []Piece{{Offset: 0, Length: ChunkTarget}, {Offset: ChunkTarget + 1, Length: 2*ChunkTarget - 1}}, false},
		{"a piece too long", whole(ChunkTarget/2, ChunkMax+ChunkTarget/2), false},
		{"a piece too short, not last", whole(ChunkMin-1, size-ChunkMin+1), false},
		{"an empty piece", whole(ChunkTarget, 0, 2*ChunkTarget), false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := fits(tt.pieces, size); got != tt.want {
				t.Errorf("fits = %v, want %v", got, tt.want)
			}
		})
	}
	if !fits(nil, 0) {
		t.Error("no pieces don't fit empty content")
	}
}

// TestFirstCommitFromTheFill checks a Copy filled from its content's
// extents cuts only what changed at its first Commit, if the extents fit
// the content.
func TestFirstCommitFromTheFill(t *testing.T) {
	const size = 16 << 20
	b := randomBytes(size, 1)
	good := chunkOf(t, b)
	tests := []struct {
		name   string
		pieces []Piece
		whole  bool
	}{
		{"the content's extents", good, false},
		{"no extents", nil, true},
		{"extents of other content", chunkOf(t, b[:size/2]), true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := &model{t: t, c: cleanCopyFrom(t, b, tt.pieces), b: slices.Clone(b)}
			m.write(randomBytes(4096, 2), 4<<20)
			m.write(randomBytes(4096, 3), 8<<20)
			part, copied := m.commit()
			if (part == nil) != tt.whole {
				t.Fatalf("cut the whole file: %v, want %v", part == nil, tt.whole)
			}
			// Each write's region: from the chunk before it, to the slack past.
			if limit := int64(2 * (ChunkMax + 4096 + snapshotSlack)); part != nil && copied > limit {
				t.Errorf("the snapshot copied %d bytes, more than %d", copied, limit)
			}
		})
	}
}

// TestFillFromAnotherChunker checks a Copy filled from extents another
// chunker cut, fixed at ChunkTarget, commits pieces that cover the content
// and hash its bytes, though they may not be a full cut's.
func TestFillFromAnotherChunker(t *testing.T) {
	const size = 8 << 20
	b := randomBytes(size, 1)
	var pieces []Piece
	for off := int64(0); off < size; off += ChunkTarget {
		pieces = append(pieces, Piece{Hash: sha256.Sum256(b[off : off+ChunkTarget]), Offset: off, Length: ChunkTarget})
	}
	c := cleanCopyFrom(t, b, pieces)
	if _, err := c.WriteAt(randomBytes(4096, 2), 4<<20); err != nil {
		t.Fatal(err)
	}
	content := slices.Clone(b)
	copy(content[4<<20:], randomBytes(4096, 2))
	err := c.Commit(t.Context(), nil, func(_ io.ReaderAt, size int64, got []Piece, st State) (uint64, error) {
		if !fits(got, size) {
			t.Errorf("the pieces don't cover the %d bytes", size)
		}
		for _, p := range got {
			if sha256.Sum256(content[p.Offset:p.Offset+int64(p.Length)]) != p.Hash {
				t.Errorf("the piece at %d doesn't hash its bytes", p.Offset)
			}
		}
		return st.Generation + 1, nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
