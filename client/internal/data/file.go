package data

import (
	"context"
	"io"
	"sync"
)

// Readahead is how many chunks past the one being read a sequential reader
// fetches ahead (milestone 3 grilling, #64).
const Readahead = 2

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
	// next is where a sequential read would start.
	next int64
	// fetched is the highest extent index prefetched so far.
	fetched int
}

// NewFile returns a File reading content from the store.
func NewFile(store *Store, content Content) *File {
	return &File{store: store, content: content, fetched: -1}
}

// Size is the file's size in bytes.
func (f *File) Size() int64 { return f.content.Size }

// ReadAt reads len(p) bytes at off, as io.ReaderAt does: a short read at the
// end of the file returns io.EOF.
func (f *File) ReadAt(ctx context.Context, p []byte, off int64) (int, error) {
	ss := spans(f.content, off, len(p))
	f.readahead(ctx, off, int64(len(p)), ss)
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

// readahead prefetches the chunks after a read that follows on from the last
// one.
func (f *File) readahead(ctx context.Context, off, n int64, ss []span) {
	if len(ss) == 0 {
		return
	}
	f.mu.Lock()
	sequential := off == f.next
	f.next = off + n
	last := ss[len(ss)-1].extent
	from := max(last+1, f.fetched+1)
	to := min(last+Readahead, len(f.content.Extents)-1)
	if sequential && from <= to {
		f.fetched = to
	}
	f.mu.Unlock()
	if !sequential {
		return
	}
	for i := from; i <= to; i++ {
		f.store.Prefetch(ctx, f.content.Extents[i])
	}
}
