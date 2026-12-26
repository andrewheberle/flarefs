package backup

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"slices"

	flarefsv1 "github.com/andrewheberle/flarefs/client/internal/gen/flarefs/v1"
	"github.com/andrewheberle/flarefs/client/internal/tracing"
	"google.golang.org/protobuf/proto"
)

// recordsMagic starts a records file. After it come the snapshot's
// ExportRecords, in the order of their keys, each as its length (a varint)
// and then the message.
const recordsMagic = "flarefs backup records 1\n"

// maxRecord bounds a record read back from a file, so a damaged length
// can't ask for all the memory there is.
const maxRecord = maxPage

// errBroken is a snapshot whose records need one that isn't there.
var errBroken = errors.New("a record needs another that the export never gave")

type (
	// recordKey is a record's opaque key.
	recordKey [16]byte
	// chunkName is a chunk's keyed name.
	chunkName [32]byte
)

func compareKeys(a, b recordKey) int  { return bytes.Compare(a[:], b[:]) }
func compareNames(a, b chunkName) int { return bytes.Compare(a[:], b[:]) }
func (n chunkName) String() string    { return hex.EncodeToString(n[:]) }

// checkRecord checks the parts of a record that aren't sealed.
func checkRecord(r *flarefsv1.ExportRecord) error {
	if len(r.GetKey()) != len(recordKey{}) || len(r.GetRecords())%len(recordKey{}) != 0 || len(r.GetChunks())%len(chunkName{}) != 0 {
		return errors.New("a record's key, or the names of what it needs, have the wrong length")
	}
	return nil
}

// recordRef is where a record is, in a file of records.
type recordRef struct {
	key recordKey
	at  int64
	// length is the message's, without its length prefix.
	length int32
	file   io.ReaderAt
	root   bool
	// gone is set for a record the Volume no longer has.
	gone bool
}

// spool collects the records of an export, in the order they come, in a
// temporary file.
type spool struct {
	f    tempFile
	w    *bufio.Writer
	at   int64
	refs []recordRef
}

func newSpool(f tempFile) *spool {
	return &spool{f: f, w: bufio.NewWriterSize(f, 1<<20)}
}

func (s *spool) add(r *flarefsv1.ExportRecord) error {
	b, err := proto.Marshal(r)
	if err != nil {
		return fmt.Errorf("encoding a record: %w", err)
	}
	if len(b) > maxRecord {
		return fmt.Errorf("a record of %d bytes is too large", len(b))
	}
	if _, err := s.w.Write(b); err != nil {
		return fmt.Errorf("keeping the export: %w", err)
	}
	s.refs = append(s.refs, recordRef{
		key: recordKey(r.GetKey()), at: s.at, length: int32(len(b)), //nolint:gosec // at most maxRecord.
		file: s.f, root: r.GetRoot(), gone: len(r.GetSealed()) == 0,
	})
	s.at += int64(len(b))
	return nil
}

// newest returns the newest of each record, by key.
func (s *spool) newest() ([]recordRef, error) {
	if err := s.w.Flush(); err != nil {
		return nil, fmt.Errorf("keeping the export: %w", err)
	}
	slices.SortStableFunc(s.refs, func(a, b recordRef) int { return compareKeys(a.key, b.key) })
	kept := s.refs[:0]
	for i, r := range s.refs {
		if i+1 == len(s.refs) || s.refs[i+1].key != r.key {
			kept = append(kept, r)
		}
	}
	return kept, nil
}

// merge returns base's records with changes made to them, both with one of
// each key in order, leaving out what's gone.
func merge(base, changes []recordRef) []recordRef {
	merged := make([]recordRef, 0, len(base)+len(changes))
	for len(base) > 0 || len(changes) > 0 {
		order := -1
		switch {
		case len(base) == 0:
			order = 1
		case len(changes) > 0:
			order = compareKeys(base[0].key, changes[0].key)
		}
		if order < 0 {
			merged, base = append(merged, base[0]), base[1:]
			continue
		}
		if order == 0 {
			base = base[1:]
		}
		if !changes[0].gone {
			merged = append(merged, changes[0])
		}
		changes = changes[1:]
	}
	return merged
}

