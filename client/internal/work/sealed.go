package work

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strconv"
	"sync"
)

// KeyLength is the length of the cache key a Dir is given, in bytes.
const KeyLength = 32

// A sealed file holds content in blocks of blockSize, each sealed with
// AES-256-GCM under a fresh random nonce on every write (ADR 0024). Block i
// is stored at headerSize + i*slotSize, as its nonce, then the block
// encrypted, then its tag; every block but the last is full, so the file's
// size gives the content's, unless a failed change left something past its
// end (sealedFile.uncut).
const (
	blockSize    = 4 << 10
	sealOverhead = 12 + 16
	slotSize     = blockSize + sealOverhead
	// headerSize is the magic, then the salt each file's key is derived
	// with.
	headerSize = magicSize + saltSize
	magicSize  = 8
	saltSize   = 32
)

// contentMagic starts a sealed Working copy or snapshot, and stateMagic a
// sealed State.
var (
	contentMagic = []byte("FFWC\x00\x00\x00\x01")
	stateMagic   = []byte("FFWS\x00\x00\x00\x01")
)

// errUnsealed is sealed content or State that doesn't open: damaged, or
// sealed under another key.
var errUnsealed = errors.New("doesn't open")

// keys are a Dir's keys, derived from the Device's cache key.
type keys struct {
	cacheKey []byte
	// state seals State files, and base sparse Working copies' bases.
	state, base cipher.AEAD
}

func newKeys(cacheKey []byte) (*keys, error) {
	if len(cacheKey) != KeyLength {
		return nil, fmt.Errorf("the cache key is %d bytes, not %d", len(cacheKey), KeyLength)
	}
	state, err := newAEAD(cacheKey, nil, "flarefs working copy state v1")
	if err != nil {
		return nil, err
	}
	base, err := newAEAD(cacheKey, nil, "flarefs working copy base v1")
	if err != nil {
		return nil, err
	}
	return &keys{cacheKey: cacheKey, state: state, base: base}, nil
}

// newAEAD derives a key from the cache key, with salt and info, and makes
// its AES-256-GCM.
func newAEAD(cacheKey, salt []byte, info string) (cipher.AEAD, error) {
	key, err := hkdf.Key(sha256.New, cacheKey, salt, info, 32)
	if err != nil {
		return nil, fmt.Errorf("deriving a Working copy key: %w", err)
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("making a Working copy cipher: %w", err)
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("making a Working copy cipher: %w", err)
	}
	return aead, nil
}

// fileAEAD is the key of the file whose header holds salt: each file has
// its own, so GCM's limit on random nonces applies per file.
func (k *keys) fileAEAD(salt []byte) (cipher.AEAD, error) {
	return newAEAD(k.cacheKey, salt, "flarefs working copy v1")
}

// sealState seals the State of Working copy id, which it's bound to.
func (k *keys) sealState(id uint64, b []byte) []byte {
	return k.seal(stateMagic, k.state, b, stateAAD(id))
}

// openState opens Working copy id's sealed State.
func (k *keys) openState(id uint64, b []byte) ([]byte, error) {
	return k.open(stateMagic, k.state, b, stateAAD(id))
}

// seal seals b whole with aead, bound to aad, after magic.
func (k *keys) seal(magic []byte, aead cipher.AEAD, b, aad []byte) []byte {
	// No capacity for the rest: Seal grows out once, and a sum with
	// len(b) is one CodeQL can't bound.
	out := make([]byte, len(magic)+aead.NonceSize())
	copy(out, magic)
	nonce := out[len(magic):]
	_, _ = rand.Read(nonce) // never fails
	return aead.Seal(out, nonce, b, aad)
}

// open opens what seal sealed.
func (k *keys) open(magic []byte, aead cipher.AEAD, b, aad []byte) ([]byte, error) {
	b, ok := cutPrefix(b, magic)
	n := aead.NonceSize()
	if !ok || len(b) < sealOverhead {
		return nil, errUnsealed
	}
	out, err := aead.Open(nil, b[:n], b[n:], aad)
	if err != nil {
		return nil, errUnsealed
	}
	return out, nil
}

