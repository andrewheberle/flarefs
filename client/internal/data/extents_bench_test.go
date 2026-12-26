package data

import (
	"fmt"
	"runtime"
	"testing"
)

// heapInUse returns the live heap's size, after a collection.
func heapInUse() int64 {
	runtime.GC()
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	return int64(m.HeapAlloc)
}

// BenchmarkExtentCacheMemory fills a cache with lists of a size past its
// limit, and reports the memory it then takes against its estimate: the
// heap in use for each byte estimated, which should be close to 1.
func BenchmarkExtentCacheMemory(b *testing.B) {
	tests := []struct {
		name    string
		files   int
		extents int
	}{
		{"small files", 1_000_000, 3},
		{"large files", 100, 20_480},
	}
	for _, tt := range tests {
		b.Run(tt.name, func(b *testing.B) {
			for b.Loop() {
				before := heapInUse()
				x := NewExtentCache(nil, nil)
				x.limit = 16 << 20
				for id := range uint64(tt.files) {
					x.Put(id+1, Content{Generation: 1, Size: int64(tt.extents), Extents: make([]Extent, tt.extents)})
				}
				used := heapInUse() - before
				est := x.estimate()
				if est > x.limit {
					b.Fatalf("estimated %d bytes, past the limit of %d", est, x.limit)
				}
				b.ReportMetric(float64(used), "heap-B")
				b.ReportMetric(float64(est), "estimate-B")
				b.ReportMetric(float64(used)/float64(est), "heap/estimate")
				runtime.KeepAlive(x)
			}
		})
	}
}

// BenchmarkExtentCacheHit reads a cached list, from caches of different
// sizes, full or not.
func BenchmarkExtentCacheHit(b *testing.B) {
	for _, files := range []int{1_000, 100_000} {
		for _, full := range []bool{false, true} {
			b.Run(fmt.Sprintf("files=%d/full=%v", files, full), func(b *testing.B) {
				x := NewExtentCache(nil, nil)
				if full {
					x.limit = listCost(1) * int64(files)
				}
				for id := range uint64(files) {
					x.Put(id+1, Content{Generation: 1, Size: 1, Extents: make([]Extent, 1)})
				}
				var id uint64
				for b.Loop() {
					id = id%uint64(files) + 1
					if _, err := x.Get(b.Context(), id); err != nil {
						b.Fatal(err)
					}
				}
			})
		}
	}
}
