package data

import (
	"container/list"
	"context"
	"crypto/hmac"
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

	"github.com/andrewheberle/flarefs/client/internal/diskfull"
	"github.com/andrewheberle/flarefs/client/internal/logattr"
	"github.com/andrewheberle/flarefs/client/internal/tracing"
)

// MaxTransfers is how many chunks a mount downloads at once: the
// ReadaheadTransfers, and 8 more kept for reads waiting on a chunk (#505).
// It isn't the limit on uploads: that's BulkTransfers.
const MaxTransfers = ReadaheadTransfers + 8

// ReadaheadTransfers is how many of the MaxTransfers downloads readahead
// may use at once, across every file, with up to PrefetchTransfers of them for
// Prefetch. The rest are kept for reads waiting
// on a chunk, so opening a document while a large file streams doesn't
// queue behind the large file's readahead (#127).
//
// It's 16, up from 6 (#505): a download takes about 0.18 s, so filling a
// 32 MiB/s link takes about 6 MiB in flight, about 20 chunks of 282 KiB, as
// a 32 MiB file's chunks averaged. Spike S4 measured only about 17% more
// from 8 to 16 in flight from home, and nothing past 4 from the office
// (#127), so it stops at 16, which is about 4.4 MiB of such chunks, rather
// than grow while throughput rises.
//
// While a read of another file waits on a download, a large file's readahead
// is held to YieldingTransfers (#671).
const ReadaheadTransfers = 16

// YieldingTransfers is how many downloads readahead may have running for a
// large file, or for no file, to start another while a read of another file
// waits on a download, and for YieldFor after (#671). That read has a
// transfer of its own, but shares the link with readahead's: at 64 Mbit/s a
// 200 KiB file took 271 ms beside 6 and 561 ms beside 16 (#647). So it's 6,
// as ReadaheadTransfers was before #505. Downloads already running carry on,
// as a chunk cancelled would be downloaded, and billed, twice.
const YieldingTransfers = 6

// YieldFor is how long after the last read of another file stopped waiting
// readahead goes on giving way (#671). Someone opening one small file often
// opens another, and without it readahead would fill the link again between
// them.
const YieldFor = time.Second

// LargeRun is how many bytes of a file have to be read in a row before its
// readahead gives way to reads of other files (#671). Someone may be waiting
// for a smaller file, which is soon read, so it keeps the ReadaheadTransfers.
const LargeRun = 8 << 20

// ReadaheadQueue is the most chunks readahead may have asked for and not
// yet fetched, across every file, counting the ReadaheadTransfers
// downloading (#505). readAhead refuses a chunk past it rather than wait, so
// a read never waits on readahead, and a reader's next read asks again.
// It holds two files' full windows of the smallest chunks: a reader that
// reads ahead of its downloads, such as one skipping to chunks already
// cached, would otherwise queue another window with each read.
const ReadaheadQueue = 2 * MaxReadaheadChunks

// BulkTransfers is how many chunks move at once outside a mount's
// downloads: a Commit's uploads, and by default the chunks `flarefs backup
// run` downloads and `flarefs restore --to-volume` and `flarefs repair`
// upload (milestone 3 grilling, #64). It stayed at 8 when MaxTransfers
// rose (#505): more uploads at once haven't been measured, and could
// crowd out an office's uplink (#563).
const BulkTransfers = 8

// openedLimit is the most bytes of opened chunks a Store keeps in memory,
// so reads that walk a chunk in small pieces open it once rather than once
// a piece. It holds a chunk for each of the MaxTransfers at the largest
// chunk size.
const openedLimit = MaxTransfers << 20

// touchEvery is how stale a cached chunk's modification time may get before
// a read brings it up to date. The times order the LRU when it's rebuilt at
// startup, so they need only be roughly right.
const touchEvery = time.Hour

// writeTries is how many times a chunk is written on a full disk, with room
// made for it before each try but the first (#682).
const writeTries = 3

// roomBeyond is how much more room than a chunk's file needs is made for it
// on a full disk, for its folder and what the file system adds.
const roomBeyond = 8 << 10

// roomFloor is the size the cache isn't taken below to make room on a full
// disk: the smallest --cache-size.
const roomFloor = 64 << 20

// stuckTries is how many files that can't be deleted are tried each time
// chunks are dropped, so a disk that deletes nothing doesn't hold up every
// read while each file is tried.
const stuckTries = 16

// stuckRest is how long a file that couldn't be deleted is left alone. Until
// then it's passed over without counting towards stuckTries, so the next
// chunks dropped are those past it (#956).
const stuckRest = time.Minute

// uncachedMessage is the warning docs/using.md tells users to look for.
const uncachedMessage = "file content can't be cached on this machine, so it may be downloaded each time it's read: check the disk that holds the cache folder"

// uncachedWarningInterval is the least time between a Store's warnings that
// it can't cache chunks, as it tries to with every one.
const uncachedWarningInterval = 10 * time.Minute

