// Package work keeps Working copies: the local copy of a file being written,
// one per file however many Handles write it, from its first write until
// it's committed and closed (design review §3.2.6, ADR 0009). If another
// Session saves the file meanwhile, opens of the older Generation keep the
// Copy they have, and later ones share another (ADR 0043).
package work

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/andrewheberle/flarefs/client/internal/logattr"
	"github.com/andrewheberle/flarefs/client/internal/tracing"
	"github.com/andrewheberle/flarefs/client/internal/vfs"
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
	// Beside is where a try to save the changes beside the file, as a
	// Conflicted copy or a Recovered copy, last created it or was about to:
	// nil until one is tried, and again once one has saved them. A later
	// try of the same changes, even after a restart, starts from it, so
	// that one whose reply was lost makes no second copy (#629).
	Beside *Beside `json:"beside,omitempty"`
	// Times are those held for the Commit. They aren't saved, so a copy
	// left by a crash has none.
	Times Times `json:"-"`
	// Attributes are the file's from an overwrite (Copy.Overwrite), held
	// for the Commit, or nil for none. Each time some are held, they're a new
	// value here. Like Times, they aren't saved.
	Attributes *Attributes `json:"-"`
	// Doubts are the Commits of the changes that were sent, and whose
	// outcome isn't known, oldest first (#605). They aren't saved: after a
	// restart, the changes are recovered instead (ADR 0014).
	Doubts []Doubt `json:"-"`
	// TooMany is set if the content was last found to have too many chunks
	// to be saved, and hasn't changed since, so that the next start keeps it
	// without reading it or trying to save it again.
	TooMany *TooMany `json:"too_many,omitempty"`
	// Incomplete is set on a leftover once a Recovered copy of it was saved
	// without the chunks that were missing from the Volume, for a later start
	// to save a complete one if they're back. A client from before it
	// recovers the leftover again, as if nothing had been saved.
	Incomplete *Incomplete `json:"incomplete,omitempty"`
	// name is what Name returns, or "" for the ID.
	name string
}

// Incomplete says that a leftover was saved as a Recovered copy with zeros
// where chunks were missing.
type Incomplete struct {
	// Saved is when that copy was first saved.
	Saved time.Time `json:"saved"`
	// Missing are the first of the bytes that were missing when the leftover
	// was last read whole: enough to tell, without reading it all, that some
	// still are.
	Missing []Range `json:"missing"`
}

// Range is the bytes of a file from Start up to End.
type Range struct {
	Start int64 `json:"start"`
	End   int64 `json:"end"`
}

// Name names the copy's files in its Dir: the file's ID, with a number
// after it if the Dir had another of the file's Copies when this one was
// filled.
func (s State) Name() string { return cmp.Or(s.name, idName(s.ID)) }

func idName(id uint64) string { return strconv.FormatUint(id, 10) }

// splitName returns the ID in a name State.Name returned.
func splitName(name string) (id uint64, ok bool) {
	text, number, numbered := strings.Cut(name, "-")
	if numbered {
		if _, err := strconv.ParseUint(number, 10, 64); err != nil {
			return 0, false
		}
	}
	id, err := strconv.ParseUint(text, 10, 64)
	return id, err == nil
}

// leftoverID returns the file's ID in the name of a leftover: one
// State.Name returned, or that setAside gave it.
func leftoverID(name string) (id uint64, ok bool) {
	rest, aside := strings.CutPrefix(name, keptPrefix)
	if aside && !strings.Contains(rest, "-") {
		return 0, false
	}
	return splitName(rest)
}

// Beside is a copy of a Working copy's changes saved beside its file.
type Beside struct {
	// Path is the copy's, from the root.
	Path []string `json:"path"`
	// Recovered says it's a Recovered copy, rather than a Conflicted copy.
	Recovered bool `json:"recovered,omitempty"`
}

// Doubt is a Commit of a Copy's changes that was sent, and whose outcome
// isn't known: its reply was lost, and nothing has said since whether it
// landed (#605).
type Doubt struct {
	// Base is the Generation it was sent on top of, and Size and Pieces
	// the content it sent.
	Base   uint64
	Size   int64
	Pieces []Piece
	// writes, early, holds and replaced are the Copy's counts at its
	// snapshot.
	writes, early, holds, replaced uint64
	// Attributes are those held at its snapshot, which it sent.
	Attributes *Attributes
}

// Attributes are what an overwrite gives a file, for the Commit to set.
type Attributes struct {
	Set uint32
	// Before are those the server can have had for the file until then,
	// without anything else having set them: what it had at the overwrite, and
	// what this machine sent it since.
	Before []uint32
	// Sent is set if the server was given them already, so the Commit leaves
	// them out, and the caller only checks afterwards that they're there.
	Sent bool
}

// InDoubtError is the error a Commit's function returns, wrapping its
// cause, when it sent a Commit on top of Base and doesn't know whether it
// landed. The Copy remembers what it sent, in State.Doubts, until a later
// Commit succeeds or saves the changes elsewhere, or Settle.
type InDoubtError struct {
	Base uint64
	Err  error
}

func (e *InDoubtError) Error() string { return e.Err.Error() }

