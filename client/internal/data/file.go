package data

import (
	"context"
	"io"
	"sync"
	"sync/atomic"
)

// Readahead is how many bytes past what it has read a sequential reader
// first fetches ahead: two chunks of the average size (milestone 3
// grilling, #64; ADR 0016). Each sequential read doubles it, up to
// MaxReadahead, and a read that isn't sequential puts it back (#127).
const Readahead = 512 << 10

// MaxReadahead is the most bytes a sequential reader fetches ahead (#505).
// The window is in bytes, not chunks, as what keeps a link full is the
// bytes in flight, whatever the chunks' sizes. It's how far ahead
// readahead asks for chunks, not how much downloads at once:
// ReadaheadTransfers limits that, and the window's other chunks wait for
// a place. At 8 MiB it stays ahead of the ReadaheadTransfers, about 6 MiB
// at a 32 MiB file's average chunk, as the reader moves.
const MaxReadahead = 8 << 20

// MaxReadaheadChunks is the most chunks readahead fetches ahead of a
// reader, however small they are (#505). The window holds 128 of the
// smallest chunk FastCDC cuts (64 KiB, internal/work), so this binds only
// on a file of smaller chunks, such as one another client cut differently.
// Without it, a file of 1-byte chunks would queue a fetch, and its
// goroutine, for each of 8 million.
const MaxReadaheadChunks = 128

// ReadFetchesAhead is how many of its later chunks a read spanning several
// fetches while it waits on one (#505). With that one, a read takes at most
// 4 of the 8 transfers kept for reads, so another file's read still finds
// one while readahead fills its share. However many chunks one large read
// spans, as a read on Windows can, it fetches at most 12 MiB early even at
// MaxChunkLength, well within the smallest cache of 64 MiB, so a chunk it
// fetched early isn't evicted before it's read.
const ReadFetchesAhead = 3

// span is the part of one extent a read covers.
type span struct {
	// extent is the extent's index in Content.Extents.
	extent int
	// from and to are offsets within the extent, to exclusive.
	from, to int64
}

// spans splits a read of n bytes at off into the extents it covers, stopping
// at the end of the file.
func spans(c Content, off int64, n int) []span {
	if off < 0 || n <= 0 || off >= c.Size {
		return nil
	}
	end := min(off+int64(n), c.Size)
	var out []span
	for i := c.locate(off); i < len(c.Extents) && off < end; i++ {
		e := c.Extents[i]
		to := min(end, e.Offset+int64(e.Length))
		out = append(out, span{extent: i, from: off - e.Offset, to: to - e.Offset})
		off = to
	}
	return out
}

// File reads one Generation of a file's content. Reading registers no Handle
// on the server (ADR 0006): the content is immutable chunks.
type File struct {
	store   *Store
	content Content

	mu sync.Mutex
	// read is the offset just past the furthest byte a sequential run of
	// reads has reached, 0 before any read.
	read int64
	// run counts the bytes that run has read, each once, but for those of a
	// read that wasn't sequential and began it. Once large is set, it stops.
	run int64
	// skipped holds the ranges before read that the run hasn't read, in no
	// order: reads can arrive out of order, so one may still fill them. It
	// holds at most maxSkipped.
	skipped []byteRange
	// window is how many bytes past read the next sequential read fetches
	// ahead.
	window int64
	// fetched is the offset just past the furthest chunk read or
	// prefetched so far.
	fetched int64
	// exact is set for a File that fetches nothing ahead of its reads.
	exact bool
	// large is set while LargeRun bytes have been read in a row, so
	// readahead gives way to reads of other files. It's written with mu
	// held, and the store reads it without.
	large atomic.Bool
}

// NewFile returns a File reading content from the store.
func NewFile(store *Store, content Content) *File {
	return &File{store: store, content: content, window: Readahead}
}

// NewExactFile returns a File reading content from the store that fetches
// only the chunks it's asked to read or Prefetch, nothing ahead of them:
// for a reader that knows what it needs, such as a Commit cutting a sparse
// Working copy, whose reads would otherwise fetch speculatively (#371).
func NewExactFile(store *Store, content Content) *File {
	f := NewFile(store, content)
	f.exact = true
	return f
}

// key says which file this is, for the store to tell its reads from others'.
func (f *File) key() fileKey {
	if f.content.ID != 0 {
		return fileKey{id: f.content.ID}
	}
	return fileKey{file: f}
}

// Content returns the content the File reads.
func (f *File) Content() Content { return f.content }

// Prefetch starts fetching the chunks holding the n bytes at off, if the
// store lacks them, without waiting. It's for a reader that will read them
// soon, so the fetches use any transfer, not readahead's share (#506).
func (f *File) Prefetch(ctx context.Context, off, n int64) {
	if n <= 0 || off >= f.content.Size {
		return
	}
	for _, s := range spans(f.content, off, int(min(n, f.content.Size-off))) {
		f.store.Want(ctx, f.content.Extents[s.extent])
	}
}

