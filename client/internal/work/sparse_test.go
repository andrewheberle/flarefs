package work

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"sort"
	"sync"
	"sync/atomic"
	"testing"
)

// chunkStore holds chunks by hash, as the Volume does, for sparse Copies'
// Sources to read, and counts the bytes they read.
type chunkStore struct {
	mu     sync.Mutex
	chunks map[[32]byte][]byte
	read   atomic.Int64
}

func newChunkStore() *chunkStore { return &chunkStore{chunks: map[[32]byte][]byte{}} }

func (s *chunkStore) put(hash [32]byte, b []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.chunks[hash] = slices.Clone(b)
}

// putAll puts each of pieces' chunks of b.
func (s *chunkStore) putAll(b []byte, pieces []Piece) {
	for _, p := range pieces {
		s.put(p.Hash, b[p.Offset:p.Offset+int64(p.Length)])
	}
}

// lose drops a chunk, as garbage collection deletes one.
func (s *chunkStore) lose(hash [32]byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.chunks, hash)
}

func (s *chunkStore) sources(pieces []Piece, size int64, _ bool) Source {
	return &storeSource{s: s, pieces: pieces, size: size}
}

// storeSource reads content of size bytes in pieces from a chunkStore.
type storeSource struct {
	s      *chunkStore
	pieces []Piece
	size   int64
}

func (*storeSource) Prefetch(context.Context, int64, int64) {}

func (r *storeSource) ReadAt(ctx context.Context, p []byte, off int64) (int, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	n := 0
	for n < len(p) {
		at := off + int64(n)
		if at >= r.size {
			return n, io.EOF
		}
		i := sort.Search(len(r.pieces), func(i int) bool { return r.pieces[i].Offset+int64(r.pieces[i].Length) > at })
		piece := r.pieces[i]
		r.s.mu.Lock()
		b, ok := r.s.chunks[piece.Hash]
		r.s.mu.Unlock()
		if !ok {
			return n, fmt.Errorf("the chunk at %d: %w", piece.Offset, ErrLostChunk)
		}
		n += copy(p[n:], b[at-piece.Offset:])
	}
	r.s.read.Add(int64(n))
	return n, nil
}

// sparseDir returns a keyed Dir in root that fills Copies sparsely from
// store.
func sparseDir(t *testing.T, root string, store *chunkStore) *Dir {
	t.Helper()
	d, err := openKeyed(root)
	if err != nil {
		t.Fatal(err)
	}
	d.SetSources(store.sources, nil)
	// Windows can't remove the folder while a copy is open.
	t.Cleanup(d.Close)
	return d
}

// sparseModel returns a model of file 1, filled sparsely with b at
// Generation 3, and clean.
func sparseModel(t *testing.T, b []byte) *model {
	t.Helper()
	return sparseModelIn(t, t.TempDir(), b)
}

// sparseModelIn is sparseModel, with the Dir in root.
func sparseModelIn(t *testing.T, root string, b []byte) *model {
	t.Helper()
	store := newChunkStore()
	pieces := chunkOf(t, b)
	store.putAll(b, pieces)
	c := sparseDir(t, root, store).Acquire(1)
	if err := c.FillSparse(State{Generation: 3}, pieces, int64(len(b))); err != nil {
		t.Fatal(err)
	}
	return &model{t: t, c: c, b: slices.Clone(b), pieces: pieces, store: store}
}

// TestFillSparse checks a sparse fill copies none of the content, and
// reads it all from the source, with its pieces saved beside the copy.
func TestFillSparse(t *testing.T) {
	const size = 8<<20 + 100
	b := randomBytes(size, 1)
	m := sparseModel(t, b)
	if n := m.store.read.Load(); n != 0 {
		t.Errorf("the fill read %d bytes from the source", n)
	}
	m.check()
	if n := m.store.read.Load(); n != size {
		t.Errorf("reading it all read %d bytes from the source, want %d", n, size)
	}
	k, err := m.c.dir.key()
	if err != nil {
		t.Fatal(err)
	}
	saved, err := m.c.dir.loadBase(k, 1)
	if err != nil {
		t.Fatal(err)
	}
	if saved == nil || saved.generation != 3 || saved.size != size || saved.horizon != size || !slices.Equal(saved.pieces, m.pieces) {
		t.Errorf("the saved base is %+v", saved)
	}
}