func (e *InDoubtError) Unwrap() error { return e.Err }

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

	mu sync.Mutex
	// copies are the files' current Copies: each is the one that opens at
	// the file's newest Generation share.
	copies map[uint64]*Copy
	// older are the Copies left to opens of a Generation that another
	// Session has replaced since (AcquireAt), until the last lets go. One
	// that has unsaved changes by then stays, for recovery at the next start.
	older map[uint64][]*Copy
	// kept are the names of the leftovers KeepLeftover keeps, and whether
	// that's noted in their States.
	kept map[string]bool
	// maxChunks is the most chunks a file can have.
	maxChunks int
	// subs are the names of the folders NewSub has made.
	subs map[string]bool
	// closed is set by Close: no Copy is filled after it.
	closed atomic.Bool
	// sourcing, if set, makes Working copies sparse: see SetSources. It's
	// atomic, not under mu, as a Copy reads it holding its own lock, which
	// Peek and Release must be free to take after mu.
	sourcing atomic.Pointer[sourcing]
	// saves numbers each save of a Working copy's base, and flushes are
	// those under way in the background, which Close waits for.
	saves   atomic.Uint64
	flushes sync.WaitGroup
	// syncHook, if set, forces a file to disk in place of its Sync: a
	// test's way to hold a flush back.
	syncHook atomic.Pointer[func(*os.File) error]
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
	return &Dir{root: root, copies: map[uint64]*Copy{}, maxChunks: maxChunks}, nil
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
// crash left behind, and those set aside since (setAside), which are tried
// again like any other. Call it before opening any, and once SetKey has given
// the key: it fails with ErrNoKey before. It also counts the leftovers it
// can't read, which it keeps as they are: those whose State can't be read,
// isn't sealed, as v0.1.0 left it, doesn't open under the key, which may
// come back, is empty, as a crash can leave it, or is damaged, and those
// whose content can't be read or isn't sealed. Content that's missing or
// empty, as a crash can leave it, doesn't count as unreadable.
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
		if ctx.Err() != nil {
			return nil, 0, fmt.Errorf("listing the Working copies: %w", ctx.Err())
		}
		name, ok := strings.CutSuffix(e.Name(), ".json")
		if !ok {
			continue
		}
		id, ok := leftoverID(name)
		if !ok || d.inUse(id, name) {
			continue
		}
		b, err := os.ReadFile(filepath.Join(d.root, e.Name()))
		if err != nil || len(b) == 0 {
			unreadable++
			continue
		}
		if b, err = k.openState(id, b); err != nil {
			unreadable++
			continue
		}
		var st State
		if err := json.Unmarshal(b, &st); err != nil || st.ID != id {
			unreadable++
			continue
		}
		st.name = name
		if _, err := d.loadBase(ctx, k, st); err != nil {
			if ctx.Err() != nil {
				return nil, 0, fmt.Errorf("listing the Working copies: %w", ctx.Err())
			}
			// A sparse leftover can't be read without its base.
			unreadable++
			continue
		}
		if err := d.checkContent(k, name); err != nil {
			unreadable++
			continue
		}
		states = append(states, st)
	}
	return states, unreadable, nil
}

// checkContent returns an error if the content of the leftover named name
// can't be opened as sealed content. There may be none: a State saved before
// a crash can outlive it.
func (d *Dir) checkContent(k *keys, name string) error {
	f, err := os.Open(d.contentPath(name))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("opening a Working copy's content: %w", err)
	}
	defer func() { _ = f.Close() }()
	if _, _, err := openLeft(f, k); err != nil {
		return fmt.Errorf("checking a Working copy's content: %w", err)
	}
	return nil
}

// openLeft is openTorn for a leftover's content. An empty file, which a
// crash can leave before the header reaches the disk, has no content.
func openLeft(f *os.File, k *keys) (s *sealedFile, torn bool, err error) {
	if fi, err := f.Stat(); err == nil && fi.Mode().IsRegular() && fi.Size() == 0 {
		return &sealedFile{f: f}, false, nil // with no blocks for a key to open
	}
	return openTorn(f, k)
}

// Leftover is the content of a Working copy a crash left. A crash can tear
// the block a write was sealing, which then doesn't open, so a Leftover
// reads each block that doesn't open as zeros, and counts it as lost
// (ADR 0014 accepts that a Recovered copy may be torn).
type Leftover struct {
	ctx context.Context
	s   *sealedFile

	mu sync.Mutex
	// lost holds the blocks that didn't open, or whose chunks are lost, and
	// torn is set if the last was torn short.
	lost map[int64]bool
	torn bool
	// missing are the blocks whose chunks are lost.
	missing spans
}

// ReadAt reads as io.ReaderAt does. A sparse leftover's blocks never
// written read from its base, and those whose chunks are lost read as
// zeros, and count as lost too.
func (l *Leftover) ReadAt(p []byte, off int64) (int, error) {
	return l.s.readAt(l.ctx, p, off, func(i int64, chunk bool) {
		l.mu.Lock()
		defer l.mu.Unlock()
		l.lost[i] = true
		if chunk {
			l.missing = l.missing.add(i, i+1)
		}
	})
}

// Missing returns the bytes read so far, in whole blocks, whose chunks are
// gone from the Volume, in order. Unlike a block the crash tore, they can
// come back.
func (l *Leftover) Missing() []Range {
	l.mu.Lock()
	defer l.mu.Unlock()
	var missing []Range
	for _, r := range l.missing {
		missing = append(missing, Range{Start: r.start * blockSize, End: min(r.end*blockSize, l.s.Size())})
	}
	return missing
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

// OpenLeftover opens the content of a leftover Working copy, with the State
// Leftovers listed it with. A sparse one reads its blocks never written from
// its saved base, through ctx.
func (d *Dir) OpenLeftover(ctx context.Context, st State) (*Leftover, error) {
	return d.openLeftover(ctx, st, ForRecovery)
}

// StillMissing reports whether any of the bytes that st, a leftover that was
// saved incomplete, says were missing still is. It reads only those, and
// stops at the first that is.
func (d *Dir) StillMissing(ctx context.Context, st State) (bool, error) {
	if st.Incomplete == nil {
		return false, nil
	}
	// Fetching nothing ahead, which every start would pay for.
	l, err := d.openLeftover(ctx, st, ForCommit)
	if err != nil {
		return false, err
	}
	defer func() { _ = l.Close() }()
	buf := make([]byte, 16*blockSize)
	for _, r := range st.Incomplete.Missing {
		for off := r.Start; off < r.End; off += int64(len(buf)) {
			if _, err := l.ReadAt(buf[:min(int64(len(buf)), r.End-off)], off); err != nil && !errors.Is(err, io.EOF) {
				return false, fmt.Errorf("looking for what Working copy %d lacked: %w", st.ID, err)
			}
			if len(l.Missing()) > 0 {
				return true, nil
			}
		}
	}
	return false, nil
}

// openLeftover is OpenLeftover, reading the base as use says.
func (d *Dir) openLeftover(ctx context.Context, st State, use SourceUse) (*Leftover, error) {
	k, err := d.key()
	if err != nil {
		return nil, err
	}
	b, err := d.loadBase(ctx, k, st)
	if err != nil {
		return nil, err
	}
	sources, _ := d.sources()
	if b != nil && sources == nil {
		return nil, fmt.Errorf("opening Working copy %d: it's sparse, and there's nothing to read its base from", st.ID)
	}
	f, err := os.Open(d.contentPath(st.Name()))
	if err != nil {
		return nil, fmt.Errorf("opening Working copy %d: %w", st.ID, err)
	}
	s, torn, err := openLeft(f, k)
	if err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("opening Working copy %d: %w", st.ID, err)
	}
	if b != nil {
		s.src, s.horizon = sources(b.pieces, b.size, use), min(b.horizon, s.size)
	}
	return &Leftover{ctx: ctx, s: s, lost: map[int64]bool{}, torn: torn}, nil
}