func stateAAD(id uint64) []byte {
	return []byte("flarefs working copy state " + strconv.FormatUint(id, 10))
}

func cutPrefix(b, prefix []byte) ([]byte, bool) {
	if len(b) < len(prefix) || string(b[:len(prefix)]) != string(prefix) {
		return b, false
	}
	return b[len(prefix):], true
}

// sealedFile is a Working copy's content, or a snapshot of it, sealed in
// blocks. Reads may run at once, but not with a write or truncation.
//
// One with a src is sparse (#371): a block never written since it was
// filled from src is a slot of zeros, a hole where the file system makes
// one, which no sealed block can be, as its nonce is random. Such a block
// reads from src up to horizon, and as zeros past it. Growing leaves holes
// too.
type sealedFile struct {
	f    *os.File
	aead cipher.AEAD
	// size is the content's size, which the file's size gives, unless
	// uncut is set.
	size int64
	// uncut says the file may be longer than size needs, as it couldn't
	// be cut back after a write or truncation that failed. What's past the
	// content's end isn't content: it's never read or copied, and is cut
	// off before the content next grows, or at the next write or Commit, if
	// it can be. A restart takes it for content.
	uncut bool

	src     Source
	horizon int64
	// present holds the blocks written since the file was filled, by
	// index, which a snapshot copies: every other block is a hole.
	present spans

	// pending, in a snapshot of a sparse Working copy, holds the blocks
	// written in the copy that the snapshot hasn't copied yet, by index,
	// and fetch copies them, failing with errMoved if they've been written
	// since.
	pmu     sync.Mutex
	pending spans
	fetch   func(ctx context.Context, first, last int64) error

	// changes counts the writes and truncations of f, each counted before
	// it's tried, so that one that fails counts as a change too: it may
	// have changed some of the content. Cutting off what's past the
	// content's end isn't counted, as the content stays the same.
	changes uint64

	// fault, if not nil, is asked before each write or truncation of f
	// whether it fails, as a full or failing disk would make it, and for
	// a write, after how many bytes, which are written first. Only tests
	// set it.
	fault func(c fileChange) (written int, err error)
}

// fileChange is a write or truncation of a sealedFile's f, which its fault
// is asked about.
type fileChange struct {
	// truncate is set for a truncation, to off bytes. A write is of n
	// bytes at off.
	truncate bool
	off      int64
	n        int
}

// writeFile writes p to f at off, all of it or failing.
func (s *sealedFile) writeFile(p []byte, off int64) error {
	if s.fault != nil {
		if n, err := s.fault(fileChange{off: off, n: len(p)}); err != nil {
			if n = min(max(n, 0), len(p)); n > 0 {
				if _, werr := s.f.WriteAt(p[:n], off); werr != nil {
					return werr
				}
			}
			return err
		}
	}
	_, err := s.f.WriteAt(p, off)
	return err
}

// truncateFile changes f's size to size bytes.
func (s *sealedFile) truncateFile(size int64) error {
	if s.fault != nil {
		if _, err := s.fault(fileChange{truncate: true, off: size}); err != nil {
			return err
		}
	}
	return s.f.Truncate(size)
}

// cut cuts f to what size bytes of content take, which removes anything
// left past them.
func (s *sealedFile) cut(size int64) error {
	if err := s.truncateFile(storedSize(size)); err != nil {
		return err
	}
	s.uncut = false
	return nil
}

// cutPastEnd cuts off what's left past the content's end, if anything
// is, which must come before the content grows over it.
func (s *sealedFile) cutPastEnd() error {
	if !s.uncut {
		return nil
	}
	if err := s.cut(s.size); err != nil {
		return fmt.Errorf("cutting off what a failed change left: %w", err)
	}
	return nil
}

// createSealed makes f, which must be empty, a sealed file with a key of
// its own.
func createSealed(f *os.File, k *keys) (*sealedFile, error) {
	header := make([]byte, headerSize)
	copy(header, contentMagic)
	_, _ = rand.Read(header[len(contentMagic):]) // never fails
	aead, err := k.fileAEAD(header[len(contentMagic):])
	if err != nil {
		return nil, err
	}
	if _, err := f.WriteAt(header, 0); err != nil {
		return nil, fmt.Errorf("writing a Working copy's header: %w", err)
	}
	return &sealedFile{f: f, aead: aead}, nil
}

