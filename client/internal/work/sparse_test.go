package work

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// chunkStore holds chunks by hash, as the Volume does, for sparse Copies'
// Sources to read, and counts the bytes they read.
type chunkStore struct {
	mu     sync.Mutex
	chunks map[[32]byte][]byte
	read   atomic.Int64
	// uses lists what each Source made was for.
	uses []SourceUse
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

func (s *chunkStore) sources(pieces []Piece, size int64, use SourceUse) Source {
	s.mu.Lock()
	s.uses = append(s.uses, use)
	s.mu.Unlock()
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
	if err := c.FillSparse(t.Context(), State{Generation: 3}, pieces, int64(len(b))); err != nil {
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
	// The fill saves its base again in the background, forced to disk
	// (#581), renaming a new file over the one it saved first: on Windows,
	// a read as it's renamed can fail with a sharing violation (#829).
	m.c.dir.flushes.Wait()
	k, err := m.c.dir.key()
	if err != nil {
		t.Fatal(err)
	}
	saved, err := m.c.dir.loadBase(t.Context(), k, State{ID: 1})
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
			if err := c.FillSparse(t.Context(), State{}, tt.pieces, tt.size); !errors.Is(err, ErrNotSparse) {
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
	l, err := d.OpenLeftover(t.Context(), State{ID: 1})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = l.Close() }()
	store.mu.Lock()
	if use := store.uses[len(store.uses)-1]; use != ForRecovery {
		t.Errorf("the leftover's Source is for %d, want ForRecovery", use)
	}
	store.mu.Unlock()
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
	// The new base is saved in the background (#581).
	m.c.dir.flushes.Wait()
	k, err := m.c.dir.key()
	if err != nil {
		t.Fatal(err)
	}
	saved, err := m.c.dir.loadBase(t.Context(), k, State{ID: 1})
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
	if _, err := os.Stat(m.c.dir.basePath("1")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the base is still there: %v", err)
	}
}

// TestSparseCopyLockOrder checks lookups (Peek and Release), writes and
// Commits of a sparse Copy, all at once, never deadlock: a Commit takes
// the Dir's Sources holding the Copy's lock, which Peek and Release take
// after the Dir's.
func TestSparseCopyLockOrder(t *testing.T) {
	const size = 2 << 20
	m := sparseModel(t, randomBytes(size, 1))
	d := m.c.dir
	done := make(chan struct{})
	var wg sync.WaitGroup
	stop := time.Now().Add(500 * time.Millisecond)
	wg.Go(func() {
		for time.Now().Before(stop) {
			if c := d.Peek(1); c != nil {
				d.Release(c)
			}
		}
	})
	wg.Go(func() {
		for i := 0; time.Now().Before(stop); i++ {
			if _, err := m.c.WriteAt(context.Background(), []byte{byte(i)}, int64(i*4099%size)); err != nil {
				t.Error(err)
				return
			}
		}
	})
	wg.Go(func() {
		for time.Now().Before(stop) {
			err := m.c.Commit(context.Background(), nil, func(content io.ReaderAt, size int64, pieces []Piece, st State) (uint64, error) {
				for _, p := range pieces {
					b := make([]byte, p.Length)
					if _, err := content.ReadAt(b, p.Offset); err != nil && !errors.Is(err, io.EOF) {
						return 0, err
					}
					m.store.put(p.Hash, b)
				}
				return st.Generation + 1, nil
			})
			if err != nil {
				t.Error(err)
				return
			}
		}
	})
	go func() {
		wg.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(30 * time.Second):
		t.Fatal("deadlocked")
	}
}

// heldSource is a Source whose reads wait for release, as a fetch of a
// chunk the cache lacks waits on the network, and say when one starts.
type heldSource struct {
	Source
	started chan<- struct{}
	release <-chan struct{}
}

func (s heldSource) ReadAt(ctx context.Context, p []byte, off int64) (int, error) {
	s.started <- struct{}{}
	<-s.release
	return s.Source.ReadAt(ctx, p, off)
}

// TestSparseSlowReadStallsOnlyItsFile checks a read of a sparse Copy
// waiting on the network holds up only writes to that file, and the reads
// queued behind them, never another file's Working copy, nor the Dir.
func TestSparseSlowReadStallsOnlyItsFile(t *testing.T) {
	const size = 1 << 20
	b := randomBytes(size, 1)
	store := newChunkStore()
	pieces := chunkOf(t, b)
	store.putAll(b, pieces)
	started, release := make(chan struct{}, 1), make(chan struct{})
	defer close(release)
	d, err := openKeyed(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	d.SetSources(func(pieces []Piece, size int64, use SourceUse) Source {
		return heldSource{store.sources(pieces, size, use), started, release}
	}, nil)
	slow, other := d.Acquire(1), d.Acquire(2)
	for _, c := range []*Copy{slow, other} {
		if err := c.FillSparse(t.Context(), State{Generation: 3}, pieces, size); err != nil {
			t.Fatal(err)
		}
	}
	go func() { _, _ = slow.ReadAt(context.Background(), make([]byte, 10), 0) }()
	<-started
	// A write to the same file waits for the read; a Release, Peek or
	// Acquire of any file mustn't.
	go func() { _, _ = slow.WriteAt(context.Background(), []byte("x"), size/2) }()
	time.Sleep(20 * time.Millisecond)
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		for _, id := range []uint64{1, 2} {
			if c := d.Peek(id); c != nil {
				d.Release(c)
			}
		}
		d.Release(d.Acquire(3))
		// Another file's writes and reads go on, though its reads of holes
		// wait on the network too: here, for their own fetch.
		if _, err := other.WriteAt(context.Background(), make([]byte, blockSize), 0); err != nil {
			t.Error(err)
		}
		if _, err := other.ReadAt(context.Background(), make([]byte, blockSize), 0); err != nil {
			t.Error(err)
		}
	}()
	select {
	case <-finished:
	case <-time.After(5 * time.Second):
		t.Fatal("a read of one file waiting on the network held up the Dir or another file")
	}
}

// TestSparseViewDoesntWaitForAFetch checks View answers at once, as of
// the last change done, while a sparse Copy's lock is held by a write
// waiting on the network for the chunk it writes into, or wanted by a
// write queued behind a read waiting on the network (#380).
func TestSparseViewDoesntWaitForAFetch(t *testing.T) {
	const size = 1 << 20
	created := time.Date(2026, 12, 3, 9, 5, 7, 0, time.UTC)
	for _, tc := range []struct {
		name string
		// hold starts what waits on the network, through c's lock, and
		// returns its errors once it's done.
		hold func(c *Copy, started <-chan struct{}) []chan error
	}{
		{"a write fetching", func(c *Copy, started <-chan struct{}) []chan error {
			wrote := make(chan error, 1)
			go func() {
				// Part of a block never written.
				_, err := c.WriteAt(context.Background(), []byte("x"), size/2+1)
				wrote <- err
			}()
			<-started
			return []chan error{wrote}
		}},
		{"a read fetching, with a write queued", func(c *Copy, started <-chan struct{}) []chan error {
			read, wrote := make(chan error, 1), make(chan error, 1)
			go func() {
				_, err := c.ReadAt(context.Background(), make([]byte, 10), 3)
				read <- err
			}()
			<-started
			go func() {
				// A block already written: it fetches nothing, but waits
				// for the read, and makes later readers of the lock wait.
				_, err := c.WriteAt(context.Background(), []byte("y"), size)
				wrote <- err
			}()
			time.Sleep(20 * time.Millisecond)
			return []chan error{read, wrote}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := randomBytes(size, 1)
			store := newChunkStore()
			pieces := chunkOf(t, b)
			store.putAll(b, pieces)
			started, release := make(chan struct{}, 64), make(chan struct{})
			d, err := openKeyed(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(d.Close)
			d.SetSources(func(pieces []Piece, size int64, use SourceUse) Source {
				return heldSource{store.sources(pieces, size, use), started, release}
			}, nil)
			c := d.Acquire(1)
			defer d.Release(c)
			if v, ok := c.View(); ok {
				t.Fatalf("View of a Copy with no content = %+v, want none", v)
			}
			if err := c.FillSparse(t.Context(), State{Generation: 3}, pieces, size); err != nil {
				t.Fatal(err)
			}
			if v, ok := c.View(); !ok || v.Dirty || v.Size != size || !v.Written.IsZero() {
				t.Fatalf("View of a Copy just filled = %+v, %v; want clean, of %d bytes, never written", v, ok, size)
			}
			// Past the end, in a block of its own: it fetches nothing.
			before := time.Now()
			if _, err := c.WriteAt(t.Context(), []byte("tail"), size); err != nil {
				t.Fatal(err)
			}
			if !c.HoldTimes(Times{Created: created}) {
				t.Fatal("HoldTimes of a dirty Copy held nothing")
			}
			want := View{Dirty: true, Generation: 3, Size: size + 4, Times: Times{Created: created}}

			done := tc.hold(c, started)
			got := make(chan View, 1)
			go func() {
				v, _ := c.View()
				got <- v
			}()
			select {
			case v := <-got:
				if v.Written.Before(before) {
					t.Errorf("View's written time %v is before the write, at %v", v.Written, before)
				}
				v.Written = time.Time{}
				if v != want {
					t.Errorf("View = %+v, want %+v", v, want)
				}
			case <-time.After(5 * time.Second):
				t.Error("View waited for a fetch")
			}
			close(release)
			for _, ch := range done {
				if err := <-ch; err != nil {
					t.Fatal(err)
				}
			}
			if v, _ := c.View(); v.Size != size+4 || !v.Dirty {
				t.Errorf("View once the fetch is done = %+v, want dirty, of %d bytes", v, size+4)
			}
			c.Discard()
			if v, ok := c.View(); ok {
				t.Errorf("View of a Copy discarded = %+v, want none", v)
			}
		})
	}
}

// TestFailedChangeKeepsWrittenTime checks a write or truncation that
// fails before changing the content keeps the written time View gives,
// zero if there was none, and one that fails after changing some of it
// moves it, as one that succeeds does.
func TestFailedChangeKeepsWrittenTime(t *testing.T) {
	const size = 1 << 20
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	for _, tc := range []struct {
		name string
		// wrote is whether the Copy is written before op.
		wrote bool
		op    func(c *Copy) error
		// wantErr is whether op fails, and moved whether it moves the
		// written time.
		wantErr, moved bool
	}{
		// A whole block, within the content: canceled before it's written.
		{"write failing before a change", true, func(c *Copy) error {
			_, err := c.WriteAt(canceled, make([]byte, blockSize), 2*blockSize)
			return err
		}, true, false},
		{"first write failing before a change", false, func(c *Copy) error {
			_, err := c.WriteAt(canceled, make([]byte, blockSize), 2*blockSize)
			return err
		}, true, false},
		// Past the end: the content grows, then the write is canceled.
		{"write failing after a change", true, func(c *Copy) error {
			_, err := c.WriteAt(canceled, []byte("x"), size+10*blockSize+1)
			return err
		}, true, true},
		{"write", true, func(c *Copy) error {
			_, err := c.WriteAt(context.Background(), []byte("y"), 5)
			return err
		}, false, true},
		// Into a block never written, whose read is canceled.
		{"truncate failing before a change", true, func(c *Copy) error { return c.Truncate(canceled, size/2+1) }, true, false},
		{"first truncate failing before a change", false, func(c *Copy) error { return c.Truncate(canceled, size/2+1) }, true, false},
		{"truncate to the same size", true, func(c *Copy) error { return c.Truncate(context.Background(), size) }, false, false},
		{"truncate", true, func(c *Copy) error { return c.Truncate(context.Background(), size/2) }, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := sparseModel(t, randomBytes(size, 1))
			if tc.wrote {
				if _, err := m.c.WriteAt(t.Context(), []byte("x"), 0); err != nil {
					t.Fatal(err)
				}
			}
			v, _ := m.c.View()
			before := v.Written
			// Later than the clock's resolution, on every platform.
			time.Sleep(20 * time.Millisecond)
			if err := tc.op(m.c); (err != nil) != tc.wantErr {
				t.Fatalf("err = %v, want an error: %v", err, tc.wantErr)
			}
			v, _ = m.c.View()
			if moved := !v.Written.Equal(before); moved != tc.moved {
				t.Errorf("the written time went from %v to %v; want it moved: %v", before, v.Written, tc.moved)
			}
		})
	}
}

// TestLastReleaseWaitsWithoutTheDir checks the last Release of a Copy whose
// lock is held, as by a write waiting on the network, doesn't hold up
// other files: Acquire of another goes on.
func TestLastReleaseWaitsWithoutTheDir(t *testing.T) {
	m := sparseModel(t, randomBytes(1<<20, 1))
	d := m.c.dir
	m.c.mu.Lock()
	released := make(chan struct{})
	go func() {
		defer close(released)
		d.Release(m.c)
	}()
	// Long enough for Release to be waiting for the Copy's lock.
	time.Sleep(50 * time.Millisecond)
	acquired := make(chan struct{})
	go func() {
		defer close(acquired)
		d.Release(d.Acquire(2))
	}()
	select {
	case <-acquired:
	case <-time.After(5 * time.Second):
		t.Error("another file's Acquire waited for the Copy's lock")
	}
	m.c.mu.Unlock()
	<-released
	<-acquired
}

// TestSparseFailedTruncate checks a truncation of a sparse Copy that fails
// reading the block it cuts short, as when its request is cancelled,
// leaves the Copy as it was, reading the same, before and after a crash.
func TestSparseFailedTruncate(t *testing.T) {
	const size = 8<<20 + 100
	root := t.TempDir()
	m := sparseModelIn(t, root, randomBytes(size, 1))
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	if err := m.c.Truncate(cancelled, 5<<20+77); err == nil {
		t.Fatal("the truncation read the block it cut short with a cancelled context")
	}
	m.check()
	m.write(randomBytes(10, 2), 1<<20)
	m.check()
	m.c.dir.Close()
	checkLeftover(t, root, m.store, m.b, 0)
}

// blockBaseSaves makes forcing d's bases to disk fail, and so the saves
// that do, until the returned func is called.
func blockBaseSaves(t *testing.T, d *Dir) func() {
	t.Helper()
	fail := func(*os.File) error { return errors.New("blocked") }
	d.syncHook.Store(&fail)
	return func() { d.syncHook.Store(nil) }
}

// TestSparseShrinkSavedBeforeGrowth checks a sparse Copy shrunk below its
// horizon, whose lower horizon can't be saved, grows again only once it's
// saved: else a crash would bring back what the truncation removed.
func TestSparseShrinkSavedBeforeGrowth(t *testing.T) {
	const size = 8 << 20
	root := t.TempDir()
	m := sparseModelIn(t, root, randomBytes(size, 1))
	unblock := blockBaseSaves(t, m.c.dir)
	m.truncate(4 << 20)
	if _, err := m.c.WriteAt(t.Context(), []byte("x"), 6<<20); err == nil {
		t.Fatal("the Copy grew past a horizon not saved")
	}
	if err := m.c.Truncate(t.Context(), 6<<20); err == nil {
		t.Fatal("the Copy grew past a horizon not saved")
	}
	m.check()
	unblock()
	m.write([]byte("x"), 6<<20)
	m.check()
	m.c.dir.Close()
	checkLeftover(t, root, m.store, m.b, 0)
}

// TestSparseRebaseFails checks a sparse Copy whose new base can't be saved
// after a Commit keeps the old one saved, which its leftover reads the same
// with.
func TestSparseRebaseFails(t *testing.T) {
	const size = 8 << 20
	root := t.TempDir()
	m := sparseModelIn(t, root, randomBytes(size, 1))
	m.write(randomBytes(10, 2), 3<<20)
	unblock := blockBaseSaves(t, m.c.dir)
	m.commit()
	m.c.dir.flushes.Wait()
	unblock()
	m.check()
	k, err := m.c.dir.key()
	if err != nil {
		t.Fatal(err)
	}
	if saved, err := m.c.dir.loadBase(t.Context(), k, State{ID: 1}); err != nil || saved.generation != 3 {
		t.Errorf("the saved base is %+v, %v: want the fill's, Generation 3", saved, err)
	}
	m.write(randomBytes(10, 3), 5<<20)
	m.c.dir.Close()
	checkLeftover(t, root, m.store, m.b, 0)
}

// TestSparseRebaseSavesALoweredHorizon checks a Commit after a lowered
// horizon couldn't be saved saves the new base before it returns, rather
// than in the background, so the horizon is on disk before the Copy grows.
func TestSparseRebaseSavesALoweredHorizon(t *testing.T) {
	const size = 8 << 20
	root := t.TempDir()
	m := sparseModelIn(t, root, randomBytes(size, 1))
	unblock := blockBaseSaves(t, m.c.dir)
	m.truncate(4 << 20)
	unblock()
	h := holdFlushes(t, m.c.dir)
	done := make(chan struct{})
	go func() {
		defer close(done)
		m.commit()
	}()
	h.waitEntered(t)
	select {
	case <-done:
		t.Fatal("the Commit didn't wait for its base, with a lowered horizon not yet saved")
	case <-time.After(50 * time.Millisecond):
	}
	h.let()
	<-done
	if b := savedBase(t, m.c.dir); b.generation != 4 || b.horizon != 4<<20 {
		t.Errorf("the saved base is Generation %d up to %d, want the Commit's up to %d", b.generation, b.horizon, 4<<20)
	}
	m.write([]byte("x"), 6<<20)
	m.check()
	m.c.dir.Close()
	checkLeftover(t, root, m.store, m.b, 0)
}

// TestSparseOvertakenSaveStillLands checks a Commit's base, overtaken by
// the next Commit's while it was forced to disk, still lands if the next
// one's save fails: the last good base stays, not the one before it.
func TestSparseOvertakenSaveStillLands(t *testing.T) {
	const size = 8 << 20
	root := t.TempDir()
	m := sparseModelIn(t, root, randomBytes(size, 1))
	m.c.dir.flushes.Wait()
	// The first flush waits until let go, and the second fails.
	entered, release := make(chan struct{}), make(chan struct{})
	var calls atomic.Int32
	hook := func(f *os.File) error {
		if calls.Add(1) == 1 {
			close(entered)
			<-release
			return f.Sync()
		}
		return errors.New("blocked")
	}
	m.c.dir.syncHook.Store(&hook)
	m.write(randomBytes(10, 2), 3<<20)
	m.commit()
	<-entered
	m.write(randomBytes(10, 3), 5<<20)
	m.commit()
	close(release)
	m.c.dir.flushes.Wait()
	m.c.dir.syncHook.Store(nil)
	if b := savedBase(t, m.c.dir); b.generation != 4 {
		t.Errorf("the saved base is Generation %d, want the first Commit's, 4", b.generation)
	}
	m.write(randomBytes(10, 4), 6<<20)
	m.c.dir.Close()
	checkLeftover(t, root, m.store, m.b, 0)
}

// TestSparseCommitNeedsLostChunk checks a Commit that must read a chunk
// gone from the Volume fails, and leaves the Copy dirty.
func TestSparseCommitNeedsLostChunk(t *testing.T) {
	const size = 8 << 20
	m := sparseModel(t, randomBytes(size, 1))
	m.write(randomBytes(10, 2), 3<<20)
	for _, p := range m.pieces {
		m.store.lose(p.Hash)
	}
	called := false
	err := m.c.Commit(t.Context(), nil, func(io.ReaderAt, int64, []Piece, State) (uint64, error) {
		called = true
		return 4, nil
	})
	if !errors.Is(err, ErrLostChunk) || called {
		t.Errorf("Commit = %v, committed %v: want ErrLostChunk, before committing", err, called)
	}
	if !m.c.State().Dirty {
		t.Error("the Copy isn't dirty")
	}
}

// TestSparseLeftoverNeedsItsBase checks a sparse leftover isn't opened
// without its base: by a Dir without Sources, nor with its base damaged,
// which Leftovers counts as unreadable, keeping it.
func TestSparseLeftoverNeedsItsBase(t *testing.T) {
	t.Run("no sources", func(t *testing.T) {
		root := t.TempDir()
		m := sparseModelIn(t, root, randomBytes(1<<20, 1))
		m.write(randomBytes(10, 2), 5000)
		m.c.dir.Close()
		d, err := openKeyed(root)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(d.Close)
		if _, err := d.OpenLeftover(t.Context(), State{ID: 1}); err == nil {
			t.Error("opened a sparse leftover with nothing to read its base from")
		}
	})
	// A power cut before a base was flushed can leave it empty or cut
	// short (#581).
	for _, damage := range []struct {
		name string
		cut  func(b []byte) []byte
	}{
		{"empty base", func([]byte) []byte { return nil }},
		{"base cut short", func(b []byte) []byte { return b[:len(b)/2] }},
	} {
		t.Run(damage.name, func(t *testing.T) {
			root := t.TempDir()
			m := sparseModelIn(t, root, randomBytes(1<<20, 1))
			m.write(randomBytes(10, 2), 5000)
			m.c.dir.Close()
			path := m.c.dir.basePath("1")
			b, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, damage.cut(b), 0o600); err != nil {
				t.Fatal(err)
			}
			d := sparseDir(t, root, m.store)
			states, unreadable, err := d.Leftovers(t.Context())
			if err != nil || len(states) != 0 || unreadable != 1 {
				t.Errorf("Leftovers = %d, %d unreadable, %v: want it unreadable", len(states), unreadable, err)
			}
			if _, err := os.Stat(d.contentPath("1")); err != nil {
				t.Errorf("the leftover isn't kept: %v", err)
			}
		})
	}
}

// flushHold holds back d's flushes of files to disk, for TestSparseFlush.
type flushHold struct {
	// entered is told of each flush begun, and release lets them all go.
	entered chan struct{}
	release chan struct{}
	once    sync.Once
}

// holdFlushes holds back d's flushes until let is called, or the test
// ends.
func holdFlushes(t *testing.T, d *Dir) *flushHold {
	t.Helper()
	h := &flushHold{entered: make(chan struct{}, 64), release: make(chan struct{})}
	held := func(f *os.File) error {
		h.entered <- struct{}{}
		<-h.release
		return f.Sync()
	}
	d.syncHook.Store(&held)
	// Before the Dir's Close, which waits for them.
	t.Cleanup(h.let)
	return h
}

func (h *flushHold) let() { h.once.Do(func() { close(h.release) }) }

// whileHeld fails the test if f doesn't return while the flushes are held
// back, which they are until the test lets them go: so f doesn't wait for
// one. The limit is generous, for slow runners.
func whileHeld(t *testing.T, what string, f func()) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		defer close(done)
		f()
	}()
	select {
	case <-done:
	case <-time.After(30 * time.Second):
		t.Fatalf("%s waited for a flush held back", what)
	}
}