// RemoveLeftover deletes a leftover Working copy that Leftovers listed. It
// deletes the state first, so a copy whose content can't be deleted isn't
// recovered again.
func (d *Dir) RemoveLeftover(st State) error {
	name := st.Name()
	for _, p := range []string{d.statePath(name), d.contentPath(name), d.basePath(name)} {
		if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("removing Working copy %d: %w", st.ID, err)
		}
	}
	return nil
}

// SaveLeftover saves the State of a leftover Working copy that Leftovers
// listed, such as with the Beside a try to recover it is about to use.
func (d *Dir) SaveLeftover(st State) error {
	k, err := d.key()
	if err != nil {
		return err
	}
	if err := d.saveState(k, st); err != nil {
		return fmt.Errorf("saving Working copy %d's state: %w", st.ID, err)
	}
	return nil
}

// Close closes every Copy's file, for when the client stops, or the Volume
// was rolled back, and lets no other be filled. It deletes nothing: a dirty
// Copy stays on disk, and is a leftover from then on, to be recovered.
// Windows can't delete a file that's open, so the files must be closed
// before then. It waits for what's using each Copy, and for the saves of
// their bases still forcing them to disk.
func (d *Dir) Close() {
	d.mu.Lock()
	d.closed.Store(true)
	copies := d.allLocked()
	d.copies, d.older = map[uint64]*Copy{}, nil
	d.mu.Unlock()
	// Without d.mu, which is taken after a Copy's own lock. A Copy being
	// filled meanwhile finds the Dir closed, or is closed here after.
	for _, c := range copies {
		c.mu.Lock()
		c.closeLocked()
		c.mu.Unlock()
	}
	// Each was begun holding its Copy's lock, with content, and the Dir not
	// closed: so none begins after.
	d.flushes.Wait()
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
	sub := &Dir{root: filepath.Join(d.root, name), copies: map[uint64]*Copy{}, maxChunks: d.maxChunks}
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
		sub.maxChunks = d.maxChunks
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
	copies := d.allLocked()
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

// allLocked returns every Copy the Dir holds. d.mu is held.
func (d *Dir) allLocked() []*Copy {
	all := slices.Collect(maps.Values(d.copies))
	for _, cs := range d.older {
		all = append(all, cs...)
	}
	return all
}

// contentPath, statePath and basePath are where the files of the Working
// copy named name (State.Name) are.
func (d *Dir) contentPath(name string) string { return filepath.Join(d.root, name) }

func (d *Dir) statePath(name string) string { return filepath.Join(d.root, name+".json") }

// inUse reports whether the file id's leftover named name is to be left
// alone: a Copy has the name, or it's the ID's own and the file has a
// current Copy, which sets it aside once it's filled.
func (d *Dir) inUse(id uint64, name string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.copies[id] != nil && name == idName(id) || d.namedLocked(id, name) != nil
}

// namedLocked returns the file id's Copy whose files are named name, or
// nil. d.mu is held.
func (d *Dir) namedLocked(id uint64, name string) *Copy {
	if c := d.copies[id]; c != nil && c.name == name {
		return c
	}
	for _, c := range d.older[id] {
		if c.name == name {
			return c
		}
	}
	return nil
}

// claim names the files c is about to be filled into: after the file's ID,
// or if another of its Copies has files by that name, which can't be moved
// while they're open on Windows, with a number after it. So it does if the
// name is that of a leftover KeepLeftover keeps. Any other leftover by the
// name is set aside. c.mu is held.
//
// It returns ErrClosed once the Dir is closed, even if it wasn't yet when the
// fill began: Close forgets which names are taken, and what has the name may
// be another Copy's unsaved changes, which are to be recovered.
func (d *Dir) claim(c *Copy) (string, error) {
	d.mu.Lock()
	if d.closed.Load() {
		d.mu.Unlock()
		return "", ErrClosed
	}
	name := idName(c.id)
	for n := 1; d.namedLocked(c.id, name) != nil || d.keptLocked(name) || n > 1 && d.leftoverAt(name); n++ {
		name = fmt.Sprintf("%d-%d", c.id, n)
	}
	c.name = name
	d.mu.Unlock()
	if name != idName(c.id) {
		return name, nil
	}
	if err := d.setAside(c.id); err != nil {
		// Only the name is let go of: the files are the leftover's, which may
		// have changes nothing else has.
		d.mu.Lock()
		defer d.mu.Unlock()
		c.name = ""
		return "", err
	}
	return name, nil
}

// leftoverAt reports whether a crash left a Working copy named name.
func (d *Dir) leftoverAt(name string) bool {
	_, err := os.Lstat(d.statePath(name))
	return !errors.Is(err, os.ErrNotExist)
}

// unclaim deletes c's files, if it has any, and then frees their name. c.mu
// is held.
func (d *Dir) unclaim(c *Copy) {
	d.mu.Lock()
	name := c.name
	d.mu.Unlock()
	if name == "" {
		return
	}
	d.remove(c, name)
	d.mu.Lock()
	defer d.mu.Unlock()
	c.name = ""
}

// now is the clock setAside names files by, which a test can replace.
var now = time.Now

// setAside renames a leftover's files out of the way of a new Working copy
// of the same file, to keptPrefix, the ID and the time: one that can't be
// read, whose recovery failed, or that waits for a chunk. The next start
// tries it again there (Leftovers). Its State goes last, as a leftover is
// found by it, and one read without its base would have zeros for what
// wasn't written. If a file can't be renamed, those that were go back. A
// client killed between two renames leaves content that no start finds.
func (d *Dir) setAside(id uint64) error {
	kept := fmt.Sprintf("%s%d-%d", keptPrefix, id, now().UnixNano())
	name := idName(id)
	moves := [][2]string{{d.contentPath(name), d.contentPath(kept)}, {d.basePath(name), d.basePath(kept)}, {d.statePath(name), d.statePath(kept)}}
	for i, p := range moves {
		err := os.Rename(p[0], p[1])
		if err == nil || errors.Is(err, os.ErrNotExist) {
			continue
		}
		for _, back := range moves[:i] {
			_ = os.Rename(back[1], back[0]) // it may not have had one
		}
		return fmt.Errorf("setting aside the leftover of Working copy %d: %w", id, err)
	}
	return nil
}

// remove deletes c's files, named name, and stops a save of its base
// under way in the background from leaving one behind.
func (d *Dir) remove(c *Copy, name string) {
	c.saving.Lock()
	defer c.saving.Unlock()
	c.landed = d.saves.Add(1)
	_ = os.Remove(d.contentPath(name))
	_ = os.Remove(d.statePath(name))
	_ = os.Remove(d.basePath(name))
}

// Len returns how many Working copies the Dir holds: open, or dirty and
// waiting for the next writer or the next start. A Copy with no content is
// only a file that's open, so it isn't one.
func (d *Dir) Len() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	n := 0
	for _, c := range d.allLocked() {
		if c.hasContent() {
			n++
		}
	}
	return n
}

