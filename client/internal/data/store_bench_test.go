package data

import (
	"crypto/sha256"
	"fmt"
	"testing"
)

// BenchmarkStoreReadAt reads a cached chunk from start to end, in the
// sizes the file system adapters ask for, starting from each state a chunk
// can be in.
func BenchmarkStoreReadAt(b *testing.B) {
	// from says where each pass finds the chunk.
	froms := []string{
		"memory",    // opened lately
		"file",      // checked this run, but not read lately
		"unchecked", // cached before a restart
		"fetch",     // not cached
	}
	for _, size := range []int{256 << 10, 1 << 20} {
		for _, read := range []int{4 << 10, 128 << 10} {
			for _, from := range froms {
				b.Run(fmt.Sprintf("chunk=%dKiB/read=%dKiB/from=%s", size>>10, read>>10, from), func(b *testing.B) {
					data := pattern(size)
					s := benchStore(b, newFakeFetcher(data))
					e := Extent{Hash: sha256.Sum256(data), Length: uint32(size)}
					name := s.keys.Load().name(e.Hash)
					p := make([]byte, read)
					if _, err := s.ReadAt(b.Context(), e, p, 0); err != nil {
						b.Fatal(err)
					}
					b.SetBytes(int64(size))
					for b.Loop() {
						s.mu.Lock()
						switch from {
						case "file":
							s.forgetOpened(name)
						case "unchecked":
							s.forgetOpened(name)
							s.byName[name].Value.(*chunk).verified = false
						case "fetch":
							s.remove(s.byName[name])
						}
						s.mu.Unlock()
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
	s, err := OpenStore(b.Context(), b.TempDir(), 64<<20, f, nil)
	if err != nil {
		b.Fatal(err)
	}
	if err := s.SetKey(testKey); err != nil {
		b.Fatal(err)
	}
	b.Cleanup(s.background.Wait)
	return s
}