// Store keeps chunks on disk, under dir/sealed/<first two hex digits>/<hex>,
// and fetches the ones it doesn't have. It holds at most its limit in bytes,
// dropping the least recently read chunks to stay under it, unless their files
// can't be deleted (#956). On a full disk it drops them to make room, and a
// chunk it still can't write is kept only in memory (#682).
//
// Each chunk is sealed with a key derived from the Device's cache key, and
// its file is named by an HMAC of its SHA-256 (ADR 0024), so a Device
// whose Volume no longer releases the key can't read its cache. A chunk
// never changes, so the cache survives restarts. A Store holds one
// Volume's chunks: R2 keeps chunks per Volume (ADR 0018), so a chunk from
// one Volume says nothing about another.
//
// A Store has its limit to itself, unless a SharedLimit opened it.
//
// A Store reads and writes chunks only once SetKey has given it the key.
type Store struct {
	// pool counts the Store's chunks against its limit, with those of the
	// Stores that share it, and holds the mutex that guards them.
	*pool

	fetch Fetcher
	keys  atomic.Pointer[sealer]
	dir   string
	log   *slog.Logger
	slots chan struct{}
	// ahead gives a place to each chunk readahead or Prefetch is fetching, of
	// ReadaheadTransfers.
	ahead *readaheadGate
	// queued holds a place for each chunk readahead has asked for and not
	// yet fetched, of ReadaheadQueue.
	queued chan struct{}
	// prefetches holds the chunks Prefetch was asked for. mu guards it.
	prefetches prefetcher
	// background tracks the goroutines that prefetch and download chunks,
	// for Close to wait for. Start one with goBackground.
	background sync.WaitGroup
	// life ends at Close, and with it what runs in the background.
	life context.Context
	end  context.CancelFunc

	hits, misses, evictions, damaged, missing, readaheads atomic.Uint64

	// The pool's mu guards the fields below. The maps are keyed by each
	// chunk's file name.

	// byName holds the Store's own chunks, whose elements are in the pool's
	// lru.
	byName map[[32]byte]*list.Element
	// used is the bytes of the Store's own chunks, sealed.
	used    int64
	flights map[[32]byte]*flight
	// opened holds chunks opened lately, most recently read first, up to
	// openedLimit bytes. One that isn't in byName is only in memory, as it
	// couldn't be written to disk, or stuck files left no room for it.
	opened       *list.List // of *openedChunk
	openedByName map[[32]byte]*list.Element
	openedUsed   int
	// warned is when the log last said chunks can't be cached.
	warned time.Time
	// closed is set by Close: nothing more starts in the background.
	closed bool
}

// pool is what the Stores that share a limit have in common: the limit, and
// their chunks in the order they were read. One mutex guards it and the
// Stores' own indexes, so dropping a chunk of another Store takes no second
// one.
type pool struct {
	mu    sync.Mutex
	limit int64
	lru   *list.List // of *chunk, most recently read first
	total int64      // bytes of chunks in lru, sealed
	// shared is set if more than one Store can use the pool.
	shared bool
}

func newPool(limit int64) (*pool, error) {
	if limit <= 0 {
		return nil, fmt.Errorf("the cache size %d must be positive", limit)
	}
	return &pool{limit: limit, lru: list.New()}, nil
}

// SharedLimit is one size limit for several Stores, one for each Volume, as
// a Shared cache has (#152). Once their chunks pass it together, the least
// recently read goes first, whichever Store it's in. The Stores share
// nothing else: each finds only its own chunks (ADR 0018). Their folders are
// taken to be on one disk, so when it's full, any Store's chunks make room.
type SharedLimit struct {
	pool *pool
}

// NewSharedLimit returns a limit of so many bytes, which no Store uses yet.
func NewSharedLimit(limit int64) (*SharedLimit, error) {
	p, err := newPool(limit)
	if err != nil {
		return nil, err
	}
	p.shared = true
	return &SharedLimit{pool: p}, nil
}

// OpenStore is the function OpenStore for a Store that shares the limit. It
// can be called while others that do are in use. The chunks already in dir
// take their place among theirs by when each was last read, and the oldest of
// them all are dropped if they don't fit. Chunks in a folder that no Store has
// open aren't counted, so open every Volume's before writing to any, which
// needs no key. That also keeps a join from dropping many chunks at once,
// which holds up the other Stores' reads until their files are gone. Close
// takes the Store's chunks out of the limit.
func (l *SharedLimit) OpenStore(ctx context.Context, dir string, f Fetcher, logger *slog.Logger) (*Store, error) {
	return openStoreIn(ctx, l.pool, dir, f, logger)
}

// chunk is a chunk on disk.
type chunk struct {
	// store is the Store that holds it.
	store *Store
	name  [32]byte
	// size is the size of its file, sealed.
	size int64
	// read is when it was last read or written, which orders the lru.
	read time.Time
	// touched is its file's modification time, which a read brings up to date
	// once it's touchEvery old.
	touched time.Time
	// verified is set once the file has been hashed since startup.
	verified bool
	// stuck is when its file last failed to be deleted, if it has. The chunk
	// stays counted, as its file still takes up room, and can be read.
	stuck time.Time
	// unreadable is set if its file is stuck and couldn't be read either, so
	// the chunk is downloaded again. It's never set with verified.
	unreadable bool
	// unseen is set by ForgetSeen: the chunk is cached, but the Volume may
	// no longer have it.
	unseen bool
}

// openedChunk is a chunk opened from its file and kept in memory.
type openedChunk struct {
	name [32]byte
	b    []byte
}

// flight is one fetch or check of a chunk, which concurrent readers share.
type flight struct {
	done chan struct{}
	// downloading is closed once the chunk has to be downloaded.
	downloading chan struct{}
	err         error
	// b is the chunk if it was downloaded, for the readers waiting on it: it
	// may leave the cache and memory before they read it.
	b []byte
	// downloaded is set if the chunk had to be downloaded.
	downloaded bool
	// readahead is set if readahead started it.
	readahead bool
}

// StoreStats counts what a Store has done since it was opened.
type StoreStats struct {
	// Hits counts reads of chunks found on disk or in memory, and Misses
	// those that waited for a download.
	Hits, Misses uint64
	// Evictions counts chunks dropped to stay within the limit, or to make
	// room on a full disk.
	Evictions uint64
	// Damaged counts cached chunks dropped because their file didn't open
	// or held the wrong bytes, and Missing those whose file had gone, though
	// the Store hadn't evicted them. Either means something else touched the
	// cache.
	Damaged, Missing uint64
	// Readaheads counts chunks downloaded because readahead asked for
	// them, before any read did.
	Readaheads uint64
	// Used is the bytes of chunks this Store has cached, sealed, and Limit
	// the most kept. If the limit is shared, it's for all its Stores together.
	Used, Limit int64
}