// Size is the file's size in bytes.
func (f *File) Size() int64 { return f.content.Size }

// ReadAt reads len(p) bytes at off, as io.ReaderAt does: a short read at the
// end of the file returns io.EOF.
func (f *File) ReadAt(ctx context.Context, p []byte, off int64) (int, error) {
	ss := spans(f.content, off, len(p))
	if !f.exact {
		f.readahead(ctx, ss)
	}
	n := 0
	// The read waits on its chunks in turn, so before it waits on each it
	// starts fetching the next few: wanted is how many it has asked for,
	// the first by reading it (#505).
	wanted := 1
	for i, s := range ss {
		for ; wanted < len(ss) && wanted <= i+ReadFetchesAhead; wanted++ {
			f.store.Want(ctx, f.content.Extents[ss[wanted].extent])
		}
		got, err := f.store.readAt(ctx, f.key(), f.content.Extents[s.extent], p[n:n+int(s.to-s.from)], s.from)
		n += got
		if err != nil {
			return n, err
		}
	}
	if n < len(p) {
		return n, io.EOF
	}
	return n, nil
}

// byteRange is the bytes from from to to, exclusive.
type byteRange struct{ from, to int64 }

// maxSkipped is the most skipped ranges a File remembers. Past it, it forgets
// the oldest, whose bytes then never count as read: a reader that skips so
// often may go on being taken for one of a smaller file.
const maxSkipped = 128

// countRun adds the bytes of a sequential read r to run, but for those the run
// has read already, and sets large once they come to LargeRun. The caller
// holds f.mu, and hasn't yet moved f.read.
func (f *File) countRun(r byteRange) {
	if f.large.Load() {
		return
	}
	// The skipped bytes it fills, leaving what's either side of it.
	var left []byteRange
	for _, s := range f.skipped {
		from, to := max(s.from, r.from), min(s.to, r.to)
		if from >= to {
			left = append(left, s)
			continue
		}
		f.run += to - from
		if s.from < from {
			left = append(left, byteRange{s.from, from})
		}
		if to < s.to {
			left = append(left, byteRange{to, s.to})
		}
	}
	// The bytes past the furthest read so far.
	if r.from > f.read {
		left = append(left, byteRange{f.read, r.from})
	}
	f.run += max(0, r.to-max(r.from, f.read))
	f.skipped = left[max(0, len(left)-maxSkipped):]
	if f.run >= LargeRun {
		f.large.Store(true)
		f.skipped = nil
	}
}

// readahead prefetches the chunks holding the window's bytes past a
// sequential read, and widens the window for the next.
//
// A read is sequential if it starts within the window around where the
// reader has got to: from window bytes before it to whatever is already
// prefetched. The kernel sends a file's reads concurrently, and they can
// arrive out of order, so a read that starts exactly where the last one
// ended is too narrow a test: it switched readahead off for a few reads of
// every few megabytes (#127).
func (f *File) readahead(ctx context.Context, ss []span) {
	if len(ss) == 0 {
		return
	}
	first, last := ss[0], ss[len(ss)-1]
	lastChunk := f.content.Extents[last.extent]
	// The bytes the read covers, and the end of the last chunk it reads:
	// the read fetches its own chunks, so readahead starts after them.
	readFrom := f.content.Extents[first.extent].Offset + first.from
	readTo := lastChunk.Offset + last.to
	chunksTo := lastChunk.Offset + int64(lastChunk.Length)
	f.mu.Lock()
	sequential := readFrom >= f.read-f.window && readFrom <= max(f.fetched, f.read+f.window)
	if !sequential {
		f.read, f.window, f.fetched = readTo, Readahead, chunksTo
		f.run, f.skipped = 0, nil
		if f.large.Swap(false) {
			f.store.ahead.recheckQueue() // Its chunks may have the higher limit now.
		}
		f.mu.Unlock()
		return
	}
	f.countRun(byteRange{readFrom, readTo})
	f.read = max(f.read, readTo)
	f.fetched = max(f.fetched, chunksTo)
	// The chunks holding the window's bytes that aren't fetched yet, up to
	// MaxReadaheadChunks past the one holding the furthest byte read. It
	// stops at the first the store refuses, its readahead queue full, and
	// the next read asks again from there.
	if horizon := min(f.read+f.window, f.content.Size); horizon > f.fetched {
		from := f.content.locate(f.fetched)
		to := min(f.content.locate(horizon-1), f.content.locate(f.read-1)+MaxReadaheadChunks)
		for i := from; i <= to; i++ {
			e := f.content.Extents[i]
			if !f.store.readAhead(ctx, f.key(), &f.large, e) {
				break
			}
			f.fetched = e.Offset + int64(e.Length)
		}
	}
	f.window = min(f.window*2, MaxReadahead)
	f.mu.Unlock()
}
