package work

import (
	"fmt"
	"io"
	"sort"
)

// chunked is the pieces of a Working copy's content as a Commit last cut
// it, when it was size bytes.
type chunked struct {
	pieces []Piece
	size   int64
}

// changed returns the ranges a Commit must cut again to bring base up to
// date with content of size bytes, dirty being the ranges written since:
// those, within size, and if the size changed, from the last byte before
// the old or new end, whichever is first. A cut the chunker finds doesn't
// depend on what follows it, but the last piece's cut is wherever the
// content ended, so that piece is cut again.
func (base *chunked) changed(size int64, dirty spans) spans {
	out := dirty.cut(size)
	if size != base.size {
		out = out.add(max(min(base.size, size)-1, 0), size)
	}
	return out
}

// partly says whether a Commit cuts only the ranges changed: if more than
// half the file changed, cutting all of it costs little more, and is
// simpler.
func (base *chunked) partly(size int64, changed spans) bool {
	return size > 0 && 2*changed.total() <= size
}

// start returns where the piece holding byte off starts: the last piece's
// start if off is past them all, and 0 if there are none.
func (base *chunked) start(off int64) int64 {
	i := sort.Search(len(base.pieces), func(i int) bool { return base.pieces[i].Offset > off })
	if i == 0 {
		return 0
	}
	return base.pieces[i-1].Offset
}

// isCut says whether a piece starts at off.
func (base *chunked) isCut(off int64) bool {
	i := sort.Search(len(base.pieces), func(i int) bool { return base.pieces[i].Offset >= off })
	return i < len(base.pieces) && base.pieces[i].Offset == off
}

// covers says whether pieces cover content of size bytes exactly, in
// order.
func covers(pieces []Piece, size int64) bool {
	var off int64
	for _, p := range pieces {
		if p.Offset != off {
			return false
		}
		off += int64(p.Length)
	}
	return off == size
}

// fits says whether pieces could be Chunk's of content of size bytes:
// they cover it exactly, in order, none longer than ChunkMax, and all but
// the last at least ChunkMin.
func fits(pieces []Piece, size int64) bool {
	var off int64
	for i, p := range pieces {
		if p.Offset != off || p.Length == 0 || p.Length > ChunkMax || (i < len(pieces)-1 && p.Length < ChunkMin) {
			return false
		}
		off += int64(p.Length)
	}
	return off == size
}

// rechunkBuffer is the buffer rechunk's chunker reads into: the least the
// chunker takes, so it reads ahead of a cut by at most ChunkMax.
const rechunkBuffer = ChunkMax

// snapshotSlack is how far past a changed range a partial snapshot copies
// to start with: room for the chunker to read ahead, by up to
// rechunkBuffer, and to find the old cuts again, which it usually does
// within a chunk or two.
const snapshotSlack = rechunkBuffer + ChunkMax

// from returns where cutting again for a range changed from off starts:
// the start of the piece holding the byte before off. A cut falls where
// the chunker's hash, which takes in the byte at the cut, first matches,
// so the cut at the end of that piece depends on the byte at off.
func (base *chunked) from(off int64) int64 {
	return base.start(max(off-1, 0))
}

// regions returns the ranges of content of size bytes a Commit cutting
// only changed will read: from where cutting each one again starts, to
// snapshotSlack past its end.
func (base *chunked) regions(size int64, changed spans) spans {
	var out spans
	for _, r := range changed {
		out = out.add(base.from(r.start), min(r.end+snapshotSlack, size))
	}
	return out
}

// rechunk returns the pieces of content, size bytes, given base, its
// pieces when last cut, and changed, the ranges changed since as changed
// returns them. It cuts from the start of the piece holding the byte before
// each range until a cut past the range falls where one of base's did:
// from there the content is as it was, so base's pieces hold again. It
// returns the pieces a full cut would, and how many bytes it cut.
func rechunk(content io.ReaderAt, size int64, base *chunked, changed spans) (pieces []Piece, cut int64, err error) {
	keep := func(from, until int64) {
		i := sort.Search(len(base.pieces), func(i int) bool { return base.pieces[i].Offset >= from })
		for ; i < len(base.pieces) && base.pieces[i].Offset < until; i++ {
			pieces = append(pieces, base.pieces[i])
		}
	}
	buf := make([]byte, rechunkBuffer)
	var pos int64 // where base's pieces hold from
	for k := 0; k < len(changed); {
		end := changed[k].end
		// A range starting where the last cut again stopped starts there.
		from := max(base.from(changed[k].start), pos)
		k++
		keep(pos, from)
		pos = size // unless the cuts agree again before the end
		err := cutFrom(io.NewSectionReader(content, from, size-from), from, buf, func(p Piece) bool {
			pieces = append(pieces, p)
			cut += int64(p.Length)
			at := p.Offset + int64(p.Length)
			// A range starting before this cut is being cut already.
			for k < len(changed) && changed[k].start < at {
				end = max(end, changed[k].end)
				k++
			}
			if at >= end && at < size && base.isCut(at) {
				pos = at
				return false
			}
			return true
		})
		if err != nil {
			return nil, 0, fmt.Errorf("cutting from %d: %w", from, err)
		}
	}
	if pos < size {
		keep(pos, size)
	}
	return pieces, cut, nil
}