// Acquire returns the file's current Copy, holding a reference to it until
// Release. The Copy may not have content yet: see Fill. A closed Dir's is
// never filled, nor kept in d, where it would hide a leftover.
func (d *Dir) Acquire(id uint64) *Copy {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.acquireLocked(id, 0)
}

// AcquireAt is Acquire for an open of the file at Generation gen. Opens
// share a Copy only with those of the same Generation, and those this
// machine's own Commits then take to a later one. So if another Session has
// moved the file on since the current Copy's opens, they keep that Copy, and
// this open gets another, which is current from then on (#617).
//
// A Copy with unsaved changes stays current all the same, for its next
// writer to save, unless they're all late writes. behind reports that the
// open got one, from before gen.
func (d *Dir) AcquireAt(id, gen uint64) (c *Copy, behind bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	behind = d.renewLocked(id, gen)
	return d.acquireLocked(id, gen), behind
}

// Renew leaves the file's current Copy, if it's from before Generation gen
// and has nothing unsaved, to the opens that have it, as AcquireAt does.
func (d *Dir) Renew(id, gen uint64) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.renewLocked(id, gen)
}

// Leave is Renew for when the file's content is replaced whole, on top of
// Generation gen: it leaves the current Copy even with changes unsaved. They
// were made to an earlier version than the one replaced, so they aren't
// dropped with it. Their open saves them to a Conflicted copy, or if it has
// closed, they're recovered at the next start.
func (d *Dir) Leave(id, gen uint64) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if c := d.copies[id]; c != nil && c.genLocked() < gen {
		d.leaveLocked(c)
	}
}

// LeaveCopy is Leave for the Copy c, whether or not it's the current one.
func (d *Dir) LeaveCopy(c *Copy, gen uint64) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.copies[c.id] == c && c.genLocked() < gen {
		d.leaveLocked(c)
	}
}

func (d *Dir) acquireLocked(id, gen uint64) *Copy {
	c := d.copies[id]
	if c == nil {
		c = &Copy{dir: d, id: id, gen: gen}
		if !d.closed.Load() {
			d.copies[id] = c
		}
	}
	c.refs++
	return c
}

// renewLocked is Renew, with d.mu held. It reports whether the current Copy
// is from before gen, and has unsaved changes. It reads the Copy's View, so
// as not to wait for c.mu, which a read of a sparse Copy holds while it
// fetches chunks. A write that lands meanwhile isn't lost: the Copy keeps
// it, for the open that made it to save.
func (d *Dir) renewLocked(id, gen uint64) (behind bool) {
	c := d.copies[id]
	if c == nil || c.genLocked() >= gen {
		return false
	}
	if v, ok := c.View(); ok && v.forNextWriter() {
		return true
	}
	d.leaveLocked(c)
	return false
}

// leaveLocked makes c, the file's current Copy, one of its older ones. d.mu
// is held.
func (d *Dir) leaveLocked(c *Copy) {
	delete(d.copies, c.id)
	if d.older == nil {
		d.older = map[uint64][]*Copy{}
	}
	d.older[c.id] = append(d.older[c.id], c)
}

// forgetLocked drops c from the Dir, and reports whether it was there. d.mu
// is held.
func (d *Dir) forgetLocked(c *Copy) bool {
	if d.copies[c.id] == c {
		delete(d.copies, c.id)
		return true
	}
	older := d.older[c.id]
	i := slices.Index(older, c)
	if i < 0 {
		return false
	}
	if older = slices.Delete(older, i, i+1); len(older) == 0 {
		delete(d.older, c.id)
	} else {
		d.older[c.id] = older
	}
	return true
}

// Behind reports whether another Session has moved the file on from the
// opens that share c, gen being its Generation now: a later open has left
// them on it, or the next one will. With unsaved changes it won't, as
// AcquireAt has it share those.
func (d *Dir) Behind(c *Copy, gen uint64) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.copies[c.id] != c {
		return true
	}
	v, ok := c.View()
	return c.genLocked() < gen && (!ok || !v.forNextWriter())
}

// Unsaved reports whether a Copy of the file, of any version, has changes
// not yet committed that aren't abandoned. Like View, it never waits for a
// read or write under way, and is as of the last change that finished.
func (d *Dir) Unsaved(id uint64) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	if c := d.copies[id]; c != nil && c.hasUnsaved() {
		return true
	}
	return slices.ContainsFunc(d.older[id], (*Copy).hasUnsaved)
}

// hasUnsaved is Unsaved for c.
func (c *Copy) hasUnsaved() bool {
	v, ok := c.View()
	return ok && v.Dirty && !c.Abandoned()
}

// Current returns the file's current Copy, or nil, without holding a
// reference: only to tell which opens have it.
func (d *Dir) Current(id uint64) *Copy {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.copies[id]
}

// Peek returns the file's current Copy if it has content, holding a
// reference as Acquire does, or nil.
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

// Hold takes a reference to c, which a caller knows of without one, and
// reports whether d still has it.
func (d *Dir) Hold(c *Copy) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.copies[c.id] != c && !slices.Contains(d.older[c.id], c) {
		return false
	}
	c.refs++
	return true
}

// Release drops a reference. When the last goes, a Copy with nothing to
// commit, or abandoned, is deleted; a dirty one stays, to be committed by
// the next writer, if it's current, or recovered after a restart. d.mu isn't held while waiting for c.mu,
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
	if c.refs > 0 || c.state.Dirty && !c.Abandoned() || !d.forgetLocked(c) {
		return // taken again meanwhile, or already gone
	}
	c.closeLocked()
	// A Copy never filled has no name: any files are a leftover's, kept.
	if c.name != "" {
		d.remove(c, c.name)
		c.name = ""
	}
}

// Abandon says the file with the ID is gone, and its changes aren't to be
// saved. Its Copies, of every version that's open, still read and write for
// those holding them, but each is deleted at its last Release, and a crash
// leaves nothing of them to recover. The caller mustn't Commit them. Saving
// that for a crash waits for what's using a Copy, such as a read fetching a
// chunk. If ctx ends first, Abandon returns its error, and it's saved once
// that's done.
func (d *Dir) Abandon(ctx context.Context, id uint64) error {
	_, err := d.abandon(ctx, id, true)
	return err
}

// AbandonOlder is Abandon for the Copies left to opens of older versions,
// for a file that may yet be opened again. It reports whether that drops
// unsaved changes, as MarkGone does for every version.
func (d *Dir) AbandonOlder(ctx context.Context, id uint64) (dropped bool, err error) {
	return d.abandon(ctx, id, false)
}