// waitEntered waits for a flush to begin.
func (h *flushHold) waitEntered(t *testing.T) {
	t.Helper()
	select {
	case <-h.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("no flush began")
	}
}

// heldModel is sparseModelIn, with d's flushes held back from the fill on.
func heldModel(t *testing.T, root string, b []byte) (*model, *flushHold) {
	t.Helper()
	store := newChunkStore()
	pieces := chunkOf(t, b)
	store.putAll(b, pieces)
	d := sparseDir(t, root, store)
	h := holdFlushes(t, d)
	c := d.Acquire(1)
	whileHeld(t, "the fill", func() {
		if err := c.FillSparse(t.Context(), State{Generation: 3}, pieces, int64(len(b))); err != nil {
			t.Error(err)
		}
	})
	return &model{t: t, c: c, b: slices.Clone(b), pieces: pieces, store: store}, h
}

// crashed copies the files in root to a new folder, as a crash would leave
// them, for checkLeftover to read while root's Dir carries on.
func crashed(t *testing.T, root string) string {
	t.Helper()
	to := t.TempDir()
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		b, err := os.ReadFile(filepath.Join(root, e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(to, e.Name()), b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return to
}

// savedBase returns Working copy 1's base as saved in d.
func savedBase(t *testing.T, d *Dir) *base {
	t.Helper()
	k, err := d.key()
	if err != nil {
		t.Fatal(err)
	}
	b, err := d.loadBase(t.Context(), k, State{ID: 1})
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// TestSparseFlush checks the first write to a sparse Copy, and the Commit
// after it, wait for no flush of its base to disk (#581), and what a crash
// leaves at each point while one is under way reads as the Copy did.
func TestSparseFlush(t *testing.T) {
	const size = 8 << 20
	t.Run("the first write", func(t *testing.T) {
		root := t.TempDir()
		m, h := heldModel(t, root, randomBytes(size, 1))
		whileHeld(t, "the first write", func() { m.write(randomBytes(10, 2), 3<<20) })
		h.waitEntered(t)
		// A crash before the flush: the base is there, if not yet on
		// disk.
		checkLeftover(t, crashed(t, root), m.store, m.b, 0)
	})
	t.Run("the Commit", func(t *testing.T) {
		root := t.TempDir()
		m, h := heldModel(t, root, randomBytes(size, 1))
		h.waitEntered(t)
		h.let()
		m.c.dir.flushes.Wait()
		h = holdFlushes(t, m.c.dir)
		m.write(randomBytes(64<<10, 2), 3<<20)
		whileHeld(t, "the Commit", func() { m.commit() })
		h.waitEntered(t)
		// A crash after the Commit, with only the old base on disk: it
		// reads the same as the new one.
		if b := savedBase(t, m.c.dir); b.generation != 3 {
			t.Errorf("the saved base is Generation %d, want the fill's, 3, until the new one is flushed", b.generation)
		}
		m.write(randomBytes(10, 3), 5<<20)
		m.check()
		checkLeftover(t, crashed(t, root), m.store, m.b, 0)
		h.let()
		m.c.dir.flushes.Wait()
		if b := savedBase(t, m.c.dir); b.generation != 4 {
			t.Errorf("the saved base is Generation %d, want the Commit's, 4, once flushed", b.generation)
		}
		m.c.dir.Close()
		checkLeftover(t, root, m.store, m.b, 0)
	})
	t.Run("a horizon lowered meanwhile", func(t *testing.T) {
		root := t.TempDir()
		m, h := heldModel(t, root, randomBytes(size, 1))
		h.waitEntered(t)
		h.let()
		m.c.dir.flushes.Wait()
		h = holdFlushes(t, m.c.dir)
		m.write(randomBytes(10, 2), 3<<20)
		m.commit()
		h.waitEntered(t)
		// The lowered horizon waits for its own flush, and the Commit's
		// older base, flushed meanwhile, never replaces it.
		truncated := make(chan struct{})
		go func() {
			defer close(truncated)
			if err := m.c.Truncate(t.Context(), 4<<20); err != nil {
				t.Error(err)
			}
		}()
		h.waitEntered(t)
		select {
		case <-truncated:
			t.Fatal("the truncation didn't wait for its base to be flushed")
		case <-time.After(50 * time.Millisecond):
		}
		h.let()
		<-truncated
		m.b = m.b[:4<<20]
		m.c.dir.flushes.Wait()
		if b := savedBase(t, m.c.dir); b.horizon != 4<<20 || b.generation != 4 {
			t.Errorf("the saved base is Generation %d up to %d, want the Commit's up to the lowered horizon, %d", b.generation, b.horizon, 4<<20)
		}
		m.write(randomBytes(10, 3), 6<<20)
		m.c.dir.Close()
		checkLeftover(t, root, m.store, m.b, 0)
	})
	t.Run("a discard", func(t *testing.T) {
		root := t.TempDir()
		m, h := heldModel(t, root, randomBytes(size, 1))
		m.write(randomBytes(10, 2), 3<<20)
		h.waitEntered(t)
		whileHeld(t, "the discard", func() { m.c.Discard() })
		h.let()
		m.c.dir.flushes.Wait()
		entries, err := os.ReadDir(root)
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range entries {
			t.Errorf("%s is left behind", e.Name())
		}
	})
	t.Run("an unmount", func(t *testing.T) {
		root := t.TempDir()
		m, h := heldModel(t, root, randomBytes(size, 1))
		m.write(randomBytes(10, 2), 3<<20)
		h.waitEntered(t)
		closed := make(chan struct{})
		go func() {
			defer close(closed)
			m.c.dir.Close()
		}()
		select {
		case <-closed:
			t.Fatal("Close didn't wait for the flush under way")
		case <-time.After(50 * time.Millisecond):
		}
		h.let()
		<-closed
		checkLeftover(t, root, m.store, m.b, 0)
	})
}
