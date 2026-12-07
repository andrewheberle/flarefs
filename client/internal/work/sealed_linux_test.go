package work

import (
	"errors"
	"fmt"
	"os/signal"
	"syscall"
	"testing"
)

// TestSealedFileWriteCutShort checks that a write the disk cuts short, as
// a full one does, leaves the file as it was before the write, so it can
// still be written, read and snapshotted. The file size limit cuts it, at
// a set number of bytes into a block's slot.
func TestSealedFileWriteCutShort(t *testing.T) {
	signal.Ignore(syscall.SIGXFSZ)
	t.Cleanup(func() { signal.Reset(syscall.SIGXFSZ) })
	for _, into := range []int64{10, 1000} {
		t.Run(fmt.Sprintf("%d bytes into the slot", into), func(t *testing.T) {
			k := testKeys(t)
			s := newSealedFile(t, k)
			want := fill(1, 2*blockSize)
			if _, err := s.WriteAt(want, 0); err != nil {
				t.Fatal(err)
			}
			var old syscall.Rlimit
			if err := syscall.Getrlimit(syscall.RLIMIT_FSIZE, &old); err != nil {
				t.Fatal(err)
			}
			// Room for one more whole block, then part of the next.
			limit := old
			limit.Cur = uint64(storedSize(3*blockSize) + into)
			if err := syscall.Setrlimit(syscall.RLIMIT_FSIZE, &limit); err != nil {
				t.Skipf("can't set the file size limit: %v", err)
			}
			n, err := s.WriteAt(fill(2, 2*blockSize), 2*blockSize)
			if err := syscall.Setrlimit(syscall.RLIMIT_FSIZE, &old); err != nil {
				t.Fatal(err)
			}
			if err == nil || !errors.Is(err, syscall.EFBIG) {
				t.Fatalf("WriteAt past the limit = %d, %v; want EFBIG", n, err)
			}
			if n != 0 {
				t.Errorf("WriteAt past the limit = %d; want 0, as nothing it wrote was kept", n)
			}
			// What was there is still whole, and can be written again.
			want[0] = 3
			if _, err := s.WriteAt([]byte{3}, 0); err != nil {
				t.Fatal(err)
			}
			checkContent(t, k, s, want)
		})
	}
}
