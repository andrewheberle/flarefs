package work

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"os"
	"slices"
	"sync/atomic"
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

// failing runs do while the Copy's file is closed, so its reads and writes
// fail, as on a full disk, then opens it again.
func (m *model) failing(do func()) {
	m.t.Helper()
	m.c.mu.Lock()
	f := m.c.content.f
	m.c.mu.Unlock()
	name := f.Name()
	_ = f.Close()
	do()
	reopened, err := os.OpenFile(name, os.O_RDWR, 0)
	if err != nil {
		m.t.Fatal(err)
	}
	m.c.mu.Lock()
	m.c.content.f = reopened
	m.c.mu.Unlock()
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
	// pieces are the last Commit's, and checked those whose bytes the
	// tests have checked the snapshot holds.
	pieces  []Piece
	checked map[Piece]bool
	// store, for a sparse Copy, holds the chunks its base reads, and those
	// of each Commit, which becomes its base.
	store *chunkStore
}

// check checks the Copy reads as the model.
func (m *model) check() {
	m.t.Helper()
	got := make([]byte, len(m.b))
	n, err := m.c.ReadAt(m.t.Context(), got, 0)
	if err != nil && !errors.Is(err, io.EOF) {
		m.t.Fatalf("reading the Copy: %v", err)
	}
	if size, _, _ := m.c.Stat(); n != len(m.b) || size != int64(len(m.b)) || !bytes.Equal(got, m.b) {
		m.t.Fatalf("the Copy reads %d of %d bytes, size %d, the same: %v", n, len(m.b), size, bytes.Equal(got[:n], m.b[:n]))
	}
}

func (m *model) write(p []byte, off int64) {
	m.t.Helper()
	if _, err := m.c.WriteAt(m.t.Context(), p, off); err != nil {
		m.t.Fatal(err)
	}
	if end := off + int64(len(p)); end > int64(len(m.b)) {
		m.b = append(m.b, make([]byte, end-int64(len(m.b)))...)
	}
	copy(m.b[off:], p)
}

func (m *model) truncate(size int64) {
	m.t.Helper()
	if err := m.c.Truncate(m.t.Context(), size); err != nil {
		m.t.Fatal(err)
	}
	if size > int64(len(m.b)) {
		m.b = append(m.b, make([]byte, size-int64(len(m.b)))...)
	}
	m.b = m.b[:size]
}

// commit commits the Copy, checking the pieces are those a full cut of
// the model gives, and that the snapshot holds the bytes of those not
// checked before. It returns what the cut did.
func (m *model) commit() cutStats {
	m.t.Helper()
	if m.checked == nil {
		m.checked = map[Piece]bool{}
	}
	err := m.c.Commit(m.t.Context(), nil, func(content io.ReaderAt, size int64, pieces []Piece, st State) (uint64, error) {
		// The model as of now: a test may write once the snapshot is taken.
		want, err := Chunk(bytes.NewReader(m.b))
		if err != nil {
			return 0, err
		}
		if size != int64(len(m.b)) {
			m.t.Errorf("committing %d bytes, want %d", size, len(m.b))
		}
		if !slices.Equal(pieces, want) {
			m.t.Errorf("%d pieces differ from a full cut's %d", len(pieces), len(want))
		}
		for _, p := range pieces {
			if m.store != nil {
				// The server would hold every chunk once committed.
				b := make([]byte, p.Length)
				if _, err := content.ReadAt(b, p.Offset); err != nil && !errors.Is(err, io.EOF) {
					return 0, err
				}
				m.store.put(p.Hash, b)
			}
			if m.checked[p] {
				continue
			}
			b := make([]byte, p.Length)
			if _, err := content.ReadAt(b, p.Offset); err != nil && !errors.Is(err, io.EOF) {
				return 0, err
			}
			if sha256.Sum256(b) != p.Hash {
				m.t.Errorf("the snapshot's bytes at %d don't match the piece", p.Offset)
			}
			m.checked[p] = true
		}
		m.pieces = pieces
		return st.Generation + 1, nil
	})
	if err != nil {
		m.t.Fatal(err)
	}
	m.c.dmu.Lock()
	defer m.c.dmu.Unlock()
	return m.c.lastCut
}

// boundary returns the start of one of the last Commit's pieces, past the
// first, or 0 if there are none.
func (m *model) boundary(r *rand.Rand) int64 {
	if len(m.pieces) < 2 {
		return 0
	}
	return m.pieces[1+r.IntN(len(m.pieces)-1)].Offset
}

