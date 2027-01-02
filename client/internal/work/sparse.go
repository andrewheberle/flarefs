package work

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"strconv"

	"github.com/andrewheberle/flarefs/client/internal/logattr"
	"github.com/andrewheberle/flarefs/client/internal/tracing"
)

// Source reads the content a sparse Working copy was filled from, or last
// committed: a Generation's chunks, which are immutable (#371).
type Source interface {
	ReadAt(ctx context.Context, p []byte, off int64) (int, error)
	// Prefetch starts fetching what the n bytes at off need, without
	// waiting.
	Prefetch(ctx context.Context, off, n int64)
}

// Sources makes the Source of content of size bytes held in pieces, for
// use.
type Sources func(pieces []Piece, size int64, use SourceUse) Source

// SourceUse is what a Source is for, which decides how it fetches.
type SourceUse int

const (
	// ForCopy is a Working copy's: a run of reads fetches ahead of them,
	// and a chunk found lost is asked for again a while later, as it may
	// be restored while the copy stays open.
	ForCopy SourceUse = iota
	// ForCommit is a Commit snapshot's: it fetches only what's read or
	// prefetched, as a Commit knows what it reads. So does the look for what
	// a leftover lacked (Dir.StillMissing).
	ForCommit
	// ForRecovery is a leftover's: it fetches ahead, as ForCopy does, but a
	// chunk found lost stays lost, so that every read of the leftover, as
	// it's cut and then uploaded, gives the same bytes.
	ForRecovery
)

// ErrLostChunk, wrapped in a Source's error, says a chunk the content needs
// is gone from the Volume. A Recovered copy reads such a block as zeros, as
// it does a torn one.
var ErrLostChunk = errors.New("a chunk of the Working copy's base is gone")

// ErrNotSparse is FillSparse's refusal: the Dir has no Sources, or the
// pieces don't cover the content. The Copy can be filled whole instead.
var ErrNotSparse = errors.New("the Working copy can't be filled sparsely")

// SetSources makes the Dir fill Working copies sparsely, reading what
// hasn't been written from sources (#371). log is told of a sparse file
// the file system couldn't make, which still works, using more disk.
func (d *Dir) SetSources(sources Sources, log *slog.Logger) {
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	d.sourcing.Store(&sourcing{sources: sources, log: log})
}

// sourcing is what SetSources gave.
type sourcing struct {
	sources Sources
	log     *slog.Logger
}

// sources returns what SetSources gave, or nil and a logger that discards.
func (d *Dir) sources() (Sources, *slog.Logger) {
	if s := d.sourcing.Load(); s != nil {
		return s.sources, s.log
	}
	return nil, slog.New(slog.DiscardHandler)
}

// base is what a sparse Working copy's blocks not yet written read from:
// the content of size bytes in pieces, as of Generation, up to horizon,
// the smallest size the copy has been since. Past horizon they read as
// zeros. It's saved beside the copy, as baseSuffix, for recovery.
// A leftover's may be older than its State: a crash can come after a
// Commit and before the base it moved to was saved. Its blocks never
// written read the same from either.
type base struct {
	generation    uint64
	size, horizon int64
	pieces        []Piece
}

// baseSuffix ends the name of a sparse Working copy's saved base, and
// baseMagic starts it.
const baseSuffix = ".base"

var baseMagic = []byte("FFWB\x00\x00\x00\x01")

func (d *Dir) basePath(name string) string { return d.contentPath(name) + baseSuffix }

// pieceSize is a piece's length in a saved base: its hash and length. Its
// offset is the sum of the lengths before it.
const pieceSize = 32 + 4

