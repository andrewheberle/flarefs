package work

import (
	"errors"
	"fmt"
	"os/signal"
	"slices"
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

// TestCopyChangeCutShort checks that a write or growth of an ordinary Copy
// that the disk cuts short, as a full one does, inside a block or between
// two, leaves the Copy its size from before, with every block whole, and
// that it can still be committed (#679, #680). The file size limit cuts it.
func TestCopyChangeCutShort(t *testing.T) {
	for _, c := range copyCutShorts() {
		t.Run(c.name, func(t *testing.T) {
			checkCutShort(t, copyCutModel(t), c, fileSizeLimit)
		})
	}
}

// fileSizeLimit is a limiter that lowers the file size limit. It waits for
// a sparse fill's background save first: go test logs each file opened, and
// the limit would fail its log's writes too.
func fileSizeLimit(t *testing.T, m *model, limit int64) func() {
	m.c.dir.flushes.Wait()
	return limitFileSize(t, limit)
}

// TestCopyExtendTornTail checks that a write that covers a torn last block
// whole, and makes it longer, replaces it, as it doesn't need what it held.
func TestCopyExtendTornTail(t *testing.T) {
	const size = 10*blockSize + 100
	b := randomBytes(size, 1)
	m := &model{t: t, c: cleanCopyFrom(t, b, chunkOf(t, b)), b: slices.Clone(b)}
	m.write(m.b[:1], 0)
	// Replacing the last block whole, at its length, isn't put back if
	// torn.
	restore := limitFileSize(t, slotAt(10)+50)
	_, err := m.c.WriteAt(t.Context(), fill(9, 100), 10*blockSize)
	restore()
	if err == nil {
		t.Fatal("the write went past the limit")
	}
	m.write(fill(7, 200), 10*blockSize)
	m.b = m.b[:10*blockSize+200]
	m.check()
	m.commit()
}