// TestFillSparseRefuses checks FillSparse refuses what it can't fill
// sparsely, so the caller fills the Copy whole.
func TestFillSparseRefuses(t *testing.T) {
	b := randomBytes(1<<20, 1)
	pieces := chunkOf(t, b)
	plain, err := openKeyed(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(plain.Close)
	tests := []struct {
		name   string
		d      *Dir
		pieces []Piece
		size   int64
	}{
		{"no sources", plain, pieces, int64(len(b))},
		{"pieces short of the size", sparseDir(t, t.TempDir(), newChunkStore()), pieces, int64(len(b)) + 1},
		{"empty", sparseDir(t, t.TempDir(), newChunkStore()), nil, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := tt.d.Acquire(1)
			if err := c.FillSparse(State{}, tt.pieces, tt.size); !errors.Is(err, ErrNotSparse) {
				t.Errorf("FillSparse = %v, want ErrNotSparse", err)
			}
			if c.HasContent() {
				t.Error("the Copy has content")
			}
		})
	}
}

// TestSparseCopies checks writes and truncations of a sparse Copy read
// back as they would from a whole one, before and after a Commit, and
// after a crash.
func TestSparseCopies(t *testing.T) {
	const size = 8<<20 + 100 // a last block cut short
	tests := []struct {
		name   string
		change func(m *model)
	}{
		{"a write inside a block", func(m *model) { m.write(randomBytes(10, 2), 5000) }},
		{"a write across blocks", func(m *model) { m.write(randomBytes(3*blockSize, 2), 3<<20+100) }},
		{"a write to the last block", func(m *model) { m.write(randomBytes(10, 2), size-5) }},
		{"a write past the end", func(m *model) { m.write(randomBytes(10, 2), size+3*blockSize+7) }},
		{"growing from a last block never written", func(m *model) { m.truncate(size + 2*blockSize) }},
		{"growing from a last block written", func(m *model) {
			m.write(randomBytes(10, 2), size-50)
			m.truncate(size + 2*blockSize)
		}},
		{"shrinking into a block, then growing", func(m *model) {
			m.truncate(5<<20 + 77)
			m.truncate(size)
		}},
		{"shrinking to a block's end, then growing", func(m *model) {
			m.truncate(5 << 20)
			m.write(randomBytes(10, 2), 6<<20)
		}},
		{"shrinking past a write, then growing", func(m *model) {
			m.write(randomBytes(10, 2), 6<<20)
			m.truncate(4 << 20)
			m.truncate(size)
		}},
		{"truncating to nothing, then growing", func(m *model) {
			m.truncate(0)
			m.write(randomBytes(10, 2), 1<<20)
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			m := sparseModelIn(t, root, randomBytes(size, 1))
			tt.change(m)
			m.check()
			m.commit()
			m.check()
			// What a crash leaves reads the same, from the saved base.
			m.write(randomBytes(10, 3), 2<<20)
			m.c.dir.Close()
			checkLeftover(t, root, m.store, m.b, 0)
		})
	}
}

