package work

import (
	"bytes"
	"context"
	"io"
	"syscall"
	"testing"
)

// TestFillSparseUsesNoDisk checks a sparse fill's content file is holes,
// using no disk for the content, nor does growing it.
func TestFillSparseUsesNoDisk(t *testing.T) {
	m := sparseModel(t, randomBytes(64<<20, 1))
	m.truncate(128 << 20)
	var st syscall.Stat_t
	if err := syscall.Stat(m.c.dir.contentPath("1"), &st); err != nil {
		t.Fatal(err)
	}
	if used := st.Blocks * 512; used > 64<<10 {
		t.Errorf("the Working copy of 128 MiB uses %d bytes of disk", used)
	}
}

// limitFileSize makes writes past limit bytes into any file fail, as a
// full disk does partway, until the returned func is called. Go ignores
// the SIGXFSZ the kernel sends, so the write fails with EFBIG.
func limitFileSize(t *testing.T, limit int64) func() {
	t.Helper()
	var old syscall.Rlimit
	if err := syscall.Getrlimit(syscall.RLIMIT_FSIZE, &old); err != nil {
		t.Fatal(err)
	}
	lower := old
	lower.Cur = uint64(limit)
	if err := syscall.Setrlimit(syscall.RLIMIT_FSIZE, &lower); err != nil {
		t.Skipf("can't limit the file size: %v", err)
	}
	return func() {
		if err := syscall.Setrlimit(syscall.RLIMIT_FSIZE, &old); err != nil {
			t.Fatal(err)
		}
	}
}

// TestSparseTruncateTailFails checks a sparse Copy whose truncation cut the
// file but couldn't write the block it cut short reads zeros from the cut
// on when it grows again, not what the truncation removed.
func TestSparseTruncateTailFails(t *testing.T) {
	const size = 8<<20 + 100
	m := sparseModel(t, randomBytes(size, 1))
	const kept = 5 << 20
	restore := limitFileSize(t, storedSize(kept))
	err := m.c.Truncate(t.Context(), kept+77)
	restore()
	if err == nil {
		t.Fatal("the truncation wrote the block it cut short past the limit")
	}
	if got, _, _ := m.c.Stat(); got != kept {
		t.Fatalf("the Copy is %d bytes after the failed truncation, want %d", got, kept)
	}
	m.b = m.b[:kept]
	m.truncate(size)
	m.check()
}

// TestSparseFailedWriteReachesSnapshot checks blocks a failed write changed
// on disk, partway, aren't taken from the base by a Commit's snapshot: it
// commits what the Copy reads, or nothing.
func TestSparseFailedWriteReachesSnapshot(t *testing.T) {
	const size = 2 << 20
	m := sparseModel(t, randomBytes(size, 1))
	const k = 100 // the block written first
	// Dirty first, as checkCutShort does.
	m.write(m.b[:1], 0)
	m.c.dir.flushes.Wait()
	restore := limitFileSize(t, headerSize+k*slotSize+slotSize+2048)
	_, err := m.c.WriteAt(t.Context(), randomBytes(3*blockSize, 2), k*blockSize)
	restore()
	if err == nil {
		t.Fatal("the write went past the limit")
	}
	live := make([]byte, blockSize)
	if _, err := m.c.ReadAt(t.Context(), live, k*blockSize); err != nil {
		t.Fatalf("reading the block written whole: %v", err)
	}
	if bytes.Equal(live, m.b[k*blockSize:(k+1)*blockSize]) {
		t.Fatal("the failed write left the block as it was: nothing to check")
	}
	err = m.c.Commit(t.Context(), nil, func(content io.ReaderAt, size int64, pieces []Piece, st State) (uint64, error) {
		got := make([]byte, blockSize)
		if _, err := content.ReadAt(got, k*blockSize); err != nil {
			return 0, err
		}
		if !bytes.Equal(got, live) {
			t.Error("the snapshot reads the block from the base, not as the Copy does")
		}
		return st.Generation + 1, nil
	})
	t.Logf("the Commit: %v", err)
}

// TestSparseChangeCutShort checks that a write or growth of a sparse Copy
// that the disk cuts short, inside a block or between two, leaves the Copy
// its size from before, with every block whole, a block never written here
// that the failure tore reading from the base again, and that it can still
// be committed (#679, #680). The file size limit cuts it.
func TestSparseChangeCutShort(t *testing.T) {
	for _, c := range sparseCutShorts() {
		t.Run(c.name, func(t *testing.T) {
			checkSparseCutShort(t, c, fileSizeLimit)
		})
	}
}

// TestSparseCutShortAfterCancel checks that a write to blocks never written
// here, cancelled before it changed the file, doesn't leave them taken for
// written, so a later write to them cut short makes them holes again.
func TestSparseCutShortAfterCancel(t *testing.T) {
	const size = 2 << 20
	const k = 100
	m := sparseModel(t, randomBytes(size, 1))
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := m.c.WriteAt(cancelled, randomBytes(3*blockSize, 2), k*blockSize); err == nil {
		t.Fatal("the write went ahead with a cancelled context")
	}
	checkCutShort(t, m, cutShort{write: randomBytes(3*blockSize, 3), at: k * blockSize, limit: slotAt(k) + 10}, fileSizeLimit)
}
