package work

import (
	"bytes"
	"errors"
	"fmt"
	"io"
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

// slotAt is where block i's slot starts in a sealed file.
func slotAt(i int64) int64 { return int64(headerSize) + i*slotSize }

// cutShort is a write to a Copy, or with write nil a truncation that grows
// it, that a file size limit of limit bytes cuts short.
type cutShort struct {
	name     string
	write    []byte
	at       int64
	truncate int64
	limit    int64
}

// checkCutShort makes the change c to m's Copy, which must fail, then
// checks that the Copy is its size from before, that each block holds all
// its old or all its new content, and that a Commit takes what it reads.
func checkCutShort(t *testing.T, m *model, c cutShort) {
	t.Helper()
	old := slices.Clone(m.b)
	changed := slices.Clone(m.b)
	// Dirty first: saving the State, with the limit lowered, would log
	// to go test's log, whose writes the limit fails too.
	m.write(m.b[:1], 0)
	restore := limitFileSize(t, c.limit)
	var err error
	if c.write == nil {
		err = m.c.Truncate(t.Context(), c.truncate)
		changed = append(changed, make([]byte, c.truncate-int64(len(changed)))...)
	} else {
		_, err = m.c.WriteAt(t.Context(), c.write, c.at)
		if end := c.at + int64(len(c.write)); end > int64(len(changed)) {
			changed = append(changed, make([]byte, end-int64(len(changed)))...)
		}
		copy(changed[c.at:], c.write)
	}
	restore()
	if err == nil {
		t.Fatal("the change went past the limit")
	}
	if size, _, _ := m.c.Stat(); size != int64(len(old)) {
		t.Fatalf("the Copy is %d bytes after the failure, want %d as before", size, len(old))
	}
	got := make([]byte, len(old))
	if _, err := m.c.ReadAt(t.Context(), got, 0); err != nil && !errors.Is(err, io.EOF) {
		t.Fatalf("reading the Copy after the failure: %v", err)
	}
	for start := 0; start < len(old); start += blockSize {
		end := min(start+blockSize, len(old))
		if !bytes.Equal(got[start:end], old[start:end]) && !bytes.Equal(got[start:end], changed[start:end]) {
			t.Errorf("block %d holds neither its old content nor its new", start/blockSize)
		}
	}
	m.b = got
	m.commit()
	m.check()
}

// TestCopyChangeCutShort checks that a write or growth of an ordinary Copy
// that the disk cuts short, as a full one does, inside a block or between
// two, leaves the Copy its size from before, with every block whole, and
// that it can still be committed (#679, #680).
func TestCopyChangeCutShort(t *testing.T) {
	// Not a multiple of the block size, as a log's rarely is: block 10 is
	// the last, of 100 bytes.
	const size = 10*blockSize + 100
	end := storedSize(size)
	gap := int64(size + 5*blockSize + 7)
	for _, c := range []cutShort{
		{name: "adding, inside the last block", write: fill(9, 3*blockSize), at: size, limit: end + 50},
		{name: "adding, between two blocks", write: fill(9, 3*blockSize), at: size, limit: slotAt(12)},
		{name: "adding, inside a later block", write: fill(9, 3*blockSize), at: size, limit: slotAt(12) + 1000},
		{name: "overwriting part of a block, inside it", write: fill(9, 10), at: 100, limit: slotAt(0) + 1000},
		{name: "adding from inside the last block", write: fill(9, 3*blockSize), at: size - 50, limit: slotAt(11) + 10},
		{name: "past the end, inside the last block", write: fill(9, 2*blockSize), at: gap, limit: end + 50},
		{name: "past the end, inside the gap", write: fill(9, 2*blockSize), at: gap, limit: slotAt(13) + 500},
		{name: "past the end, between two blocks of the gap", write: fill(9, 2*blockSize), at: gap, limit: slotAt(13)},
		{name: "past the end, inside the write", write: fill(9, 2*blockSize), at: gap, limit: slotAt(16) + 10},
		{name: "past the end, in a later step of the gap", write: fill(9, 10), at: size + 3<<20, limit: storedSize(size + 2<<20 + 5000)},
		{name: "past the end, in the write after the gap's steps", write: fill(9, 10), at: size + 3<<20, limit: storedSize(size + 3<<20)},
		{name: "growing, inside the last block", truncate: size + 3<<20 + 77, limit: end + 50},
		{name: "growing, in a later step", truncate: size + 3<<20 + 77, limit: storedSize(size + 1<<20 + 3000)},
	} {
		t.Run(c.name, func(t *testing.T) {
			b := randomBytes(size, 1)
			m := &model{t: t, c: cleanCopyFrom(t, b, chunkOf(t, b)), b: slices.Clone(b)}
			checkCutShort(t, m, c)
		})
	}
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