// checkLeftover checks the leftover of file 1 in root reads as want, with
// lost blocks lost.
func checkLeftover(t *testing.T, root string, store *chunkStore, want []byte, lost int) {
	t.Helper()
	d := sparseDir(t, root, store)
	states, unreadable, err := d.Leftovers(t.Context())
	if err != nil || unreadable != 0 || len(states) != 1 || !states[0].Dirty {
		t.Fatalf("Leftovers = %+v, %d unreadable, %v", states, unreadable, err)
	}
	l, err := d.OpenLeftover(t.Context(), 1)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = l.Close() }()
	got := make([]byte, len(want))
	if n, err := l.ReadAt(got, 0); n != len(want) || (err != nil && !errors.Is(err, io.EOF)) {
		t.Fatalf("reading the leftover: %d bytes, %v", n, err)
	}
	if l.Size() != int64(len(want)) || !bytes.Equal(got, want) {
		t.Errorf("the leftover reads %d bytes, the same: %v", l.Size(), bytes.Equal(got, want))
	}
	if l.Lost() != lost {
		t.Errorf("%d blocks lost, want %d", l.Lost(), lost)
	}
}

// TestSparseCommitsCutWhatChanged is TestCommitsCutWhatChanged for sparse
// Copies, which also check each Copy reads as its model.
func TestSparseCommitsCutWhatChanged(t *testing.T) {
	var commits, partials atomic.Int64
	t.Run("seeds", func(t *testing.T) {
		for seed := range uint64(10) {
			t.Run(fmt.Sprint(seed), func(t *testing.T) {
				t.Parallel()
				commitsCutWhatChanged(t, seed, &commits, &partials, true)
			})
		}
	})
	if p, c := partials.Load(), commits.Load(); p < c/3 {
		t.Errorf("%d of %d Commits cut only what changed", p, c)
	}
}

// TestSparseLostChunk checks a sparse Copy's read of a block whose chunk is
// lost fails, and its leftover reads it as zeros, counted as lost.
func TestSparseLostChunk(t *testing.T) {
	const size = 8 << 20
	root := t.TempDir()
	m := sparseModelIn(t, root, randomBytes(size, 1))
	m.write(randomBytes(10, 2), 1<<20)
	// A chunk written nowhere.
	gone := m.pieces[len(m.pieces)/2]
	if gone.Offset < 2<<20 {
		t.Fatalf("the chunk at %d is where the test wrote", gone.Offset)
	}
	m.store.lose(gone.Hash)
	if _, err := m.c.ReadAt(t.Context(), make([]byte, 10), gone.Offset); !errors.Is(err, ErrLostChunk) {
		t.Errorf("reading the lost chunk = %v, want ErrLostChunk", err)
	}
	m.c.dir.Close()
	// Every block holding some of the chunk is lost.
	first, last := gone.Offset/blockSize, (gone.Offset+int64(gone.Length)-1)/blockSize
	want := slices.Clone(m.b)
	clear(want[first*blockSize : (last+1)*blockSize])
	checkLeftover(t, root, m.store, want, int(last-first+1))
}

