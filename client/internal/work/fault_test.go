package work

import (
	"bytes"
	"errors"
	"io"
	"os"
	"slices"
	"testing"
	"time"
)

// errFault is the error a diskFault fails a change with.
var errFault = errors.New("the disk failed, as the test asked")

// errReplyLost is the error of a Commit whose reply a test loses.
var errReplyLost = errors.New("the reply was lost, as the test asked")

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
	// noCuts fails every truncation, but no write for it, so the clean-up
	// after a write that fails puts back the blocks it can, and can't cut
	// the file back.
	noCuts bool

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
	case d.noCuts && c.truncate:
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

// apply makes the change c to m's Copy, and returns what the Copy would
// hold if it succeeded, and its error.
func (c cutShort) apply(m *model) ([]byte, error) {
	changed := slices.Clone(m.b)
	if c.write == nil {
		err := m.c.Truncate(m.t.Context(), c.truncate)
		return append(changed, make([]byte, c.truncate-int64(len(changed)))...), err
	}
	_, err := m.c.WriteAt(m.t.Context(), c.write, c.at)
	if end := c.at + int64(len(c.write)); end > int64(len(changed)) {
		changed = append(changed, make([]byte, end-int64(len(changed)))...)
	}
	copy(changed[c.at:], c.write)
	return changed, err
}

// writeAndCommit checks that m's Copy, after a change that failed, can be
// committed as it is, whatever the failure left in the content file, then
// written, across its last block and past its end, and committed
// again.
func writeAndCommit(m *model) {
	m.t.Helper()
	m.commit()
	m.write(fill(6, 2*blockSize), max(int64(len(m.b))-100, 0))
	m.check()
	m.commit()
	m.check()
}

