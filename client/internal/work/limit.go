package work

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/andrewheberle/flarefs/client/internal/tracing"
	"github.com/andrewheberle/flarefs/client/internal/vfs"
)

// MaxChunks is the most chunks a file in a Volume can have. It matches the
// server's MAX_EXTENTS (server/src/volume/content.ts) and the web app's
// MAX_CHUNKS (web/src/upload.ts), which a test of the web app's compares. At
// the 256 KiB average it's a file of about 100 GiB. One of up to 24 GiB
// always fits, as only a file's last chunk is under ChunkMin, and one over
// 390.625 GiB never does.
const MaxChunks = 400_000

// maxChunks is a new Dir's limit. Only the integration tests' build lowers it
// (limit_lowlimit.go).
var maxChunks = MaxChunks

// SetMaxChunks lowers the most chunks a file can have, for tests. Call it
// before any Copy is acquired.
func (d *Dir) SetMaxChunks(n int) { d.maxChunks = n }

// MaxChunks returns the most chunks a file can have.
func (d *Dir) MaxChunks() int { return d.maxChunks }

// maxSize returns the size past which no file has as few as max chunks.
func maxSize(max int) int64 { return int64(max) * ChunkMax }

// CheckSize returns a *TooLargeError if a file of size bytes has more than
// max chunks however it's cut.
func CheckSize(size int64, max int) error {
	if size <= maxSize(max) {
		return nil
	}
	return &TooLargeError{Chunks: int((size-1)/ChunkMax + 1), Max: max}
}

// TooLargeError says that content has more chunks than a file can have. It
// wraps vfs.ErrTooLarge.
type TooLargeError struct {
	// Chunks is how many the content has, or the fewest it can have, if it
	// wasn't all cut.
	Chunks int
	// Max is the limit.
	Max int
}

func (e *TooLargeError) Error() string {
	return fmt.Sprintf("%v: it has at least %d chunks, and a file can have %d", vfs.ErrTooLarge, e.Chunks, e.Max)
}

func (e *TooLargeError) Unwrap() error { return vfs.ErrTooLarge }

// ChunkWithin is Chunk for content of size bytes that can have at most max
// chunks. For content with more, it returns a *TooLargeError as soon as it
// knows, which may be before it reads any.
func ChunkWithin(r io.Reader, size int64, max int) ([]Piece, error) {
	if err := CheckSize(size, max); err != nil {
		return nil, err
	}
	var pieces []Piece
	err := cutFrom(r, 0, make([]byte, chunkBuffer), func(p Piece) bool {
		pieces = append(pieces, p)
		return len(pieces) <= max
	})
	if err != nil {
		return nil, err
	}
	if len(pieces) > max {
		return nil, &TooLargeError{Chunks: len(pieces), Max: max}
	}
	return pieces, nil
}

// TooMany is content that was found to have too many chunks to be saved.
type TooMany struct {
	// Chunks is how many it has, or more than the limit there was, if it
	// wasn't all cut.
	Chunks int `json:"chunks"`
	// Size is its size.
	Size int64 `json:"size"`
}

// TooLarge returns a *TooLargeError if the leftover st, whose content is size
// bytes, is known to have more chunks than a file can have, which needs none
// of it read. One found so under a lower limit than now isn't.
func (d *Dir) TooLarge(st State, size int64) error {
	if m := st.TooMany; m != nil && m.Size == size && m.Chunks > d.maxChunks {
		return &TooLargeError{Chunks: m.Chunks, Max: d.maxChunks}
	}
	return nil
}

// KeepLeftover keeps a leftover Working copy that has too many chunks to be
// saved, as its State's TooMany says, and saves that, so that the next start
// needn't read it to find out. New Working copies of the file leave its files
// where they are, rather than set them aside, so that every start finds it.
// It reports whether the Dir was keeping it already.
func (d *Dir) KeepLeftover(ctx context.Context, st State) (already bool, err error) {
	name := st.Name()
	d.mu.Lock()
	noted, already := d.kept[name]
	if d.kept == nil {
		d.kept = map[string]bool{}
	}
	d.kept[name] = noted
	d.mu.Unlock()
	if noted {
		return true, nil
	}
	k, err := d.key()
	if err != nil {
		return already, err
	}
	if err := d.syncLeftover(name); err != nil {
		return already, fmt.Errorf("saving Working copy %d's content: %w", st.ID, err)
	}
	if err := d.saveStateWith(ctx, k, st, d.syncFile); err != nil {
		return already, fmt.Errorf("saving Working copy %d's state: %w", st.ID, err)
	}
	d.mu.Lock()
	d.kept[name] = true
	d.mu.Unlock()
	return already, nil
}

// keptLocked reports whether KeepLeftover keeps the leftover by the name.
// d.mu is held.
func (d *Dir) keptLocked(name string) bool {
	_, ok := d.kept[name]
	return ok
}

// syncLeftover forces a leftover's content to disk. An earlier run may have
// written it just before it stopped.
func (d *Dir) syncLeftover(name string) error {
	// Windows syncs only a file that's open for writing.
	f, err := os.OpenFile(d.contentPath(name), os.O_RDWR, 0)
	if err != nil {
		return err
	}
	return errors.Join(d.syncFile(f), f.Close())
}

// syncContent forces the content to disk. It's called before that's noted to
// have too many chunks (markTooManyLocked): otherwise a power cut could leave
// the note with earlier content of the same size, which may fit, and the next
// start wouldn't recover it. Reads go on meanwhile.
func (c *Copy) syncContent() error {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if c.content == nil {
		return nil
	}
	return c.dir.syncFile(c.content.f)
}