// openSealed opens f as a sealed file, failing with errUnsealed if it isn't
// one: no header, or a size no sealed file has.
func openSealed(f *os.File, k *keys) (*sealedFile, error) {
	s, torn, err := openTorn(f, k)
	if err != nil {
		return nil, err
	}
	if torn {
		return nil, errUnsealed
	}
	return s, nil
}

// openTorn opens f as openSealed does, but takes a size no sealed file has
// as one whose last block was torn, as a crash can leave it: that block is
// left out, and torn says so.
func openTorn(f *os.File, k *keys) (s *sealedFile, torn bool, err error) {
	fi, err := f.Stat()
	if err != nil {
		return nil, false, fmt.Errorf("checking a Working copy: %w", err)
	}
	salt, err := readHeader(f)
	if err != nil {
		return nil, false, err
	}
	size, ok := contentSize(fi.Size())
	if !ok {
		// Only whole blocks, up to the torn one.
		torn = true
		size = (fi.Size() - headerSize) / slotSize * blockSize
	}
	aead, err := k.fileAEAD(salt)
	if err != nil {
		return nil, false, err
	}
	return &sealedFile{f: f, aead: aead, size: size}, torn, nil
}

// readHeader returns the salt from f's header, or errUnsealed if f has
// none.
func readHeader(f *os.File) ([]byte, error) {
	header := make([]byte, headerSize)
	if _, err := f.ReadAt(header, 0); err != nil {
		if errors.Is(err, io.EOF) {
			return nil, errUnsealed
		}
		return nil, fmt.Errorf("reading a Working copy's header: %w", err)
	}
	salt, ok := cutPrefix(header, contentMagic)
	if !ok {
		return nil, errUnsealed
	}
	return salt, nil
}

// contentSize is the size of the content a sealed file of stored bytes
// holds, and whether a sealed file can be that size.
func contentSize(stored int64) (int64, bool) {
	stored -= int64(headerSize)
	full, last := stored/slotSize, stored%slotSize
	switch {
	case stored < 0:
		return 0, false
	case last == 0:
		return full * blockSize, true
	case last <= sealOverhead:
		return 0, false
	}
	return full*blockSize + last - sealOverhead, true
}

// storedSize is the size of a sealed file holding size bytes.
func storedSize(size int64) int64 {
	stored := int64(headerSize) + size/blockSize*slotSize
	if last := size % blockSize; last > 0 {
		stored += last + sealOverhead
	}
	return stored
}

// Size is the content's size.
func (s *sealedFile) Size() int64 { return s.size }

// Close closes the file.
func (s *sealedFile) Close() error { return s.f.Close() }

// blockAAD binds a sealed block to its place in the file.
func blockAAD(i int64) [8]byte {
	var aad [8]byte
	binary.BigEndian.PutUint64(aad[:], uint64(i))
	return aad
}

// buffers holds the buffers reads and writes use for sealed blocks, so a
// busy Working copy doesn't make garbage at every call.
var buffers = sync.Pool{New: func() any { return new([]byte) }}

// buffer returns a buffer of n bytes from buffers, and a function that
// gives it back.
func buffer(n int) ([]byte, func()) {
	p := buffers.Get().(*[]byte)
	if cap(*p) < n {
		*p = make([]byte, n)
	}
	b := (*p)[:n]
	return b, func() { buffers.Put(p) }
}

// slotLen is how many bytes block i takes in the file, while the content
// is size bytes.
func slotLen(i, size int64) int {
	return int(min(blockSize, size-i*blockSize)) + sealOverhead
}

// zeros is read only: blocks that don't open read as it when reading
// leniently, and growing writes it.
var zeros = make([]byte, 1<<20)