// Stats returns the Store's counts.
func (s *Store) Stats() StoreStats {
	s.mu.Lock()
	used, limit := s.used, s.limit
	s.mu.Unlock()
	return StoreStats{
		Hits:       s.hits.Load(),
		Misses:     s.misses.Load(),
		Evictions:  s.evictions.Load(),
		Damaged:    s.damaged.Load(),
		Missing:    s.missing.Load(),
		Readaheads: s.readaheads.Load(),
		Used:       used,
		Limit:      limit,
	}
}

// OpenStore opens the chunk cache in dir, creating it if needed, and
// rebuilds its index from the files there. It removes the chunks cached in
// plaintext before ADR 0024, which are fetched again as they're needed.
func OpenStore(ctx context.Context, dir string, limit int64, f Fetcher, logger *slog.Logger) (*Store, error) {
	p, err := newPool(limit)
	if err != nil {
		return nil, err
	}
	return openStoreIn(ctx, p, dir, f, logger)
}

// openStoreIn is OpenStore for a Store that counts its chunks in p.
func openStoreIn(ctx context.Context, p *pool, dir string, f Fetcher, logger *slog.Logger) (*Store, error) {
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("opening the chunk cache: %w", err)
	}
	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}
	s := &Store{
		pool:         p,
		fetch:        f,
		dir:          filepath.Join(dir, "sealed"),
		log:          logger,
		slots:        make(chan struct{}, MaxTransfers),
		ahead:        newReadaheadGate(),
		queued:       make(chan struct{}, ReadaheadQueue),
		byName:       map[[32]byte]*list.Element{},
		flights:      map[[32]byte]*flight{},
		opened:       list.New(),
		openedByName: map[[32]byte]*list.Element{},
	}
	s.life, s.end = context.WithCancel(context.Background())
	if n, err := removeDir(ctx, filepath.Join(dir, "chunks")); err != nil {
		return nil, fmt.Errorf("removing the chunks cached in plaintext: %w", err)
	} else if n >= 0 {
		logger.Info("removed the chunks cached in plaintext, as the cache is now sealed", slog.Int64("bytes", n))
	}
	// Downloads interrupted by a crash leave files in tmp.
	if err := os.RemoveAll(s.tmpDir()); err != nil {
		return nil, fmt.Errorf("clearing the chunk cache's temporary files: %w", err)
	}
	if err := os.MkdirAll(s.tmpDir(), 0o700); err != nil {
		return nil, fmt.Errorf("creating the chunk cache: %w", err)
	}
	found, err := s.index(ctx)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.merge(found)
	s.evict()
	return s, nil
}

// ErrClosed is a fetch asked of a Store after Close.
var ErrClosed = errors.New("the chunk cache is closed")

// Close cancels the fetches running in the background, and returns once
// they've stopped, so the Store writes nothing more to its folder and
// another can open it. Call it once nothing reads or puts chunks.
func (s *Store) Close() {
	s.mu.Lock()
	s.closed = true
	s.mu.Unlock()
	s.end()
	s.background.Wait()
	if s.shared {
		s.leave()
	}
}

// leave takes the Store's chunks out of the pool, but leaves their files, so
// the Stores still using it don't remove them from under whatever opens the
// folder next.
func (s *Store) leave() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, el := range s.byName {
		s.forget(el)
	}
}

// goBackground runs f in the background, with a context that carries ctx's
// values and ends at Close, not with ctx. It reports false, without running
// f, once the Store is closed. The caller holds s.mu.
func (s *Store) goBackground(ctx context.Context, f func(context.Context)) bool {
	if s.closed {
		return false
	}
	ctx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	stop := context.AfterFunc(s.life, cancel)
	s.background.Go(func() {
		defer cancel()
		defer stop()
		f(ctx)
	})
	return true
}

// removeDir removes dir and returns the bytes of the files it held, or -1
// if there was no dir.
func removeDir(ctx context.Context, dir string) (int64, error) {
	var n int64
	err := filepath.WalkDir(dir, func(_ string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if d.Type().IsRegular() {
			if info, err := d.Info(); err == nil {
				n += info.Size()
			}
		}
		return nil
	})
	if errors.Is(err, fs.ErrNotExist) {
		return -1, nil
	}
	if err != nil {
		return 0, fmt.Errorf("measuring %s: %w", dir, err)
	}
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	if err := os.RemoveAll(dir); err != nil {
		return 0, fmt.Errorf("removing %s: %w", dir, err)
	}
	return n, nil
}

// readFile reads a cached chunk's file; tests count its calls.
var readFile = readSealed

// writeFile writes a chunk's temporary file; tests make it fail.
var writeFile = os.WriteFile

// deleteFile deletes a cached chunk's file; tests make it fail.
var deleteFile = os.Remove

// maxSealed is the largest file that can hold a sealed chunk.
const maxSealed = MaxChunkLength + sealOverhead

// readSealed reads a cached chunk's file. A file too big to hold a sealed
// chunk can only be damaged, so it's refused as one that doesn't open,
// before any of it is read; so is one that changes size as it's read.
func readSealed(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if info.Size() > maxSealed {
		return nil, errUnsealed
	}
	// One byte more than the file holds, to see it hasn't grown.
	b := make([]byte, info.Size()+1)
	n, err := io.ReadFull(f, b)
	if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) && !errors.Is(err, io.EOF) {
		return nil, err
	}
	if int64(n) != info.Size() {
		return nil, errUnsealed
	}
	return b[:n], nil
}

// openFile reads and opens the chunk cached in the file named name.
func (s *Store) openFile(ctx context.Context, k *sealer, name [32]byte) (b []byte, err error) {
	_, span := tracing.Start(ctx, "chunk open")
	defer tracing.End(span, &err)
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	sealed, err := readFile(s.path(name))
	if err != nil {
		return nil, err
	}
	return k.open(name, sealed)
}

