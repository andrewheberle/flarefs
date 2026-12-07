package data

import (
	"crypto/sha256"
	"fmt"
	"testing"
)

// BenchmarkStoreReadAt reads a cached chunk from start to end, in the
// sizes the file system adapters ask for. Cold reads open the chunk from
// its file first, as a chunk not read lately would be.
func BenchmarkStoreReadAt(b *testing.B) {
	for _, size := range []int{256 << 10, 1 << 20} {
		for _, read := range []int{4 << 10, 128 << 10} {
			for _, cold := range []bool{false, true} {
				b.Run(fmt.Sprintf("chunk=%dKiB/read=%dKiB/cold=%v", size>>10, read>>10, cold), func(b *testing.B) {
					chunk := pattern(size)
					s := benchStore(b, newFakeFetcher(chunk))
					e := Extent{Hash: sha256.Sum256(chunk), Length: uint32(size)}
					p := make([]byte, read)
					if _, err := s.ReadAt(b.Context(), e, p, 0); err != nil {
						b.Fatal(err)
					}
					b.SetBytes(int64(size))
					for b.Loop() {
						if cold {
							// As a chunk not read lately: from its file.
							s.mu.Lock()
							s.forgetOpened(s.keys.Load().name(e.Hash))
							s.mu.Unlock()
						}
						for off := 0; off < size; off += read {
							if _, err := s.ReadAt(b.Context(), e, p, int64(off)); err != nil {
								b.Fatal(err)
							}
						}
					}
				})
			}
		}
	}
}

func benchStore(b *testing.B, f Fetcher) *Store {
	b.Helper()
	s, err := OpenStore(b.TempDir(), 64<<20, f, nil)
	if err != nil {
		b.Fatal(err)
	}
	if err := s.SetKey(testKey); err != nil {
		b.Fatal(err)
	}
	b.Cleanup(s.background.Wait)
	return s
}