// readBlocks reads and opens blocks first to last, which must be within
// the content, and calls each with the block's index and content, which is
// valid only during the call. A block that doesn't open fails the read,
// unless lost isn't nil: then it reads as zeros, and lost is told, with
// chunk set if that's because its chunk is gone from the Volume. A sparse
// file's holes read from its src, through ctx; a block whose chunk is lost
// fails the read, or with lost not nil, reads as zeros.
func (s *sealedFile) readBlocks(ctx context.Context, first, last int64, each func(i int64, b []byte), lost func(i int64, chunk bool)) error {
	if err := s.ensure(ctx, first, last); err != nil {
		return err
	}
	raw, done := buffer(int((last-first)*slotSize) + slotLen(last, s.size))
	defer done()
	if _, err := s.f.ReadAt(raw, int64(headerSize)+first*slotSize); err != nil {
		if errors.Is(err, io.EOF) {
			return fmt.Errorf("block %d: %w", last, errUnsealed)
		}
		return fmt.Errorf("reading blocks %d to %d: %w", first, last, err)
	}
	slotOf := func(i int64) []byte {
		slot := raw[(i-first)*slotSize:]
		return slot[:min(len(slot), slotSize)]
	}
	n := s.aead.NonceSize()
	for i := first; i <= last; i++ {
		slot := slotOf(i)
		if s.src != nil && isZero(slot) {
			// A run of holes reads from the source at once.
			j := i
			for j < last && isZero(slotOf(j+1)) {
				j++
			}
			b, err := readSource(ctx, s.src, i, j, s.size, s.horizon, lost)
			if err != nil {
				return err
			}
			for k := i; k <= j; k++ {
				each(k, b[(k-i)*blockSize:min((k-i+1)*blockSize, int64(len(b)))])
			}
			i = j
			continue
		}
		aad := blockAAD(i)
		// Opened in place, over the slot's ciphertext.
		b, err := s.aead.Open(slot[n:n], slot[:n], slot[n:], aad[:])
		if err != nil {
			if lost == nil {
				return fmt.Errorf("block %d: %w", i, errUnsealed)
			}
			lost(i, false)
			b = zeros[:len(slot)-sealOverhead]
		}
		each(i, b)
	}
	return nil
}

// ensure has a snapshot of a sparse Working copy copy the blocks from
// first to last it hasn't yet, a megabyte at least, so they aren't taken
// for holes.
func (s *sealedFile) ensure(ctx context.Context, first, last int64) error {
	if s.fetch == nil {
		return nil
	}
	s.pmu.Lock()
	defer s.pmu.Unlock()
	for _, r := range s.pending.within(first, last+1) {
		if !s.pending.overlaps(r.start, r.end) {
			continue // copied with the run before
		}
		runs := s.pending.within(r.start, max(r.end, r.start+moreBlocks))
		for _, run := range runs {
			if err := s.fetch(ctx, run.start, run.end-1); err != nil {
				return err
			}
		}
		s.pending = s.pending.without(runs)
	}
	return nil
}

// ReadAt reads as io.ReaderAt does. A sparse file's reads of blocks never
// written aren't cancelled: see readAt.
func (s *sealedFile) ReadAt(p []byte, off int64) (int, error) {
	return s.readAt(context.Background(), p, off, nil)
}

// readAt reads as ReadAt does, but blocks that don't open read as zeros,
// and lost is told of each, if lost isn't nil. ctx is for reading blocks
// never written from a sparse file's src.
func (s *sealedFile) readAt(ctx context.Context, p []byte, off int64, lost func(i int64, chunk bool)) (int, error) {
	if off < 0 {
		return 0, fmt.Errorf("reading at %d: negative offset", off)
	}
	if off >= s.size {
		return 0, io.EOF
	}
	end := min(off+int64(len(p)), s.size)
	if end == off {
		return 0, nil
	}
	n := 0
	err := s.readBlocks(ctx, off/blockSize, (end-1)/blockSize, func(i int64, b []byte) {
		start := max(off-i*blockSize, 0)
		stop := min(end-i*blockSize, int64(len(b)))
		n += copy(p[n:], b[start:stop])
	}, lost)
	if err != nil {
		return 0, err
	}
	if n < len(p) {
		return n, io.EOF
	}
	return n, nil
}