// TestCommitsCutWhatChanged applies random writes, truncations and
// appends to a Copy, and checks each Commit's pieces are those a full cut
// gives (#370).
func TestCommitsCutWhatChanged(t *testing.T) {
	var commits, partials atomic.Int64
	// A group, so the count is checked once every seed has run.
	t.Run("seeds", func(t *testing.T) {
		for seed := range uint64(10) {
			t.Run(fmt.Sprint(seed), func(t *testing.T) {
				t.Parallel()
				commitsCutWhatChanged(t, seed, &commits, &partials, false)
			})
		}
	})
	// Some Commits cut the whole file, as after shrinking past a write.
	if p, c := partials.Load(), commits.Load(); p < c/3 {
		t.Errorf("%d of %d Commits cut only what changed", p, c)
	}
}

// commitsCutWhatChanged is one seed's run of TestCommitsCutWhatChanged,
// or with sparse set, of TestSparseCommitsCutWhatChanged.
func commitsCutWhatChanged(t *testing.T, seed uint64, commits, partials *atomic.Int64, sparse bool) {
	r := rand.New(rand.NewPCG(seed, 370))
	b := randomBytes(1<<20+r.IntN(3<<20), seed)
	var m *model
	switch {
	case sparse:
		m = sparseModel(t, b)
	default:
		// Half start from the content's extents, as a fill does.
		m = &model{t: t, b: slices.Clone(b)}
		if seed%2 == 1 {
			m.pieces = chunkOf(t, b)
		}
		m.c = cleanCopyFrom(t, b, m.pieces)
	}
	bytesOf := func(n int64) []byte { return randomBytes(int(n), r.Uint64()) }
	for range 6 {
		for range 1 + r.IntN(4) {
			size := int64(len(m.b))
			switch r.IntN(9) {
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
			case 7, 8:
				// On a cut, which depends on the byte there.
				m.write(bytesOf(1+r.Int64N(4096)), m.boundary(r))
			}
		}
		if sparse {
			m.check()
		}
		commits.Add(1)
		if m.commit().partly {
			partials.Add(1)
		}
	}
}

// readLog is content that records the furthest byte read from it.
type readLog struct {
	r        io.ReaderAt
	furthest atomic.Int64
}

func (l *readLog) ReadAt(p []byte, off int64) (int, error) {
	n, err := l.r.ReadAt(p, off)
	for end := off + int64(n); ; {
		f := l.furthest.Load()
		if end <= f || l.furthest.CompareAndSwap(f, end) {
			break
		}
	}
	return n, err
}

// TestRechunkReadsToTheNextCut checks that cutting again after a change
// gives a full cut's pieces, reading only to the first old cut past the
// change, plus ChunkMin, when the cut there holds again (#507). With random
// content it does, except that a change ending on a cut moves that cut, as
// the chunker's hash there takes in the bytes before it, so the cut reads
// to the next one.
func TestRechunkReadsToTheNextCut(t *testing.T) {
	const size = 8 << 20
	old := randomBytes(size, 1)
	base := &chunked{pieces: chunkOf(t, old), size: size}
	mid := base.pieces[len(base.pieces)/2]
	tests := []struct {
		name string
		off  int64
		n    int
		// next is set if the cut read to the next old cut's reach.
		next bool
	}{
		{"within a piece", mid.Offset + int64(mid.Length)/2, 4096, false},
		{"on a cut", mid.Offset, 4096, false},
		{"ending on a cut", mid.Offset - 4096, 4096, true},
		{"across pieces", mid.Offset - 100<<10, 300 << 10, false},
		{"at the start", 0, 512, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b := slices.Clone(old)
			copy(b[tt.off:], randomBytes(tt.n, uint64(tt.off)))
			changed := spans{{tt.off, tt.off + int64(tt.n)}}
			content := &readLog{r: bytes.NewReader(b)}
			pieces, _, err := rechunk(content, size, base, changed)
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(pieces, chunkOf(t, b)) {
				t.Fatal("the pieces differ from a full cut's")
			}
			end := changed[0].end
			if tt.next {
				end++
			}
			if got, reach := content.furthest.Load(), base.reach(end, size); got > reach {
				t.Errorf("read to %d, past the reach at %d", got, reach)
			}
		})
	}
}

