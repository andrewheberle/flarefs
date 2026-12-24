package volume

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"os"
	"time"

	"github.com/andrewheberle/flarefs/client/internal/logattr"
	"github.com/andrewheberle/flarefs/client/internal/session"
)

// A Volume keeps its folder listings across restarts (ADR 0048) in one file
// in its cache folder, written at a clean unmount: a header, then the
// listings as meta.Cache.ExportListings encodes them, sealed with
// AES-256-GCM under a key derived from the Device's cache key (ADR 0024),
// with the header as additional data, so neither can change without the
// other.
//
//	magic       8 bytes
//	seq         8 bytes, big-endian
//	emptied     8 bytes, big-endian, nanoseconds since the Unix epoch
//	incarnation its length in 2 bytes, big-endian, then its bytes
//	nonce       12 bytes
//	listings    sealed, with GCM's tag
//
// The header holds the listings' session.Cursor in the clear: the Hello
// that asks to catch them up needs it, and the key comes only in its
// answer. It tells about how many changes the Volume has had, and nothing
// about any file.
var listingsMagic = []byte("FFKL\x00\x00\x00\x01")

// listingsInfo is what the listings' key is derived with.
const listingsInfo = "flarefs kept listings v1"

// errListings is a file of kept listings that doesn't open: damaged,
// changed, or sealed under another key.
var errListings = errors.New("doesn't open")

// keptListings are the listings a file holds, still sealed.
type keptListings struct {
	cursor session.Cursor
	// header is the part in the clear, and sealed the nonce and the rest.
	header, sealed []byte
}

// parseListings reads the header of a file of kept listings.
func parseListings(b []byte) (*keptListings, error) {
	rest, ok := bytes.CutPrefix(b, listingsMagic)
	if !ok || len(rest) < 8+8+2 {
		return nil, errListings
	}
	seq := binary.BigEndian.Uint64(rest)
	emptied := int64(binary.BigEndian.Uint64(rest[8:]))
	n := int(binary.BigEndian.Uint16(rest[16:]))
	rest = rest[18:]
	if len(rest) < n {
		return nil, errListings
	}
	inc := bytes.Clone(rest[:n])
	header := b[:len(b)-len(rest)+n]
	return &keptListings{
		cursor: session.Cursor{Seq: seq, Incarnation: inc, Emptied: time.Unix(0, emptied)},
		header: header,
		sealed: b[len(header):],
	}, nil
}

// open unseals the listings with the Device's cache key.
func (k *keptListings) open(cacheKey []byte) ([]byte, error) {
	aead, err := listingsAEAD(cacheKey)
	if err != nil {
		return nil, err
	}
	n := aead.NonceSize()
	if len(k.sealed) < n+aead.Overhead() {
		return nil, errListings
	}
	b, err := aead.Open(nil, k.sealed[:n], k.sealed[n:], k.header)
	if err != nil {
		return nil, errListings
	}
	return b, nil
}

// sealListings makes the file that keeps listings with cur, sealed with
// the Device's cache key.
func sealListings(cur session.Cursor, cacheKey, listings []byte) ([]byte, error) {
	if len(cur.Incarnation) > math.MaxUint16 {
		return nil, fmt.Errorf("an Incarnation of %d bytes is too long to keep", len(cur.Incarnation))
	}
	aead, err := listingsAEAD(cacheKey)
	if err != nil {
		return nil, err
	}
	b := bytes.Clone(listingsMagic)
	b = binary.BigEndian.AppendUint64(b, cur.Seq)
	b = binary.BigEndian.AppendUint64(b, uint64(cur.Emptied.UnixNano()))
	b = binary.BigEndian.AppendUint16(b, uint16(len(cur.Incarnation)))
	b = append(b, cur.Incarnation...)
	header := len(b)
	nonce := make([]byte, aead.NonceSize())
	_, _ = rand.Read(nonce) // never fails
	b = append(b, nonce...)
	return aead.Seal(b, nonce, listings, b[:header]), nil
}

