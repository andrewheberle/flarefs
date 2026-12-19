// Package work keeps Working copies: the local copy of a file being written,
// one per file however many Handles write it, from its first write until
// it's committed and closed (design review §3.2.6, ADR 0009).
package work

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/andrewheberle/flarefs/client/internal/tracing"
	"go.opentelemetry.io/otel/attribute"
)

// State is what's known of a Working copy, kept beside its content so a
// copy left by a crash can be recovered.
type State struct {
	// ID is the file's.
	ID uint64 `json:"id"`
	// Generation is the one the content is based on.
	Generation uint64 `json:"generation"`
	// Path is where the file was when the copy was last saved, from the
	// root; nil if unknown.
	Path []string `json:"path"`
	// Dirty is set when the content has changes not yet committed.
	Dirty bool `json:"dirty"`
	// Times are those held for the Commit. They aren't saved, so a copy
	// left by a crash has none.
	Times Times `json:"-"`
}

// Times are times set on a file while it has changes not yet committed,
// held to go with the Commit rather than sent at once (#135). A zero time
// isn't set.
type Times struct {
	Created, Written, Changed time.Time
}

// IsZero says whether no time is set.
func (t Times) IsZero() bool {
	return t.Created.IsZero() && t.Written.IsZero() && t.Changed.IsZero()
}

// over returns t with the times set in newer replacing its own.
func (t Times) over(newer Times) Times {
	if !newer.Created.IsZero() {
		t.Created = newer.Created
	}
	if !newer.Written.IsZero() {
		t.Written = newer.Written
	}
	if !newer.Changed.IsZero() {
		t.Changed = newer.Changed
	}
	return t
}

// Dir holds a Volume's Working copies, in a folder of their own. Their
// content and State are sealed with keys derived from the Device's cache
// key (ADR 0024), so a Dir reads and writes them only once SetKey has
// given it the key.
type Dir struct {
	root string
	keys atomic.Pointer[keys]

	mu     sync.Mutex
	copies map[uint64]*Copy
	// subs are the names of the folders NewSub has made.
	subs map[string]bool
	// closed is set by Close: no Copy is filled after it.
	closed atomic.Bool
	// sourcing, if set, makes Working copies sparse: see SetSources. It's
	// atomic, not under mu, as a Copy reads it holding its own lock, which
	// Peek and Release must be free to take after mu.
	sourcing atomic.Pointer[sourcing]
}

// ErrNoKey is a Working copy filled, or leftovers listed, before SetKey.
var ErrNoKey = errors.New("the Working copies have no key yet")

// ErrClosed is a Working copy filled after its Dir was closed.
var ErrClosed = errors.New("the Working copies are closed")

// SetKey gives the Dir the Device's cache key for the Volume, which the
// Volume releases at each Hello (ADR 0024). The key is held only in memory.
func (d *Dir) SetKey(cacheKey []byte) error {
	k, err := newKeys(cacheKey)
	if err != nil {
		return err
	}
	d.keys.Store(k)
	return nil
}

func (d *Dir) key() (*keys, error) {
	k := d.keys.Load()
	if k == nil {
		return nil, ErrNoKey
	}
	return k, nil
}

// OpenDir opens the folder of Working copies, creating it if needed.
func OpenDir(root string) (*Dir, error) {
	if err := os.MkdirAll(root, 0o700); err != nil {
		return nil, fmt.Errorf("creating the Working copies' folder: %w", err)
	}
	// Snapshots left by a crash: each Working copy's own content is newer.
	// Temporary files left by a crash: each was being written to replace a
	// file that's still there.
	for _, pattern := range []string{snapshotPrefix + "*", "*" + tmpSuffix} {
		stale, err := filepath.Glob(filepath.Join(root, pattern))
		if err != nil {
			return nil, fmt.Errorf("listing files a crash left: %w", err)
		}
		for _, name := range stale {
			if err := os.Remove(name); err != nil {
				return nil, fmt.Errorf("removing a file a crash left: %w", err)
			}
		}
	}
	return &Dir{root: root, copies: map[uint64]*Copy{}}, nil
}

// snapshotPrefix starts the name of a snapshot of a Working copy that a
// Commit is reading, and tmpSuffix ends that of a file being written to
// replace another.
const (
	snapshotPrefix = "snapshot-"
	tmpSuffix      = ".tmp"
	// keptPrefix starts the name of a leftover set aside: see setAside.
	keptPrefix = "kept-"
)

// Leftovers lists the Working copies on disk that no Copy has open: those a
// crash left behind. Call it before opening any, and once SetKey has given
// the key: it fails with ErrNoKey before. A leftover from before ADR 0024,
// in plaintext, is sealed in place first. It also counts the leftovers it
// can't read, which it keeps as they are: those whose State can't be read,
// doesn't open under the key, which may come back, is empty, as a crash
// can leave it, or is damaged, and those whose content can't be sealed or
// was sealed under another key.
func (d *Dir) Leftovers(ctx context.Context) (states []State, unreadable int, err error) {
	k, err := d.key()
	if err != nil {
		return nil, 0, err
	}
	entries, err := os.ReadDir(d.root)
	if err != nil {
		return nil, 0, fmt.Errorf("listing the Working copies: %w", err)
	}
	for _, e := range entries {
		idText, ok := strings.CutSuffix(e.Name(), ".json")
		if !ok {
			continue
		}
		id, err := strconv.ParseUint(idText, 10, 64)
		if err != nil {
			continue
		}
		d.mu.Lock()
		_, open := d.copies[id]
		d.mu.Unlock()
		if open {
			continue
		}
		b, err := os.ReadFile(filepath.Join(d.root, e.Name()))
		if err != nil || len(b) == 0 {
			unreadable++
			continue
		}
		plain := !bytes.HasPrefix(b, stateMagic)
		if !plain {
			if b, err = k.openState(id, b); err != nil {
				unreadable++
				continue
			}
		}
		var st State
		if err := json.Unmarshal(b, &st); err != nil || st.ID != id {
			unreadable++
			continue
		}
		if _, err := d.loadBase(ctx, k, id); err != nil {
			if ctx.Err() != nil {
				return nil, 0, fmt.Errorf("listing the Working copies: %w", ctx.Err())
			}
			// A sparse leftover can't be read without its base.
			unreadable++
			continue
		}
		if err := d.sealLeftover(ctx, k, st, plain); err != nil {
			if ctx.Err() != nil {
				return nil, 0, fmt.Errorf("sealing the Working copies: %w", ctx.Err())
			}
			unreadable++
			continue
		}
		states = append(states, st)
	}
	return states, unreadable, nil
}