// ErrNoKey is a read or write of a Store that SetKey hasn't been given its
// key.
var ErrNoKey = errors.New("the chunk cache has no key yet")

// SetKey gives the Store the Device's cache key for the Volume, which the
// Volume releases at each Hello (ADR 0024). The key is held only in memory.
// Another key than before drops the chunks held only in memory, which were
// named with the old one.
func (s *Store) SetKey(cacheKey []byte) error {
	k, err := newSealer(cacheKey)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if old := s.keys.Load(); old != nil {
		if hmac.Equal(old.names, k.names) {
			return nil
		}
		for name := range s.openedByName {
			if _, ok := s.uncached(name); ok {
				s.forgetOpened(name)
			}
		}
	}
	s.keys.Store(k)
	return nil
}

// key returns the Store's sealer, or ErrNoKey.
func (s *Store) key() (*sealer, error) {
	k := s.keys.Load()
	if k == nil {
		return nil, ErrNoKey
	}
	return k, nil
}

func (s *Store) tmpDir() string { return filepath.Join(s.dir, "tmp") }

// path is the file a chunk named name is cached in.
func (s *Store) path(name [32]byte) string {
	h := hex.EncodeToString(name[:])
	return filepath.Join(s.dir, h[:2], h)
}

// index returns the chunks cached in the Store's folder, most recently read
// first.
func (s *Store) index(ctx context.Context) ([]*chunk, error) {
	var found []*chunk
	err := filepath.WalkDir(s.dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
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
		c := &chunk{store: s, size: info.Size(), read: info.ModTime(), touched: info.ModTime()}
		copy(c.name[:], b)
		found = append(found, c)
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("indexing the chunk cache: %w", err)
	}
	slices.SortFunc(found, func(a, b *chunk) int { return b.touched.Compare(a.touched) })
	return found, nil
}

// merge adds the chunks index found, each after those in the pool that were
// read since it was. The caller holds s.mu.
func (s *Store) merge(found []*chunk) {
	next := s.lru.Front()
	for _, c := range found {
		for next != nil && !next.Value.(*chunk).read.Before(c.read) {
			next = next.Next()
		}
		if next != nil {
			s.count(c, s.lru.InsertBefore(c, next))
		} else {
			s.count(c, s.lru.PushBack(c))
		}
	}
}

// add indexes a chunk just written to disk. The caller holds s.mu.
func (s *Store) add(name [32]byte, size int64) {
	now := time.Now()
	c := &chunk{store: s, name: name, size: size, read: now, touched: now, verified: true}
	s.count(c, s.lru.PushFront(c))
}

// count records c, whose element in the pool is el. The caller holds s.mu.
func (s *Store) count(c *chunk, el *list.Element) {
	s.byName[c.name] = el
	s.used += c.size
	s.total += c.size
}

// markRead notes that a cached chunk was read just now. It reports whether
// the chunk's file is due the new time, for the caller to give it with
// touchFile once it has let go of s.mu, which it holds.
func (s *Store) markRead(el *list.Element) (stale bool) {
	c := el.Value.(*chunk)
	s.lru.MoveToFront(el)
	c.read = time.Now()
	if c.read.Sub(c.touched) <= touchEvery {
		return false
	}
	c.touched = c.read
	return true
}

// touchFile brings the modification time of the file named name up to date.
func (s *Store) touchFile(name [32]byte) {
	_ = os.Chtimes(s.path(name), time.Time{}, time.Now())
}

// ReadAt reads the extent's chunk into p from offset off within it, fetching
// the chunk first if it isn't cached. It reads len(p) bytes unless the chunk
// ends first. It doesn't say which file it reads, as a File's reads do, so
// every large file's readahead gives way to it.
func (s *Store) ReadAt(ctx context.Context, e Extent, p []byte, off int64) (int, error) {
	return s.readAt(ctx, fileKey{}, e, p, off)
}

// readAt is ReadAt for a read of file.
func (s *Store) readAt(ctx context.Context, file fileKey, e Extent, p []byte, off int64) (int, error) {
	k, err := s.key()
	if err != nil {
		return 0, err
	}
	name := k.name(e.Hash)
	// The read counts once, as a miss if either try waited for a download.
	var waited bool
	defer func() {
		if waited {
			s.misses.Add(1)
		} else {
			s.hits.Add(1)
		}
	}()
	// A chunk evicted between ensuring it and opening it, or whose file has
	// gone or no longer opens, is fetched again.
	var unsealed bool
	for range 2 {
		b, downloaded, err := s.ensure(ctx, k, name, e, false, &file)
		waited = waited || downloaded
		if err != nil {
			return 0, err
		}
		var el *list.Element
		if b == nil {
			b, el, err = s.load(ctx, k, name)
		}
		if errors.Is(err, fs.ErrNotExist) || errors.Is(err, errUnsealed) {
			s.drop(el, err)
			unsealed = unsealed || errors.Is(err, errUnsealed)
			continue
		}
		if err != nil && s.markUnreadable(ctx, el, err) {
			continue
		}
		if err != nil {
			return 0, fmt.Errorf("reading a cached chunk: %w", err)
		}
		if off >= int64(len(b)) {
			return 0, nil
		}
		return copy(p, b[off:]), nil
	}
	if unsealed {
		return 0, fmt.Errorf("reading a cached chunk: %w", errUnsealed)
	}
	return 0, errors.New("a cached chunk keeps being evicted")
}