// markTooManyLocked notes, and saves, that the content has chunks chunks,
// too many to be saved, for the next start, once it's on disk (syncContent). If that can't be saved, the next
// start reads the content to find out. c.mu is held.
func (c *Copy) markTooManyLocked(chunks int) error {
	c.state.TooMany = &TooMany{Chunks: chunks, Size: c.content.Size()}
	return c.saveSyncedLocked()
}

// unmarkTooManyLocked forgets that the content has too many chunks, before a
// change to it: what's left may fit, and a start that still took it for too
// large wouldn't recover it. So that's forced to disk first, and if it can't
// be, the change mustn't be made. Shrinking can, as then the size that was
// noted isn't the content's (TooLarge), and it's what frees a full disk.
// c.mu is held.
func (c *Copy) unmarkTooManyLocked(shrinking bool) error {
	was := c.state.TooMany
	if was == nil {
		return nil
	}
	c.state.TooMany = nil
	if err := c.saveSyncedLocked(); err != nil {
		// Kept, so that the next change tries again.
		c.state.TooMany = was
		if !shrinking {
			return err
		}
	}
	return nil
}

// tallyBatch is how much a tally reads at once: enough chunks that little is
// read twice, for the last of them, whose end isn't known yet. It's also the
// most that one write reads back, as others wait for it.
const tallyBatch = 16 * ChunkMax

// tallyRuns is the most runs of bytes a tally keeps track of. A copy's writes
// can arrive a few at a time, and out of order.
const tallyRuns = 64

// tally counts the chunks of content as it's written from start to end, as a
// copy does, so that the write that takes it past the limit can be refused. On
// Windows that's the only way to tell a program that closes the file without
// flushing it. It reads the content back, but only once it's past the size
// that always fits.
//
// It stops at any other change, such as to what it has counted: that content
// is checked only when it's saved.
type tally struct {
	on bool
	// wrote is what has been written.
	wrote spans
	// at is a cut, and chunks how many chunks there are before it.
	at     int64
	chunks int
	// read is how many bytes it has read back, for tests.
	read int64
}

// reaches returns how far the content is written without a gap from its
// start, once the bytes from start up to end are written too.
func (t *tally) reaches(start, end int64) int64 {
	var to int64
	for _, r := range t.wrote {
		if start <= to {
			to = max(to, end)
		}
		if r.start > to {
			return to
		}
		to = max(to, r.end)
	}
	if start <= to {
		to = max(to, end)
	}
	return to
}

// admit returns a *TooLargeError if writing p at off to content takes what's
// written from its start past limit chunks. Nothing is written yet.
//
// One write reads back no more than tallyBatch. If that's not enough to tell,
// as when it joins what's written to a large part further on, it's let through,
// and the next go on from there. Should they end first, the save tells. So ctx
// is only for tracing.
func (t *tally) admit(ctx context.Context, content io.ReaderAt, p []byte, off int64, limit int) error {
	if !t.on || len(p) == 0 {
		return nil
	}
	if t.at > 0 && off <= t.at {
		// The cut at t.at depends on the byte there.
		*t = tally{read: t.read}
		return nil
	}
	end := off + int64(len(p))
	to := t.reaches(off, end)
	if to == t.reaches(0, 0) {
		return nil
	}
	at, chunks := t.at, t.chunks
	// However the rest is cut, only its last chunk is under ChunkMin.
	mayPass := func() bool { return int64(chunks)+(to-at+ChunkMin-1)/ChunkMin > int64(limit) }
	if !mayPass() {
		return nil
	}
	_, span := tracing.Start(ctx, "counting chunks")
	defer span.End()
	for most := int64(tallyBatch); mayPass(); {
		stop := min(at+tallyBatch, to)
		back := max(min(stop, off)-at, 0) + max(stop-max(at, end), 0)
		if back > most {
			return nil
		}
		most -= back
		t.read += back
		r := io.MultiReader(
			section(content, at, min(stop, off)),
			bytes.NewReader(p[min(max(at-off, 0), int64(len(p))):max(min(stop, end)-off, 0)]),
			section(content, max(at, end), stop),
		)
		var starts []int64
		next := at
		err := cutLengths(r, make([]byte, chunkBuffer), func(b []byte) bool {
			starts = append(starts, next)
			next += int64(len(b))
			return true
		})
		if err != nil || next != stop {
			// The save checks it, and fails if it can't be read.
			*t = tally{read: t.read}
			return nil
		}
		if stop == to && chunks+len(starts) > limit {
			return &TooLargeError{Chunks: chunks + len(starts), Max: limit}
		}
		for i, s := range starts {
			if s < off {
				// What's before it, and the byte there, is written, so it's a
				// cut whether or not p is.
				t.at, t.chunks = s, chunks+i
			}
		}
		if stop == to {
			return nil
		}
		// The last was cut where the input ended.
		at, chunks = starts[len(starts)-1], chunks+len(starts)-1
	}
	return nil
}

// wroteTo notes that the bytes from start up to end were written.
func (t *tally) wroteTo(start, end int64) {
	if !t.on {
		return
	}
	t.wrote = t.wrote.add(start, end)
	if len(t.wrote) > tallyRuns {
		*t = tally{read: t.read}
	}
}

// truncated notes that the content was cut, or extended with zeros, to size
// bytes. Emptied, it's written from its start again.
func (t *tally) truncated(size int64) {
	switch {
	case size == 0:
		*t = tally{on: true, read: t.read}
	case t.at > 0 && size <= t.at:
		*t = tally{read: t.read}
	case t.on:
		t.wrote = t.wrote.cut(size)
	}
}

// stop stops the count, for content that isn't what it has noted.
func (t *tally) stop() { *t = tally{read: t.read} }

// section reads r from start up to end, or nothing if that's not past start.
func section(r io.ReaderAt, start, end int64) io.Reader {
	return io.NewSectionReader(r, start, max(end-start, 0))
}