// checkCutShort makes the change c to m's Copy, with limit lowered to
// c.limit, which must fail, then checks that the Copy is its size from
// before, that each block holds all its old or all its new content, and
// that it can be written and committed.
func checkCutShort(t *testing.T, m *model, c cutShort, limit limiter) {
	t.Helper()
	old := slices.Clone(m.b)
	// Dirty first: saving the State, with the file size limit lowered,
	// would log to go test's log, whose writes the limit fails too.
	m.write(m.b[:1], 0)
	restore := limit(t, m, c.limit)
	changed, err := c.apply(m)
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
	m.check()
	writeAndCommit(m)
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

// cleanupFails is a change to a Copy that the disk cuts short at limit,
// after which every change fails, so the clean-up after it does too. size
// is what the Copy holds after, its whole blocks within the file as the
// failure left it, and torn the blocks within size that the failure tore.
type cleanupFails struct {
	cutShort
	size int64
	torn []int64
}

// checkCleanupFails makes the change c to m's Copy, which must fail, with
// the clean-up after it failing too. It checks that the Copy is c.size,
// that the blocks in c.torn don't open, and that each other block holds
// all its old or all its new content. Then it writes the torn blocks
// again, whole, and checks that the Copy can be written and committed.
func checkCleanupFails(t *testing.T, m *model, c cleanupFails) {
	t.Helper()
	old := slices.Clone(m.b)
	m.write(m.b[:1], 0)
	restore := injectFault(m, &diskFault{limit: c.limit, thenAll: true})
	changed, err := c.apply(m)
	restore()
	if !errors.Is(err, errFault) {
		t.Fatalf("the change failed with %v, want the disk's error", err)
	}
	if size, _, _ := m.c.Stat(); size != c.size {
		t.Fatalf("the Copy is %d bytes after the failure, want %d", size, c.size)
	}
	got := make([]byte, c.size)
	for start := int64(0); start < c.size; start += blockSize {
		i, end := start/blockSize, min(start+blockSize, c.size)
		_, err := m.c.ReadAt(t.Context(), got[start:end], start)
		if err != nil && !errors.Is(err, io.EOF) {
			if !slices.Contains(c.torn, i) || !errors.Is(err, errUnsealed) {
				t.Fatalf("reading block %d: %v", i, err)
			}
			continue
		}
		switch {
		case slices.Contains(c.torn, i):
			t.Errorf("block %d opens, though torn", i)
		case end <= int64(len(old)) && bytes.Equal(got[start:end], old[start:end]):
		case end <= int64(len(changed)) && bytes.Equal(got[start:end], changed[start:end]):
		default:
			t.Errorf("block %d holds neither its old content nor its new", i)
		}
	}
	m.b = got
	for _, i := range c.torn {
		m.write(fill(7, int(min(blockSize, c.size-i*blockSize))), i*blockSize)
	}
	m.check()
	writeAndCommit(m)
}

// TestCopyCleanupFails checks an ordinary Copy whose change the disk cut
// short, and that it then can't put back or cut back, takes its size from
// the file, if its old last block was written again longer, and is committed
// once the blocks it tore within its old size are written again. A last
// block torn past its old size is left out, at whatever size it was torn.
func TestCopyCleanupFails(t *testing.T) {
	const size = copyCutSize
	for _, c := range []cleanupFails{
		// Blocks 10 and 11 written whole, and 12 torn 1000 bytes into its
		// slot: a size a last block can have, but it doesn't open.
		{cutShort: cutShort{name: "adding", write: fill(9, 3*blockSize), at: size, limit: slotAt(12) + 1000}, size: 12 * blockSize},
		// Block 12 torn 10 bytes into its slot: too few for a block.
		// The file keeps the 10 bytes past the Copy's size, which no
		// snapshot may copy.
		{cutShort: cutShort{name: "adding, torn too short for a block", write: fill(9, 3*blockSize), at: size, limit: slotAt(12) + 10}, size: 12 * blockSize},
		// Blocks 10 and 11 written whole, and cut short between 11 and 12.
		{cutShort: cutShort{name: "adding, between two blocks", write: fill(9, 3*blockSize), at: size, limit: slotAt(12)}, size: 12 * blockSize},
		// The gap's zeros, written from block 10, torn 500 bytes into
		// block 13's slot.
		{cutShort: cutShort{name: "past the end, inside the gap", write: fill(9, 2*blockSize), at: size + 5*blockSize + 7, limit: slotAt(13) + 500}, size: 13 * blockSize},
		{cutShort: cutShort{name: "overwriting part of a block", write: fill(9, 10), at: 100, limit: slotAt(0) + 1000}, size: size, torn: []int64{0}},
		// The second step of zeros is torn in block 266, at a size a last
		// block can have.
		{cutShort: cutShort{name: "growing", truncate: size + 3<<20 + 77, limit: storedSize(size + 1<<20 + 3000)}, size: 266 * blockSize},
	} {
		t.Run(c.name, func(t *testing.T) {
			checkCleanupFails(t, copyCutModel(t), c)
		})
	}
}

// TestSparseCleanupFails checks what TestCopyCleanupFails does, for a
// sparse Copy: a block never written here that the failure tore can't be
// made a hole again.
func TestSparseCleanupFails(t *testing.T) {
	const size = sparseCutSize
	const k = 100
	for _, c := range []struct {
		cleanupFails
		tail bool
	}{
		{cleanupFails: cleanupFails{cutShort: cutShort{name: "first write to blocks", write: randomBytes(3*blockSize, 2), at: k * blockSize, limit: slotAt(k+1) + 2048}, size: size, torn: []int64{k + 1}}},
		// Block k written whole, and k+1 and k+2 holes still.
		{cleanupFails: cleanupFails{cutShort: cutShort{name: "first write to blocks, between two", write: randomBytes(3*blockSize, 2), at: k * blockSize, limit: slotAt(k + 1)}, size: size}},
		// The last block sealed again, whole, and the growth past it
		// failing.
		{cleanupFails: cleanupFails{cutShort: cutShort{name: "past the end", write: fill(9, 2*blockSize), at: size + 5*blockSize + 7, limit: slotAt(514)}, size: 513 * blockSize}, tail: true},
		{cleanupFails: cleanupFails{cutShort: cutShort{name: "first write to a block partly covered", write: randomBytes(10, 2), at: k*blockSize + 100, limit: slotAt(k) + 1000}, size: size, torn: []int64{k}}},
		// Blocks 512 and 513 written whole, and 514 torn, past the end. Its
		// 10 bytes stay in the file until it next grows.
		{cleanupFails: cleanupFails{cutShort: cutShort{name: "adding to a last block written", write: fill(9, 3*blockSize), at: size, limit: slotAt(514) + 10}, size: 514 * blockSize}, tail: true},
		{cleanupFails: cleanupFails{cutShort: cutShort{name: "growing", truncate: size + 3<<20 + 77, limit: storedSize(size) + 5000}, size: size}},
	} {
		t.Run(c.name, func(t *testing.T) {
			m := sparseModel(t, randomBytes(size, 1))
			if c.tail {
				m.write(fill(8, 10), size-50)
			}
			checkCleanupFails(t, m, c.cleanupFails)
		})
	}
}

// faultSize is the size of the Copies the truncation and State tests change.
const faultSize = 8<<20 + 100

// A faultKind is a kind of Copy faultModels makes.
type faultKind int

const (
	ordinaryCopy faultKind = iota
	sparseCopy
	// sparseTailCopy is a sparse Copy whose last block was written here.
	sparseTailCopy
)

// faultModel makes a Copy of a faultKind.
type faultModel struct {
	kind faultKind
	name string
	new  func(t *testing.T) *model
}

// faultModels are the Copies the notCutBack, truncation and State tests
// change, of size bytes.
func faultModels(size int) []faultModel {
	return []faultModel{
		{ordinaryCopy, "ordinary", func(t *testing.T) *model {
			b := randomBytes(size, 1)
			return &model{t: t, c: cleanCopyFrom(t, b, chunkOf(t, b)), b: slices.Clone(b)}
		}},
		{sparseCopy, "sparse", func(t *testing.T) *model { return sparseModel(t, randomBytes(size, 1)) }},
		{sparseTailCopy, "sparse, last block written", func(t *testing.T) *model {
			m := sparseModel(t, randomBytes(size, 1))
			m.write(fill(8, 10), int64(size)-50)
			return m
		}},
	}
}

// notCutBackSize is the size of the Copies the notCutBack tests change,
// whose last block is of 100 bytes.
const notCutBackSize = 64*blockSize + 100

// notCutBack is an append to a Copy of notCutBackSize that the disk tears, and
// whose file then can't be cut back.
type notCutBack struct {
	name string
	// into is how far into the second block past the old last one the
	// write is torn.
	into int64
	// onlyCut says only the cut fails, and not the rest of the clean-up.
	onlyCut bool
}

// notCutBacks are the ways it goes: all the clean-up failing, with the
// torn part too short for a block, or as long as a last block can be, and
// only the cut failing.
func notCutBacks() []notCutBack {
	return []notCutBack{
		{"torn too short for a block", 10, false},
		{"torn at a size a block can have", 1000, false},
		{"only the cut failing", 1000, true},
	}
}

// make makes one of mc's Copies and the append to it, which must fail, and
// checks what the Copy holds after: what it held, and if its old last block
// couldn't be put back, the blocks the append wrote whole.
func (c notCutBack) make(t *testing.T, mc faultModel) *model {
	t.Helper()
	m := mc.new(t)
	const last = notCutBackSize / blockSize
	// Changes not yet committed, which the failure must not lose. A sparse
	// Copy's last block stays one never written here.
	m.write(fill(4, 20), 100)
	if mc.kind != sparseCopy {
		m.write(fill(4, 20), notCutBackSize-20)
	}
	restore := injectFault(m, &diskFault{limit: slotAt(last+2) + c.into, thenAll: !c.onlyCut, noCuts: c.onlyCut})
	_, err := m.c.WriteAt(t.Context(), fill(9, 3*blockSize), notCutBackSize)
	restore()
	if !errors.Is(err, errFault) {
		t.Fatalf("the write failed with %v, want the disk's error", err)
	}
	if !c.onlyCut {
		m.b = append(m.b, fill(9, (last+2)*blockSize-notCutBackSize)...)
	}
	m.check()
	return m
}

// TestNotCutBack checks a Copy whose file couldn't be cut back after an
// append the disk tore: it can be committed as it is, and written, grown and
// made shorter, before a Commit or after one, with a grown part reading as
// zeros.
func TestNotCutBack(t *testing.T) {
	for _, c := range notCutBacks() {
		for _, mc := range faultModels(notCutBackSize) {
			for _, next := range []struct {
				name string
				do   func(m *model)
			}{
				{"adding", func(m *model) { m.write(fill(5, 100), int64(len(m.b))) }},
				{"writing past the end", func(m *model) { m.write(fill(5, 100), int64(len(m.b))+2*blockSize+50) }},
				{"growing inside a block", func(m *model) { m.truncate(int64(len(m.b)) + 50) }},
				{"growing", func(m *model) { m.truncate(int64(len(m.b)) + 5*blockSize + 77) }},
				{"shrinking", func(m *model) { m.truncate(int64(len(m.b)) - 50) }},
				{"shrinking, then growing", func(m *model) {
					size := int64(len(m.b))
					m.truncate(size - 2*blockSize)
					m.truncate(size + 3*blockSize)
				}},
				{"writing inside", func(m *model) { m.write(fill(5, 100), int64(len(m.b))-100) }},
			} {
				for _, committed := range []bool{false, true} {
					name := next.name
					if committed {
						name += " after a Commit"
					}
					t.Run(c.name+"/"+mc.name+"/"+name, func(t *testing.T) {
						m := c.make(t, mc)
						if committed {
							m.commit()
							m.check()
						}
						next.do(m)
						m.check()
						m.commit()
						writeAndCommit(m)
					})
				}
			}
		}
	}
}

// TestNotCutBackAgain checks a Copy whose file couldn't be cut back, and
// can't be before it next grows either: the write or growth fails, and
// changes nothing. A write within the Copy's size doesn't need the cut, nor
// does a Commit.
func TestNotCutBackAgain(t *testing.T) {
	for _, c := range notCutBacks() {
		for _, mc := range faultModels(notCutBackSize) {
			t.Run(c.name+"/"+mc.name, func(t *testing.T) {
				m := c.make(t, mc)
				size := int64(len(m.b))
				for _, grow := range []struct {
					name string
					do   func() error
				}{
					{"adding", func() error { _, err := m.c.WriteAt(t.Context(), fill(5, 100), size); return err }},
					{"writing past the end", func() error { _, err := m.c.WriteAt(t.Context(), fill(5, 100), size+3*blockSize); return err }},
					{"writing across the end", func() error { _, err := m.c.WriteAt(t.Context(), fill(5, 100), size-50); return err }},
					{"growing", func() error { return m.c.Truncate(t.Context(), size+3*blockSize) }},
				} {
					restore := injectFault(m, &diskFault{truncation: 1})
					err := grow.do()
					restore()
					if !errors.Is(err, errFault) {
						t.Fatalf("%s failed with %v, want the disk's error", grow.name, err)
					}
					m.check()
				}
				restore := injectFault(m, &diskFault{truncation: 1})
				m.write(fill(5, 10), size-10)
				restore()
				restore = injectFault(m, &diskFault{truncation: 1})
				m.commit()
				restore()
				m.check()
				writeAndCommit(m)
			})
		}
	}
}

// TestNotCutBackThenTorn checks a write within the size of a Copy whose
// file couldn't be cut back, that tears its last block and can't be cleaned
// up either, doesn't take what's left past the Copy's end for content.
func TestNotCutBackThenTorn(t *testing.T) {
	for _, mc := range faultModels(notCutBackSize) {
		t.Run(mc.name, func(t *testing.T) {
			const last = notCutBackSize / blockSize
			m := notCutBack{into: 1000, onlyCut: true}.make(t, mc)
			restore := injectFault(m, &diskFault{limit: slotAt(last) + 50, noCuts: true})
			_, err := m.c.WriteAt(t.Context(), fill(6, notCutBackSize-last*blockSize), last*blockSize)
			restore()
			if !errors.Is(err, errFault) {
				t.Fatalf("the write failed with %v, want the disk's error", err)
			}
			if size, _, _ := m.c.Stat(); size != notCutBackSize {
				t.Fatalf("the Copy is %d bytes after the failure, want %d as before", size, notCutBackSize)
			}
			// Written again whole, as its old content isn't known.
			m.write(fill(7, notCutBackSize-last*blockSize), last*blockSize)
			m.check()
			writeAndCommit(m)
		})
	}
}

// TestNotCutBackThenStopped checks a Copy whose file couldn't be cut back,
// is recovered as it was if the client stops after a write or a Commit that
// came once the disk worked again: what was left past its end is gone.
func TestNotCutBackThenStopped(t *testing.T) {
	for _, c := range notCutBacks() {
		for _, mc := range faultModels(notCutBackSize) {
			for _, stop := range []struct {
				name string
				do   func(m *model)
			}{
				{"after a write", func(m *model) { m.write(fill(5, 10), 0) }},
				{"before a Commit's reply", func(m *model) {
					if err := m.c.Commit(m.t.Context(), nil, func(io.ReaderAt, int64, []Piece, State) (uint64, error) {
						return 0, errReplyLost
					}); !errors.Is(err, errReplyLost) {
						m.t.Fatalf("the Commit failed with %v, want its reply lost", err)
					}
				}},
				{"after a Commit and a write", func(m *model) {
					m.commit()
					m.write(fill(5, 10), 0)
				}},
				{"after a Commit and a write, with cuts failing again", func(m *model) {
					m.commit()
					defer injectFault(m, &diskFault{noCuts: true})()
					m.write(fill(5, 10), 0)
				}},
			} {
				t.Run(c.name+"/"+mc.name+"/"+stop.name, func(t *testing.T) {
					m := c.make(t, mc)
					stop.do(m)
					m.c.dir.Close()
					d, err := openKeyed(m.c.dir.root)
					if err != nil {
						t.Fatal(err)
					}
					t.Cleanup(d.Close)
					if m.store != nil {
						d.SetSources(m.store.sources, nil)
					}
					l, err := d.OpenLeftover(t.Context(), State{ID: 1})
					if err != nil {
						t.Fatal(err)
					}
					defer func() { _ = l.Close() }()
					got := make([]byte, l.Size())
					if _, err := l.ReadAt(got, 0); err != nil && !errors.Is(err, io.EOF) {
						t.Fatal(err)
					}
					if l.Lost() != 0 || !bytes.Equal(got, m.b) {
						t.Errorf("recovered %d bytes, with %d blocks lost, want the Copy's %d and none", len(got), l.Lost(), len(m.b))
					}
				})
			}
		}
	}
}

// waitForClock waits longer than the clock's resolution, on every
// platform, so a time taken after differs from one taken before.
func waitForClock() { time.Sleep(20 * time.Millisecond) }

// writtenTime returns the written time View gives m's Copy.
func writtenTime(m *model) time.Time {
	v, _ := m.c.View()
	return v.Written
}

// TestTruncateFails checks a truncation the disk fails, shrinking or
// growing, leaves the Copy as it was, though the written time moves, as
// the file may have changed, and that it can still be written and
// committed.
func TestTruncateFails(t *testing.T) {
	const size = faultSize
	all := []faultKind{ordinaryCopy, sparseCopy, sparseTailCopy}
	for _, c := range []struct {
		name  string
		to    int64
		fault diskFault
		// on are the kinds of Copy the truncation fails for.
		on []faultKind
	}{
		{"shrinking, inside a block", 5<<20 + 77, diskFault{truncation: 1}, all},
		{"shrinking, between two blocks", 5 << 20, diskFault{truncation: 1}, all},
		// An ordinary Copy grows by writing zeros, a megabyte at a time,
		// and a sparse one by truncating, after sealing again a last
		// block written.
		{"growing, the first write", size + 3<<20 + 77, diskFault{write: 1}, []faultKind{ordinaryCopy, sparseTailCopy}},
		{"growing, a later write", size + 3<<20 + 77, diskFault{write: 2}, []faultKind{ordinaryCopy}},
		{"growing, the truncation", size + 3<<20 + 77, diskFault{truncation: 1}, []faultKind{sparseCopy, sparseTailCopy}},
	} {
		for _, mc := range faultModels(faultSize) {
			if !slices.Contains(c.on, mc.kind) {
				continue
			}
			t.Run(c.name+"/"+mc.name, func(t *testing.T) {
				m := mc.new(t)
				m.write(m.b[:1], 0)
				before := writtenTime(m)
				waitForClock()
				f := c.fault
				restore := injectFault(m, &f)
				err := m.c.Truncate(t.Context(), c.to)
				restore()
				if !errors.Is(err, errFault) {
					t.Fatalf("the truncation failed with %v, want the disk's error", err)
				}
				if writtenTime(m).Equal(before) {
					t.Error("the written time didn't move")
				}
				m.check()
				m.write(fill(5, 3*blockSize), 4<<20+100)
				m.truncate(c.to)
				m.check()
				m.commit()
			})
		}
	}
}

// TestTruncateTailFails checks a truncation that cuts the file, then can't
// write the block it cut short, leaves the Copy at the whole blocks it
// kept, with the written time moved, reads zeros past them once it grows,
// and can be committed. With the disk failing on, cutting back the block
// partly written fails too, and what was written of it is left out.
func TestTruncateTailFails(t *testing.T) {
	const size = faultSize
	const kept = 5 << 20
	for _, c := range []struct {
		name  string
		fault diskFault
	}{
		{"failing whole", diskFault{write: 1}},
		{"cut short", diskFault{limit: storedSize(kept) + 50}},
		{"failing whole, and not cut back", diskFault{write: 1, thenAll: true}},
		// The torn bytes stay in the file past the Copy's size, until it
		// next grows.
		{"cut short, and not cut back", diskFault{limit: storedSize(kept) + 10, thenAll: true}},
		{"cut short at a size a block can have, and not cut back", diskFault{limit: storedSize(kept) + 50, thenAll: true}},
	} {
		for _, mc := range faultModels(faultSize) {
			t.Run(c.name+"/"+mc.name, func(t *testing.T) {
				m := mc.new(t)
				m.write(m.b[:1], 0)
				before := writtenTime(m)
				waitForClock()
				f := c.fault
				restore := injectFault(m, &f)
				err := m.c.Truncate(t.Context(), kept+77)
				restore()
				if !errors.Is(err, errFault) {
					t.Fatalf("the truncation failed with %v, want the disk's error", err)
				}
				if f.truncations == 0 {
					t.Fatal("the truncation failed before cutting the file")
				}
				if writtenTime(m).Equal(before) {
					t.Error("the written time didn't move")
				}
				m.b = m.b[:kept]
				m.check()
				m.truncate(size)
				m.check()
				m.commit()
				m.write(fill(5, 10), kept+30)
				m.check()
				m.commit()
			})
		}
	}
}

// blockStateSaves makes saving the State of m's Copy fail, until the
// returned func is called: a folder where its temporary file goes stops
// it being written, on every system.
func blockStateSaves(t *testing.T, m *model) func() {
	t.Helper()
	tmp := m.c.dir.statePath(m.c.State().Name()) + tmpSuffix
	if err := os.Mkdir(tmp, 0o700); err != nil {
		t.Fatal(err)
	}
	return func() {
		if err := os.Remove(tmp); err != nil {
			t.Fatal(err)
		}
	}
}

// TestStateSaveFails checks a Copy whose State can't be saved: its first
// write fails and leaves it clean and as it was, and a Commit whose State
// can't be saved after fails, with the Copy reading the same. Either way,
// once the State can be saved, it can be written and committed.
func TestStateSaveFails(t *testing.T) {
	for _, mc := range faultModels(faultSize) {
		// A Copy written already has no first write.
		if mc.kind != sparseTailCopy {
			t.Run("before the first write/"+mc.name, func(t *testing.T) {
				m := mc.new(t)
				unblock := blockStateSaves(t, m)
				if _, err := m.c.WriteAt(t.Context(), fill(5, 10), 100); err == nil {
					t.Fatal("the first write went ahead without saving the State")
				}
				if v, _ := m.c.View(); v.Dirty || !v.Written.IsZero() {
					t.Errorf("the Copy is dirty: %v, written at %v, after a write that failed", v.Dirty, v.Written)
				}
				m.check()
				unblock()
				m.write(fill(5, 10), 100)
				m.commit()
				m.check()
			})
		}
		t.Run("after a Commit/"+mc.name, func(t *testing.T) {
			m := mc.new(t)
			m.write(fill(5, 10), 100)
			gen := m.c.State().Generation
			unblock := blockStateSaves(t, m)
			err := m.c.Commit(t.Context(), nil, func(content io.ReaderAt, _ int64, pieces []Piece, st State) (uint64, error) {
				// The server holds the chunks committed, which a sparse
				// Copy then reads from.
				for _, p := range pieces {
					b := make([]byte, p.Length)
					if _, err := content.ReadAt(b, p.Offset); err != nil && !errors.Is(err, io.EOF) {
						return 0, err
					}
					if m.store != nil {
						m.store.put(p.Hash, b)
					}
				}
				return st.Generation + 1, nil
			})
			if err == nil {
				t.Fatal("the Commit succeeded without saving the State")
			}
			if st := m.c.State(); st.Dirty || st.Generation != gen+1 {
				t.Errorf("the State is %+v, want the Commit's Generation %d, clean", st, gen+1)
			}
			m.check()
			unblock()
			m.write(fill(6, 10), 3<<20)
			m.commit()
			m.check()
			// The next Commit is based on the one whose State wasn't saved.
			if st := m.c.State(); st.Generation != gen+2 {
				t.Errorf("the next Commit made Generation %d, want %d", st.Generation, gen+2)
			}
		})
	}
}