// load returns the chunk cached in the file named name, opening it unless
// it was opened lately, and the chunk's entry in the index as it was when
// load read the file. The slice it returns is never changed.
func (s *Store) load(ctx context.Context, k *sealer, name [32]byte) ([]byte, *list.Element, error) {
	s.mu.Lock()
	entry := s.byName[name]
	if el, ok := s.openedByName[name]; ok {
		s.opened.MoveToFront(el)
		b := el.Value.(*openedChunk).b
		s.mu.Unlock()
		return b, entry, nil
	}
	s.mu.Unlock()
	b, err := s.openFile(ctx, k, name)
	if err != nil {
		return nil, entry, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	// Keep it only while its file is in the cache, so a chunk dropped
	// meanwhile isn't kept in memory past its file. Only download keeps one
	// without a file.
	if _, ok := s.byName[name]; ok {
		s.keepOpened(name, b)
	}
	return b, entry, nil
}

// keepOpened keeps an opened chunk in memory, which nothing may change
// afterwards, dropping the least recently
// read ones beyond openedLimit. The caller holds s.mu.
func (s *Store) keepOpened(name [32]byte, b []byte) {
	// A fetched chunk's slice may have room beyond its length, which it
	// holds too.
	if _, ok := s.openedByName[name]; ok || cap(b) > openedLimit {
		return
	}
	s.openedByName[name] = s.opened.PushFront(&openedChunk{name: name, b: b})
	s.openedUsed += cap(b)
	for s.openedUsed > openedLimit {
		s.forgetOpened(s.opened.Back().Value.(*openedChunk).name)
	}
}

// forgetOpened drops a chunk from memory, if it's there. The caller holds
// s.mu.
func (s *Store) forgetOpened(name [32]byte) {
	el, ok := s.openedByName[name]
	if !ok {
		return
	}
	s.opened.Remove(el)
	delete(s.openedByName, name)
	s.openedUsed -= cap(el.Value.(*openedChunk).b)
}

// uncached returns the chunk named name if it's only in memory, as it couldn't
// be cached or there was no room for it, or if its file can't be read. The
// caller holds s.mu.
func (s *Store) uncached(name [32]byte) ([]byte, bool) {
	if el, ok := s.byName[name]; ok && !el.Value.(*chunk).unreadable {
		return nil, false
	}
	el, ok := s.openedByName[name]
	if !ok {
		return nil, false
	}
	return el.Value.(*openedChunk).b, true
}

// ready says whether the chunk named name can be read without a fetch or a
// check: it's on disk and checked, or uncached has it. The caller holds s.mu.
func (s *Store) ready(name [32]byte) bool {
	if el, ok := s.byName[name]; ok && el.Value.(*chunk).verified {
		return true
	}
	_, ok := s.uncached(name)
	return ok
}

// markUnreadable notes that a stuck chunk's file couldn't be read, for the
// reason err gives, so the chunk is downloaded, but stays counted. It reports
// whether it did: not if el is no longer the chunk's entry or isn't stuck, if
// ctx ended, which says nothing about the file, or if the file has gone or is
// damaged, which drop is for.
func (s *Store) markUnreadable(ctx context.Context, el *list.Element, err error) bool {
	if el == nil || ctx.Err() != nil || errors.Is(err, fs.ErrNotExist) || errors.Is(err, errUnsealed) || errors.Is(err, errWrongBytes) {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	c := el.Value.(*chunk)
	if s.byName[c.name] != el || c.stuck.IsZero() {
		return false
	}
	c.verified, c.unreadable = false, true
	return true
}

// drop removes a cached chunk whose file couldn't be used, for the reason
// err gives, if el is still its entry: the chunk may have been evicted, or
// another reader may have dropped it and fetched it again since. Only a
// chunk it removes is counted and logged, so an eviction isn't taken for a
// missing file, and readers finding the same bad file count it once. A
// missing file's path is left alone: a file there now was put there since,
// by another mount sharing the cache folder.
func (s *Store) drop(el *list.Element, err error) {
	if el == nil {
		return
	}
	name := el.Value.(*chunk).name
	missing := errors.Is(err, fs.ErrNotExist)
	s.mu.Lock()
	current := s.byName[name] == el
	switch {
	case current && missing:
		s.forget(el)
	case current:
		s.remove(el)
	}
	s.mu.Unlock()
	if !current {
		return
	}
	msg, count := "dropping a damaged cached chunk", &s.damaged
	if missing {
		msg, count = "dropping a cached chunk whose file is missing", &s.missing
	}
	count.Add(1)
	s.log.Warn(msg, logattr.Local("cache_entry", hex.EncodeToString(name[:])), logattr.Local("err", err))
}

// Has reports whether the chunk is cached, and has been seen in the Volume.
// A Store holds the chunks of one Volume, downloaded from it or uploaded to
// it, so every cached chunk has been (#136), until ForgetSeen. It doesn't
// count as a read.
func (s *Store) Has(hash [32]byte) bool {
	k, err := s.key()
	if err != nil {
		return false
	}
	name := k.name(hash)
	s.mu.Lock()
	defer s.mu.Unlock()
	el, ok := s.byName[name]
	return ok && !el.Value.(*chunk).unseen
}

// ForgetSeen forgets that the chunks cached so far have been seen in the
// Volume, for a Volume that was rolled back (ADR 0027): its record of the
// chunks uploaded since has gone. Their content stays cached, to be read.
// It's for this run only, as a Commit that wrongly skips a chunk is refused
// and finds out which the Volume lacks (ADR 0022).
func (s *Store) ForgetSeen() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, el := range s.byName {
		el.Value.(*chunk).unseen = true
	}
}

// Seen notes that the Volume has the chunk, if it's cached.
func (s *Store) Seen(hash [32]byte) {
	k, err := s.key()
	if err != nil {
		return
	}
	name := k.name(hash)
	s.mu.Lock()
	defer s.mu.Unlock()
	if el, ok := s.byName[name]; ok {
		el.Value.(*chunk).unseen = false
	}
}

// ErrNotCached says the chunk cache doesn't hold a chunk.
var ErrNotCached = errors.New("the chunk isn't cached")

// errWrongBytes says a cached chunk's file opened, but doesn't hold the chunk.
var errWrongBytes = errors.New("the cached file doesn't hold its chunk")

// Cached returns a chunk the cache holds, opened and checked against its
// hash, without fetching it: ErrNotCached if it isn't cached. One only in
// memory, as uncached says, was checked when it was downloaded. Nothing may change what Cached returns. A cached copy
// that no longer opens, or doesn't match its hash, is dropped, and counts
// as not cached. So does one whose file can be neither read nor deleted,
// though it's kept. It doesn't count as a read.
func (s *Store) Cached(ctx context.Context, hash [32]byte) ([]byte, error) {
	k, err := s.key()
	if err != nil {
		return nil, err
	}
	return s.cachedNamed(ctx, k, k.name(hash), hash)
}

// cachedNamed is Cached for the chunk k names name.
func (s *Store) cachedNamed(ctx context.Context, k *sealer, name, hash [32]byte) ([]byte, error) {
	s.mu.Lock()
	el, ok := s.byName[name]
	inMemory, uncached := s.uncached(name)
	s.mu.Unlock()
	if uncached {
		return inMemory, nil
	}
	if !ok {
		return nil, ErrNotCached
	}
	b, err := s.openFile(ctx, k, name)
	if err == nil && sha256.Sum256(b) != hash {
		err = errWrongBytes
	}
	switch {
	case err == nil:
		return b, nil
	case errors.Is(err, fs.ErrNotExist), errors.Is(err, errUnsealed), errors.Is(err, errWrongBytes):
		s.drop(el, err)
		return nil, ErrNotCached
	case s.markUnreadable(ctx, el, err):
		return nil, ErrNotCached
	default:
		return nil, fmt.Errorf("reading a cached chunk: %w", err)
	}
}

// Read returns a chunk the cache holds, for a reader that knows only its
// hash, as a request to a Shared cache does (#152). It's Cached, but counts
// as a read: the chunk becomes the last to be dropped, and a hit is counted. A
// miss isn't, as nothing was downloaded. As with Cached, any other failure to
// read the file is returned, and the chunk kept, as it says nothing about what
// the file holds.
func (s *Store) Read(ctx context.Context, hash [32]byte) ([]byte, error) {
	k, err := s.key()
	if err != nil {
		return nil, err
	}
	name := k.name(hash)
	b, err := s.cachedNamed(ctx, k, name, hash)
	if err != nil {
		return nil, err
	}
	s.hits.Add(1)
	var stale bool
	s.mu.Lock()
	if el, ok := s.byName[name]; ok {
		stale = s.markRead(el)
	} else if el, ok := s.openedByName[name]; ok {
		s.opened.MoveToFront(el)
	}
	s.mu.Unlock()
	if stale {
		s.touchFile(name)
	}
	return b, nil
}

// Put adds a chunk this client already has, such as one it uploaded, so it
// needn't be downloaded to be read. The caller vouches for its hash.
func (s *Store) Put(hash [32]byte, b []byte) error {
	k, err := s.key()
	if err != nil {
		return err
	}
	name := k.name(hash)
	s.mu.Lock()
	el, ok := s.byName[name]
	if ok {
		el.Value.(*chunk).unseen = false
	}
	s.mu.Unlock()
	if ok {
		return nil
	}
	size, err := s.write(context.Background(), k, name, b)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.byName[name]; ok {
		return nil // put meanwhile, by a fetch
	}
	s.add(name, size)
	s.evict()
	return nil
}

// readAhead fetches the extent's chunk in the background, if it isn't cached,
// once one of the ReadaheadTransfers places is free. It's for file's
// readahead, which gives way to reads of other files while large is set. The
// fetch carries on after ctx ends, until Close, but is traced as part of its
// span.
//
// It reports whether the chunk is cached or on its way. It refuses, without
// waiting, a chunk past the ReadaheadQueue already waiting or downloading,
// and once the Store is closed.
func (s *Store) readAhead(ctx context.Context, file fileKey, large *atomic.Bool, e Extent) bool {
	k, err := s.key()
	if err != nil {
		return false
	}
	name := k.name(e.Hash)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ready(name) {
		return true
	}
	select {
	case s.queued <- struct{}{}:
	default:
		return false
	}
	// Asked for here rather than in the background, so chunks are fetched in
	// the order they're asked for.
	p := s.ahead.ask(file, large)
	ok := s.goBackground(ctx, func(ctx context.Context) {
		defer func() { <-s.queued }()
		defer s.ahead.leave(p)
		if s.cached(name) {
			return
		}
		select {
		case <-p.ready:
		case <-ctx.Done():
			return
		}
		if _, _, err := s.ensure(ctx, k, name, e, true, nil); err != nil {
			s.log.DebugContext(ctx, "reading a chunk ahead", logattr.Local("chunk", hex.EncodeToString(e.Hash[:])), logattr.Local("err", err))
		}
	})
	if !ok {
		s.ahead.leave(p)
		<-s.queued
	}
	return ok
}

// Want fetches the extent's chunk in the background, if it isn't cached,
// for a reader that will wait on it soon, such as a Commit that knows what
// its cut reads (#506). Unlike readahead it takes no readahead place, so its
// fetches may use every one of the MaxTransfers, and they aren't counted
// as readahead. The fetch carries on after ctx ends, until Close, but is
// traced as part of its span.
func (s *Store) Want(ctx context.Context, e Extent) {
	k, err := s.key()
	if err != nil {
		return
	}
	name := k.name(e.Hash)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.goBackground(ctx, func(ctx context.Context) {
		if s.cached(name) {
			return
		}
		if _, _, err := s.ensure(ctx, k, name, e, false, nil); err != nil {
			s.log.DebugContext(ctx, "fetching a wanted chunk", logattr.Local("chunk", hex.EncodeToString(e.Hash[:])), logattr.Local("err", err))
		}
	})
}

// cached is ready, for a caller that doesn't hold s.mu.
func (s *Store) cached(name [32]byte) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.ready(name)
}