// sealLeftover seals a leftover from before ADR 0024 in place: its content,
// then, if plainState, its State. A crash between leaves sealed content
// with a plaintext State, so content that's sealed already is left as it
// is, if it's sealed under k. A State sealed under k says its content is
// too, but the content is still sealed if it's plaintext, in case a crash
// kept the State's renaming but not the content's.
func (d *Dir) sealLeftover(ctx context.Context, k *keys, st State, plainState bool) error {
	check := checkKey
	if !plainState {
		check = nil
	}
	if err := d.sealContent(ctx, k, st.ID, check); err != nil {
		return fmt.Errorf("sealing Working copy %d: %w", st.ID, err)
	}
	if plainState {
		if err := d.saveState(k, st); err != nil {
			return fmt.Errorf("sealing Working copy %d: %w", st.ID, err)
		}
	}
	return nil
}

// errOtherKey is sealed content that no block of opens under the key.
var errOtherKey = errors.New("sealed under another key")

// sealContent seals Working copy id's plaintext content, through a
// temporary file, unless there is none, or it's sealed already, in which
// case check, if not nil, checks it's sealed under k.
func (d *Dir) sealContent(ctx context.Context, k *keys, id uint64, check func(*os.File, *keys) error) error {
	plain, err := os.Open(d.contentPath(id))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer func() { _ = plain.Close() }()
	if sealed, err := isSealed(plain); err != nil {
		return err
	} else if sealed {
		if check == nil {
			return nil
		}
		return check(plain, k)
	}
	ctx, span := tracing.Start(ctx, "working copy seal")
	defer span.End()
	tmp := d.contentPath(id) + tmpSuffix
	f, err := os.OpenFile(tmp, os.O_RDWR|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	err = func() error {
		s, err := createSealed(f, k)
		if err != nil {
			return err
		}
		if _, err := io.Copy(&writer{s: s}, ctxReader{ctx, plain}); err != nil {
			return err
		}
		return f.Sync()
	}()
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		// Windows can't replace a file that's open.
		_ = plain.Close()
		err = os.Rename(tmp, d.contentPath(id))
	}
	if err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

// ctxReader reads from r until ctx is done.
type ctxReader struct {
	ctx context.Context
	r   io.Reader
}

func (c ctxReader) Read(p []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	return c.r.Read(p)
}

// checkKey returns errOtherKey if f, sealed content, has blocks and none
// opens under k. One is enough: a crash tears at most the blocks being
// written, and the rest still open, as Leftover reads them.
func checkKey(f *os.File, k *keys) error {
	s, _, err := openTorn(f, k)
	if err != nil {
		return err
	}
	b, done := buffer(blockSize)
	defer done()
	blocks := (s.size + blockSize - 1) / blockSize
	for i := range blocks {
		err := s.readInto(context.Background(), i, b[:min(blockSize, s.size-i*blockSize)])
		if err == nil {
			return nil
		}
		if !errors.Is(err, errUnsealed) {
			return err
		}
	}
	if blocks > 0 {
		return errOtherKey
	}
	return nil
}

// isSealed says whether f is sealed content: it has a sealed file's header.
// That's so even if its blocks are torn, or sealed under another key, so
// sealed content is never sealed again as if it were plaintext.
func isSealed(f *os.File) (bool, error) {
	_, err := readHeader(f)
	if errors.Is(err, errUnsealed) {
		return false, nil
	}
	return err == nil, err
}

// Leftover is the content of a Working copy a crash left. A crash can tear
// the block a write was sealing, which then doesn't open, so a Leftover
// reads each block that doesn't open as zeros, and counts it as lost
// (ADR 0014 accepts that a Recovered copy may be torn).
type Leftover struct {
	ctx context.Context
	s   *sealedFile

	mu sync.Mutex
	// lost holds the blocks that didn't open, and torn is set if the last
	// was torn short.
	lost map[int64]bool
	torn bool
}

// ReadAt reads as io.ReaderAt does. A sparse leftover's blocks never
// written read from its base, and those whose chunks are lost read as
// zeros, and count as lost too.
func (l *Leftover) ReadAt(p []byte, off int64) (int, error) {
	return l.s.readAt(l.ctx, p, off, func(i int64) {
		l.mu.Lock()
		l.lost[i] = true
		l.mu.Unlock()
	})
}

// Lost is how many blocks of 4 KiB were lost, of those read so far.
func (l *Leftover) Lost() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	n := len(l.lost)
	if l.torn {
		n++
	}
	return n
}

// Size is the content's size.
func (l *Leftover) Size() int64 { return l.s.Size() }

// Close closes the content.
func (l *Leftover) Close() error { return l.s.Close() }

// OpenLeftover opens the content of a leftover Working copy, which
// Leftovers has listed. A sparse one reads its blocks never written from
// its saved base, through ctx.
func (d *Dir) OpenLeftover(ctx context.Context, id uint64) (*Leftover, error) {
	k, err := d.key()
	if err != nil {
		return nil, err
	}
	b, err := d.loadBase(ctx, k, id)
	if err != nil {
		return nil, err
	}
	sources, _ := d.sources()
	if b != nil && sources == nil {
		return nil, fmt.Errorf("opening Working copy %d: it's sparse, and there's nothing to read its base from", id)
	}
	f, err := os.Open(d.contentPath(id))
	if err != nil {
		return nil, fmt.Errorf("opening Working copy %d: %w", id, err)
	}
	s, torn, err := openTorn(f, k)
	if err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("opening Working copy %d: %w", id, err)
	}
	if b != nil {
		s.src, s.horizon = sources(b.pieces, b.size, ForRecovery), min(b.horizon, s.size)
	}
	return &Leftover{ctx: ctx, s: s, lost: map[int64]bool{}, torn: torn}, nil
}

// RemoveLeftover deletes a leftover Working copy. It deletes the state
// first, so a copy whose content can't be deleted isn't recovered again.
func (d *Dir) RemoveLeftover(id uint64) error {
	for _, p := range []string{d.statePath(id), d.contentPath(id), d.basePath(id)} {
		if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("removing Working copy %d: %w", id, err)
		}
	}
	return nil
}

// Close closes every Copy's file, for when the client stops, or the Volume
// was rolled back, and lets no other be filled. It deletes nothing: a dirty
// Copy stays on disk, and is a leftover from then on, to be recovered.
// Windows can't delete a file that's open, so the files must be closed
// before then. It waits for what's using each Copy.
func (d *Dir) Close() {
	d.mu.Lock()
	d.closed.Store(true)
	copies := d.copies
	d.copies = map[uint64]*Copy{}
	d.mu.Unlock()
	// Without d.mu, which is taken after a Copy's own lock. A Copy being
	// filled meanwhile finds the Dir closed, or is closed here after.
	for _, c := range copies {
		c.mu.Lock()
		c.closeLocked()
		c.mu.Unlock()
	}
}