// readInto reads block i's content into b, if it's within the content.
func (s *sealedFile) readInto(ctx context.Context, i int64, b []byte) error {
	if i*blockSize >= s.size {
		return nil
	}
	return s.readBlocks(ctx, i, i, func(_ int64, old []byte) { copy(b, old) }, nil)
}

// WriteAt writes p at off, as io.WriterAt does. Writing past the end leaves
// a gap that reads as zeros: see grow. Each block written is sealed again whole, so a write
// covering only part of a block reads it first. A sparse file's reads of
// blocks never written aren't cancelled: see writeAt.
func (s *sealedFile) WriteAt(p []byte, off int64) (int, error) {
	return s.writeAt(context.Background(), p, off)
}

// writeAt is WriteAt, with ctx for reading blocks never written from a
// sparse file's src. If it fails partway, it puts the file back: see restore.
func (s *sealedFile) writeAt(ctx context.Context, p []byte, off int64) (int, error) {
	if off < 0 {
		return 0, fmt.Errorf("writing at %d: negative offset", off)
	}
	if len(p) == 0 {
		return 0, nil
	}
	// Only a write that grows the content needs what's past its end gone,
	// but a restart would take that for content, so every write tries.
	if err := s.cutPastEnd(); err != nil && off+int64(len(p)) > s.size {
		return 0, err
	}
	u := undo{size: s.size}
	defer u.release()
	if off > s.size {
		if err := s.grow(ctx, off, &u); err != nil {
			s.restore(&u)
			return 0, err
		}
	}
	if err := s.write(ctx, p, off, &u); err != nil {
		s.restore(&u)
		return 0, err
	}
	return len(p), nil
}

// undo is what a write or growth, which may take several steps, needs to
// put the file back as it was, if it fails partway.
type undo struct {
	// size is the content's size before the call.
	size int64
	// old holds the slots, sealed as they were before the call, of the
	// blocks within size that it seals again from what they held: those
	// it covers only partly, and the last, if the call makes it longer.
	// No call has more than two: the first and last it writes, as each
	// step of a growth after the first is past the old end.
	old  [2]oldBlock
	kept int
	// buf holds old's slots, one each, from buffers.
	buf  []byte
	done func()
	// holes are the blocks of a sparse file, by index, that were holes
	// before the call wrote them.
	holes spans
	// tried says the call tried to change the file.
	tried bool
}

// oldBlock is block i's slot from before a call, of n bytes.
type oldBlock struct {
	i int64
	n int
}

// has says whether u holds block i's old content.
func (u *undo) has(i int64) bool {
	for _, o := range u.old[:u.kept] {
		if o.i == i {
			return true
		}
	}
	return false
}

// keep returns where to hold block i's old slot, of n bytes, or nil if u
// has no room, which no call needs.
func (u *undo) keep(i int64, n int) []byte {
	if u.kept == len(u.old) {
		return nil
	}
	if u.buf == nil {
		u.buf, u.done = buffer(len(u.old) * slotSize)
	}
	b := u.buf[u.kept*slotSize:][:n]
	u.old[u.kept] = oldBlock{i: i, n: n}
	u.kept++
	return b
}

// slot is the old slot u.old[k] holds.
func (u *undo) slot(k int) []byte {
	return u.buf[k*slotSize:][:u.old[k].n]
}

// drop forgets the last slot keep gave.
func (u *undo) drop() { u.kept-- }

// release gives back u's buffer.
func (u *undo) release() {
	if u.done != nil {
		u.done()
	}
}