// TestRechunkReadsOnWhereCutsMoved checks that cutting again still gives a
// full cut's pieces where it must read past the reach, piece by piece:
// content whose cuts resynchronise only late, and random changes, half of
// them starting on a cut, some reaching the end of the content.
func TestRechunkReadsOnWhereCutsMoved(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 507))
	for _, old := range [][]byte{lateResync(), randomBytes(3<<20, 2)} {
		size := int64(len(old))
		base := &chunked{pieces: chunkOf(t, old), size: size}
		for i := range 40 {
			b := slices.Clone(old)
			var changed spans
			for range 1 + r.IntN(3) {
				off := r.Int64N(size)
				if i%2 == 0 {
					off = base.pieces[r.IntN(len(base.pieces))].Offset
				}
				n := 1 + r.Int64N(min(size-off, 600<<10))
				copy(b[off:], randomBytes(int(n), r.Uint64()))
				changed = changed.add(off, off+n)
			}
			pieces, _, err := rechunk(bytes.NewReader(b), size, base, changed)
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(pieces, chunkOf(t, b)) {
				t.Fatalf("case %d: the pieces differ from a full cut's", i)
			}
		}
	}
}

// TestCommitsCutAll checks when a Commit cuts the whole file, rather than
// only what changed, after a first Commit following a write at 1 MiB.
func TestCommitsCutAll(t *testing.T) {
	const size = 8 << 20
	tests := []struct {
		name   string
		change func(m *model)
		whole  bool
	}{
		{"a small write", func(m *model) { m.write(randomBytes(4096, 7), 2<<20) }, false},
		{"several small writes", func(m *model) {
			m.write(randomBytes(100, 7), 10)
			m.write(randomBytes(4096, 8), 5<<20)
		}, false},
		{"a write where the cuts after another agree again", func(m *model) {
			// A change mid-piece leaves the cut at its end, which depends
			// on only the bytes just before it, where it was; the second
			// range starts at that cut.
			p := m.pieces[4]
			m.write(randomBytes(100, 7), p.Offset+int64(p.Length)/2)
			// Keeping the byte the cut takes in, so the cut stays.
			at := p.Offset + int64(p.Length)
			b := randomBytes(100, 8)
			b[0] = m.b[at]
			m.write(b, at)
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
		{"a write that failed", func(m *model) {
			m.write(randomBytes(4096, 7), 2<<20)
			// A failed write leaves the Copy unable to say what changed.
			m.failing(func() {
				if _, err := m.c.WriteAt(m.t.Context(), []byte("x"), 0); err == nil {
					m.t.Fatal("a write to a closed file succeeded")
				}
			})
		}, true},
		{"a truncation that failed", func(m *model) {
			m.write(randomBytes(4096, 7), 2<<20)
			// Mid-block, so it fails reading the block it cuts short,
			// before changing anything.
			m.failing(func() {
				if err := m.c.Truncate(m.t.Context(), 3<<20+100); err == nil {
					m.t.Fatal("truncating a closed file succeeded")
				}
			})
		}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			b := randomBytes(size, 1)
			m := &model{t: t, c: cleanCopy(t, b), b: slices.Clone(b)}
			m.write(randomBytes(4096, 2), 1<<20)
			if m.commit().partly {
				t.Fatal("the first Commit cut only what changed")
			}
			tt.change(m)
			if cut := m.commit(); cut.partly == tt.whole {
				t.Fatalf("cut only what changed: %v, want %v", cut.partly, !tt.whole)
			}
		})
	}
}

// TestPartialSnapshots checks a Commit cutting only what changed copies
// only the blocks that cut reads, to each change's reach, unless they're
// more than half the file: then it copies it all, and still cuts only what
// changed.
func TestPartialSnapshots(t *testing.T) {
	const size = 8 << 20
	tests := []struct {
		name   string
		writes []int64
		whole  bool
	}{
		{"one write", []int64{4 << 20}, false},
		{"writes far apart", []int64{1 << 20, 6 << 20}, false},
		{"writes all over the file", spread(size, 256<<10), true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			b := randomBytes(size, 1)
			m := &model{t: t, c: cleanCopyFrom(t, b, chunkOf(t, b)), b: slices.Clone(b)}
			for _, off := range tt.writes {
				m.write(randomBytes(4096, uint64(off)), off)
			}
			cut := m.commit()
			if !cut.partly {
				t.Fatal("cut the whole file")
			}
			if limit := int64(len(tt.writes)) * (2*ChunkMax + 4096); cut.bytes > limit {
				t.Errorf("cut %d bytes, more than %d", cut.bytes, limit)
			}
			if whole := cut.copied == size; whole != tt.whole {
				t.Errorf("the snapshot copied %d bytes of %d", cut.copied, size)
			}
		})
	}
}

