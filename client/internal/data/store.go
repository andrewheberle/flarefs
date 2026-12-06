package data

import (
	"container/list"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/andrewheberle/flarefs/client/internal/tracing"
)

// MaxTransfers is how many chunks download at once (milestone 3 grilling,
// #64). Spike S4 puts 8 near where more in flight stops helping: an office
// link was full by 4, and a home link gained about 17% from 8 to 16 (#127).
const MaxTransfers = 8

// ReadaheadTransfers is how many of the MaxTransfers downloads readahead
// may use at once, across every file. The rest are kept for reads waiting
// on a chunk, so opening a document while a large file streams doesn't
// queue behind the large file's readahead (#127).
const ReadaheadTransfers = MaxTransfers - 2

// touchEvery is how stale a cached chunk's modification time may get before
// a read brings it up to date. The times order the LRU when it's rebuilt at
// startup, so they need only be roughly right.
const touchEvery = time.Hour

// Store keeps chunks on disk, under dir/chunks/<first two hex digits>/<hex>,
// and fetches the ones it doesn't have. It holds at most its limit in bytes,
// dropping the least recently read chunks to stay under it. Chunks are named
// by their SHA-256, so a chunk never changes and the cache survives restarts.
// A Store holds one Volume's chunks: R2 keeps chunks per Volume (ADR 0018),
// so a chunk from one Volume says nothing about another.
type Store struct {
	fetch Fetcher
	dir   string
	limit int64
	log   *slog.Logger
	slots chan struct{}
	// ahead holds a place for each chunk readahead is fetching, of
	// ReadaheadTransfers.
	ahead chan struct{}
	// background tracks the goroutines that prefetch and download chunks,
	// so tests can wait for them to finish writing before their TempDir is
	// removed.
	background sync.WaitGroup

	hits, misses, evictions, readaheads atomic.Uint64

	mu      sync.Mutex
	lru     *list.List // of *chunk, most recently read first
	byHash  map[[32]byte]*list.Element
	used    int64
	flights map[[32]byte]*flight
}

// chunk is a chunk on disk.
type chunk struct {
	hash    [32]byte
	size    int64
	touched time.Time
	// verified is set once the file has been hashed since startup.
	verified bool
}

// flight is one fetch or check of a chunk, which concurrent readers share.
type flight struct {
	done chan struct{}
	err  error
	// downloaded is set if the chunk had to be downloaded.
	downloaded bool
	// readahead is set if readahead started it.
	readahead bool
}

// StoreStats counts what a Store has done since it was opened.
type StoreStats struct {
	// Hits counts reads of chunks found on disk, and Misses those that
	// waited for a download.
	Hits, Misses uint64
	// Evictions counts chunks dropped to stay within the limit.
	Evictions uint64
	// Readaheads counts chunks downloaded because readahead asked for
	// them, before any read did.
	Readaheads uint64
	// Used is the bytes of chunks cached, and Limit the most kept.
	Used, Limit int64
}

// Stats returns the Store's counts.
func (s *Store) Stats() StoreStats {
	s.mu.Lock()
	used := s.used
	s.mu.Unlock()
	return StoreStats{
		Hits:       s.hits.Load(),
		Misses:     s.misses.Load(),
		Evictions:  s.evictions.Load(),
		Readaheads: s.readaheads.Load(),
		Used:       used,
		Limit:      s.limit,
	}
}

// OpenStore opens the chunk cache in dir, creating it if needed, and
// rebuilds its index from the files there.
func OpenStore(dir string, limit int64, f Fetcher, logger *slog.Logger) (*Store, error) {
	if limit <= 0 {
		return nil, fmt.Errorf("the cache size %d must be positive", limit)
	}
	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}
	s := &Store{
		fetch:   f,
		dir:     filepath.Join(dir, "chunks"),
		limit:   limit,
		log:     logger,
		slots:   make(chan struct{}, MaxTransfers),
		ahead:   make(chan struct{}, ReadaheadTransfers),
		lru:     list.New(),
		byHash:  map[[32]byte]*list.Element{},
		flights: map[[32]byte]*flight{},
	}
	// Downloads interrupted by a crash leave files in tmp.
	if err := os.RemoveAll(s.tmpDir()); err != nil {
		return nil, fmt.Errorf("clearing the chunk cache's temporary files: %w", err)
	}
	if err := os.MkdirAll(s.tmpDir(), 0o700); err != nil {
		return nil, fmt.Errorf("creating the chunk cache: %w", err)
	}
	if err := s.index(); err != nil {
		return nil, err
	}
	s.mu.Lock()
	s.evict()
	s.mu.Unlock()
	return s, nil
}

func (s *Store) tmpDir() string { return filepath.Join(s.dir, "tmp") }

func (s *Store) path(hash [32]byte) string {
	h := hex.EncodeToString(hash[:])
	return filepath.Join(s.dir, h[:2], h)
}