// write writes p at off, which is within the content or at its end,
// noting in u what's needed to undo it.
func (s *sealedFile) write(ctx context.Context, p []byte, off int64, u *undo) error {
	end := off + int64(len(p))
	size := max(s.size, end)
	first, last := off/blockSize, (end-1)/blockSize
	var holes spans
	if s.src != nil {
		// Before present is changed: add may change its array.
		holes = spans{{first, last + 1}}.without(s.present.within(first, last+1))
	}
	// The last block within the size before the call, which a write past
	// it makes longer.
	tail := int64(-1)
	if u.size%blockSize > 0 && end > u.size {
		tail = u.size / blockSize
	}
	out, done := buffer(int((last - first + 1) * slotSize))
	defer done()
	out = out[:0]
	block, doneBlock := buffer(blockSize)
	defer doneBlock()
	for i := first; i <= last; i++ {
		start := i * blockSize
		b := block[:min(blockSize, size-start)]
		// A block p covers only part of keeps the rest of what it held,
		// and is zeros past its old end. One within the old size that
		// isn't a hole keeps its old slot, as does the old last block, if
		// made longer: a hole goes back to being one instead.
		partly := off > start || end < start+int64(len(b))
		var old []byte
		if (partly || i == tail) && start < u.size && !u.has(i) && !holes.overlaps(i, i+1) {
			old = u.keep(i, slotLen(i, u.size))
		}
		if old != nil {
			if _, err := s.f.ReadAt(old, int64(headerSize)+i*slotSize); err != nil {
				return fmt.Errorf("reading block %d: %w", i, unexpectedEOF(err))
			}
			if s.src != nil && isZero(old) {
				// A hole, though taken for written.
				u.drop()
				old = nil
				holes = holes.add(i, i+1)
			}
		}
		switch {
		case partly && old != nil:
			clear(b)
			if err := s.openSlot(i, old, b); err != nil {
				return err
			}
		case partly:
			clear(b)
			if err := s.readInto(ctx, i, b); err != nil {
				return err
			}
		}
		copy(b[max(off-start, 0):], p[max(start-off, 0):])
		out = s.sealBlock(out, i, b)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if s.src != nil {
		// Before writing: a write that fails may still have changed some
		// of the slots, which a snapshot must copy. A slot still zeros is
		// read as a hole, copied or not.
		for _, h := range holes {
			u.holes = u.holes.add(h.start, h.end)
		}
		s.present = s.present.add(first, last+1)
	}
	s.changes++
	u.tried = true
	at := int64(headerSize) + first*slotSize
	if err := s.writeFile(out, at); err != nil {
		return fmt.Errorf("writing blocks %d to %d: %w", first, last, err)
	}
	s.size = size
	return nil
}

// restore puts the file back after a write or growth that failed partway,
// such as on a full disk, so that it reads and can be committed. The file
// is cut to its size from before the call, which removes the blocks added
// past the old end, whole or torn. Each block the call sealed again from
// what it read gets back its slot as it was, at its old length, in the
// space it had. Each block of a sparse file that was a hole, and that
// the failure tore, is made one again, by zeroing the bytes written to its
// slot, which may be all the space it has. None of it fetches anything,
// or needs more space.
//
// A block the call covered whole, at its old length, keeps what it holds:
// its new content, if written whole, but if the failure tore it, it no
// longer opens, as its old content isn't known. On a disk that writes in
// place, overwriting needs no space, so a full one doesn't cause it.
//
// If the file can't be cut, notCut decides the content's size, and a block
// that can't be put back stays as the failure left it. An old last block
// the call made longer doesn't open, for a restart, between its old slot
// being written back and the file being cut, so if the client stops there,
// its changes since the last save are lost: the rest of them are recovered
// on restart, as a Recovered copy (ADR 0014).
func (s *sealedFile) restore(u *undo) {
	if !u.tried {
		return
	}
	// Each slot as it was, whole: if this too is cut short where the
	// failure was, the rest of the slot is still as it was.
	for k, o := range u.old[:u.kept] {
		_ = s.writeFile(u.slot(k), int64(headerSize)+o.i*slotSize)
	}
	err := s.cut(u.size)
	s.size = u.size
	// Blocks that open were written whole: the rest are made holes again.
	var again spans
	for _, h := range u.holes.within(0, blocksIn(u.size)) {
		for i := h.start; i < h.end; i++ {
			if s.holeAgain(i) {
				again = again.add(i, i+1)
			}
		}
	}
	if err != nil {
		s.notCut(u.size)
	}
	// Those past the end are gone, or left out.
	s.present = s.present.without(again).cut(blocksIn(s.size))
}

// blocksIn is how many blocks size bytes of content take.
func blocksIn(size int64) int64 { return (size + blockSize - 1) / blockSize }

// openSlot opens block i's sealed slot into b.
func (s *sealedFile) openSlot(i int64, slot, b []byte) error {
	n := s.aead.NonceSize()
	aad := blockAAD(i)
	if _, err := s.aead.Open(b[:0], slot[:n], slot[n:], aad[:]); err != nil {
		return fmt.Errorf("block %d: %w", i, errUnsealed)
	}
	return nil
}

// holeAgain makes block i, of a sparse file, a hole again after a call
// that wrote it failed, unless it opens, being written whole: it zeros
// the slot up to its last byte that isn't zero, as the rest of it may have
// no space. It says whether block i is a hole now.
func (s *sealedFile) holeAgain(i int64) bool {
	raw, done := buffer(slotLen(i, s.size))
	defer done()
	at := int64(headerSize) + i*slotSize
	n, err := s.f.ReadAt(raw, at)
	if err != nil && !errors.Is(err, io.EOF) {
		return false
	}
	raw = raw[:n]
	if n == slotLen(i, s.size) && !isZero(raw) {
		nonce := s.aead.NonceSize()
		aad := blockAAD(i)
		if _, err := s.aead.Open(nil, raw[:nonce], raw[nonce:], aad[:]); err == nil {
			return false
		}
	}
	written := len(raw)
	for written > 0 && raw[written-1] == 0 {
		written--
	}
	if written == 0 {
		return true
	}
	return s.writeFile(zeros[:written], at) == nil
}

// notCut sets the content's size after a write or truncation that failed,
// and whose file then couldn't be cut to old bytes of content. That's old,
// if the last block still opens at that size, or if something was already
// left past the end: whatever else is in the file isn't content. Otherwise
// the call wrote over the old last block, and it couldn't be put back, so
// the size is taken from the file, without a last block the failure tore
// past old. One torn that holds some of the old content is kept, though it
// doesn't open, so that its loss shows: reads of it and Commits fail until
// it's written again whole, or cut off.
func (s *sealedFile) notCut(old int64) {
	before := s.uncut
	s.size, s.uncut = old, true
	if before || s.lastOpens(old) {
		// With something left over from before, the call can't have made
		// the content longer, as that cuts it off first.
		return
	}
	fi, err := s.f.Stat()
	if err != nil {
		return
	}
	size, ok := contentSize(fi.Size())
	if !ok {
		size = (fi.Size() - headerSize) / slotSize * blockSize
	}
	if start := (blocksIn(size) - 1) * blockSize; start >= old && !s.lastOpens(size) {
		size = start
	}
	s.size, s.uncut = size, fi.Size() != storedSize(size)
}

// lastOpens says whether the last block of size bytes of content opens, or
// in a sparse file, is a hole.
func (s *sealedFile) lastOpens(size int64) bool {
	if size == 0 {
		return true
	}
	i := blocksIn(size) - 1
	raw, done := buffer(slotLen(i, size))
	defer done()
	if _, err := s.f.ReadAt(raw, int64(headerSize)+i*slotSize); err != nil {
		return false
	}
	if s.src != nil && isZero(raw) {
		return true
	}
	b, doneBlock := buffer(blockSize)
	defer doneBlock()
	return s.openSlot(i, raw, b) == nil
}

// sealBlock appends block i, holding b, sealed, to out.
func (s *sealedFile) sealBlock(out []byte, i int64, b []byte) []byte {
	n := s.aead.NonceSize()
	at := len(out)
	out = slices.Grow(out, n+len(b)+s.aead.Overhead())[:at+n]
	_, _ = rand.Read(out[at:]) // never fails
	aad := blockAAD(i)
	return s.aead.Seal(out, out[at:], b, aad[:])
}

// grow fills the content with zeros up to size, a megabyte at a time,
// noting in u what's needed to undo it. Unlike a plaintext file's, the gap
// isn't sparse: each block of it is written, sealed. A sparse file's is:
// see growSparse.
func (s *sealedFile) grow(ctx context.Context, size int64, u *undo) error {
	if s.src != nil {
		return s.growSparse(ctx, size, u)
	}
	for s.size < size {
		if err := s.write(ctx, zeros[:min(int64(len(zeros)), size-s.size)], s.size, u); err != nil {
			return err
		}
	}
	return nil
}

// growSparse grows a sparse file to size, leaving the new blocks holes,
// which read as zeros as they're past horizon. Only a last block cut short
// that was written is sealed again, with zeros to its new end.
func (s *sealedFile) growSparse(ctx context.Context, size int64, u *undo) error {
	if part := s.size % blockSize; part > 0 {
		i := s.size / blockSize
		hole, err := s.isHole(ctx, i)
		if err != nil {
			return err
		}
		if !hole {
			stop := min((i+1)*blockSize, size)
			if err := s.write(ctx, zeros[:stop-s.size], s.size, u); err != nil {
				return err
			}
		}
	}
	if size <= s.size {
		return nil
	}
	s.changes++
	u.tried = true
	if err := s.truncateFile(storedSize(size)); err != nil {
		return fmt.Errorf("growing to %d: %w", size, err)
	}
	s.size = size
	return nil
}

// isHole says whether block i, within the content, is a hole: a sparse
// file's block never written.
func (s *sealedFile) isHole(ctx context.Context, i int64) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	raw, done := buffer(slotLen(i, s.size))
	defer done()
	if _, err := s.f.ReadAt(raw, int64(headerSize)+i*slotSize); err != nil {
		return false, fmt.Errorf("reading block %d: %w", i, unexpectedEOF(err))
	}
	return isZero(raw), nil
}