// MarkGone starts Abandon for a caller that can't wait: what holds the file's
// Copies finds them abandoned from now on. Abandon is still to be called, to
// delete those nothing holds, and to save the rest as abandoned for a crash.
// It reports whether that drops unsaved changes.
func (d *Dir) MarkGone(id uint64) (dropped bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, c := range d.older[id] {
		dropped = c.markGone() || dropped
	}
	if c := d.copies[id]; c != nil {
		dropped = c.markGone() || dropped
	}
	return dropped
}

// markGone sets gone before abandoned, as Gone promises. It returns what
// markAbandoned does.
func (c *Copy) markGone() (dropped bool) {
	c.gone.Store(true)
	return c.markAbandoned()
}

// markAbandoned sets abandoned, and reports whether that drops changes not
// yet committed: false if they were dropped before.
func (c *Copy) markAbandoned() (dropped bool) {
	v, ok := c.View()
	return !c.abandoned.Swap(true) && ok && v.Dirty
}

func (d *Dir) abandon(ctx context.Context, id uint64, current bool) (dropped bool, err error) {
	d.mu.Lock()
	copies := slices.Clone(d.older[id])
	if c := d.copies[id]; c != nil && current {
		copies = append(copies, c)
	}
	for _, c := range copies {
		c.refs++
	}
	d.mu.Unlock()
	saved := make(chan error, len(copies))
	for _, c := range copies {
		if current {
			dropped = c.markGone() || dropped
		} else {
			dropped = c.markAbandoned() || dropped
		}
		go func() {
			err := c.saveAbandoned()
			d.Release(c)
			saved <- err
		}()
	}
	var errs []error
	for range copies {
		select {
		case err := <-saved:
			errs = append(errs, err)
		case <-ctx.Done():
			return dropped, fmt.Errorf("waiting to abandon Working copy %d: %w", id, ctx.Err())
		}
	}
	return dropped, errors.Join(errs...)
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
	// gen is the Generation of the opens that share it, as far as the
	// content doesn't say (genLocked), and name what its files are named, or
	// "" while it has none (State.Name). Both are guarded by dir.mu.
	gen  uint64
	name string

	// committing makes one Commit at a time, so a flush during another's
	// Commit waits, then commits what changed meanwhile.
	committing sync.Mutex

	// mu is taken before dir.mu, never after it.
	mu      sync.RWMutex
	content *sealedFile
	// filled says whether content isn't nil, for reading without mu.
	filled atomic.Bool
	// abandoned is set by Abandon and AbandonOlder, and gone by Abandon
	// alone. Both are for good.
	abandoned, gone atomic.Bool
	// based is a sparse Copy's base, as saved beside it, or nil, and
	// unsaved says its horizon was lowered but couldn't be saved yet.
	based   *base
	unsaved bool
	// landed is the number of the last save of the base to land, or of
	// the copy's removal, and saving guards it, held while a save renames
	// its base into place or the copy's files are removed, so an older save
	// never replaces a newer one, nor lands after a removal (saveBaseLater).
	saving sync.Mutex
	landed uint64
	state  State
	// late is set if the changes are all late writes (WriteLateAt), and early
	// counts the writes and truncations that weren't, so that a Commit can
	// tell which came during it.
	late  bool
	early uint64
	// overwrites counts the times the file was overwritten under the Copy
	// (Overwritten and Overwrite).
	overwrites uint64
	// written is when the content was last written or truncated.
	written time.Time
	// view is what View returns, replaced under mu by publishLocked
	// whenever it changes, so a listing can read it without waiting for
	// mu, which a write to a sparse Copy holds while it fetches a chunk
	// (#380). It's nil while the Copy has no content.
	view atomic.Pointer[View]
	// doubted says State.Doubts isn't empty, for reading without mu.
	doubted atomic.Bool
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
	// tally counts the content's chunks as it's written. c.mu guards it.
	tally tally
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

// genLocked returns the Generation of the opens that share the Copy: the
// one the first was made at, or the last this machine's own changes took
// them to. dir.mu is held.
func (c *Copy) genLocked() uint64 {
	if v, ok := c.View(); ok {
		return max(c.gen, v.Generation)
	}
	return c.gen
}

// Generation returns the Generation of the opens that share the Copy, as
// genLocked does.
func (c *Copy) Generation() uint64 {
	c.dir.mu.Lock()
	defer c.dir.mu.Unlock()
	return c.genLocked()
}

// Advance records that this machine moved the content of the opens that
// share the Copy on to Generation gen.
func (c *Copy) Advance(gen uint64) {
	c.dir.mu.Lock()
	defer c.dir.mu.Unlock()
	c.gen = max(c.gen, gen)
}

// hasContent says whether the Copy has content, without taking c.mu, so
// Peek can ask holding d.mu.
func (c *Copy) hasContent() bool { return c.filled.Load() }

// Abandoned says whether the Copy's changes aren't to be saved (Abandon).
func (c *Copy) Abandoned() bool { return c.abandoned.Load() }

// Gone says whether the file itself is gone for good (Abandon), rather than
// one that may yet be opened again (AbandonOlder). Once Abandon has made the
// Copy Abandoned, it's Gone too.
func (c *Copy) Gone() bool { return c.gone.Load() }

// HasContent says whether the Copy has been filled.
func (c *Copy) HasContent() bool { return c.hasContent() }

// InDoubt says whether a Commit of the Copy's changes is in doubt
// (State.Doubts). It never waits.
func (c *Copy) InDoubt() bool { return c.doubted.Load() }

// Unsettled says whether a Commit in doubt may be what made the file's
// Generation gen: the content is still based on an earlier one. The opens
// that share the Copy can have gone on to gen already (Advance), if the
// Commit's answer came as it gave up waiting. Like InDoubt, it never waits.
func (c *Copy) Unsettled(gen uint64) bool {
	v, ok := c.View()
	return ok && c.InDoubt() && v.Generation < gen
}

// setDoubtsLocked replaces State.Doubts. c.mu is held, for writing.
func (c *Copy) setDoubtsLocked(doubts []Doubt) {
	c.state.Doubts = doubts
	c.doubted.Store(len(doubts) > 0)
}

// Settle records that the file holds, at Generation gen, what the Commit
// in doubt d sent, which is one of State.Doubts: it landed. The Copy is
// based on gen from then on, and clean unless it was written since d's
// snapshot, and no Commit is in doubt. It reports false, changing nothing,
// if d is no longer in doubt, or the content was replaced since. The caller
// moves the opens that share the Copy on to gen (Advance), before or after.
//
// The attributes it sent, or those a program set since (SetAttributes), are no
// longer held, but not a later overwrite's. The server may not have applied
// them, so keep gets them, if there are any, before a program can set others.
// It mustn't call the Copy. Settle waits for a Commit or SetAttributes under
// way.
func (c *Copy) Settle(ctx context.Context, gen uint64, d Doubt, keep func(*Attributes)) bool {
	c.committing.Lock()
	defer c.committing.Unlock()
	c.mu.Lock()
	defer c.mu.Unlock()
	defer c.publishLocked()
	if c.content == nil || c.replaced != d.replaced || !slices.ContainsFunc(c.state.Doubts, func(x Doubt) bool {
		return x.writes == d.writes && x.Base == d.Base && x.Size == d.Size
	}) {
		return false
	}
	c.setDoubtsLocked(nil)
	c.state.Beside = nil
	c.state.Generation = gen
	if a := c.state.Attributes; a != nil && (a == d.Attributes || a.Sent) {
		keep(a)
		c.state.Attributes = nil
	}
	if c.writes == d.writes {
		c.state.Dirty = false
		if c.holds == d.holds {
			c.state.Times = Times{}
		}
	}
	// As a Commit that succeeds has it: what's left unsaved is all late
	// writes unless another write came since the snapshot.
	c.late = c.early == d.early
	c.rebaseLocked(ctx, gen, d.Size, d.Pieces)
	if err := c.saveLocked(); err != nil {
		_, log := c.dir.sources()
		log.WarnContext(ctx, "can't save a Working copy's state after finding its save landed", logattr.Local("err", err))
	}
	return true
}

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
	name, err := c.dir.claim(c)
	if err != nil {
		return err
	}
	st.ID, st.name = c.id, name
	b := &base{generation: st.Generation, size: size, horizon: size, pieces: pieces}
	f, err := os.OpenFile(c.dir.contentPath(name), os.O_RDWR|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		c.dir.unclaim(c)
		return fmt.Errorf("creating Working copy %d: %w", c.id, err)
	}
	s, err := createSealed(f, k)
	if err == nil {
		makeSparse(ctx, f, log)
		if err = ctx.Err(); err == nil {
			err = f.Truncate(storedSize(size))
		}
		// On disk before the first write lands, so a crash of the client
		// leaves a base to read the copy with, and forced to disk in the
		// background, so the write doesn't wait for that (#581).
		if err == nil {
			err = c.saveBase(ctx, k, st, b, false)
		}
		if err == nil {
			c.saveBaseLater(ctx, k, st, b, "can't force a Working copy's base to disk: after a power cut, the changes not yet saved to the server may not be recoverable")
		}
	}
	if err != nil {
		_ = f.Close()
		c.dir.unclaim(c)
		return fmt.Errorf("filling Working copy %d: %w", c.id, err)
	}
	s.size, s.src, s.horizon = size, sources(pieces, size, ForCopy), size
	st.Dirty = false
	c.content, c.based = s, b
	c.state = st
	c.setDoubtsLocked(nil)
	c.replaced++
	c.forget()
	c.tally.stop()
	if fits(pieces, size) {
		c.dmu.Lock()
		c.base = &chunked{pieces: pieces, size: size}
		c.dmu.Unlock()
	}
	if err := c.saveLocked(); err != nil {
		c.closeLocked()
		c.based = nil
		c.forget()
		c.dir.unclaim(c)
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
	name, err := c.dir.claim(c)
	if err != nil {
		return err
	}
	st.ID, st.name = c.id, name
	f, err := os.OpenFile(c.dir.contentPath(name), os.O_RDWR|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		c.dir.unclaim(c)
		return fmt.Errorf("creating Working copy %d: %w", c.id, err)
	}
	s, err := createSealed(f, k)
	if err == nil && fill != nil {
		err = fill(&writer{s: s})
	}
	if err != nil {
		_ = f.Close()
		c.dir.unclaim(c)
		return fmt.Errorf("filling Working copy %d: %w", c.id, err)
	}
	st.Dirty = false
	c.content, c.based = s, nil
	c.state = st
	c.setDoubtsLocked(nil)
	c.replaced++
	c.forget()
	c.tally = tally{on: s.Size() == 0}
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
		c.dir.unclaim(c)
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
	return c.writeLocked(ctx, p, off, false)
}

// ErrOverwritten is a late write to a file that this machine has overwritten
// since the close.
var ErrOverwritten = errors.New("the file was overwritten since the view's version")

// WriteLateAt is WriteAt for a write through a view of the file that has
// outlived its close (ADR 0047). If all the changes are such writes, they're
// for the view's open to save, at its final Close, and not for the file's
// next writer. overwrites is what Overwrites was at the close: if it isn't
// that now, the view shows what was replaced, and it returns ErrOverwritten.
func (c *Copy) WriteLateAt(ctx context.Context, p []byte, off int64, overwrites uint64) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.overwrites != overwrites {
		return 0, ErrOverwritten
	}
	return c.writeLocked(ctx, p, off, true)
}