// subPrefix starts the name of a Dir's folder inside another: see NewSub.
const subPrefix = "incarnation-"

// NewSub returns a new Dir in a folder of its own inside d's, with d's key,
// for the files of the Volume's next Incarnation, whose IDs may be those of
// other files (ADR 0027). If its folder can't be made, it returns the
// error with the Dir, whose Copies then can't be filled.
func (d *Dir) NewSub() (*Dir, error) {
	b := make([]byte, 8)
	_, _ = rand.Read(b) // never fails
	name := subPrefix + hex.EncodeToString(b)
	d.mu.Lock()
	if d.subs == nil {
		d.subs = map[string]bool{}
	}
	d.subs[name] = true
	d.mu.Unlock()
	sub := &Dir{root: filepath.Join(d.root, name), copies: map[uint64]*Copy{}}
	sub.keys.Store(d.keys.Load())
	if err := os.MkdirAll(sub.root, 0o700); err != nil {
		return sub, fmt.Errorf("creating the Working copies' folder: %w", err)
	}
	return sub, nil
}

// Subs opens the folders earlier runs' NewSub made inside d's, with d's
// key, for their leftovers to be recovered. It leaves out those this run
// made, which may be in use.
func (d *Dir) Subs() ([]*Dir, error) {
	entries, err := os.ReadDir(d.root)
	if err != nil {
		return nil, fmt.Errorf("listing the Working copies' folders: %w", err)
	}
	var subs []*Dir
	var errs []error
	for _, e := range entries {
		d.mu.Lock()
		mine := d.subs[e.Name()]
		d.mu.Unlock()
		if mine || !e.IsDir() || !strings.HasPrefix(e.Name(), subPrefix) {
			continue
		}
		sub, err := OpenDir(filepath.Join(d.root, e.Name()))
		if err != nil {
			errs = append(errs, err)
			continue
		}
		sub.keys.Store(d.keys.Load())
		subs = append(subs, sub)
	}
	return subs, errors.Join(errs...)
}

// RemoveIfEmpty deletes the Dir's folder, if nothing is left in it.
func (d *Dir) RemoveIfEmpty() { _ = os.Remove(d.root) }

// SetPaths records where each file with unsaved changes is, as path gives
// it, for recovery. A file path doesn't know keeps the path it has.
func (d *Dir) SetPaths(path func(id uint64) ([]string, error)) {
	d.mu.Lock()
	copies := make([]*Copy, 0, len(d.copies))
	for _, c := range d.copies {
		copies = append(copies, c)
	}
	d.mu.Unlock()
	for _, c := range copies {
		if v, ok := c.View(); !ok || !v.Dirty {
			continue
		}
		if p, err := path(c.id); err == nil {
			_ = c.SetPath(p) // else it's recovered by the path it has
		}
	}
}

func (d *Dir) contentPath(id uint64) string {
	return filepath.Join(d.root, strconv.FormatUint(id, 10))
}

func (d *Dir) statePath(id uint64) string {
	return filepath.Join(d.root, strconv.FormatUint(id, 10)+".json")
}

// setAside renames a leftover's files out of the way of a new Working copy
// of the same file, to keptPrefix, the ID and the time: one that can't be
// read, or whose recovery failed. They're kept for someone to look at, as
// the README says; nothing reads them again.
func (d *Dir) setAside(id uint64) error {
	kept := filepath.Join(d.root, fmt.Sprintf("%s%d-%d", keptPrefix, id, time.Now().UnixNano()))
	for _, p := range [][2]string{{d.contentPath(id), kept}, {d.statePath(id), kept + ".json"}, {d.basePath(id), kept + baseSuffix}} {
		if err := os.Rename(p[0], p[1]); err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("setting aside the leftover of Working copy %d: %w", id, err)
		}
	}
	return nil
}

func (d *Dir) remove(id uint64) {
	_ = os.Remove(d.contentPath(id))
	_ = os.Remove(d.statePath(id))
	_ = os.Remove(d.basePath(id))
}

// Len returns how many Working copies the Dir holds: open, or dirty and
// waiting for the next writer.
func (d *Dir) Len() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return len(d.copies)
}

// Acquire returns the file's Copy, holding a reference to it until Release.
// The Copy may not have content yet: see Fill. A closed Dir's is never
// filled, nor kept in d, where it would hide a leftover.
func (d *Dir) Acquire(id uint64) *Copy {
	d.mu.Lock()
	defer d.mu.Unlock()
	c := d.copies[id]
	if c == nil {
		c = &Copy{dir: d, id: id}
		if !d.closed.Load() {
			d.copies[id] = c
		}
	}
	c.refs++
	return c
}

// Peek returns the file's Copy if it has content, holding a reference as
// Acquire does, or nil.
func (d *Dir) Peek(id uint64) *Copy {
	d.mu.Lock()
	defer d.mu.Unlock()
	c := d.copies[id]
	if c == nil || !c.hasContent() {
		return nil
	}
	c.refs++
	return c
}

// Release drops a reference. When the last goes, a Copy with nothing to
// commit, or abandoned, is deleted; a dirty one stays, to be committed by
// the next writer or recovered after a restart. d.mu isn't held while waiting for c.mu,
// which a read of a sparse Copy holds while it fetches chunks: every other
// file's Acquire, Peek and Release would wait too.
func (d *Dir) Release(c *Copy) {
	d.mu.Lock()
	c.refs--
	last := c.refs == 0
	d.mu.Unlock()
	if !last {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	d.mu.Lock()
	defer d.mu.Unlock()
	if c.refs > 0 || c.state.Dirty && !c.Abandoned() || d.copies[c.id] != c {
		return // taken again meanwhile, or already gone
	}
	// A Copy never filled made no files: any there are a leftover's, kept.
	made := c.content != nil
	c.closeLocked()
	if made {
		d.remove(c.id)
	}
	delete(d.copies, c.id)
}

// Abandon says the file with the ID is gone, and its changes aren't to be
// saved. Its Copy, if it has one, still reads and writes for those holding
// it, but is deleted at the last Release, and a crash leaves nothing of it
// to recover. The caller mustn't Commit it. Saving that for a crash waits
// for what's using the Copy, such as a read fetching a chunk. If ctx ends
// first, Abandon returns its error, and it's saved once that's done.
func (d *Dir) Abandon(ctx context.Context, id uint64) error {
	d.mu.Lock()
	c := d.copies[id]
	if c == nil {
		d.mu.Unlock()
		return nil
	}
	c.refs++
	d.mu.Unlock()
	c.abandoned.Store(true)
	saved := make(chan error, 1)
	go func() {
		err := c.saveAbandoned()
		d.Release(c)
		saved <- err
	}()
	select {
	case err := <-saved:
		return err
	case <-ctx.Done():
		return fmt.Errorf("waiting to abandon Working copy %d: %w", id, ctx.Err())
	}
}

// saveAbandoned saves the State of a Copy just abandoned, if it has content.
func (c *Copy) saveAbandoned() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.content == nil {
		return nil
	}
	return c.saveLocked()
}

