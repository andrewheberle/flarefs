package work

import (
	"crypto/cipher"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"sort"
	"sync"
)

// errMoved is a partial snapshot that can't copy more of the Working copy,
// as the content it was taken of has changed there since.
var errMoved = errors.New("the Working copy changed since the snapshot")

// partial is a snapshot of some of a Working copy's blocks: those a Commit
// that cuts only what changed reads (#370). It holds them sealed, as the
// Working copy does, in regions of blocks one after another past the
// header. A read of a block it doesn't hold copies it through more, which
// fails with errMoved if the Working copy changed there since the
// snapshot. Reads may run at once.
type partial struct {
	f    *os.File
	aead cipher.AEAD
	size int64
	// more copies the slots of blocks first to last to f at at, returning
	// how many bytes that took.
	more func(f *os.File, at, first, last int64) (int64, error)

	mu      sync.RWMutex
	regions []region
	end     int64 // where the next region goes in f
	// copied counts the bytes of content copied, and extra those copied
	// after the snapshot was taken.
	copied, extra int64
}

// region is blocks first to last, stored from at.
type region struct{ first, last, at int64 }

// moreBlocks is the least a partial snapshot copies when a read needs
// more: a megabyte.
const moreBlocks = (1 << 20) / blockSize

// Size is the content's size.
func (p *partial) Size() int64 { return p.size }

// Close closes the file.
func (p *partial) Close() error { return p.f.Close() }

// add copies the content's blocks first to last, which it doesn't hold.
// p.mu is held for writing.
func (p *partial) add(first, last int64) error {
	n, err := p.more(p.f, p.end, first, last)
	if err != nil {
		return err
	}
	i := sort.Search(len(p.regions), func(i int) bool { return p.regions[i].first > first })
	p.regions = slices.Insert(p.regions, i, region{first: first, last: last, at: p.end})
	p.end += n
	p.copied += min((last+1)*blockSize, p.size) - first*blockSize
	return nil
}

// find returns the region holding block i, if there is one, or else the
// first block after i that one holds, or -1.
func (p *partial) find(i int64) (region, bool, int64) {
	k := sort.Search(len(p.regions), func(k int) bool { return p.regions[k].last >= i })
	switch {
	case k == len(p.regions):
		return region{}, false, -1
	case p.regions[k].first <= i:
		return p.regions[k], true, 0
	}
	return region{}, false, p.regions[k].first
}

// region returns the region holding block i, copying blocks from i, up to
// last or further, if none does.
func (p *partial) region(i, last int64) (region, error) {
	p.mu.RLock()
	r, ok, _ := p.find(i)
	p.mu.RUnlock()
	if ok {
		return r, nil
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	r, ok, next := p.find(i)
	if ok {
		return r, nil
	}
	stop := min(max(last, i+moreBlocks-1), (p.size-1)/blockSize)
	if next >= 0 {
		stop = min(stop, next-1)
	}
	before := p.copied
	if err := p.add(i, stop); err != nil {
		return region{}, err
	}
	p.extra += p.copied - before
	r, _, _ = p.find(i)
	return r, nil
}

// ReadAt reads as io.ReaderAt does.
func (p *partial) ReadAt(b []byte, off int64) (int, error) {
	if off < 0 {
		return 0, fmt.Errorf("reading at %d: negative offset", off)
	}
	if off >= p.size {
		return 0, io.EOF
	}
	end := min(off+int64(len(b)), p.size)
	n := 0
	for i, last := off/blockSize, (end-1)/blockSize; i <= last; {
		r, err := p.region(i, last)
		if err != nil {
			return n, err
		}
		stop := min(last, r.last)
		raw, done := buffer(int((stop-i)*slotSize) + slotLen(stop, p.size))
		_, err = p.f.ReadAt(raw, r.at+(i-r.first)*slotSize)
		if err != nil {
			done()
			return n, fmt.Errorf("reading blocks %d to %d of a snapshot: %w", i, stop, unexpectedEOF(err))
		}
		nonce := p.aead.NonceSize()
		for j := i; j <= stop; j++ {
			slot := raw[(j-i)*slotSize:]
			slot = slot[:min(len(slot), slotSize)]
			aad := blockAAD(j)
			// Opened in place, over the slot's ciphertext.
			plain, err := p.aead.Open(slot[nonce:nonce], slot[:nonce], slot[nonce:], aad[:])
			if err != nil {
				done()
				return n, fmt.Errorf("block %d of a snapshot: %w", j, errUnsealed)
			}
			start := max(off-j*blockSize, 0)
			n += copy(b[n:], plain[start:min(end-j*blockSize, int64(len(plain)))])
		}
		done()
		i = stop + 1
	}
	if n < len(b) {
		return n, io.EOF
	}
	return n, nil
}

// copySlots copies the slots of blocks first to last of src, sealed
// content of size bytes, to dst at at, and returns how many bytes that
// was. It moves both files' offsets: copying file to file from them lets
// Linux use copy_file_range.
func copySlots(src, dst *os.File, at, first, last, size int64) (int64, error) {
	n := (last-first)*slotSize + int64(slotLen(last, size))
	if _, err := src.Seek(int64(headerSize)+first*slotSize, io.SeekStart); err != nil {
		return 0, err
	}
	if _, err := dst.Seek(at, io.SeekStart); err != nil {
		return 0, err
	}
	if _, err := io.CopyN(dst, src, n); err != nil {
		return 0, fmt.Errorf("copying blocks %d to %d: %w", first, last, unexpectedEOF(err))
	}
	return n, nil
}

// unexpectedEOF returns err, or io.ErrUnexpectedEOF if it's io.EOF: a file
// shorter than the content it holds, which a reader mustn't take for the
// end of the content.
func unexpectedEOF(err error) error {
	if errors.Is(err, io.EOF) {
		return io.ErrUnexpectedEOF
	}
	return err
}