// inUse returns the records, in order of their keys, that a snapshot holds:
// the roots, and every record reached from them. The export doesn't say
// when the others stop being needed, and the chunks they name would look
// needed for as long as they stayed.
func inUse(ctx context.Context, records []recordRef) (_ []recordRef, err error) {
	ctx, span := tracing.Start(ctx, "backup find records in use")
	defer tracing.End(span, &err)
	used := make([]bool, len(records))
	var pending []int
	for i, r := range records {
		if r.root {
			used[i] = true
			pending = append(pending, i)
		}
	}
	var buf []byte
	for len(pending) > 0 {
		if err := ctx.Err(); err != nil {
			return nil, err //nolint:wrapcheck // the caller says what was interrupted.
		}
		i := pending[len(pending)-1]
		pending = pending[:len(pending)-1]
		r, b, err := records[i].read(buf)
		if err != nil {
			return nil, err
		}
		buf = b
		for key := range slices.Chunk(r.GetRecords(), len(recordKey{})) {
			at, found := slices.BinarySearchFunc(records, recordKey(key), func(r recordRef, k recordKey) int { return compareKeys(r.key, k) })
			if !found {
				return nil, errBroken
			}
			if !used[at] {
				used[at] = true
				pending = append(pending, at)
			}
		}
	}
	kept := make([]recordRef, 0, len(records))
	for i, r := range records {
		if used[i] {
			kept = append(kept, r)
		}
	}
	return kept, nil
}

// read reads the record, using buf if it's large enough, and returns the
// buffer it used.
func (r recordRef) read(buf []byte) (*flarefsv1.ExportRecord, []byte, error) {
	buf = slices.Grow(buf[:0], int(r.length))[:r.length]
	if _, err := r.file.ReadAt(buf, r.at); err != nil {
		return nil, buf, fmt.Errorf("reading a record: %w", err)
	}
	m := &flarefsv1.ExportRecord{}
	if err := proto.Unmarshal(buf, m); err != nil {
		return nil, buf, fmt.Errorf("decoding a record: %w", err)
	}
	return m, buf, nil
}

// recordsInfo describes a records file, in its snapshot's manifest.
type recordsInfo struct {
	Count  int    `json:"count"`
	Bytes  int64  `json:"bytes"`
	SHA256 string `json:"sha256"`
}

// writeRecords writes a records file.
func writeRecords(ctx context.Context, w io.Writer, records []recordRef) (_ recordsInfo, err error) {
	ctx, span := tracing.Start(ctx, "backup write records")
	defer tracing.End(span, &err)
	sum := sha256.New()
	out := bufio.NewWriterSize(io.MultiWriter(w, sum), 1<<20)
	size := int64(len(recordsMagic))
	if _, err := out.WriteString(recordsMagic); err != nil {
		return recordsInfo{}, fmt.Errorf("writing the records: %w", err)
	}
	var buf []byte
	for _, r := range records {
		if err := ctx.Err(); err != nil {
			return recordsInfo{}, err //nolint:wrapcheck // the caller says what was interrupted.
		}
		buf = binary.AppendUvarint(buf[:0], uint64(r.length)) //nolint:gosec // a length isn't negative.
		n := len(buf)
		buf = slices.Grow(buf, int(r.length))[:n+int(r.length)]
		if _, err := r.file.ReadAt(buf[n:], r.at); err != nil {
			return recordsInfo{}, fmt.Errorf("reading a record: %w", err)
		}
		if _, err := out.Write(buf); err != nil {
			return recordsInfo{}, fmt.Errorf("writing the records: %w", err)
		}
		size += int64(len(buf))
	}
	if err := out.Flush(); err != nil {
		return recordsInfo{}, fmt.Errorf("writing the records: %w", err)
	}
	return recordsInfo{Count: len(records), Bytes: size, SHA256: hex.EncodeToString(sum.Sum(nil))}, nil
}