// Copy is one file's Working copy.
type Copy struct {
	dir  *Dir
	id   uint64
	refs int // guarded by dir.mu

	// committing makes one Commit at a time, so a flush during another's
	// Commit waits, then commits what changed meanwhile.
	committing sync.Mutex

	// mu is taken before dir.mu, never after it.
	mu      sync.RWMutex
	content *sealedFile
	// filled says whether content isn't nil, for reading without mu.
	filled atomic.Bool
	// abandoned is set by Abandon, for good.
	abandoned atomic.Bool
	// based is a sparse Copy's base, as saved beside it, or nil, and
	// unsaved says its horizon was lowered but couldn't be saved yet.
	based   *base
	unsaved bool
	state   State
	// written is when the content was last written or truncated.
	written time.Time
	// view is what View returns, replaced under mu by publishLocked
	// whenever it changes, so a listing can read it without waiting for
	// mu, which a write to a sparse Copy holds while it fetches a chunk
	// (#380). It's nil while the Copy has no content.
	view atomic.Pointer[View]
	// writes counts writes and truncations, replaced counts the times the
	// content was replaced, and holds counts calls to HoldTimes, so that a
	// Commit, which doesn't hold mu while it runs, can tell what happened
	// meanwhile.
	writes, replaced, holds uint64

	// dmu guards base, dirty and forgets. It's taken while holding mu,
	// for reading or writing.
	dmu sync.Mutex
	// base is the content's pieces as a Commit last cut them, or as the
	// Copy was filled from, and dirty the bytes written since, so that the
	// next Commit cuts again only those (#370). base is nil when the next
	// Commit must cut the whole file. Neither is saved, so a Recovered
	// copy is cut whole.
	base  *chunked
	dirty spans
	// forgets counts the times base was dropped, so that a Commit, which
	// cuts without holding mu, keeps its pieces only if nothing made them
	// useless meanwhile.
	forgets uint64
	// lastCut is what the last cut did, for tests.
	lastCut cutStats

	// afterSnapshot, if not nil, is called once a Commit's first snapshot
	// is taken: a test's way to write while the Commit cuts.
	afterSnapshot func()
}

// cutStats is what a Commit's cut did: whether it cut only what changed,
// how many bytes it cut, and how many its snapshot copied.
type cutStats struct {
	partly        bool
	bytes, copied int64
}

// Observer is told how long each Commit took to cut a Working copy into
// chunks.
type Observer interface {
	ObserveChunking(ctx context.Context, d time.Duration)
}

// ErrSavedElsewhere, wrapped in the error a Commit's function returns, says
// it saved the changes somewhere other than the file, such as a Conflicted
// copy.
var ErrSavedElsewhere = errors.New("the changes were saved elsewhere")

// ErrNoContent is returned by reads and writes of a Copy with no content.
var ErrNoContent = errors.New("the Working copy has no content")

// hasContent says whether the Copy has content, without taking c.mu, so
// Peek can ask holding d.mu.
func (c *Copy) hasContent() bool { return c.filled.Load() }

// Abandoned says whether the Copy's changes aren't to be saved (Abandon).
func (c *Copy) Abandoned() bool { return c.abandoned.Load() }

// HasContent says whether the Copy has been filled.
func (c *Copy) HasContent() bool { return c.hasContent() }

// Fill gives the Copy content if it has none: fill writes the current
// Generation's content, or with fill nil the Copy starts empty, as after an
// overwrite. It does nothing if the Copy already has content. Filled with
// content, the Copy's first Commit cuts the whole file: see FillFrom.
func (c *Copy) Fill(st State, fill func(w io.Writer) error) error {
	return c.FillFrom(st, nil, fill)
}

// FillSparse gives the Copy content if it has none, as Fill does, but
// copies none of it (#371): the content is size bytes in pieces, as of
// st's Generation, and blocks not yet written read from the Dir's Sources.
// The pieces are saved beside the copy, for recovery. With them as its
// base, the Copy's first Commit cuts only what changed, as FillFrom's
// does. It returns ErrNotSparse if the Dir has no Sources, or the pieces
// don't cover the content: the caller can fill it whole instead.
func (c *Copy) FillSparse(ctx context.Context, st State, pieces []Piece, size int64) error {
	sources, log := c.dir.sources()
	if sources == nil || size <= 0 || !covers(pieces, size) {
		return ErrNotSparse
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	defer c.publishLocked()
	if c.content != nil {
		return nil
	}
	if c.dir.closed.Load() {
		return ErrClosed
	}
	k, err := c.dir.key()
	if err != nil {
		return err
	}
	if err := c.dir.setAside(c.id); err != nil {
		return err
	}
	b := &base{generation: st.Generation, size: size, horizon: size, pieces: pieces}
	f, err := os.OpenFile(c.dir.contentPath(c.id), os.O_RDWR|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return fmt.Errorf("creating Working copy %d: %w", c.id, err)
	}
	s, err := createSealed(f, k)
	if err == nil {
		makeSparse(ctx, f, log)
		if err = ctx.Err(); err == nil {
			err = f.Truncate(storedSize(size))
		}
		if err == nil {
			err = c.dir.saveBase(ctx, k, c.id, b)
		}
	}
	if err != nil {
		_ = f.Close()
		c.dir.remove(c.id)
		return fmt.Errorf("filling Working copy %d: %w", c.id, err)
	}
	s.size, s.src, s.horizon = size, sources(pieces, size, ForCopy), size
	st.ID = c.id
	st.Dirty = false
	c.content, c.based = s, b
	c.state = st
	c.replaced++
	c.forget()
	if fits(pieces, size) {
		c.dmu.Lock()
		c.base = &chunked{pieces: pieces, size: size}
		c.dmu.Unlock()
	}
	if err := c.saveLocked(); err != nil {
		c.closeLocked()
		c.based = nil
		c.forget()
		c.dir.remove(c.id)
		return err
	}
	// Only now: Peek, which doesn't wait for c.mu, mustn't find content
	// a failed save is about to remove.
	c.filled.Store(true)
	return nil
}

// FillFrom is Fill, given pieces, the extents of the content fill writes,
// so that even the Copy's first Commit cuts only what changed (#370). They
// are used only if they cover exactly the content fill wrote, in pieces
// of the sizes Chunk cuts. Pieces another chunker cut would only make a
// Commit's pieces differ from a full cut's, which costs some
// deduplication, not content: each piece is still its bytes' hash.
func (c *Copy) FillFrom(st State, pieces []Piece, fill func(w io.Writer) error) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	defer c.publishLocked()
	if c.content != nil {
		return nil
	}
	if c.dir.closed.Load() {
		return ErrClosed
	}
	k, err := c.dir.key()
	if err != nil {
		return err
	}
	if err := c.dir.setAside(c.id); err != nil {
		return err
	}
	f, err := os.OpenFile(c.dir.contentPath(c.id), os.O_RDWR|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return fmt.Errorf("creating Working copy %d: %w", c.id, err)
	}
	s, err := createSealed(f, k)
	if err == nil && fill != nil {
		err = fill(&writer{s: s})
	}
	if err != nil {
		_ = f.Close()
		c.dir.remove(c.id)
		return fmt.Errorf("filling Working copy %d: %w", c.id, err)
	}
	st.ID = c.id
	st.Dirty = false
	c.content, c.based = s, nil
	c.state = st
	c.replaced++
	c.forget()
	if fill == nil {
		pieces = nil
	}
	if fill == nil || fits(pieces, s.Size()) {
		c.dmu.Lock()
		c.base = &chunked{pieces: pieces, size: s.Size()}
		c.dmu.Unlock()
	}
	if err := c.saveLocked(); err != nil {
		c.closeLocked()
		c.dir.remove(c.id)
		return err
	}
	c.filled.Store(true)
	return nil
}