// isZero says whether b is all zeros.
func isZero(b []byte) bool {
	for len(b) > 0 {
		n := min(len(b), len(zeros))
		if !bytes.Equal(b[:n], zeros[:n]) {
			return false
		}
		b = b[n:]
	}
	return true
}

// Truncate changes the content's size. Growing adds zeros, sealed or, in
// a sparse file, holes past its horizon, and
// shrinking to inside a block seals that block again, shorter. A sparse
// file's reads of blocks never written aren't cancelled: see truncate.
func (s *sealedFile) Truncate(size int64) error {
	return s.truncate(context.Background(), size)
}

// truncate is Truncate, with ctx for reading blocks never written from a
// sparse file's src. Shrinking a sparse file lowers its horizon.
func (s *sealedFile) truncate(ctx context.Context, size int64) error {
	switch {
	case size < 0:
		return fmt.Errorf("truncating to %d: negative size", size)
	case size > s.size:
		if err := s.cutPastEnd(); err != nil {
			return err
		}
		u := undo{size: s.size}
		defer u.release()
		if err := s.grow(ctx, size, &u); err != nil {
			s.restore(&u)
			return err
		}
		return nil
	case size == s.size:
		return nil
	}
	// The file is cut to the whole blocks first, so that if it can't be,
	// nothing has changed. The block cut short is then written again,
	// shorter, from what it held.
	i, last := size/blockSize, size%blockSize
	b, done := buffer(blockSize)
	defer done()
	if last > 0 {
		if err := s.readInto(ctx, i, b); err != nil {
			return err
		}
	}
	s.changes++
	if err := s.cut(i * blockSize); err != nil {
		s.notCut(s.size)
		return fmt.Errorf("truncating: %w", err)
	}
	s.size = i * blockSize
	if s.src != nil {
		// Up to the blocks kept whole: the block cut short is written
		// next, and if that fails, nothing of it is kept.
		s.horizon = min(s.horizon, i*blockSize)
		s.present = s.present.cut(i)
	}
	if last > 0 {
		if err := s.writeFile(s.sealBlock(nil, i, b[:last]), int64(headerSize)+i*slotSize); err != nil {
			// What was written of the block would otherwise stay in the
			// file, past the content's end.
			if err := s.cut(s.size); err != nil {
				s.notCut(s.size)
			}
			return fmt.Errorf("writing block %d: %w", i, err)
		}
		if s.src != nil {
			s.present = s.present.add(i, i+1)
		}
	}
	s.size = size
	return nil
}

// writer writes to a sealedFile from the start, as io.Writer.
type writer struct {
	s   *sealedFile
	off int64
}

func (w *writer) Write(p []byte) (int, error) {
	n, err := w.s.WriteAt(p, w.off)
	w.off += int64(n)
	return n, err
}