// sealBase returns the base of the Working copy st is of, sealed, as
// saveBase writes it.
func sealBase(k *keys, st State, b *base) []byte {
	plain := make([]byte, 0, 32+len(b.pieces)*pieceSize)
	plain = binary.BigEndian.AppendUint64(plain, b.generation)
	plain = binary.BigEndian.AppendUint64(plain, uint64(b.size))
	plain = binary.BigEndian.AppendUint64(plain, uint64(b.horizon))
	plain = binary.BigEndian.AppendUint64(plain, uint64(len(b.pieces)))
	for _, p := range b.pieces {
		plain = append(plain, p.Hash[:]...)
		plain = binary.BigEndian.AppendUint32(plain, p.Length)
	}
	return k.seal(baseMagic, k.base, plain, baseAAD(st.ID))
}

// saveBase writes b, the base of c's content with State st, sealed,
// through a temporary file of its own, forced to disk first if synced. It
// waits for that, and a save begun in the background before it never
// replaces it. c.mu is held.
func (c *Copy) saveBase(ctx context.Context, k *keys, st State, b *base, synced bool) error {
	n := c.dir.saves.Add(1)
	return c.dir.writeBase(ctx, c, st, sealBase(k, st, b), n, synced)
}

// saveBaseLater saves b, the base of c's content with State st, as
// saveBase does, forced to disk, but in the background: the first write to
// a file and the close after a Commit wait for no flush (#581). It never
// replaces a base saved after it began, nor lands once the copy is removed,
// and Close waits for it. Until it lands, the base it replaces, if any,
// stays, and a failure is logged as failed says, with the base's Generation
// (ADR 0038). c.mu is held.
func (c *Copy) saveBaseLater(ctx context.Context, k *keys, st State, b *base, failed string) {
	d := c.dir
	n := d.saves.Add(1)
	sealed := sealBase(k, st, b)
	ctx = context.WithoutCancel(ctx)
	d.flushes.Add(1)
	go func() {
		defer d.flushes.Done()
		ctx, span := tracing.Start(ctx, "working copy base save")
		defer span.End()
		tracing.SetID(span, c.id)
		err := d.writeBase(ctx, c, st, sealed, n, true)
		tracing.Record(span, err)
		if err != nil {
			_, log := d.sources()
			log.WarnContext(ctx, failed, slog.Uint64("generation", b.generation), logattr.Local("err", err))
		}
	}()
}

// writeBase writes sealed, the base sealBase sealed for the Working copy
// st is of, held by c, through a temporary file named for n, the save's
// number, forced to disk first if synced. It renames it into place only if
// no later save has landed, nor the copy been removed, meanwhile: so a save
// that's overtaken while forcing its base to disk still lands if the save
// that overtook it fails, and the last good base stays.
func (d *Dir) writeBase(ctx context.Context, c *Copy, st State, sealed []byte, n uint64, synced bool) error {
	path := d.basePath(st.Name())
	tmp := path + "-" + strconv.FormatUint(n, 10) + tmpSuffix
	sync := d.syncFile
	if !synced {
		sync = nil
	}
	err := writeFile(ctx, tmp, sealed, sync)
	if err == nil {
		err = ctx.Err()
	}
	if err == nil {
		// Under c.saving, so a removal, or another save, can't come between
		// the check and the rename.
		c.saving.Lock()
		if n > c.landed {
			if err = os.Rename(tmp, path); err == nil {
				c.landed = n
			}
		}
		c.saving.Unlock()
	}
	// Gone once renamed; left, if not.
	_ = os.Remove(tmp)
	if err != nil {
		return fmt.Errorf("saving Working copy %d's base: %w", st.ID, err)
	}
	return nil
}

// syncFile forces f to disk, through the hook a test set, if any.
func (d *Dir) syncFile(f *os.File) error {
	if h := d.syncHook.Load(); h != nil {
		return (*h)(f)
	}
	return f.Sync()
}