// Overwrites returns how many times the file was overwritten under the Copy.
func (c *Copy) Overwrites() uint64 {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.overwrites
}

// Overwritten is Discard for a file this machine has overwritten, making
// Generation gen of it, which the opens that share the Copy go on to.
func (c *Copy) Overwritten(gen uint64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.overwrites++
	c.Advance(gen)
	if c.content == nil || c.dir.closed.Load() {
		return
	}
	defer c.publishLocked()
	c.discardLocked()
}

// writeLocked is WriteAt, or WriteLateAt if late is set. c.mu is held.
func (c *Copy) writeLocked(ctx context.Context, p []byte, off int64, late bool) (int, error) {
	defer c.publishLocked()
	if c.content == nil {
		return 0, ErrNoContent
	}
	// What's written through a mapping, late or not, isn't refused, as no
	// program may be told, and it would be lost: it's kept, and the save checks
	// it. Nor is a write to a file that's gone, which is never saved.
	if late || vfs.Mapped(ctx) || c.Gone() {
		c.tally.stop()
	} else {
		if end := off + int64(len(p)); end > c.content.Size() {
			if err := CheckSize(end, c.dir.maxChunks); err != nil {
				return 0, fmt.Errorf("writing Working copy %d: %w", c.id, err)
			}
		}
		if err := c.tally.admit(ctx, c.content, p, off, c.dir.maxChunks); err != nil {
			return 0, fmt.Errorf("writing Working copy %d: %w", c.id, err)
		}
	}
	if err := c.unmarkTooManyLocked(false); err != nil {
		return 0, err
	}
	clean := !c.state.Dirty
	if err := c.dirtyLocked(); err != nil {
		return 0, err
	}
	c.late = late && (c.late || clean)
	if !late {
		c.early++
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
		c.tally.stop()
		return n, fmt.Errorf("writing Working copy %d: %w", c.id, err)
	}
	c.tally.wroteTo(off, off+int64(n))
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
	return c.truncateLocked(ctx, size)
}

