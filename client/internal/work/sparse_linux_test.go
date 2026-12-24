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
// be committed (#679, #680).
func TestSparseChangeCutShort(t *testing.T) {
	// Block 512 is the last, of 100 bytes.
	const size = 2<<20 + 100
	const k = 100 // a block never written here
	end := storedSize(size)
	gap := int64(size + 5*blockSize + 7)
	for _, c := range []struct {
		cutShort
		// tail writes the last block here first.
		tail bool
	}{
		{cutShort: cutShort{name: "first write to blocks, inside one", write: randomBytes(3*blockSize, 2), at: k * blockSize, limit: slotAt(k+1) + 2048}},
		{cutShort: cutShort{name: "first write to blocks, between two", write: randomBytes(3*blockSize, 2), at: k * blockSize, limit: slotAt(k + 1)}},
		{cutShort: cutShort{name: "first write to blocks, inside the first", write: randomBytes(3*blockSize, 2), at: k * blockSize, limit: slotAt(k) + 10}},
		{cutShort: cutShort{name: "first write to blocks partly covered, inside the first", write: randomBytes(2*blockSize, 2), at: k*blockSize + 100, limit: slotAt(k) + 1000}},
		{cutShort: cutShort{name: "first write to blocks partly covered, inside the last", write: randomBytes(2*blockSize, 2), at: k*blockSize + 100, limit: slotAt(k+2) + 50}},
		{cutShort: cutShort{name: "adding to a last block never written, inside it", write: fill(9, 3*blockSize), at: size, limit: slotAt(512) + 50}},
		{cutShort: cutShort{name: "adding to a last block never written, inside a later block", write: fill(9, 3*blockSize), at: size, limit: slotAt(514) + 10}},
		{cutShort: cutShort{name: "adding to a last block written, inside it", write: fill(9, 3*blockSize), at: size, limit: end + 50}, tail: true},
		{cutShort: cutShort{name: "adding to a last block written, between two blocks", write: fill(9, 3*blockSize), at: size, limit: slotAt(514)}, tail: true},
		{cutShort: cutShort{name: "adding to a last block written, inside a later block", write: fill(9, 3*blockSize), at: size, limit: slotAt(514) + 10}, tail: true},
		{cutShort: cutShort{name: "past the end, sealing the last block", write: fill(9, 2*blockSize), at: gap, limit: end + 50}, tail: true},
		{cutShort: cutShort{name: "past the end, growing", write: fill(9, 2*blockSize), at: gap, limit: slotAt(514)}, tail: true},
		{cutShort: cutShort{name: "past the end, in the write after the gap's steps", write: fill(9, 2*blockSize), at: gap, limit: storedSize(gap) + 100}, tail: true},
		{cutShort: cutShort{name: "past the end of a last block never written, in the write", write: fill(9, 2*blockSize), at: gap, limit: storedSize(gap) + 100}},
		{cutShort: cutShort{name: "growing, sealing the last block", truncate: size + 3<<20 + 77, limit: end + 50}, tail: true},
		{cutShort: cutShort{name: "growing, after sealing the last block", truncate: size + 3<<20 + 77, limit: end + 5000}, tail: true},
		{cutShort: cutShort{name: "growing from a last block never written", truncate: size + 3<<20 + 77, limit: end + 5000}},
	} {
		t.Run(c.name, func(t *testing.T) {
			m := sparseModel(t, randomBytes(size, 1))
			if c.tail {
				m.write(fill(8, 10), size-50)
			}
			read := m.store.read.Load()
			checkCutShort(t, m, c.cutShort)
			if c.write != nil && c.at < size && m.store.read.Load() == read {
				t.Error("nothing was read from the base")
			}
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
	checkCutShort(t, m, cutShort{write: randomBytes(3*blockSize, 3), at: k * blockSize, limit: slotAt(k) + 10})
}
