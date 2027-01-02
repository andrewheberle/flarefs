package work

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"
	"unicode/utf16"

	chunkers "github.com/PlakarKorp/go-cdc-chunkers/v2"
	// Registers FastCDC with chunkers.
	_ "github.com/PlakarKorp/go-cdc-chunkers/v2/chunkers/fastcdc"
)

// Chunk sizes for FastCDC, from spike S4 (ADR 0016): a 256 KiB target,
// from a quarter of it to four times it.
const (
	ChunkMin    = 64 << 10
	ChunkTarget = 256 << 10
	ChunkMax    = 1 << 20
)

// chunkAlgorithm names the chunker by its version, so its cut points, and
// with them deduplication, stay the same across library updates.
const chunkAlgorithm = "fastcdc-v1.0.0"

// Piece is one chunk of a Working copy.
type Piece struct {
	Hash   [32]byte
	Offset int64
	Length uint32
}

// Chunk splits r into content-defined chunks and hashes each one.
func Chunk(r io.Reader) ([]Piece, error) {
	var pieces []Piece
	err := cutFrom(r, 0, make([]byte, chunkBuffer), func(p Piece) bool {
		pieces = append(pieces, p)
		return true
	})
	if err != nil {
		return nil, err
	}
	return pieces, nil
}

// chunkBuffer is the size of the buffer the chunker reads into: twice the
// largest chunk, as the chunker's own default.
const chunkBuffer = 2 * ChunkMax

// cutFrom cuts r, content that starts at off, into chunks, reading into
// buf, and passes each to each, until it returns false or r ends. A cut
// depends only on the bytes from the chunk's start, and on how far the
// content ends past it, so cutting from a chunk's start finds the same
// cuts as cutting from the start of the file does.
func cutFrom(r io.Reader, off int64, buf []byte, each func(Piece) bool) error {
	return cutLengths(r, buf, func(b []byte) bool {
		p := Piece{Hash: sha256.Sum256(b), Offset: off, Length: uint32(len(b))}
		off += int64(len(b))
		return each(p)
	})
}

// cutLengths is cutFrom for the chunks' bytes, which aren't hashed, and are
// valid only during the call.
func cutLengths(r io.Reader, buf []byte, each func([]byte) bool) error {
	c, err := chunkers.NewChunkerBuffer(chunkAlgorithm, r, &chunkers.ChunkerOpts{
		MinSize: ChunkMin, NormalSize: ChunkTarget, MaxSize: ChunkMax,
	}, buf)
	if err != nil {
		return fmt.Errorf("starting the chunker: %w", err)
	}
	for {
		b, err := c.Next()
		if err != nil && !errors.Is(err, io.EOF) {
			return fmt.Errorf("chunking: %w", err)
		}
		if len(b) > 0 && !each(b) {
			return nil
		}
		if errors.Is(err, io.EOF) {
			return nil
		}
	}
}

// maxName is the longest name, in UTF-16 code units (ADR 0011).
const maxName = 255

// ConflictName names a Conflicted copy of name, made on machine at t:
// `<name> (<machine>'s conflicted copy <YYYY-MM-DD HHMMSS>).<ext>`.
// Characters Windows refuses become `_` (ADR 0011), and a name too long
// loses the end of its stem.
func ConflictName(name, machine string, t time.Time) string {
	return besideName(name, machine, "conflicted copy", t)
}

// RecoveredName names a Recovered copy of name, made on machine at t:
// `<name> (<machine>'s unsaved changes <YYYY-MM-DD HHMMSS>).<ext>`, cut
// to fit as ConflictName's names are.
func RecoveredName(name, machine string, t time.Time) string {
	return besideName(name, machine, "unsaved changes", t)
}

// besideName names a file saved beside name, tagged with what it holds.
func besideName(name, machine, what string, t time.Time) string {
	stem, ext := name, ""
	if i := strings.LastIndexByte(name, '.'); i > 0 {
		stem, ext = name[:i], name[i:]
	}
	tag := fmt.Sprintf(" (%s's %s %s)", clean(machine), what, t.Format("2006-01-02 150405"))
	room := maxName - utf16Len(tag) - utf16Len(ext)
	if room < 1 {
		// An extension this long is no extension worth keeping.
		stem, ext = name, ""
		room = maxName - utf16Len(tag)
	}
	runes := []rune(stem)
	for utf16Len(string(runes)) > room {
		runes = runes[:len(runes)-1]
	}
	// A cut can leave a trailing space, which is fine mid-name.
	return string(runes) + tag + ext
}

// clean replaces the characters a name can't hold.
func clean(s string) string {
	return strings.Map(func(r rune) rune {
		if r < 0x20 || strings.ContainsRune(`<>:"/\|?*`, r) {
			return '_'
		}
		return r
	}, s)
}

func utf16Len(s string) int { return len(utf16.Encode([]rune(s))) }