// index lists the cached chunks, oldest first at the back of the LRU.
func (s *Store) index() error {
	var found []*chunk
	err := filepath.WalkDir(s.dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if path == s.tmpDir() {
				return filepath.SkipDir
			}
			return nil
		}
		b, err := hex.DecodeString(d.Name())
		if err != nil || len(b) != 32 || filepath.Base(filepath.Dir(path)) != d.Name()[:2] {
			return nil // not ours: leave it alone
		}
		info, err := d.Info()
		if err != nil {
			return nil // removed meanwhile
		}
		c := &chunk{size: info.Size(), touched: info.ModTime()}
		copy(c.hash[:], b)
		found = append(found, c)
		return nil
	})
	if err != nil {
		return fmt.Errorf("indexing the chunk cache: %w", err)
	}
	slices.SortFunc(found, func(a, b *chunk) int { return b.touched.Compare(a.touched) })
	for _, c := range found {
		s.byHash[c.hash] = s.lru.PushBack(c)
		s.used += c.size
	}
	return nil
}

// ReadAt reads the extent's chunk into p from offset off within it, fetching
// the chunk first if it isn't cached. It reads len(p) bytes unless the chunk
// ends first.
func (s *Store) ReadAt(ctx context.Context, e Extent, p []byte, off int64) (int, error) {
	// A chunk evicted between ensuring it and opening it is fetched again.
	for try := range 2 {
		downloaded, err := s.ensure(ctx, e, false)
		if try == 0 {
			if downloaded {
				s.misses.Add(1)
			} else {
				s.hits.Add(1)
			}
		}
		if err != nil {
			return 0, err
		}
		f, err := os.Open(s.path(e.Hash))
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return 0, fmt.Errorf("opening cached chunk %x: %w", e.Hash, err)
		}
		n, err := f.ReadAt(p, off)
		_ = f.Close()
		if err != nil && !errors.Is(err, io.EOF) {
			return n, fmt.Errorf("reading cached chunk %x: %w", e.Hash, err)
		}
		return n, nil
	}
	return 0, fmt.Errorf("cached chunk %x keeps being evicted", e.Hash)
}

// Has reports whether the chunk is cached. A Store holds the chunks of one
// Volume, downloaded from it or uploaded to it, so a cached chunk has been
// seen in the Volume (#136). It doesn't count as a read.
func (s *Store) Has(hash [32]byte) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, ok := s.byHash[hash]
	return ok
}

// Put adds a chunk this client already has, such as one it uploaded, so it
// needn't be downloaded to be read. The caller vouches for its hash.
func (s *Store) Put(hash [32]byte, b []byte) error {
	s.mu.Lock()
	_, ok := s.byHash[hash]
	s.mu.Unlock()
	if ok {
		return nil
	}
	if err := s.write(hash, b); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.byHash[hash]; ok {
		return nil // put meanwhile, by a fetch
	}
	c := &chunk{hash: hash, size: int64(len(b)), touched: time.Now(), verified: true}
	s.byHash[hash] = s.lru.PushFront(c)
	s.used += c.size
	s.evict()
	return nil
}

// Prefetch fetches the extent's chunk in the background, if it isn't cached,
// once one of the ReadaheadTransfers places is free. The fetch carries on
// after ctx ends, but is traced as part of its span.
func (s *Store) Prefetch(ctx context.Context, e Extent) {
	ctx = context.WithoutCancel(ctx)
	s.background.Go(func() {
		if s.cached(e) {
			return
		}
		s.ahead <- struct{}{}
		defer func() { <-s.ahead }()
		if _, err := s.ensure(ctx, e, true); err != nil {
			s.log.DebugContext(ctx, "prefetching a chunk", slog.String("chunk", hex.EncodeToString(e.Hash[:])), slog.Any("err", err))
		}
	})
}

// cached says whether the extent's chunk is on disk and checked.
func (s *Store) cached(e Extent) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	el, ok := s.byHash[e.Hash]
	return ok && el.Value.(*chunk).verified
}

// ensure returns once the chunk is on disk and checked, and whether it had
// to be downloaded, by this call or one it waited for. Readers of the same
// chunk share one fetch, which carries on if they give up. readahead says
// readahead is asking, which a fetch it starts records.
func (s *Store) ensure(ctx context.Context, e Extent, readahead bool) (downloaded bool, err error) {
	s.mu.Lock()
	if el, ok := s.byHash[e.Hash]; ok {
		c := el.Value.(*chunk)
		if c.verified {
			s.lru.MoveToFront(el)
			stale := time.Since(c.touched) > touchEvery
			if stale {
				c.touched = time.Now()
			}
			s.mu.Unlock()
			if stale {
				_ = os.Chtimes(s.path(e.Hash), time.Time{}, c.touched)
			}
			return false, nil
		}
	}
	fl, ok := s.flights[e.Hash]
	if !ok {
		fl = &flight{done: make(chan struct{}), readahead: readahead}
		s.flights[e.Hash] = fl
		runCtx := context.WithoutCancel(ctx)
		s.background.Go(func() { s.run(runCtx, e, fl) })
	}
	s.mu.Unlock()
	select {
	case <-fl.done:
		return fl.downloaded, fl.err
	case <-ctx.Done():
		// Waiting on the network, so counted as downloaded.
		return true, fmt.Errorf("waiting for chunk %x: %w", e.Hash, ctx.Err())
	}
}