// recordsFile is an open file of records.
type recordsFile interface {
	io.Reader
	io.ReaderAt
}

// readRecords reads the records file f, checking it against its manifest's
// info, and returns where each record is, and the chunks they need, each
// once and in order.
func readRecords(ctx context.Context, f recordsFile, info recordsInfo) ([]recordRef, []chunkName, error) {
	var chunks []chunkName
	records, err := scanRecords(ctx, f, info, func(_ recordRef, m *flarefsv1.ExportRecord) error {
		for name := range slices.Chunk(m.GetChunks(), len(chunkName{})) {
			chunks = append(chunks, chunkName(name))
		}
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	slices.SortFunc(chunks, compareNames)
	return records, slices.Compact(chunks), nil
}

// scanRecords reads the records file f, passing each record to each, and
// returns where they are. Only once it returns has the file been checked
// against its manifest's info, so each's work is good only if it succeeds.
func scanRecords(ctx context.Context, f recordsFile, info recordsInfo, each func(recordRef, *flarefsv1.ExportRecord) error) (_ []recordRef, err error) {
	ctx, span := tracing.Start(ctx, "backup read records")
	defer tracing.End(span, &err)
	sum := sha256.New()
	in := &countingReader{r: bufio.NewReaderSize(io.TeeReader(f, sum), 1<<20)}
	magic := make([]byte, len(recordsMagic))
	if _, err := io.ReadFull(in, magic); errors.Is(err, errStore) {
		return nil, err //nolint:wrapcheck // the store says what failed.
	} else if err != nil || string(magic) != recordsMagic {
		return nil, errors.New("it isn't a file of records this client can read")
	}
	var records []recordRef
	var buf []byte
	for {
		if err := ctx.Err(); err != nil {
			return nil, err //nolint:wrapcheck // the caller says what was interrupted.
		}
		length, err := binary.ReadUvarint(in)
		if err == io.EOF {
			break
		}
		if errors.Is(err, errStore) {
			return nil, err //nolint:wrapcheck // as above.
		}
		if err != nil || length > maxRecord {
			return nil, errors.New("it's damaged: a record's length can't be read")
		}
		ref := recordRef{at: in.n, length: int32(length), file: f} //nolint:gosec // at most maxRecord.
		buf = slices.Grow(buf[:0], int(ref.length))[:ref.length]
		if _, err := io.ReadFull(in, buf); err != nil {
			return nil, fmt.Errorf("it's damaged: %w", err)
		}
		m := &flarefsv1.ExportRecord{}
		if err := proto.Unmarshal(buf, m); err != nil {
			return nil, fmt.Errorf("it's damaged: %w", err)
		}
		if err := checkRecord(m); err != nil {
			return nil, fmt.Errorf("it's damaged: %w", err)
		}
		ref.key, ref.root = recordKey(m.GetKey()), m.GetRoot()
		if n := len(records); n > 0 && compareKeys(records[n-1].key, ref.key) >= 0 {
			return nil, errors.New("it's damaged: its records are out of order")
		}
		records = append(records, ref)
		if err := each(ref, m); err != nil {
			return nil, err
		}
	}
	if got := hex.EncodeToString(sum.Sum(nil)); got != info.SHA256 || len(records) != info.Count {
		return nil, errors.New("it's damaged: it doesn't match the checksum in its manifest")
	}
	return records, nil
}

// countingReader counts what's read through it.
type countingReader struct {
	r *bufio.Reader
	n int64
}

func (c *countingReader) Read(b []byte) (int, error) {
	n, err := c.r.Read(b)
	c.n += int64(n)
	return n, err //nolint:wrapcheck // io.EOF has to reach the caller as it is.
}

func (c *countingReader) ReadByte() (byte, error) {
	b, err := c.r.ReadByte()
	if err == nil {
		c.n++
	}
	return b, err //nolint:wrapcheck // as in Read.
}