// spread returns offsets every step bytes through size bytes, from the
// middle of the first step.
func spread(size, step int64) []int64 {
	var out []int64
	for off := step / 2; off < size; off += step {
		out = append(out, off)
	}
	return out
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
			t.Parallel()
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
			cut := m.commit()
			switch {
			case tt.write && cut.partly:
				t.Error("cut only what changed, though the Copy was written past the snapshot")
			case !tt.write && !cut.partly:
				t.Error("cut the whole file")
			case !tt.write && cut.copied <= int64(4<<20+2*ChunkMax):
				t.Errorf("copied %d bytes: the cut found the old cuts within the snapshot, and the test needs content that resynchronises later", cut.copied)
			}
		})
	}
}

// TestSnapshotReadPastAChange checks a read of a partial snapshot, past
// what it holds, fails if the content there was written since the
// snapshot, or its size changed, rather than reading content the snapshot
// wasn't taken of.
func TestSnapshotReadPastAChange(t *testing.T) {
	const size = 8 << 20
	tests := []struct {
		name   string
		change func(m *model)
		moved  bool
	}{
		{"unchanged", func(*model) {}, false},
		{"written there", func(m *model) { m.write(randomBytes(4096, 4), size-4096) }, true},
		{"written elsewhere", func(m *model) { m.write(randomBytes(4096, 4), 4096) }, false},
		{"grown", func(m *model) { m.truncate(size + 1) }, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			b := randomBytes(size, 1)
			m := &model{t: t, c: cleanCopyFrom(t, b, chunkOf(t, b)), b: slices.Clone(b)}
			m.write(randomBytes(4096, 3), 4<<20)
			var readErr error
			err := m.c.Commit(t.Context(), nil, func(content io.ReaderAt, _ int64, _ []Piece, st State) (uint64, error) {
				if _, ok := content.(*partial); !ok {
					t.Fatal("the snapshot holds all the file")
				}
				tt.change(m)
				got := make([]byte, 4096)
				var n int
				n, readErr = content.ReadAt(got, size-4096)
				if !tt.moved && (readErr != nil || n != len(got) || !bytes.Equal(got, b[size-4096:])) {
					t.Errorf("read %d bytes past the snapshot, %v, and not the content it was taken of: %v", n, readErr, !bytes.Equal(got, b[size-4096:]))
				}
				return st.Generation + 1, nil
			})
			if err != nil {
				t.Fatal(err)
			}
			if tt.moved && !errors.Is(readErr, errMoved) {
				t.Errorf("reading past the snapshot: %v, want errMoved", readErr)
			}
		})
	}
}

