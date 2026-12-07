package work

import (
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
// size gives the content's.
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
	// state seals State files.
	state cipher.AEAD
}

func newKeys(cacheKey []byte) (*keys, error) {
	if len(cacheKey) != KeyLength {
		return nil, fmt.Errorf("the cache key is %d bytes, not %d", len(cacheKey), KeyLength)
	}
	state, err := newAEAD(cacheKey, nil, "flarefs working copy state v1")
	if err != nil {
		return nil, err
	}
	return &keys{cacheKey: cacheKey, state: state}, nil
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
	out := make([]byte, len(stateMagic)+k.state.NonceSize(), len(stateMagic)+len(b)+sealOverhead)
	copy(out, stateMagic)
	nonce := out[len(stateMagic):]
	_, _ = rand.Read(nonce) // never fails
	return k.state.Seal(out, nonce, b, stateAAD(id))
}

// openState opens Working copy id's sealed State.
func (k *keys) openState(id uint64, b []byte) ([]byte, error) {
	b, ok := cutPrefix(b, stateMagic)
	n := k.state.NonceSize()
	if !ok || len(b) < sealOverhead {
		return nil, errUnsealed
	}
	out, err := k.state.Open(nil, b[:n], b[n:], stateAAD(id))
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
type sealedFile struct {
	f    *os.File
	aead cipher.AEAD
	// size is the content's size, which the file's size gives.
	size int64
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
	fi, err := f.Stat()
	if err != nil {
		return nil, fmt.Errorf("checking a Working copy: %w", err)
	}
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
	size, ok := contentSize(fi.Size())
	if !ok {
		return nil, errUnsealed
	}
	aead, err := k.fileAEAD(salt)
	if err != nil {
		return nil, err
	}
	return &sealedFile{f: f, aead: aead, size: size}, nil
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

// readBlocks reads and opens blocks first to last, which must be within
// the content, and calls each with the block's index and content.
func (s *sealedFile) readBlocks(first, last int64, each func(i int64, b []byte)) error {
	raw, done := buffer(int((last-first)*slotSize) + slotLen(last, s.size))
	defer done()
	if _, err := s.f.ReadAt(raw, int64(headerSize)+first*slotSize); err != nil {
		if errors.Is(err, io.EOF) {
			return fmt.Errorf("block %d: %w", last, errUnsealed)
		}
		return err
	}
	n := s.aead.NonceSize()
	var buf [blockSize]byte
	for i := first; i <= last; i++ {
		slot := raw[(i-first)*slotSize:]
		slot = slot[:min(len(slot), slotSize)]
		aad := blockAAD(i)
		b, err := s.aead.Open(buf[:0], slot[:n], slot[n:], aad[:])
		if err != nil {
			return fmt.Errorf("block %d: %w", i, errUnsealed)
		}
		each(i, b)
	}
	return nil
}

// ReadAt reads as io.ReaderAt does.
func (s *sealedFile) ReadAt(p []byte, off int64) (int, error) {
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
	err := s.readBlocks(off/blockSize, (end-1)/blockSize, func(i int64, b []byte) {
		start := max(off-i*blockSize, 0)
		stop := min(end-i*blockSize, int64(len(b)))
		n += copy(p[n:], b[start:stop])
	})
	if err != nil {
		return 0, err
	}
	if n < len(p) {
		return n, io.EOF
	}
	return n, nil
}

// readInto reads block i's content into b, if it's within the content.
func (s *sealedFile) readInto(i int64, b []byte) error {
	if i*blockSize >= s.size {
		return nil
	}
	return s.readBlocks(i, i, func(_ int64, old []byte) { copy(b, old) })
}

// WriteAt writes p at off, as io.WriterAt does. Writing past the end fills
// the gap with zeros. Each block written is sealed again whole, so a write
// covering only part of a block reads it first.
func (s *sealedFile) WriteAt(p []byte, off int64) (int, error) {
	if off < 0 {
		return 0, fmt.Errorf("writing at %d: negative offset", off)
	}
	if len(p) == 0 {
		return 0, nil
	}
	if off > s.size {
		if err := s.grow(off); err != nil {
			return 0, err
		}
	}
	end := off + int64(len(p))
	size := max(s.size, end)
	first, last := off/blockSize, (end-1)/blockSize
	out, done := buffer(int((last - first + 1) * slotSize))
	defer done()
	out = out[:0]
	var block [blockSize]byte
	for i := first; i <= last; i++ {
		start := i * blockSize
		b := block[:min(blockSize, size-start)]
		// A block p covers only part of keeps the rest of what it held,
		// and is zeros past its old end.
		if off > start || end < start+int64(len(b)) {
			clear(b)
			if err := s.readInto(i, b); err != nil {
				return 0, err
			}
		}
		copy(b[max(off-start, 0):], p[max(start-off, 0):])
		out = s.sealBlock(out, i, b)
	}
	if _, err := s.f.WriteAt(out, int64(headerSize)+first*slotSize); err != nil {
		return 0, err
	}
	s.size = size
	return len(p), nil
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

// grow fills the content with zeros up to size, a megabyte at a time.
func (s *sealedFile) grow(size int64) error {
	zeros := make([]byte, 1<<20)
	for s.size < size {
		if _, err := s.WriteAt(zeros[:min(int64(len(zeros)), size-s.size)], s.size); err != nil {
			return err
		}
	}
	return nil
}

// Truncate changes the content's size. Growing fills with zeros, and
// shrinking to inside a block seals that block again, shorter.
func (s *sealedFile) Truncate(size int64) error {
	switch {
	case size < 0:
		return fmt.Errorf("truncating to %d: negative size", size)
	case size > s.size:
		return s.grow(size)
	case size == s.size:
		return nil
	}
	if last := size % blockSize; last > 0 {
		i := size / blockSize
		var b [blockSize]byte
		if err := s.readInto(i, b[:]); err != nil {
			return err
		}
		if _, err := s.f.WriteAt(s.sealBlock(nil, i, b[:last]), int64(headerSize)+i*slotSize); err != nil {
			return err
		}
	}
	if err := s.f.Truncate(storedSize(size)); err != nil {
		return err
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