// ensure returns once the chunk, named name, can be read, and whether it had
// to be downloaded, by this call or one it waited for. If it was, or it's only
// in memory, b is its bytes, which nothing may change. Otherwise the chunk is
// on disk and checked, and b is nil. Readers of the same chunk share one
// fetch, which carries on if they give up. readahead says readahead is
// asking, which a fetch it starts records. reader is the file a read is
// waiting to read, or nil if none is: readahead for other files gives way
// while it waits on a download.
func (s *Store) ensure(ctx context.Context, k *sealer, name [32]byte, e Extent, readahead bool, reader *fileKey) (b []byte, downloaded bool, err error) {
	s.mu.Lock()
	if el, ok := s.byName[name]; ok {
		if el.Value.(*chunk).verified {
			stale := s.markRead(el)
			s.mu.Unlock()
			if stale {
				s.touchFile(name)
			}
			return nil, false, nil
		}
	}
	if b, ok := s.uncached(name); ok {
		s.opened.MoveToFront(s.openedByName[name])
		s.mu.Unlock()
		return b, false, nil
	}
	fl, ok := s.flights[name]
	if !ok {
		fl = &flight{done: make(chan struct{}), downloading: make(chan struct{}), readahead: readahead}
		if !s.goBackground(ctx, func(ctx context.Context) { s.run(ctx, k, name, e, fl) }) {
			s.mu.Unlock()
			return nil, false, ErrClosed
		}
		s.flights[name] = fl
	}
	s.mu.Unlock()
	if reader != nil {
		// Not while the flight only checks a cached copy, which takes none of
		// the link.
		select {
		case <-fl.downloading:
		case <-fl.done:
		case <-ctx.Done():
		}
		// Asked again, as with several ready the select above picks any of
		// them: a read that has nothing to wait for doesn't count.
		select {
		case <-fl.done:
		case <-ctx.Done():
		default:
			defer s.ahead.reading(*reader)()
		}
	}
	select {
	case <-fl.done:
		return fl.b, fl.downloaded, fl.err
	case <-ctx.Done():
		// Waiting on the network, so counted as downloaded.
		return nil, true, fmt.Errorf("waiting for a chunk: %w", ctx.Err())
	}
}