// Overwrite empties the content, for a program that overwrites the file, and
// marks the Copy dirty even if it was empty. It holds the file's new
// attributes for the next Commit, over any held already. before are those the
// server has for the file, as far as is known. Written and change
// times held from before go, as an overwrite sets its own. Unlike Overwritten,
// it's not yet known to the server, so a Commit under way counts it as a write
// made meanwhile, and the next one saves it.
func (c *Copy) Overwrite(ctx context.Context, attributes, before uint32) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	defer c.publishLocked()
	if err := c.truncateLocked(ctx, 0); err != nil {
		return err
	}
	c.overwrites++
	c.written = time.Now()
	c.state.Times = Times{Created: c.state.Times.Created}
	c.holds++
	a := &Attributes{Set: attributes, Before: []uint32{before}}
	if held := c.state.Attributes; held != nil {
		// Its Commit may be under way.
		a.Before = append(append(a.Before, held.Set), held.Before...)
		slices.Sort(a.Before)
		a.Before = slices.Compact(a.Before)
	}
	c.state.Attributes = a
	return nil
}

// truncateLocked is Truncate, with c.mu held, for writing.
func (c *Copy) truncateLocked(ctx context.Context, size int64) error {
	if c.content == nil {
		return ErrNoContent
	}
	if size > c.content.Size() && !c.Gone() {
		if err := CheckSize(size, c.dir.maxChunks); err != nil {
			return fmt.Errorf("truncating Working copy %d: %w", c.id, err)
		}
	}
	if err := c.unmarkTooManyLocked(size < c.content.Size()); err != nil {
		return err
	}
	if err := c.dirtyLocked(); err != nil {
		return err
	}
	c.late = false
	c.early++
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
		c.tally.stop()
		return fmt.Errorf("truncating Working copy %d: %w", c.id, err)
	}
	c.tally.truncated(size)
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
// when it was last written, and the times and attributes held for the next
// Commit.
type View struct {
	Dirty bool
	// Late is set if the changes are all late writes (WriteLateAt).
	Late bool
	// Generation is the one the content is based on.
	Generation uint64
	Size       int64
	// Written is zero if the content hasn't been written since the Copy
	// was filled.
	Written time.Time
	Times   Times
	// Attributes are nil if none are held.
	Attributes *uint32
	// Overwrites is what Copy.Overwrites returns.
	Overwrites uint64
}

// forNextWriter reports whether the Copy has changes that the file's next
// writer is to save if their own open doesn't.
func (v View) forNextWriter() bool { return v.Dirty && !v.Late }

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
	var attributes *uint32
	if a := c.state.Attributes; a != nil {
		attributes = &a.Set
	}
	c.view.Store(&View{Dirty: c.state.Dirty, Late: c.state.Dirty && c.late, Generation: c.state.Generation, Size: c.content.Size(), Written: c.written, Times: c.state.Times,
		Attributes: attributes, Overwrites: c.overwrites})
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

// SetAttributes runs set, which gives the file these attributes on the server.
// If an overwrite left some for the next Commit, that no longer carries them,
// as it would undo these, and set waits for a Commit under way, which could
// land after it. Only if an earlier Commit is in doubt are these held instead,
// as that one may yet have set the overwrite's.
func (c *Copy) SetAttributes(attributes uint32, set func() error) error {
	// Not State, which waits for a write's fetch (#380).
	if v, ok := c.View(); !ok || v.Attributes == nil {
		return set()
	}
	c.committing.Lock()
	defer c.committing.Unlock()
	held := c.State().Attributes
	if err := set(); err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	defer c.publishLocked()
	now := c.state.Attributes
	switch {
	case now == nil:
	case now != held:
		// Overwritten again meanwhile.
		c.state.Attributes = &Attributes{Set: now.Set, Before: append(slices.Clone(now.Before), attributes)}
	case len(c.state.Doubts) > 0:
		c.state.Attributes = &Attributes{Set: attributes, Before: []uint32{now.Set}, Sent: true}
	default:
		c.state.Attributes = nil
	}
	return nil
}

// sentAttributesLocked forgets the attributes held if they're sent, which a
// Commit gave the file, or that were saved elsewhere with its content, rather
// than others held since. c.mu is held, for writing.
func (c *Copy) sentAttributesLocked(sent *Attributes) {
	if c.state.Attributes == sent {
		c.state.Attributes = nil
	}
}

// Commit runs commit with a snapshot of the content and its pieces, and
// records its result. Reads and writes go on while commit runs. On success
// the Copy is based on the Generation commit returns, and clean unless it
// was written meanwhile. If commit's error wraps ErrSavedElsewhere, the
// Copy is clean too, but left to the opens that have it, unless it was
// written meanwhile: then it stays dirty, so its next Commit saves those
// writes too. If the
// content was replaced meanwhile, as by Discard, the result isn't
// recorded. The State commit gets carries the times and attributes held,
// which are forgotten once committed or saved elsewhere, unless more were held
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
	c.cutPastEnd()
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
	tooLarge, isTooLarge := errors.AsType[*TooLargeError](err)
	var unsynced error
	if isTooLarge {
		unsynced = c.syncContent()
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	defer c.publishLocked()
	var doubt *InDoubtError
	switch {
	case c.replaced != snap.replaced:
		return err
	case errors.As(err, &doubt):
		c.setDoubtsLocked(append(slices.Clone(c.state.Doubts), Doubt{
			Base: doubt.Base, Size: snap.size, Pieces: pieces,
			writes: snap.writes, early: snap.early, holds: snap.holds, replaced: snap.replaced,
			Attributes: snap.st.Attributes,
		}))
		return err
	case errors.Is(err, ErrSavedElsewhere):
		// The copy beside the file was made: the next one, of writes made
		// meanwhile, has another name.
		c.setDoubtsLocked(nil)
		c.state.Beside = nil
		c.sentAttributesLocked(snap.st.Attributes)
		if c.writes == snap.writes {
			c.savedElsewhereLocked()
			return err
		}
		c.late = c.early == snap.early
		if c.holds == snap.holds {
			c.state.Times = Times{}
		}
		// If this fails, the next try of the writes made meanwhile starts
		// from the copy just made, finds other content there, and takes
		// another name.
		if serr := c.saveLocked(); serr != nil {
			_, log := c.dir.sources()
			log.WarnContext(ctx, "can't save a Working copy's state after saving its changes beside the file", logattr.Local("err", serr))
		}
		return err
	case err != nil:
		if isTooLarge && c.content != nil && c.writes == snap.writes {
			serr := unsynced
			if serr == nil {
				serr = c.markTooManyLocked(tooLarge.Chunks)
			}
			if serr != nil {
				_, log := c.dir.sources()
				log.WarnContext(ctx, "can't note that a Working copy has too many chunks to be saved: the next start reads it to find out", logattr.Local("err", serr))
			}
		}
		return err
	}
	c.sentAttributesLocked(snap.st.Attributes)
	if c.holds == snap.holds {
		c.state.Times = Times{}
	}
	c.setDoubtsLocked(nil)
	c.state.Beside = nil
	c.state.Generation = gen
	c.state.Dirty = c.writes != snap.writes
	c.late = c.early == snap.early
	c.rebaseLocked(ctx, gen, snap.size, pieces)
	return c.saveLocked()
}