// TestCommitAgainAfterAReadPastAChange checks a Commit whose commit fails
// reading past a partial snapshot, where the content changed, commits
// again from a snapshot of the whole file.
func TestCommitAgainAfterAReadPastAChange(t *testing.T) {
	const size = 8 << 20
	b := randomBytes(size, 1)
	m := &model{t: t, c: cleanCopyFrom(t, b, chunkOf(t, b)), b: slices.Clone(b)}
	m.write(randomBytes(4096, 3), 4<<20)
	calls := 0
	err := m.c.Commit(t.Context(), nil, func(content io.ReaderAt, size int64, pieces []Piece, st State) (uint64, error) {
		calls++
		if calls == 1 {
			m.write(randomBytes(4096, 4), size-4096)
		} else if want := chunkOf(t, m.b); !slices.Equal(pieces, want) {
			t.Errorf("the second try's %d pieces differ from a full cut's %d", len(pieces), len(want))
		}
		// As an upload of a chunk the server lacks reads it.
		last := pieces[len(pieces)-1]
		got := make([]byte, last.Length)
		if _, err := content.ReadAt(got, last.Offset); err != nil {
			return 0, fmt.Errorf("reading a chunk to upload: %w", err)
		}
		if calls == 2 && !bytes.Equal(got, m.b[last.Offset:]) {
			t.Error("the second try's snapshot lacks the write made during the first")
		}
		return st.Generation + 1, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if calls != 2 {
		t.Errorf("commit called %d times, want 2", calls)
	}
	if m.c.lastCut.partly {
		t.Error("the second Commit cut only what changed")
	}
	// The write during the first try came before the second's snapshot.
	if m.c.State().Dirty {
		t.Error("dirty after committing the write in the second try")
	}
}

// TestNoCommitAgainAfterAReplacement checks a Commit whose read past a
// partial snapshot fails because the content was replaced, as by an
// overwrite, doesn't commit the replacement: it fails, and leaves the
// replacement dirty for its own Commit.
func TestNoCommitAgainAfterAReplacement(t *testing.T) {
	const size = 8 << 20
	b := randomBytes(size, 1)
	m := &model{t: t, c: cleanCopyFrom(t, b, chunkOf(t, b)), b: slices.Clone(b)}
	m.write(randomBytes(4096, 3), 4<<20)
	calls := 0
	err := m.c.Commit(t.Context(), nil, func(content io.ReaderAt, size int64, _ []Piece, st State) (uint64, error) {
		calls++
		m.c.Discard()
		if err := m.c.Fill(State{Generation: 9}, nil); err != nil {
			t.Fatal(err)
		}
		if _, err := m.c.WriteAt(m.t.Context(), []byte("replacement"), 0); err != nil {
			t.Fatal(err)
		}
		if _, err := content.ReadAt(make([]byte, 4096), size-4096); err != nil {
			return 0, fmt.Errorf("reading a chunk to upload: %w", err)
		}
		return st.Generation + 1, nil
	})
	if !errors.Is(err, errMoved) {
		t.Errorf("Commit = %v, want errMoved", err)
	}
	if calls != 1 {
		t.Errorf("commit called %d times, want once", calls)
	}
	if st := m.c.State(); !st.Dirty || st.Generation != 9 {
		t.Errorf("the replacement's State is %+v, want it dirty at Generation 9", st)
	}
}

// TestSnapshotOfAShortFile checks a partial snapshot's read past what it
// holds, of a Copy whose file is shorter than its content, as damage can
// leave it, fails rather than ending the content early.
func TestSnapshotOfAShortFile(t *testing.T) {
	const size = 8 << 20
	b := randomBytes(size, 1)
	m := &model{t: t, c: cleanCopyFrom(t, b, chunkOf(t, b)), b: slices.Clone(b)}
	m.write(randomBytes(4096, 3), 1<<20)
	var readErr error
	err := m.c.Commit(t.Context(), nil, func(content io.ReaderAt, size int64, _ []Piece, st State) (uint64, error) {
		m.c.mu.Lock()
		err := m.c.content.f.Truncate(int64(headerSize) + (size/2)/blockSize*slotSize)
		m.c.mu.Unlock()
		if err != nil {
			t.Fatal(err)
		}
		_, readErr = content.ReadAt(make([]byte, 4096), size-4096)
		return st.Generation + 1, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if !errors.Is(readErr, io.ErrUnexpectedEOF) {
		t.Errorf("reading past the end of the file: %v, want io.ErrUnexpectedEOF", readErr)
	}
}

func TestCovers(t *testing.T) {
	pieces := []Piece{{Offset: 0, Length: 10}, {Offset: 10, Length: 5}}
	tests := []struct {
		name   string
		pieces []Piece
		size   int64
		want   bool
	}{
		{"all", pieces, 15, true},
		{"short", pieces[:1], 15, false},
		{"long", pieces, 12, false},
		{"a gap", []Piece{{Offset: 0, Length: 10}, {Offset: 11, Length: 4}}, 15, false},
		{"none of nothing", nil, 0, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := covers(tt.pieces, tt.size); got != tt.want {
				t.Errorf("covers = %v, want %v", got, tt.want)
			}
		})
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
	const size = 8 << 20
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
			t.Parallel()
			m := &model{t: t, c: cleanCopyFrom(t, b, tt.pieces), b: slices.Clone(b)}
			m.write(randomBytes(4096, 2), 4<<20)
			if cut := m.commit(); cut.partly == tt.whole {
				t.Fatalf("cut only what changed: %v, want %v", cut.partly, !tt.whole)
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
	if _, err := c.WriteAt(t.Context(), randomBytes(4096, 2), 4<<20); err != nil {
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
