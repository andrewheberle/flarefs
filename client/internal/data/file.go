package data

import (
	"context"
	"io"
	"sync"
)

// Readahead is how many chunks past the one being read a sequential reader
// first fetches ahead (milestone 3 grilling, #64). Each sequential read
// doubles it, up to MaxReadahead, and a read that isn't sequential puts it
// back (#127).
const Readahead = 2

// MaxReadahead is the most chunks a sequential reader fetches ahead: as
// many as readahead may download at once across every file, so readahead
// alone can fill its share of the transfers.
const MaxReadahead = ReadaheadTransfers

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
	// read is the index of the extent holding the furthest byte a
	// sequential run of reads has reached, or -1 before any read.
	read int
	// window is how many chunks past read the next sequential read fetches
	// ahead.
	window int
	// fetched is the highest extent index read or prefetched so far.
	fetched int
	// exact is set for a File that fetches nothing ahead of its reads.
	exact bool
}

// NewFile returns a File reading content from the store.
func NewFile(store *Store, content Content) *File {
	return &File{store: store, content: content, read: -1, window: Readahead, fetched: -1}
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
	for _, s := range ss {
		got, err := f.store.ReadAt(ctx, f.content.Extents[s.extent], p[n:n+int(s.to-s.from)], s.from)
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

// readahead prefetches the chunks after a sequential read, and widens the
// window for the next.
//
// A read is sequential if it starts within the window around where the
// reader has got to: from window chunks before it to whatever is already
// prefetched. The kernel sends a file's reads concurrently, and they can
// arrive out of order, so a read that starts exactly where the last one
// ended is too narrow a test: it switched readahead off for a few reads of
// every few megabytes (#127).
func (f *File) readahead(ctx context.Context, ss []span) {
	if len(ss) == 0 {
		return
	}
	first, last := ss[0].extent, ss[len(ss)-1].extent
	f.mu.Lock()
	sequential := first >= f.read-f.window && first <= max(f.fetched, f.read+f.window)
	if !sequential {
		f.read, f.window, f.fetched = last, Readahead, last
		f.mu.Unlock()
		return
	}
	f.read = max(f.read, last)
	from := max(f.read+1, f.fetched+1)
	to := min(f.read+f.window, len(f.content.Extents)-1)
	f.fetched = max(f.fetched, to, last)
	f.window = min(f.window*2, MaxReadahead)
	f.mu.Unlock()
	for i := from; i <= to; i++ {
		f.store.Prefetch(ctx, f.content.Extents[i])
	}
}