// rebaseLocked makes a sparse Copy's blocks never written read from the
// Generation just committed, of size bytes in pieces, rather than the one
// it was filled from. Those blocks hold the same bytes in both, and the
// new one's chunks are those the Volume keeps, while the old one's may be
// deleted 31 days after a Commit replaced them (ADR 0022), long before a
// mail client closes its mailbox. The new base is saved in the background,
// so the close after a Commit doesn't wait for the disk (#581): until it's
// there, the old one stays, and reads the same, and if it can't be saved,
// the old one stays for good. Only a lowered horizon not yet saved is saved
// first, as growingLocked would. If that fails, the Copy keeps the old base.
// c.mu is held.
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
		if c.unsaved {
			err = c.saveBase(ctx, k, c.state, b, true)
		} else {
			c.saveBaseLater(ctx, k, c.state, b, "can't save a Working copy's base after a Commit: a crash leaves it reading from the Generation before, whose chunks may go 31 days after this Commit")
		}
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
		err = c.saveBase(ctx, k, c.state, c.based, true)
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

	writes, early, replaced, holds, forgets uint64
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

// cutPastEnd tries to cut off what a failed change left past the content's
// end, before a Commit: if the client stops before it hears the Commit was
// saved, a restart would take that for content, and find the file differs.
// The Commit doesn't need it gone, so it goes on if the cut fails.
func (c *Copy) cutPastEnd() {
	c.mu.RLock()
	uncut := c.content != nil && c.content.uncut
	c.mu.RUnlock()
	if !uncut {
		return // without waiting for reads under way, as a write lock does
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.content != nil {
		_ = c.content.cutPastEnd()
	}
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
	s = &snapshot{size: size, st: c.state, writes: c.writes, early: c.early, replaced: c.replaced, holds: c.holds}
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

// copyAll copies all of the content to f, without anything a failed change
// left past its end. c.mu is held for reading.
func (c *Copy) copyAll(f *os.File, k *keys, s *snapshot) error {
	// Copying file to file lets Linux use copy_file_range, which is from
	// the file's offset. Every other read and write gives its own offset,
	// and Commits are one at a time, so moving it races with nothing.
	if _, err := c.content.f.Seek(0, io.SeekStart); err != nil {
		return err
	}
	if _, err := io.Copy(f, io.LimitReader(c.content.f, storedSize(s.size))); err != nil {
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
// it has on disk is a leftover, and is kept. It reports whether that drops
// unsaved changes.
func (c *Copy) Discard() (dropped bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.dir.closed.Load() {
		return false
	}
	defer c.publishLocked()
	dropped = c.content != nil && c.state.Dirty && !c.Abandoned()
	c.discardLocked()
	return dropped
}

// savedElsewhereLocked is for a Copy whose changes were all just saved
// somewhere other than the file. Those that have it keep the content they
// were reading, as a view of the file still shows it, and the file's next
// open gets another Copy. c.mu is held.
func (c *Copy) savedElsewhereLocked() {
	c.dir.mu.Lock()
	if c.dir.copies[c.id] == c {
		c.dir.leaveLocked(c)
	}
	c.dir.mu.Unlock()
	c.state.Dirty, c.state.Times = false, Times{}
	// If this fails, a crash would leave the changes to be recovered too:
	// saved twice, rather than lost.
	_ = c.saveLocked()
}

// discardLocked drops the content. c.mu is held.
func (c *Copy) discardLocked() {
	c.closeLocked()
	c.based, c.unsaved = nil, false
	c.state = State{}
	c.tally.stop()
	c.setDoubtsLocked(nil)
	c.written = time.Time{}
	c.replaced++
	c.forget()
	c.dir.unclaim(c)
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

// SetBeside records where a try to save the changes beside the file is
// about to create its copy, and saves it before it returns, so that a later
// try, even after a crash, starts there. A Commit that saves the changes
// clears it. A Copy whose content was dropped saves nothing.
func (c *Copy) SetBeside(b *Beside) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.content == nil {
		return nil
	}
	prev := c.state.Beside
	c.state.Beside = b
	if err := c.saveLocked(); err != nil {
		c.state.Beside = prev
		return err
	}
	return nil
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
func (c *Copy) saveLocked() error { return c.saveWithLocked(nil) }

// saveSyncedLocked is saveLocked, forced to disk.
func (c *Copy) saveSyncedLocked() error { return c.saveWithLocked(c.dir.syncFile) }

func (c *Copy) saveWithLocked(sync func(*os.File) error) error {
	k, err := c.dir.key()
	if err != nil {
		return err
	}
	st := c.state
	st.Dirty = st.Dirty && !c.Abandoned()
	if err := c.dir.saveStateWith(context.Background(), k, st, sync); err != nil {
		return fmt.Errorf("saving Working copy %d's state: %w", c.id, err)
	}
	return nil
}

// saveState writes a Working copy's State, sealed, through a temporary
// file.
func (d *Dir) saveState(k *keys, st State) error {
	return d.saveStateWith(context.Background(), k, st, nil)
}

// saveStateWith is saveState, forced to disk with sync first, if that isn't
// nil.
func (d *Dir) saveStateWith(ctx context.Context, k *keys, st State, sync func(*os.File) error) error {
	b, err := json.Marshal(st)
	if err != nil {
		return fmt.Errorf("encoding the state: %w", err)
	}
	tmp := d.statePath(st.Name()) + tmpSuffix
	if err := writeFile(ctx, tmp, k.sealState(st.ID, b), sync); err != nil {
		return err
	}
	rename := os.Rename
	if sync != nil {
		rename = renameDurably
	}
	if err := rename(tmp, d.statePath(st.Name())); err != nil {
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
