package work

import (
	"slices"
	"sort"
)

// span is the bytes from start up to end.
type span struct{ start, end int64 }

// spans are byte ranges in order, none touching another.
type spans []span

// add returns s with the bytes from start up to end added, joining the
// ranges they touch. It may change s's array.
func (s spans) add(start, end int64) spans {
	if start >= end {
		return s
	}
	// The first range ending at or after start, and the first starting
	// after end: those between touch the new one.
	i := sort.Search(len(s), func(i int) bool { return s[i].end >= start })
	j := sort.Search(len(s), func(j int) bool { return s[j].start > end })
	if i < j {
		start, end = min(start, s[i].start), max(end, s[j-1].end)
	}
	return slices.Replace(s, i, j, span{start, end})
}

// overlaps says whether any byte from start up to end is in s.
func (s spans) overlaps(start, end int64) bool {
	i := sort.Search(len(s), func(i int) bool { return s[i].end > start })
	return start < end && i < len(s) && s[i].start < end
}

// cut returns s without the bytes at or past size, in a new array.
func (s spans) cut(size int64) spans {
	var out spans
	for _, r := range s {
		if r.start < size {
			out = append(out, span{r.start, min(r.end, size)})
		}
	}
	return out
}

// within returns the parts of s from start up to end, in a new array.
func (s spans) within(start, end int64) spans {
	var out spans
	for _, r := range s {
		if lo, hi := max(r.start, start), min(r.end, end); lo < hi {
			out = append(out, span{lo, hi})
		}
	}
	return out
}

// without returns s without the bytes in other, in a new array, in one
// pass over both, which are sorted.
func (s spans) without(other spans) spans {
	var out spans
	j := 0
	for _, r := range s {
		// Ranges of other ending before r can't overlap it, nor any after.
		for j < len(other) && other[j].end <= r.start {
			j++
		}
		start := r.start
		for k := j; k < len(other) && other[k].start < r.end; k++ {
			if start < other[k].start {
				out = append(out, span{start, other[k].start})
			}
			start = max(start, other[k].end)
		}
		if start < r.end {
			out = append(out, span{start, r.end})
		}
	}
	return out
}

// end is the end of the last range, or 0 if there are none.
func (s spans) end() int64 {
	if len(s) == 0 {
		return 0
	}
	return s[len(s)-1].end
}

// total is how many bytes the ranges hold.
func (s spans) total() int64 {
	var n int64
	for _, r := range s {
		n += r.end - r.start
	}
	return n
}