// run checks the cached copy of a chunk, or fetches it.
func (s *Store) run(ctx context.Context, k *sealer, name [32]byte, e Extent, fl *flight) {
	err := s.check(ctx, k, name, e)
	if err != nil {
		fl.downloaded = true
		close(fl.downloading)
		fl.b, err = s.download(ctx, k, name, e)
		if err == nil && fl.readahead {
			s.readaheads.Add(1)
		}
	}
	s.mu.Lock()
	delete(s.flights, name)
	s.mu.Unlock()
	fl.err = err
	close(fl.done)
}

// check opens and hashes a chunk cached before this run, or whose file
// couldn't be read, and drops it if its file has gone, doesn't open or is
// wrong. One sealed under another key doesn't open.
func (s *Store) check(ctx context.Context, k *sealer, name [32]byte, e Extent) error {
	s.mu.Lock()
	el, ok := s.byName[name]
	s.mu.Unlock()
	if !ok {
		return fs.ErrNotExist
	}
	b, err := s.openFile(ctx, k, name)
	if err == nil && sha256.Sum256(b) != e.Hash {
		err = errWrongBytes
	}
	if err == nil {
		s.mu.Lock()
		if s.byName[name] == el {
			c := el.Value.(*chunk)
			c.verified, c.unreadable = true, false
			c.read = time.Now()
			s.lru.MoveToFront(el)
			// The read that asked for the check needn't open it again.
			s.keepOpened(name, b)
		}
		s.mu.Unlock()
		return nil
	}
	if ctx.Err() != nil {
		return err // Cut short by Close, which says nothing about the file.
	}
	if !s.markUnreadable(ctx, el, err) {
		s.drop(el, err)
	}
	return err
}

// download fetches a chunk, checks it and adds it to the cache. It keeps it in
// memory too, which is the only place if it can't be cached, or if stuck files
// leave no room for it and it's evicted at once. It returns the chunk.
func (s *Store) download(ctx context.Context, k *sealer, name [32]byte, e Extent) (b []byte, err error) {
	// Covers the wait for a transfer slot, which the fetch's own span
	// doesn't.
	ctx, span := tracing.Start(ctx, "chunk download")
	defer tracing.End(span, &err)
	select {
	case s.slots <- struct{}{}:
	case <-ctx.Done():
		return nil, fmt.Errorf("waiting to fetch a chunk: %w", ctx.Err())
	}
	b, err = s.fetch.Fetch(ctx, e.Hash)
	<-s.slots
	if errors.Is(err, ErrCorruptChunk) {
		// Without the hash, which would confirm a known file; the
		// context ties the line to the read's trace.
		s.log.ErrorContext(ctx, "the server's copy of a chunk failed its integrity check")
	}
	if err != nil {
		return nil, err
	}
	if int64(len(b)) != int64(e.Length) || sha256.Sum256(b) != e.Hash {
		return nil, fmt.Errorf("fetching a chunk of %d bytes, and getting %d: %w", e.Length, len(b), ErrChunkMismatch)
	}
	size, werr := s.write(ctx, k, name, b)
	s.mu.Lock()
	defer s.mu.Unlock()
	// If it failed, write has logged it, and the reads waiting for the chunk
	// don't need it on disk.
	if werr == nil {
		if el, ok := s.byName[name]; ok {
			// An entry whose file was replaced from outside: forget it, but
			// keep the file just written.
			s.uncount(el)
		}
		s.add(name, size)
		s.evict()
	}
	// The reads that follow needn't open the file just written, nor download
	// the chunk again if it isn't there. Under a key replaced meanwhile,
	// nothing would read it from memory again.
	if s.keys.Load() == k {
		s.keepOpened(name, b)
	}
	return b, nil
}