// WriteAt writes p at off, and marks the Copy dirty. ctx is for reading
// what a sparse Copy's partly written blocks held.
func (c *Copy) WriteAt(ctx context.Context, p []byte, off int64) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	defer c.publishLocked()
	if c.content == nil {
		return 0, ErrNoContent
	}
	if err := c.dirtyLocked(); err != nil {
		return 0, err
	}
	c.writes++
	size := c.content.Size()
	if err := c.growingLocked(ctx, off+int64(len(p))); err != nil {
		return 0, fmt.Errorf("writing Working copy %d: %w", c.id, err)
	}
	changes := c.content.changes
	n, err := c.content.writeAt(ctx, p, off)
	c.wroteLocked(changes)
	if err != nil {
		c.forget()
		return n, fmt.Errorf("writing Working copy %d: %w", c.id, err)
	}
	// Writing past the end leaves a gap that reads as zeros.
	c.dmu.Lock()
	c.dirty = c.dirty.add(min(off, size), off+int64(n))
	c.dmu.Unlock()
	return n, nil
}

// Truncate changes the size, and marks the Copy dirty. ctx is for reading
// what a sparse Copy's block cut short held. Shrinking a sparse Copy below
// its horizon saves the lower horizon, so the blocks a later growth leaves
// as holes read as zeros after a crash too.
func (c *Copy) Truncate(ctx context.Context, size int64) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	defer c.publishLocked()
	if c.content == nil {
		return ErrNoContent
	}
	if err := c.dirtyLocked(); err != nil {
		return err
	}
	c.writes++
	old := c.content.Size()
	if err := c.growingLocked(ctx, size); err != nil {
		return fmt.Errorf("truncating Working copy %d: %w", c.id, err)
	}
	changes := c.content.changes
	err := c.content.truncate(ctx, size)
	c.wroteLocked(changes)
	if b := c.based; b != nil && c.content.horizon < b.horizon {
		// The lower horizon is saved once the content is cut, as a
		// leftover's horizon is at most its size: a crash between reads
		// the same. If it can't be, the next growth tries again first.
		lower := *b
		lower.horizon = c.content.horizon
		c.based = &lower
		_ = c.saveBaseLocked(ctx)
	}
	if err != nil {
		c.forget()
		return fmt.Errorf("truncating Working copy %d: %w", c.id, err)
	}
	c.dmu.Lock()
	defer c.dmu.Unlock()
	switch {
	case size > old:
		c.dirty = c.dirty.add(old, size)
	case size < c.dirty.end():
		// Shrinking past bytes written is rare enough that the next Commit
		// cuts the whole file.
		c.forgetLocked()
	}
	return nil
}

// ReadAt reads as io.ReaderAt does. ctx is for reading a sparse Copy's
// blocks never written.
func (c *Copy) ReadAt(ctx context.Context, p []byte, off int64) (int, error) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if c.content == nil {
		return 0, ErrNoContent
	}
	n, err := c.content.readAt(ctx, p, off, nil)
	if err != nil && !errors.Is(err, io.EOF) {
		return n, fmt.Errorf("reading Working copy %d: %w", c.id, err)
	}
	return n, err // io.EOF stays bare, as io.ReaderAt says
}

// Stat returns the content's size and the time it was last written.
func (c *Copy) Stat() (int64, time.Time, error) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if c.content == nil {
		return 0, time.Time{}, ErrNoContent
	}
	fi, err := c.content.f.Stat()
	if err != nil {
		return 0, time.Time{}, fmt.Errorf("checking Working copy %d: %w", c.id, err)
	}
	return c.content.Size(), fi.ModTime(), nil
}

// View is what a listing shows of a Copy: whether it's dirty, its size,
// when it was last written, and the times held for the next Commit.
type View struct {
	Dirty bool
	// Generation is the one the content is based on.
	Generation uint64
	Size       int64
	// Written is zero if the content hasn't been written since the Copy
	// was filled.
	Written time.Time
	Times   Times
}

// View returns what a listing shows of the Copy, and false if it has no
// content. Unlike State and Stat, it never waits: not even for a write
// fetching a chunk (#380). It's as of the last change that finished.
func (c *Copy) View() (View, bool) {
	v := c.view.Load()
	if v == nil {
		return View{}, false
	}
	return *v, true
}

// wroteLocked notes the time as when the content was last changed, after
// a write or truncation, if it changed the content file: changes is the
// file's count of changes from before. One that failed counts if it got as
// far as trying to change the file, as it may have changed some of it; one
// that failed before then, or changed nothing, such as a truncation to the
// same size, keeps the time it had. c.mu is held, for writing.
func (c *Copy) wroteLocked(changes uint64) {
	if c.content != nil && c.content.changes != changes {
		c.written = time.Now()
	}
}

// publishLocked replaces what View returns. c.mu is held, for writing.
func (c *Copy) publishLocked() {
	if c.content == nil {
		c.view.Store(nil)
		return
	}
	c.view.Store(&View{Dirty: c.state.Dirty, Generation: c.state.Generation, Size: c.content.Size(), Written: c.written, Times: c.state.Times})
}

// State returns what's known of the Copy.
func (c *Copy) State() State {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.state
}

