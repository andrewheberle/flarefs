package volume

import (
	"github.com/andrewheberle/flarefs/client/internal/data"
	flarefsv1 "github.com/andrewheberle/flarefs/client/internal/gen/flarefs/v1"
	"github.com/andrewheberle/flarefs/client/internal/work"
)

// deltaOf returns what a Commit of pieces changes in the Generation base of
// file id (ADR 0039), or nil if the Commit must carry the whole list: the
// server doesn't take deltas, the extents of base aren't cached, as after an
// overwrite at Open or a reconnect, or the delta would be no smaller.
func (f *FS) deltaOf(id, base uint64, pieces []work.Piece) *flarefsv1.Delta {
	if f.acceptsDeltas == nil || !f.acceptsDeltas() {
		return nil
	}
	c, ok := f.extents.Peek(id)
	if !ok || c.Generation != base {
		return nil
	}
	splices, ok := splicesOf(c.Extents, pieces)
	if !ok {
		return nil
	}
	return &flarefsv1.Delta{Splices: splices, Extents: uint32(len(pieces))}
}

// splicesOf returns the splices that turn base into pieces, or false if they
// would be no smaller than the whole list, which is so of an empty one. It
// matches extents by where they are in the file as well as by content: a
// Commit that cut only what changed keeps the others where they were (#370).
func splicesOf(base []data.Extent, pieces []work.Piece) ([]*flarefsv1.Splice, bool) {
	var splices []*flarefsv1.Splice
	var open *flarefsv1.Splice // the splice being added to, if any
	// A splice costs less than an extent does, so this is at least the
	// delta's size, counted in extents.
	cost := 0
	for i, j := 0, 0; i < len(base) || j < len(pieces); {
		if i < len(base) && j < len(pieces) && base[i] == (data.Extent{Hash: pieces[j].Hash, Offset: pieces[j].Offset, Length: pieces[j].Length}) {
			open = nil
			i++
			j++
			continue
		}
		if open == nil {
			open = &flarefsv1.Splice{At: uint32(i)}
			splices = append(splices, open)
			cost++
		}
		// The one that starts first has no match, and with a tie neither has.
		removes := j == len(pieces) || (i < len(base) && base[i].Offset <= pieces[j].Offset)
		inserts := i == len(base) || (j < len(pieces) && pieces[j].Offset <= base[i].Offset)
		if removes {
			open.Remove++
			i++
		}
		if inserts {
			open.Insert = append(open.Insert, extentOf(pieces[j]))
			cost++
			j++
		}
		if cost >= len(pieces) {
			return nil, false
		}
	}
	return splices, len(pieces) > 0
}

// extentOf is p as a Commit carries it.
func extentOf(p work.Piece) *flarefsv1.Extent {
	return &flarefsv1.Extent{Sha256: p.Hash[:], Length: p.Length}
}

// extentsOf is pieces as a Commit carries the whole list.
func extentsOf(pieces []work.Piece) []*flarefsv1.Extent {
	extents := make([]*flarefsv1.Extent, len(pieces))
	for i, p := range pieces {
		extents[i] = extentOf(p)
	}
	return extents
}