// write seals a chunk into the file named name, and returns the file's
// size. On a full disk it makes room and tries again. It logs a warning if
// it fails, though not every time.
func (s *Store) write(ctx context.Context, k *sealer, name [32]byte, b []byte) (int64, error) {
	sealed := k.seal(name, b)
	for try := 1; ; try++ {
		err := s.writeSealed(name, sealed)
		if err == nil {
			return int64(len(sealed)), nil
		}
		retry := false
		if try < writeTries && diskfull.Is(err) {
			var rerr error
			if retry, rerr = s.makeRoom(int64(len(sealed)) + roomBeyond); rerr != nil {
				err = errors.Join(err, rerr)
			}
		}
		if !retry {
			err = fmt.Errorf("caching a chunk: %w", err)
			s.warnUncached(ctx, err)
			return 0, err
		}
	}
}

// makeRoom drops the pool's least recently read chunks until at least need
// bytes are freed, dropping another would take it below roomFloor, or
// dropOldest gives up on files that can't be deleted. It reports whether it
// freed any, and why not enough if files it tried couldn't be deleted.
func (p *pool) makeRoom(need int64) (bool, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	freed, err := p.dropOldest(func(c *chunk, freed int64) bool {
		return freed < need && p.total-c.size >= roomFloor
	})
	if freed < need && err != nil {
		return freed > 0, fmt.Errorf("making room for it: %w", err)
	}
	return freed > 0, nil
}

// warnUncached logs that a chunk couldn't be cached, for the reason err gives,
// unless it did within uncachedWarningInterval.
func (s *Store) warnUncached(ctx context.Context, err error) {
	s.mu.Lock()
	now := time.Now()
	due := s.warned.IsZero() || now.Sub(s.warned) >= uncachedWarningInterval
	if due {
		s.warned = now
	}
	s.mu.Unlock()
	if due {
		// The error holds the cache's path.
		s.log.WarnContext(ctx, uncachedMessage, logattr.Local("cache_dir", s.dir), logattr.Local("err", err))
	}
}

// writeSealed writes a sealed chunk to the file named name. It writes through
// a temporary file, so a crash never leaves a partial chunk under its final
// name.
func (s *Store) writeSealed(name [32]byte, sealed []byte) error {
	final := s.path(name)
	if err := os.MkdirAll(filepath.Dir(final), 0o700); err != nil {
		return fmt.Errorf("creating the chunk's folder: %w", err)
	}
	// The folder for temporary files goes too if the whole cache is cleared
	// while mounted.
	if err := os.MkdirAll(s.tmpDir(), 0o700); err != nil {
		return fmt.Errorf("creating the chunk cache's temporary folder: %w", err)
	}
	var r [8]byte
	_, _ = rand.Read(r[:])
	tmp := filepath.Join(s.tmpDir(), hex.EncodeToString(r[:]))
	if err := writeFile(tmp, sealed, 0o600); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, final); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

// evict drops the pool's least recently read chunks until it fits its limit,
// or dropOldest gives up on files that can't be deleted. The caller holds p.mu.
func (p *pool) evict() {
	_, _ = p.dropOldest(func(*chunk, int64) bool { return p.total > p.limit })
}

// dropOldest drops the pool's chunks from the least recently read on, while
// more says to, given the next one and the bytes freed so far. It passes over
// a chunk whose file can't be deleted, such as one that's open on Windows,
// which stays cached and counted. It tries at most stuckTries of those, and
// none that failed within stuckRest. It returns the bytes freed, and the last
// failure to delete a file. The caller holds p.mu.
func (p *pool) dropOldest(more func(c *chunk, freed int64) bool) (freed int64, err error) {
	now := time.Now()
	tries := 0
	for el := p.lru.Back(); el != nil && tries < stuckTries; {
		c := el.Value.(*chunk)
		if !more(c, freed) {
			break
		}
		// Before forget takes el out of the list.
		next := el.Prev()
		if c.stuck.IsZero() || now.Sub(c.stuck) >= stuckRest {
			gone, derr := c.store.deleteChunk(c, now)
			if derr != nil {
				tries++
				err = derr
			} else {
				c.store.forget(el)
				c.store.evictions.Add(1)
				// A file that had already gone frees nothing.
				if !gone {
					freed += c.size
				}
			}
		}
		el = next
	}
	return freed, err
}

// deleteChunk deletes c's file, and reports whether it had already gone. If it
// can't, it notes that the file is stuck, and logs it the first time. The
// caller holds s.mu.
func (s *Store) deleteChunk(c *chunk, now time.Time) (gone bool, err error) {
	err = deleteFile(s.path(c.name))
	if errors.Is(err, fs.ErrNotExist) {
		return true, nil
	}
	if err != nil {
		if c.stuck.IsZero() {
			s.log.Warn("removing a cached chunk", logattr.Local("cache_entry", hex.EncodeToString(c.name[:])), logattr.Local("err", err))
		}
		c.stuck = now
	}
	return false, err
}

// remove drops one of the Store's chunks from the index, and deletes its file
// if it can. It's for a damaged chunk, which isn't kept if it can't: its next
// download normally replaces the file. The caller holds s.mu.
func (s *Store) remove(el *list.Element) {
	_, _ = s.deleteChunk(s.forget(el), time.Now())
}

// forget drops one of the Store's chunks from the index, and from memory, but
// leaves its file. The caller holds s.mu.
func (s *Store) forget(el *list.Element) *chunk {
	c := s.uncount(el)
	s.forgetOpened(c.name)
	return c
}

// uncount drops one of the Store's chunks from the index. The caller holds
// s.mu.
func (s *Store) uncount(el *list.Element) *chunk {
	c := el.Value.(*chunk)
	s.lru.Remove(el)
	delete(s.byName, c.name)
	s.used -= c.size
	s.total -= c.size
	return c
}
