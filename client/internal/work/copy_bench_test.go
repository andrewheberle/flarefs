package work

import (
	"fmt"
	"io"
	"testing"
)

// BenchmarkCopy writes a Working copy from start to end, reads it back,
// and rewrites part of it in place, in the sizes the file system adapters
// pass, as an application saving a document does.
func BenchmarkCopy(b *testing.B) {
	const size = 4 << 20
	for _, op := range []string{"write", "read", "overwrite"} {
		for _, piece := range []int{4 << 10, 64 << 10, 1000} {
			b.Run(fmt.Sprintf("%s/piece=%d", op, piece), func(b *testing.B) {
				d, err := OpenDir(b.TempDir())
				if err != nil {
					b.Fatal(err)
				}
				// Also built against a Dir without keys, to compare.
				if k, ok := any(d).(interface{ SetKey([]byte) error }); ok {
					if err := k.SetKey(make([]byte, 32)); err != nil {
						b.Fatal(err)
					}
				}
				b.Cleanup(d.Close)
				c := d.Acquire(1)
				if err := c.Fill(State{}, func(w io.Writer) error {
					_, err := w.Write(make([]byte, size))
					return err
				}); err != nil {
					b.Fatal(err)
				}
				p := make([]byte, piece)
				b.SetBytes(size)
				for b.Loop() {
					for off := int64(0); off+int64(piece) <= size; off += int64(piece) {
						switch op {
						case "write":
							_, err = c.WriteAt(b.Context(), p, off)
						case "read":
							_, err = c.ReadAt(b.Context(), p, off)
						case "overwrite":
							// Every fourth piece, as an edit in place.
							if off/int64(piece)%4 == 0 {
								_, err = c.WriteAt(b.Context(), p, off+100)
							}
						}
						if err != nil {
							b.Fatal(err)
						}
					}
				}
			})
		}
	}
}