// Touch notes now as when the content was last changed, if the Copy is
// dirty, and reports whether it did, for a change the content file doesn't
// show: filling it empty in place of content the server holds, or a
// truncation to the same size (#407). Unlike HoldTimes, later writes move
// the time on.
func (c *Copy) Touch() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	defer c.publishLocked()
	if c.content == nil || !c.state.Dirty {
		return false
	}
	c.written = time.Now()
	return true
}

// HoldTimes holds t for the next Commit, over any times held already, if
// the Copy is dirty, and reports whether it did. Times held win over later
// writes: the Commit sets them, not the time it's made.
func (c *Copy) HoldTimes(t Times) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	defer c.publishLocked()
	if c.content == nil || !c.state.Dirty {
		return false
	}
	c.state.Times = c.state.Times.over(t)
	c.holds++
	return true
}

// TakeTimes returns the times held and forgets them, if the Copy is clean.
// Such times were held while a Commit ran, too late for it, and no write
// since will bring another: the caller must send them itself.
func (c *Copy) TakeTimes() (Times, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	defer c.publishLocked()
	t := c.state.Times
	if c.state.Dirty || t.IsZero() {
		return Times{}, false
	}
	c.state.Times = Times{}
	return t, true
}

// Commit runs commit with a snapshot of the content and its pieces, and
// records its result. Reads and writes go on while commit runs. On success
// the Copy is based on the Generation commit returns, and clean unless it
// was written meanwhile. If commit's error wraps ErrSavedElsewhere, the
// content is dropped, as Discard does, unless it was written meanwhile:
// then it stays dirty, so its next Commit saves those writes too. If the
// content was replaced meanwhile, as by Discard, the result isn't
// recorded. The State commit gets carries the times held, which are
// forgotten once committed or saved elsewhere, unless more were held
// meanwhile. A clean Copy commits nothing.
//
// The pieces are those a full cut of the snapshot gives, but once the
// Copy has a base, the pieces of its last Commit or of the content it was
// filled from, Commit cuts again only the chunks around what was written
// since, unless more than half the file was (#370). The snapshot then
// holds only those chunks, unless with the room the chunker needs to read
// ahead they're more than half the file. A cut that needs more of the
// content than the snapshot holds copies it, if it hasn't been written
// since; if it has, Commit cuts the whole file from a new snapshot. So
// does commit returning an error that wraps errMoved, which a read of
// such content gives: once, as commit may have saved something already.
// If the content was replaced by then, as by an overwrite, Commit commits
// nothing, and returns the error: the content now isn't this Commit's to
// save. obs, if not nil, is told how long the cuts took.
func (c *Copy) Commit(ctx context.Context, obs Observer, commit func(content io.ReaderAt, size int64, pieces []Piece, st State) (uint64, error)) error {
	c.committing.Lock()
	defer c.committing.Unlock()
	// took is how long the cuts took, and cut says one ran: on Windows,
	// a small cut can take no time the clock shows.
	var took time.Duration
	var cut bool
	defer func() {
		if obs != nil && cut {
			obs.ObserveChunking(ctx, took)
		}
	}()
	snap, err := c.snapshot(ctx, false, nil)
	if err != nil || snap == nil {
		return err
	}
	if c.afterSnapshot != nil {
		c.afterSnapshot()
	}
	start := time.Now()
	pieces, err := c.cut(ctx, snap)
	took, cut = time.Since(start), true
	var gen uint64
	if err == nil {
		gen, err = commit(snap.content, snap.size, pieces, snap.st)
	}
	if errors.Is(err, errMoved) && snap.base != nil {
		// Written where the cut, or commit, had to read past the snapshot:
		// cut it all, unless the content was replaced.
		replaced := snap.replaced
		snap.close()
		again, serr := c.snapshot(ctx, true, &replaced)
		if serr != nil {
			return serr
		}
		if again == nil {
			return err
		}
		snap = again
		start := time.Now()
		pieces, err = c.cut(ctx, snap)
		took += time.Since(start)
		if err == nil {
			gen, err = commit(snap.content, snap.size, pieces, snap.st)
		}
	}
	defer snap.close()

	c.mu.Lock()
	defer c.mu.Unlock()
	defer c.publishLocked()
	switch {
	case c.replaced != snap.replaced:
		return err
	case errors.Is(err, ErrSavedElsewhere):
		if c.writes == snap.writes {
			c.discardLocked()
		} else if c.holds == snap.holds {
			c.state.Times = Times{}
		}
		return err
	case err != nil:
		return err
	}
	if c.holds == snap.holds {
		c.state.Times = Times{}
	}
	c.state.Generation = gen
	c.state.Dirty = c.writes != snap.writes
	c.rebaseLocked(ctx, gen, snap.size, pieces)
	return c.saveLocked()
}

// rebaseLocked makes a sparse Copy's blocks never written read from the
// Generation just committed, of size bytes in pieces, rather than the one
// it was filled from. Those blocks hold the same bytes in both, and the
// new one's chunks are those the Volume keeps, while the old one's may be
// deleted 31 days after a Commit replaced them (ADR 0022), long before a
// mail client closes its mailbox. If the new base can't be saved, the old
// one, still saved, stays. c.mu is held.
func (c *Copy) rebaseLocked(ctx context.Context, gen uint64, size int64, pieces []Piece) {
	if c.based == nil || c.content == nil {
		return
	}
	sources, log := c.dir.sources()
	if sources == nil {
		return
	}
	b := &base{generation: gen, size: size, horizon: min(c.content.horizon, size), pieces: pieces}
	k, err := c.dir.key()
	if err == nil {
		err = c.dir.saveBase(ctx, k, c.id, b)
	}
	if err != nil {
		log.WarnContext(ctx, "can't move a Working copy's base to the Generation just committed: it reads from the one before, whose chunks may go 31 days after this Commit",
			slog.Uint64("generation", gen), slog.Any("err", err))
		return
	}
	c.based, c.unsaved = b, false
	c.content.src, c.content.horizon = sources(pieces, size, ForCopy), b.horizon
}

// saveBaseLocked saves c.based, a sparse Copy's base, and notes whether
// it's unsaved. c.mu is held.
func (c *Copy) saveBaseLocked(ctx context.Context) error {
	k, err := c.dir.key()
	if err == nil {
		err = c.dir.saveBase(ctx, k, c.id, c.based)
	}
	c.unsaved = err != nil
	return err
}

// growingLocked saves a sparse Copy's lowered horizon, if it couldn't be
// when it was lowered, before the content grows to end: past the horizon
// the new blocks are holes, which after a crash would otherwise read what
// the truncation removed. c.mu is held.
func (c *Copy) growingLocked(ctx context.Context, end int64) error {
	if !c.unsaved || end <= c.content.Size() {
		return nil
	}
	return c.saveBaseLocked(ctx)
}