// listingsAEAD derives the listings' key from the Device's cache key.
func listingsAEAD(cacheKey []byte) (cipher.AEAD, error) {
	if len(cacheKey) != session.CacheKeyLength {
		return nil, fmt.Errorf("the cache key is %d bytes, not %d", len(cacheKey), session.CacheKeyLength)
	}
	key, err := hkdf.Key(sha256.New, cacheKey, nil, listingsInfo, 32)
	if err != nil {
		return nil, fmt.Errorf("deriving the kept listings' key: %w", err)
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("making the kept listings' cipher: %w", err)
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("making the kept listings' cipher: %w", err)
	}
	return aead, nil
}

// maxListingsSize is larger than any file of kept listings: 200,000
// entries, each under 1 KiB with a name of 255 characters at most.
const maxListingsSize = 256 << 20

// readListings reads the listings kept at path, or returns nil if none
// are. A file larger than maxListingsSize isn't read, so a damaged one
// can't take all the memory there is.
func readListings(path string) (*keptListings, error) {
	b, err := readAtMost(path, maxListingsSize)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err == nil {
		var k *keptListings
		if k, err = parseListings(b); err == nil {
			return k, nil
		}
	}
	return nil, fmt.Errorf("reading the kept folder listings: %w", err)
}

// KeptCursor returns the Cursor of the folder listings an earlier mount
// kept, for the Session's Config.Kept, or nil if it kept none.
func (v *Volume) KeptCursor() *session.Cursor {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.kept == nil {
		return nil
	}
	c := v.kept.cursor
	c.Incarnation = bytes.Clone(c.Incarnation)
	return &c
}

// RestoreListings is for the Session's Config.Restore: it unseals the
// folder listings an earlier mount kept with the Device's cache key, and
// loads them into the caches. If they don't open, it discards them.
func (v *Volume) RestoreListings(cacheKey []byte) error {
	v.mu.Lock()
	k := v.kept
	v.kept = nil
	v.mu.Unlock()
	if k == nil {
		return errors.New("no folder listings were kept")
	}
	b, err := k.open(cacheKey)
	if err == nil {
		err = v.cur.Load().fs.ImportListings(b)
	}
	if err != nil {
		v.discardListings()
		return fmt.Errorf("restoring the kept folder listings: %w", err)
	}
	return nil
}

// KeepListings writes the caches' folder listings to Options.ListingsFile,
// sealed with the Device's cache key, with cur, the Cursor they reflect
// the Volume up to, for the next mount to catch up. Call it at a clean
// unmount, once the Session is closed and cur taken from it. It waits for
// the changes of times sent without waiting for their replies, which then
// have none, to drop what was recorded ahead of them. With no cur, it
// writes nothing.
func (v *Volume) KeepListings(cur *session.Cursor, cacheKey []byte) error {
	if v.opts.ListingsFile == "" || cur == nil {
		return nil
	}
	f := v.cur.Load().fs
	f.timesAnswered.Wait()
	b, err := sealListings(*cur, cacheKey, f.ExportListings())
	if err == nil {
		err = writeWhole(v.opts.ListingsFile, b)
	}
	if err != nil {
		return fmt.Errorf("keeping the folder listings: %w", err)
	}
	return nil
}

// discardListings removes the file of kept listings, which doesn't open.
func (v *Volume) discardListings() {
	if err := os.Remove(v.opts.ListingsFile); err != nil && !errors.Is(err, fs.ErrNotExist) {
		v.log.Warn("can't remove the folder listings kept at the last unmount, which don't open", logattr.Local("err", err))
	}
}

// readAtMost reads the file at path, unless it's larger than limit.
func readAtMost(path string, limit int64) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	fi, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if fi.Size() > limit {
		return nil, fmt.Errorf("larger than %d bytes: %w", limit, errListings)
	}
	// It may have grown since.
	b, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(b)) > limit {
		return nil, fmt.Errorf("larger than %d bytes: %w", limit, errListings)
	}
	return b, nil
}
