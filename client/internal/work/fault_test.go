package work

import (
	"bytes"
	"errors"
	"io"
	"slices"
	"testing"
)

// errFault is the error a diskFault fails a change with.
var errFault = errors.New("the disk failed, as the test asked")

// diskFault fails changes to a Copy's content file, as a full or failing
// disk does, through its sealedFile's fault. Writes and truncations are
// counted from 1.
type diskFault struct {
	// limit, if not 0, cuts a write short at it, and fails a growth past
	// it, as the file size limit does. size gives the file's size, to
	// tell a growth.
	limit int64
	size  func() int64
	// write and truncation, if not 0, fail that write or truncation
	// whole.
	write, truncation int
	// thenAll fails every change after the first that fails, so the
	// clean-up after it fails too.
	thenAll bool

	writes, truncations int
	failed              bool
}

// change is the sealedFile's fault.
func (d *diskFault) change(c fileChange) (int, error) {
	if c.truncate {
		d.truncations++
	} else {
		d.writes++
	}
	n, err := d.decide(c)
	if err != nil {
		d.failed = true
	}
	return n, err
}

func (d *diskFault) decide(c fileChange) (int, error) {
	switch {
	case d.thenAll && d.failed:
		return 0, errFault
	case c.truncate && d.truncation == d.truncations:
		return 0, errFault
	case c.truncate && d.limit > 0 && c.off > d.limit && c.off > d.size():
		return 0, errFault
	case c.truncate:
		return 0, nil
	case d.write == d.writes:
		return 0, errFault
	case d.limit > 0 && c.off+int64(c.n) > d.limit:
		return int(max(d.limit-c.off, 0)), errFault
	}
	return 0, nil
}

// injectFault has d fail the changes to m's Copy's content file until the
// returned func is called.
func injectFault(m *model, d *diskFault) func() {
	m.c.mu.Lock()
	defer m.c.mu.Unlock()
	f := m.c.content.f
	d.size = func() int64 {
		fi, err := f.Stat()
		if err != nil {
			return 0
		}
		return fi.Size()
	}
	m.c.content.fault = d.change
	return func() {
		m.c.mu.Lock()
		defer m.c.mu.Unlock()
		if m.c.content != nil {
			m.c.content.fault = nil
		}
	}
}

// faultLimit is a limiter that has a diskFault cut changes short.
func faultLimit(_ *testing.T, m *model, limit int64) func() {
	return injectFault(m, &diskFault{limit: limit})
}

// slotAt is where block i's slot starts in a sealed file.
func slotAt(i int64) int64 { return int64(headerSize) + i*slotSize }

// A limiter makes changes to m's Copy's content file past limit bytes
// fail, as a full disk does partway, until the returned func is called.
type limiter func(t *testing.T, m *model, limit int64) func()

// cutShort is a write to a Copy, or with write nil a truncation that grows
// it, that a limit of limit bytes cuts short.
type cutShort struct {
	name     string
	write    []byte
	at       int64
	truncate int64
	limit    int64
}

// checkCutShort makes the change c to m's Copy, with limit lowered to
// c.limit, which must fail, then checks that the Copy is its size from
// before, that each block holds all its old or all its new content, and
// that a Commit takes what it reads.
func checkCutShort(t *testing.T, m *model, c cutShort, limit limiter) {
	t.Helper()
	old := slices.Clone(m.b)
	changed := slices.Clone(m.b)
	// Dirty first: saving the State, with the file size limit lowered,
	// would log to go test's log, whose writes the limit fails too.
	m.write(m.b[:1], 0)
	restore := limit(t, m, c.limit)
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

// copyCutSize is the size of the ordinary Copy copyCutShorts change: not
// a multiple of the block size, as a log's rarely is. Block 10 is the
// last, of 100 bytes.
const copyCutSize = 10*blockSize + 100

// copyCutModel returns a model of a clean ordinary Copy of copyCutSize.
func copyCutModel(t *testing.T) *model {
	b := randomBytes(copyCutSize, 1)
	return &model{t: t, c: cleanCopyFrom(t, b, chunkOf(t, b)), b: slices.Clone(b)}
}

// copyCutShorts are the changes to an ordinary Copy of copyCutSize that
// tests cut short.
func copyCutShorts() []cutShort {
	const size = copyCutSize
	end := storedSize(size)
	gap := int64(size + 5*blockSize + 7)
	return []cutShort{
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
	}
}

// sparseCutSize is the size of the sparse Copy sparseCutShorts change.
// Block 512 is the last, of 100 bytes.
const sparseCutSize = 2<<20 + 100

// sparseCutShort is a change to a sparse Copy of sparseCutSize that a
// test cuts short.
type sparseCutShort struct {
	cutShort
	// tail writes the last block here first.
	tail bool
}

// sparseCutShorts are the changes to a sparse Copy of sparseCutSize that
// tests cut short.
func sparseCutShorts() []sparseCutShort {
	const size = sparseCutSize
	const k = 100 // a block never written here
	end := storedSize(size)
	gap := int64(size + 5*blockSize + 7)
	return []sparseCutShort{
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
	}
}

// checkSparseCutShort makes the change c to a sparse Copy of
// sparseCutSize, as checkCutShort does, and checks that a write to blocks
// never written read them from the base.
func checkSparseCutShort(t *testing.T, c sparseCutShort, limit limiter) {
	t.Helper()
	m := sparseModel(t, randomBytes(sparseCutSize, 1))
	if c.tail {
		m.write(fill(8, 10), sparseCutSize-50)
	}
	read := m.store.read.Load()
	checkCutShort(t, m, c.cutShort, limit)
	if c.write != nil && c.at < sparseCutSize && m.store.read.Load() == read {
		t.Error("nothing was read from the base")
	}
}

// TestCopyChangeFails checks what TestCopyChangeCutShort does, on every
// system, with the disk failing through the content file's fault rather
// than the file size limit.
func TestCopyChangeFails(t *testing.T) {
	for _, c := range copyCutShorts() {
		t.Run(c.name, func(t *testing.T) {
			checkCutShort(t, copyCutModel(t), c, faultLimit)
		})
	}
}

// TestSparseChangeFails checks what TestSparseChangeCutShort does, on
// every system, with the disk failing through the content file's fault.
func TestSparseChangeFails(t *testing.T) {
	for _, c := range sparseCutShorts() {
		t.Run(c.name, func(t *testing.T) {
			checkSparseCutShort(t, c, faultLimit)
		})
	}
}