// snapshot is a copy of a Working copy's content for a Commit to read
// while writes go on, with the State and counts it was taken at.
type snapshot struct {
	content interface {
		io.ReaderAt
		Close() error
	}
	name string
	size int64
	st   State
	// base and changed are what a Commit cutting only what changed needs;
	// base is nil if it cuts the whole file. part is the content if it's a
	// partial snapshot, and copied how many bytes of content it copied.
	base    *chunked
	changed spans
	part    *partial
	copied  int64

	writes, replaced, holds, forgets uint64
}

// close closes and deletes the snapshot's file.
func (s *snapshot) close() {
	_ = s.content.Close()
	_ = os.Remove(s.name)
}

// cut returns the snapshot's pieces: those of the ranges changed, cut
// again, and the base's elsewhere, or with no base, those of all of it.
// The Copy keeps them as its base for the next Commit, unless the content
// was replaced or the base dropped meanwhile.
func (c *Copy) cut(ctx context.Context, s *snapshot) (pieces []Piece, err error) {
	_, span := tracing.Start(ctx, "chunking")
	cut := s.size
	defer func() {
		if span.IsRecording() {
			span.SetAttributes(attribute.Int64("flarefs.bytes", cut), attribute.Int64("flarefs.size", s.size),
				attribute.Int("flarefs.pieces", len(pieces)), attribute.Bool("flarefs.partial", s.base != nil))
			if s.part != nil {
				span.SetAttributes(attribute.Int64("flarefs.extra_bytes", s.part.extra))
			}
		}
		tracing.End(span, &err)
	}()
	tracing.SetID(span, c.id)
	if s.base == nil {
		pieces, err = Chunk(io.NewSectionReader(s.content, 0, s.size))
	} else {
		pieces, cut, err = rechunk(s.content, s.size, s.base, s.changed)
	}
	if err != nil {
		return nil, err
	}
	if !covers(pieces, s.size) {
		return nil, fmt.Errorf("cutting Working copy %d: the pieces don't cover its %d bytes", c.id, s.size)
	}
	copied := s.copied
	if s.part != nil {
		copied = s.part.copied
	}
	c.dmu.Lock()
	if c.forgets == s.forgets {
		c.base = &chunked{pieces: pieces, size: s.size}
	}
	c.lastCut = cutStats{partly: s.base != nil, bytes: cut, copied: copied}
	c.dmu.Unlock()
	return pieces, nil
}

// snapshot copies dirty content to a file of its own, and returns it with
// the State and counts it was taken at. It returns nil if there's nothing
// to commit. Writes wait for the copy, but reads go on. The snapshot is
// the sealed file copied as it is, so it opens under the same key. Unless
// whole is set, and if the Copy has a base, it's for a cut of only what
// changed, and copies only the blocks that cut reads, unless they're more
// than half the file, and more if a read needs them, while that's still
// the content of the snapshot. Either way the bytes written are no longer
// dirty: the snapshot's cut is the new base. If replaced isn't nil, it
// returns nil if the content was replaced since that count.
func (c *Copy) snapshot(ctx context.Context, whole bool, replaced *uint64) (s *snapshot, err error) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if c.content == nil || !c.state.Dirty || (replaced != nil && c.replaced != *replaced) {
		return nil, nil
	}
	_, span := tracing.Start(ctx, "snapshot")
	defer func() {
		if span.IsRecording() && s != nil {
			copied := s.copied
			if s.part != nil {
				copied = s.part.copied
			}
			span.SetAttributes(attribute.Int64("flarefs.bytes", copied), attribute.Bool("flarefs.partial", s.part != nil))
		}
		tracing.End(span, &err)
	}()
	tracing.SetID(span, c.id)
	k, err := c.dir.key()
	if err != nil {
		return nil, err
	}
	size := c.content.Size()
	s = &snapshot{size: size, st: c.state, writes: c.writes, replaced: c.replaced, holds: c.holds}
	c.dmu.Lock()
	if base := c.base; base != nil && !whole {
		if changed := base.changed(size, c.dirty); base.partly(size, changed) {
			s.base, s.changed = base, changed
		}
	}
	c.base, c.dirty = nil, nil
	s.forgets = c.forgets
	c.dmu.Unlock()

	f, err := os.CreateTemp(c.dir.root, snapshotPrefix+"*")
	if err != nil {
		return nil, fmt.Errorf("creating a snapshot of Working copy %d: %w", c.id, err)
	}
	s.name = f.Name()
	var regions spans
	if s.base != nil {
		regions = s.base.regions(size, s.changed)
	}
	switch {
	case c.content.src != nil:
		err = c.copySparse(ctx, f, s, regions)
	case s.base == nil || 2*regions.total() > size:
		err = c.copyAll(f, k, s)
	default:
		err = c.copyPart(f, s, regions)
	}
	if err != nil {
		_ = f.Close()
		_ = os.Remove(f.Name())
		return nil, fmt.Errorf("taking a snapshot of Working copy %d: %w", c.id, err)
	}
	return s, nil
}

// copySparse copies to f the header and the blocks written, each where it
// is in the content, leaving the rest holes, which read from the same
// source as the Copy's, through ctx (#371). The source is immutable, so
// only written blocks can change meanwhile. For a cut of only what
// changed, it copies just the written blocks of regions, and copies others
// when a read needs them, as a partial snapshot does: while they're still
// as they were, or failing with errMoved. c.mu is held for reading.
func (c *Copy) copySparse(ctx context.Context, f *os.File, s *snapshot, regions spans) error {
	sources, log := c.dir.sources()
	makeSparse(ctx, f, log)
	header := make([]byte, headerSize)
	if _, err := c.content.f.ReadAt(header, 0); err != nil {
		return err
	}
	if _, err := f.WriteAt(header, 0); err != nil {
		return err
	}
	blocks := (s.size + blockSize - 1) / blockSize
	written := c.content.present.cut(blocks)
	now := written
	if s.base != nil {
		now = nil
		for _, r := range regions {
			for _, w := range written.within(r.start/blockSize, (r.end-1)/blockSize+1) {
				now = now.add(w.start, w.end)
			}
		}
	}
	var copied int64
	for _, r := range now {
		if _, err := copySlots(c.content.f, f, int64(headerSize)+r.start*slotSize, r.start, r.end-1, s.size); err != nil {
			return err
		}
		copied += min(r.end*blockSize, s.size) - r.start*blockSize
	}
	if err := f.Truncate(storedSize(s.size)); err != nil {
		return err
	}
	snap := &sealedFile{f: f, aead: c.content.aead, size: s.size, src: c.content.src, horizon: c.content.horizon}
	if s.base != nil {
		// The cut reads around each change, which a source of its own
		// fetches at once, and nothing more: the Copy's source would fetch
		// ahead of the reads, by as much as their order, with the uploads',
		// happened to suggest.
		snap.src = sources(c.based.pieces, c.based.size, ForCommit)
		for _, r := range regions {
			first, end := r.start/blockSize, (r.end+blockSize-1)/blockSize
			for _, h := range (spans{{first, end}}).without(written) {
				start, stop := h.start*blockSize, min(h.end*blockSize, snap.horizon, s.size)
				snap.src.Prefetch(ctx, start, stop-start)
			}
		}
	}
	snap.pending = written.without(now)
	snap.fetch = func(ctx context.Context, first, last int64) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		c.mu.RLock()
		defer c.mu.RUnlock()
		c.dmu.Lock()
		moved := c.forgets != s.forgets || c.dirty.overlaps(first*blockSize, (last+1)*blockSize)
		c.dmu.Unlock()
		if moved || c.replaced != s.replaced || c.content == nil || c.content.Size() != s.size {
			return errMoved
		}
		_, err := copySlots(c.content.f, f, int64(headerSize)+first*slotSize, first, last, s.size)
		return err
	}
	s.content, s.copied = bound{ctx: ctx, s: snap}, copied
	return nil
}

