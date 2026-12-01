package spike

import (
	"sort"
	"time"
)

// Durations summarises a set of timings.
type Durations []time.Duration

// Percentile returns the p-th percentile (0–100) by nearest rank, or 0 for
// an empty set.
func (d Durations) Percentile(p float64) time.Duration {
	if len(d) == 0 {
		return 0
	}
	s := append(Durations(nil), d...)
	sort.Slice(s, func(i, j int) bool { return s[i] < s[j] })
	rank := int(p/100*float64(len(s))+0.5) - 1
	if rank < 0 {
		rank = 0
	}
	if rank >= len(s) {
		rank = len(s) - 1
	}
	return s[rank]
}

// Min returns the smallest duration, or 0 for an empty set.
func (d Durations) Min() time.Duration { return d.Percentile(0) }

// Max returns the largest duration, or 0 for an empty set.
func (d Durations) Max() time.Duration { return d.Percentile(100) }

// Ms formats a duration in milliseconds with one decimal place.
func Ms(d time.Duration) float64 { return float64(d.Microseconds()) / 1000 }
