// Package probe times calls for a one-off measurement (#86 follow-ups). It
// isn't meant to merge.
package probe

import (
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"
)

type stat struct {
	n     int
	total time.Duration
	max   time.Duration
}

var (
	mu    sync.Mutex
	stats = map[string]*stat{}
)

// Since records the time since start under kind: defer probe.Since("x", time.Now()).
func Since(kind string, start time.Time) {
	d := time.Since(start)
	mu.Lock()
	defer mu.Unlock()
	s := stats[kind]
	if s == nil {
		s = &stat{}
		stats[kind] = s
	}
	s.n++
	s.total += d
	s.max = max(s.max, d)
}

// Summary returns one line per kind, the most total time first.
func Summary() string {
	mu.Lock()
	defer mu.Unlock()
	kinds := make([]string, 0, len(stats))
	for k := range stats {
		kinds = append(kinds, k)
	}
	sort.Slice(kinds, func(i, j int) bool { return stats[kinds[i]].total > stats[kinds[j]].total })
	var b strings.Builder
	for _, k := range kinds {
		s := stats[k]
		fmt.Fprintf(&b, "PROBE %-28s n=%-7d total=%-12s mean=%-10s max=%s\n", k, s.n, s.total.Round(time.Millisecond),
			(s.total / time.Duration(s.n)).Round(10*time.Microsecond), s.max.Round(time.Millisecond))
	}
	return b.String()
}

// Reset clears what's recorded.
func Reset() {
	mu.Lock()
	defer mu.Unlock()
	stats = map[string]*stat{}
}