// copyAll copies all of the content to f. c.mu is held for reading.
func (c *Copy) copyAll(f *os.File, k *keys, s *snapshot) error {
	// Copying file to file lets Linux use copy_file_range, which is from
	// the file's offset. Every other read and write gives its own offset,
	// and Commits are one at a time, so moving it races with nothing.
	if _, err := c.content.f.Seek(0, io.SeekStart); err != nil {
		return err
	}
	if _, err := io.Copy(f, c.content.f); err != nil {
		return err
	}
	content, err := openSealed(f, k)
	if err != nil {
		return err
	}
	s.content = content
	s.copied = s.size
	return nil
}

// copyPart copies to f the header, and the blocks of regions, the ranges
// a Commit that cuts only what changed reads. c.mu is held for reading.
func (c *Copy) copyPart(f *os.File, s *snapshot, regions spans) error {
	header := make([]byte, headerSize)
	if _, err := c.content.f.ReadAt(header, 0); err != nil {
		return err
	}
	if _, err := f.WriteAt(header, 0); err != nil {
		return err
	}
	p := &partial{f: f, aead: c.content.aead, size: s.size, end: int64(headerSize)}
	p.more = func(f *os.File, at, first, last int64) (int64, error) {
		return copySlots(c.content.f, f, at, first, last, s.size)
	}
	// Ranges a block apart would share it.
	var blocks spans
	for _, r := range regions {
		blocks = blocks.add(r.start/blockSize, (r.end-1)/blockSize+1)
	}
	for _, b := range blocks {
		if err := p.add(b.start, b.end-1); err != nil {
			return err
		}
	}
	// From here, more blocks are copied only while they're as they were.
	p.more = func(f *os.File, at, first, last int64) (int64, error) {
		c.mu.RLock()
		defer c.mu.RUnlock()
		c.dmu.Lock()
		moved := c.forgets != s.forgets || c.dirty.overlaps(first*blockSize, (last+1)*blockSize)
		c.dmu.Unlock()
		if moved || c.replaced != s.replaced || c.content == nil || c.content.Size() != s.size {
			return 0, errMoved
		}
		return copySlots(c.content.f, f, at, first, last, s.size)
	}
	s.content, s.part = p, p
	return nil
}

// Discard drops the content, as after an overwrite: the next write fills
// the Copy again from the current Generation. Once the Dir is closed, what
// it has on disk is a leftover, and is kept.
func (c *Copy) Discard() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.dir.closed.Load() {
		return
	}
	defer c.publishLocked()
	c.discardLocked()
}

// DiscardIfCleanBefore drops the content if it's clean and based on a
// Generation before gen, and reports whether it did. It checks and drops
// under one lock, so a write that finishes meanwhile is never lost.
func (c *Copy) DiscardIfCleanBefore(gen uint64) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.content == nil || c.state.Dirty || c.state.Generation >= gen {
		return false
	}
	defer c.publishLocked()
	c.discardLocked()
	return true
}

// discardLocked drops the content. c.mu is held.
func (c *Copy) discardLocked() {
	c.closeLocked()
	c.based, c.unsaved = nil, false
	c.state = State{}
	c.written = time.Time{}
	c.replaced++
	c.forget()
	c.dir.remove(c.id)
}

// SetPath records where the file is, for recovery.
func (c *Copy) SetPath(path []string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.state.Path = path
	if c.content == nil {
		return nil
	}
	return c.saveLocked()
}

// dirtyLocked marks the Copy dirty, saving that first so a crash leaves it
// to be recovered. c.mu is held.
func (c *Copy) dirtyLocked() error {
	if c.state.Dirty {
		return nil
	}
	c.state.Dirty = true
	if err := c.saveLocked(); err != nil {
		c.state.Dirty = false
		return err
	}
	return nil
}

// saveLocked saves the State: with nothing to commit, if the Copy is
// abandoned, so that the next start removes what a crash left. c.mu is held.
func (c *Copy) saveLocked() error {
	k, err := c.dir.key()
	if err != nil {
		return err
	}
	st := c.state
	st.Dirty = st.Dirty && !c.Abandoned()
	if err := c.dir.saveState(k, st); err != nil {
		return fmt.Errorf("saving Working copy %d's state: %w", c.id, err)
	}
	return nil
}

// saveState writes a Working copy's State, sealed, through a temporary
// file.
func (d *Dir) saveState(k *keys, st State) error {
	b, err := json.Marshal(st)
	if err != nil {
		return fmt.Errorf("encoding the state: %w", err)
	}
	tmp := d.statePath(st.ID) + tmpSuffix
	if err := os.WriteFile(tmp, k.sealState(st.ID, b), 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, d.statePath(st.ID)); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

// forget drops the base and the bytes written since, so the next Commit
// cuts the whole file. c.mu is held.
func (c *Copy) forget() {
	c.dmu.Lock()
	defer c.dmu.Unlock()
	c.forgetLocked()
}

// forgetLocked is forget, with c.dmu held too.
func (c *Copy) forgetLocked() {
	c.base, c.dirty = nil, nil
	c.forgets++
}

// closeLocked closes the content file. c.mu is held.
func (c *Copy) closeLocked() {
	if c.content != nil {
		_ = c.content.Close()
		c.content = nil
		c.filled.Store(false)
		c.view.Store(nil)
	}
}