// loadBase reads the base of the Working copy st is of, or returns nil if it
// has none.
func (d *Dir) loadBase(ctx context.Context, k *keys, st State) (*base, error) {
	id := st.ID
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	sealed, err := os.ReadFile(d.basePath(st.Name()))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("reading Working copy %d's base: %w", id, err)
	}
	plain, err := k.open(baseMagic, k.base, sealed, baseAAD(id))
	if err != nil {
		return nil, fmt.Errorf("reading Working copy %d's base: %w", id, err)
	}
	if len(plain) < 32 {
		return nil, fmt.Errorf("reading Working copy %d's base: %w", id, errUnsealed)
	}
	b := &base{
		generation: binary.BigEndian.Uint64(plain),
		size:       int64(binary.BigEndian.Uint64(plain[8:])),
		horizon:    int64(binary.BigEndian.Uint64(plain[16:])),
	}
	n := binary.BigEndian.Uint64(plain[24:])
	rest := plain[32:]
	if uint64(len(rest)) != n*pieceSize {
		return nil, fmt.Errorf("reading Working copy %d's base: %d bytes of pieces, not %d", id, len(rest), n*pieceSize)
	}
	b.pieces = make([]Piece, n)
	var off int64
	for i := range b.pieces {
		p := &b.pieces[i]
		copy(p.Hash[:], rest[i*pieceSize:])
		p.Length = binary.BigEndian.Uint32(rest[i*pieceSize+32:])
		p.Offset = off
		off += int64(p.Length)
	}
	if !covers(b.pieces, b.size) || b.horizon < 0 || b.horizon > b.size {
		return nil, fmt.Errorf("reading Working copy %d's base: its pieces don't cover its %d bytes up to %d", id, b.size, b.horizon)
	}
	return b, nil
}

func baseAAD(id uint64) []byte {
	return []byte("flarefs working copy base " + strconv.FormatUint(id, 10))
}

// bound reads a sealed file with a fixed context, for a Commit or a
// recovery, which read it as an io.ReaderAt.
type bound struct {
	ctx context.Context
	s   *sealedFile
}

func (b bound) ReadAt(p []byte, off int64) (int, error) { return b.s.readAt(b.ctx, p, off, nil) }
func (b bound) Close() error                            { return b.s.Close() }

// readSource reads blocks first to last of content of size bytes from src
// up to horizon, and zeros past it. A block whose chunk is lost reads as
// zeros, and lost is told, if lost isn't nil.
func readSource(ctx context.Context, src Source, first, last, size, horizon int64, lost func(i int64, chunk bool)) ([]byte, error) {
	start, end := first*blockSize, min((last+1)*blockSize, size)
	b := make([]byte, end-start)
	if stop := min(end, horizon); stop > start {
		_, err := src.ReadAt(ctx, b[:stop-start], start)
		if errors.Is(err, io.EOF) {
			err = io.ErrUnexpectedEOF
		}
		switch {
		case err == nil:
		case lost != nil && errors.Is(err, ErrLostChunk) && first < last:
			// Block by block, so only those whose chunks are lost read as
			// zeros.
			for i := first; i <= last; i++ {
				one, err := readSource(ctx, src, i, i, size, horizon, lost)
				if err != nil {
					return nil, err
				}
				copy(b[(i-first)*blockSize:], one)
			}
		case lost != nil && errors.Is(err, ErrLostChunk):
			lost(first, true)
			clear(b)
		default:
			return nil, fmt.Errorf("reading blocks %d to %d from the base: %w", first, last, err)
		}
	}
	return b, nil
}

// makeSparse asks the file system to keep f's unwritten ranges as holes,
// which Windows does only when asked (#371). log is told if it can't.
func makeSparse(ctx context.Context, f *os.File, log *slog.Logger) {
	if err := setSparse(ctx, f); err != nil && log != nil {
		log.Debug("can't make a Working copy's file sparse: it uses disk for the blocks not yet written", slog.Any("err", err))
	}
}

// writeFile writes b to a new file at path, forced to disk by sync before
// it's closed, unless sync is nil. A rename over the old one then never
// leaves an empty or partial file after a power cut: a base the copy can't
// be read without.
func writeFile(ctx context.Context, path string, b []byte, sync func(*os.File) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(b)
	if err == nil {
		err = ctx.Err()
	}
	if err == nil && sync != nil {
		err = sync(f)
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return err
}