// TestSparseWriteDuringACommit checks a write to a block never written,
// during a Commit, doesn't reach that Commit's snapshot.
func TestSparseWriteDuringACommit(t *testing.T) {
	const size = 8 << 20
	b := randomBytes(size, 1)
	m := sparseModel(t, b)
	m.write(randomBytes(4096, 2), 1<<20)
	want := slices.Clone(m.b)
	m.c.afterSnapshot = func() {
		m.c.afterSnapshot = nil
		m.write(randomBytes(4096, 3), 6<<20)
	}
	err := m.c.Commit(t.Context(), nil, func(content io.ReaderAt, size int64, pieces []Piece, st State) (uint64, error) {
		got := make([]byte, size)
		if _, err := content.ReadAt(got, 0); err != nil && !errors.Is(err, io.EOF) {
			return 0, err
		}
		if !bytes.Equal(got, want) {
			t.Error("the snapshot holds the write made after it was taken")
		}
		if full := chunkOf(t, want); !slices.Equal(pieces, full) {
			t.Errorf("%d pieces differ from a full cut's %d", len(pieces), len(full))
		}
		m.store.putAll(want, pieces)
		return st.Generation + 1, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if !m.c.State().Dirty {
		t.Error("the write during the Commit isn't left dirty")
	}
	m.check()
	m.commit()
	m.check()
}

// TestSparseSnapshotCopiesWrittenBlocksLater checks a sparse Copy's
// snapshot for a cut of only what changed copies blocks written before,
// away from the change, only when a read needs them, and that if they've
// been written since, the Commit cuts the whole file from a new snapshot.
func TestSparseSnapshotCopiesWrittenBlocksLater(t *testing.T) {
	for _, rewrite := range []bool{false, true} {
		t.Run(fmt.Sprintf("rewritten %v", rewrite), func(t *testing.T) {
			const size = 8 << 20
			m := sparseModel(t, randomBytes(size, 1))
			const away = 6 << 20
			m.write(randomBytes(4096, 2), 1<<20)
			m.write(randomBytes(4096, 3), away)
			m.commit()
			m.write(randomBytes(4096, 4), 1<<20)
			calls := 0
			err := m.c.Commit(t.Context(), nil, func(content io.ReaderAt, size int64, pieces []Piece, st State) (uint64, error) {
				calls++
				if calls == 1 {
					if copied := m.c.lastCut.copied; copied >= away-1<<20 {
						t.Errorf("the snapshot copied %d bytes, as far as the write away from the change", copied)
					}
					if rewrite {
						m.write(randomBytes(4096, 5), away)
					}
				}
				// As an upload of a chunk the server lacks reads it.
				got := make([]byte, 4096)
				if _, err := content.ReadAt(got, away); err != nil {
					return 0, fmt.Errorf("reading a chunk to upload: %w", err)
				}
				if calls == 1 && !bytes.Equal(got, m.b[away:away+4096]) {
					t.Error("the snapshot's block written before the change isn't what was written")
				}
				if want := chunkOf(t, m.b); calls == 2 && !slices.Equal(pieces, want) {
					t.Errorf("the second try's %d pieces differ from a full cut's %d", len(pieces), len(want))
				}
				return st.Generation + 1, nil
			})
			if err != nil {
				t.Fatal(err)
			}
			if want := map[bool]int{false: 1, true: 2}[rewrite]; calls != want {
				t.Errorf("commit called %d times, want %d", calls, want)
			}
		})
	}
}

// TestSparseCopyRebases checks a sparse Copy reads what it hasn't written
// from its last Commit once that's made, saved for recovery too, so the
// chunks only the fill's Generation held can go.
func TestSparseCopyRebases(t *testing.T) {
	const size = 8 << 20
	root := t.TempDir()
	m := sparseModelIn(t, root, randomBytes(size, 1))
	filled := m.pieces
	m.write(randomBytes(64<<10, 2), 3<<20)
	m.commit()
	kept := map[[32]byte]bool{}
	for _, p := range m.pieces {
		kept[p.Hash] = true
	}
	for _, p := range filled {
		if !kept[p.Hash] {
			m.store.lose(p.Hash)
		}
	}
	m.check()
	k, err := m.c.dir.key()
	if err != nil {
		t.Fatal(err)
	}
	saved, err := m.c.dir.loadBase(k, 1)
	if err != nil {
		t.Fatal(err)
	}
	if saved.generation != 4 || !slices.Equal(saved.pieces, m.pieces) {
		t.Errorf("the saved base is Generation %d, its pieces the last Commit's: %v", saved.generation, slices.Equal(saved.pieces, m.pieces))
	}
	m.write(randomBytes(10, 3), 5<<20)
	m.c.dir.Close()
	checkLeftover(t, root, m.store, m.b, 0)
}

// TestSparseCopyRemoved checks a sparse Copy's saved base goes with it.
func TestSparseCopyRemoved(t *testing.T) {
	root := t.TempDir()
	m := sparseModelIn(t, root, randomBytes(1<<20, 1))
	m.c.dir.Release(m.c)
	if _, err := os.Stat(m.c.dir.basePath(1)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the base is still there: %v", err)
	}
}