// run checks the cached copy of a chunk, or fetches it.
func (s *Store) run(ctx context.Context, e Extent, fl *flight) {
	err := s.check(e)
	if err != nil {
		fl.downloaded = true
		err = s.download(ctx, e)
		if err == nil && fl.readahead {
			s.readaheads.Add(1)
		}
	}
	s.mu.Lock()
	delete(s.flights, e.Hash)
	s.mu.Unlock()
	fl.err = err
	close(fl.done)
}

// check hashes a chunk cached before this run, and drops it if it's wrong.
func (s *Store) check(e Extent) error {
	s.mu.Lock()
	el, ok := s.byHash[e.Hash]
	s.mu.Unlock()
	if !ok {
		return fs.ErrNotExist
	}
	b, err := os.ReadFile(s.path(e.Hash))
	if err == nil && sha256.Sum256(b) == e.Hash {
		s.mu.Lock()
		if s.byHash[e.Hash] == el {
			el.Value.(*chunk).verified = true
			s.lru.MoveToFront(el)
		}
		s.mu.Unlock()
		return nil
	}
	s.log.Warn("dropping a damaged cached chunk", slog.String("chunk", hex.EncodeToString(e.Hash[:])), slog.Any("err", err))
	s.mu.Lock()
	if s.byHash[e.Hash] == el {
		s.remove(el)
	}
	s.mu.Unlock()
	return errors.New("damaged")
}

// download fetches a chunk, checks it and adds it to the cache.
func (s *Store) download(ctx context.Context, e Extent) (err error) {
	// Covers the wait for a transfer slot, which the fetch's own span
	// doesn't.
	ctx, span := tracing.Start(ctx, "chunk download")
	defer tracing.End(span, &err)
	select {
	case s.slots <- struct{}{}:
	case <-ctx.Done():
		return fmt.Errorf("waiting to fetch chunk %x: %w", e.Hash, ctx.Err())
	}
	b, err := s.fetch.Fetch(ctx, e.Hash)
	<-s.slots
	if err != nil {
		return err
	}
	if int64(len(b)) != int64(e.Length) || sha256.Sum256(b) != e.Hash {
		return fmt.Errorf("chunk %x came back as %d bytes that don't match it", e.Hash, len(b))
	}
	if err := s.write(e.Hash, b); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if el, ok := s.byHash[e.Hash]; ok {
		// An entry whose file was replaced from outside: forget it, but
		// keep the file just written.
		s.used -= el.Value.(*chunk).size
		s.lru.Remove(el)
	}
	c := &chunk{hash: e.Hash, size: int64(len(b)), touched: time.Now(), verified: true}
	s.byHash[e.Hash] = s.lru.PushFront(c)
	s.used += c.size
	s.evict()
	return nil
}

// write puts a chunk in place through a temporary file, so a crash never
// leaves a partial chunk under its final name.
func (s *Store) write(hash [32]byte, b []byte) error {
	final := s.path(hash)
	if err := os.MkdirAll(filepath.Dir(final), 0o700); err != nil {
		return fmt.Errorf("creating the chunk's folder: %w", err)
	}
	var r [8]byte
	_, _ = rand.Read(r[:])
	tmp := filepath.Join(s.tmpDir(), hex.EncodeToString(r[:]))
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("caching chunk %x: %w", hash, err)
	}
	if err := os.Rename(tmp, final); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("caching chunk %x: %w", hash, err)
	}
	return nil
}

// evict drops the least recently read chunks until the cache fits its
// limit. The caller holds s.mu.
func (s *Store) evict() {
	for s.used > s.limit {
		el := s.lru.Back()
		if el == nil {
			return
		}
		s.remove(el)
		s.evictions.Add(1)
	}
}

// remove drops a chunk from the index and the disk. The caller holds s.mu.
func (s *Store) remove(el *list.Element) {
	c := el.Value.(*chunk)
	s.lru.Remove(el)
	delete(s.byHash, c.hash)
	s.used -= c.size
	if err := os.Remove(s.path(c.hash)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		s.log.Warn("removing a cached chunk", slog.String("chunk", hex.EncodeToString(c.hash[:])), slog.Any("err", err))
	}
}
