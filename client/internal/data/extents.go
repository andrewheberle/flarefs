// Package data is the client's file content: which chunks a file is made of,
// fetching them, and caching them on disk (design review §3.2.6).
package data

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"sync"

	flarefsv1 "github.com/andrewheberle/flarefs/client/internal/gen/flarefs/v1"
)

// MaxChunkLength is the largest chunk the server accepts.
const MaxChunkLength = 4 << 20

// Caller makes calls on the Session.
type Caller interface {
	Call(ctx context.Context, msg *flarefsv1.ClientMessage) (*flarefsv1.Reply, error)
}

// Extent is one chunk of a file, at its offset.
type Extent struct {
	Hash   [32]byte
	Offset int64
	Length uint32
}

// Content is a file's content at one Generation.
type Content struct {
	// ID is the file's ID, or 0 if whoever made the Content didn't know it.
	// An ExtentCache sets it on every one it gives.
	ID         uint64
	Generation uint64
	Size       int64
	Extents    []Extent
}

// newContent checks a GetExtents result that carries the whole list, and
// works out each extent's offset.
func newContent(r *flarefsv1.GetExtentsResult) (Content, error) {
	c := Content{Generation: r.GetGeneration(), Extents: make([]Extent, 0, len(r.GetExtents()))}
	if err := c.add(r.GetExtents()); err != nil {
		return Content{}, err
	}
	return c, c.hasSize(r.GetSize())
}

// changed returns the content r gives as changes to c, which the server was
// asked for changes since.
func (c Content) changed(r *flarefsv1.GetExtentsResult) (Content, error) {
	d := r.GetDelta()
	out := Content{Generation: r.GetGeneration(), Extents: make([]Extent, 0, d.GetExtents())}
	pos := 0
	keep := func(to int) {
		for _, e := range c.Extents[pos:to] {
			out.place(e.Hash, e.Length)
		}
	}
	for i, sp := range d.GetSplices() {
		at, end := int(sp.GetAt()), int(sp.GetAt())+int(sp.GetRemove())
		if at < pos || end > len(c.Extents) {
			return Content{}, fmt.Errorf("splice %d replaces extents %d to %d of %d, and the one before it ended at %d", i, at, end, len(c.Extents), pos)
		}
		keep(at)
		if err := out.add(sp.GetInsert()); err != nil {
			return Content{}, fmt.Errorf("splice %d: %w", i, err)
		}
		pos = end
	}
	keep(len(c.Extents))
	if len(out.Extents) != int(d.GetExtents()) {
		return Content{}, fmt.Errorf("the splices make %d extents, not %d", len(out.Extents), d.GetExtents())
	}
	return out, out.hasSize(r.GetSize())
}

// add checks extents from the server, and puts them at the end.
func (c *Content) add(extents []*flarefsv1.Extent) error {
	for i, e := range extents {
		if len(e.GetSha256()) != 32 {
			return fmt.Errorf("extent %d has a %d-byte hash", i, len(e.GetSha256()))
		}
		if e.GetLength() == 0 || e.GetLength() > MaxChunkLength {
			return fmt.Errorf("extent %d is %d bytes long", i, e.GetLength())
		}
		c.place([32]byte(e.GetSha256()), e.GetLength())
	}
	return nil
}

// place puts an extent at the end.
func (c *Content) place(hash [32]byte, length uint32) {
	c.Extents = append(c.Extents, Extent{Hash: hash, Offset: c.Size, Length: length})
	c.Size += int64(length)
}

// hasSize checks that the extents add up to size.
func (c *Content) hasSize(size uint64) error {
	if uint64(c.Size) != size {
		return fmt.Errorf("the extents add up to %d bytes, not the size %d", c.Size, size)
	}
	return nil
}

// locate returns the index of the extent holding byte off, or
// len(c.Extents) if off is at or past the end.
func (c Content) locate(off int64) int {
	return sort.Search(len(c.Extents), func(i int) bool {
		e := c.Extents[i]
		return e.Offset+int64(e.Length) > off
	})
}

// ExtentCache keeps each file's current extents until a push says its
// content changed, so opening a file again costs no call. It then keeps
// them as stale, to ask the server only for what changed since (ADR 0039).
type ExtentCache struct {
	call Caller
	log  *slog.Logger

	mu    sync.Mutex
	epoch uint64
	// resets counts the calls to Reset, after which no extents held before
	// may be used to ask from.
	resets uint64
	byID   map[uint64]cachedContent
	// asking holds, by file ID, the call under way for a file's content
	// that a Get may wait for: until a push or a Reset, which may make its
	// answer out of date before it's made.
	asking map[uint64]*asking
}

// asking is one call for a file's content, which Gets share.
type asking struct {
	done chan struct{}
	c    Content
	err  error
}

// cachedContent is a file's content in the cache: stale if a push has said
// it changed since.
type cachedContent struct {
	Content
	stale bool
}

// NewExtentCache returns an empty ExtentCache that calls c. log may be nil.
func NewExtentCache(c Caller, log *slog.Logger) *ExtentCache {
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	return &ExtentCache{call: c, log: log, byID: map[uint64]cachedContent{}, asking: map[uint64]*asking{}}
}

// Get returns the file's current content. While another Get asks the
// server for it, it waits for that call's answer rather than making its own,
// unless that call fails, as when its caller gives up.
func (x *ExtentCache) Get(ctx context.Context, id uint64) (Content, error) {
	for {
		x.mu.Lock()
		held, ok := x.byID[id]
		if ok && !held.stale {
			x.mu.Unlock()
			return held.Content, nil
		}
		if a := x.asking[id]; a != nil {
			x.mu.Unlock()
			select {
			case <-a.done:
			case <-ctx.Done():
				return Content{}, ctx.Err()
			}
			if a.err == nil {
				return a.c, nil
			}
			continue
		}
		a := &asking{done: make(chan struct{})}
		x.asking[id] = a
		epoch, resets := x.epoch, x.resets
		x.mu.Unlock()

		a.c, a.err = x.fetch(ctx, id, held.Content, resets)
		a.c.ID = id
		x.mu.Lock()
		if a.err == nil && x.epoch == epoch {
			x.byID[id] = cachedContent{Content: a.c}
		}
		if x.asking[id] == a {
			delete(x.asking, id)
		}
		x.mu.Unlock()
		close(a.done)
		if a.err != nil {
			return Content{}, a.err
		}
		return a.c, nil
	}
}

// Refresh brings the file's content up to date, as Get does, for a file
// whose content a push said changed. It also returns the extents of chunks
// before didn't have, in the content's order and once each, which a read of
// the file would have to fetch: every extent, if before has none. before is
// what Held gave just before the push was applied, so a read that brings the
// new content first doesn't hide what the push changed.
func (x *ExtentCache) Refresh(ctx context.Context, id uint64, before Content) (Content, []Extent, error) {
	c, err := x.Get(ctx, id)
	if err != nil {
		return Content{}, nil, err
	}
	return c, c.newSince(before), nil
}

// Held returns the file's content as cached, even if a push has said it
// changed since, without a call; none if nothing is cached.
func (x *ExtentCache) Held(id uint64) Content {
	x.mu.Lock()
	defer x.mu.Unlock()
	return x.byID[id].Content
}

// newSince returns c's extents of chunks before has none of, once each.
func (c Content) newSince(before Content) []Extent {
	seen := make(map[[32]byte]bool, len(before.Extents))
	for _, e := range before.Extents {
		seen[e.Hash] = true
	}
	var fresh []Extent
	for _, e := range c.Extents {
		if !seen[e.Hash] {
			seen[e.Hash] = true
			fresh = append(fresh, e)
		}
	}
	return fresh
}

// fetch asks the server for the file's current content: only for what
// changed since held, if held has any extents. resets is what x.resets was
// when held was read. If a Reset comes during the call, the Session may have
// sent it again after the reconnect, so changes it gives may be to other
// content than held, and the whole list is asked for.
func (x *ExtentCache) fetch(ctx context.Context, id uint64, held Content, resets uint64) (Content, error) {
	var since uint64
	if len(held.Extents) > 0 {
		since = held.Generation
	}
	r, err := x.ask(ctx, id, since)
	if err != nil {
		return Content{}, err
	}
	if since != 0 && r.GetDelta() != nil {
		if !x.resetSince(resets) {
			c, err := held.changed(r)
			if err == nil {
				return c, nil
			}
			x.log.WarnContext(ctx, "the server's changes to a file's extents don't fit the ones held: asking for the whole list",
				slog.Uint64("id", id), slog.Uint64("since", since), slog.Any("err", err))
		}
		if r, err = x.ask(ctx, id, 0); err != nil {
			return Content{}, err
		}
	}
	c, err := newContent(r)
	if err != nil {
		return Content{}, fmt.Errorf("the extents of %d: %w", id, err)
	}
	return c, nil
}

// resetSince reports whether Reset was called since x.resets was resets.
func (x *ExtentCache) resetSince(resets uint64) bool {
	x.mu.Lock()
	defer x.mu.Unlock()
	return x.resets != resets
}

// ask makes the GetExtents call, for what changed since a Generation if
// since isn't 0. A server older than that field gives the whole list.
func (x *ExtentCache) ask(ctx context.Context, id, since uint64) (*flarefsv1.GetExtentsResult, error) {
	reply, err := x.call.Call(ctx, &flarefsv1.ClientMessage{
		Call: &flarefsv1.ClientMessage_GetExtents{GetExtents: &flarefsv1.GetExtents{Id: id, SinceGeneration: since}},
	})
	if err != nil {
		return nil, fmt.Errorf("getting the extents of %d: %w", id, err)
	}
	r := reply.GetGetExtents()
	if r == nil {
		return nil, errors.New("the server answered GetExtents with something else")
	}
	return r, nil
}

// Peek returns the file's current content if it's cached, without a call.
func (x *ExtentCache) Peek(id uint64) (Content, bool) {
	x.mu.Lock()
	defer x.mu.Unlock()
	c, ok := x.byID[id]
	if !ok || c.stale {
		return Content{}, false
	}
	return c.Content, true
}

// Put records a file's content after this Session committed it: the server
// doesn't push a Session its own changes.
func (x *ExtentCache) Put(id uint64, c Content) {
	x.mu.Lock()
	defer x.mu.Unlock()
	x.epoch++
	c.ID = id
	x.byID[id] = cachedContent{Content: c}
	delete(x.asking, id)
}

// Apply marks stale the extents of files whose content a push or a catch-up
// changed, and drops those of files that were removed. Those already of the
// Generation the file is now at stay current, as after a catch-up that
// includes this Session's own Commit (ADR 0048). It doesn't block.
func (x *ExtentCache) Apply(changes []*flarefsv1.Change) {
	x.mu.Lock()
	defer x.mu.Unlock()
	x.epoch++
	for _, ch := range changes {
		switch ch.GetKind() {
		case flarefsv1.ChangeKind_CHANGE_KIND_CONTENT:
			delete(x.asking, ch.GetId())
			if c, ok := x.byID[ch.GetId()]; ok && (ch.GetEntry() == nil || ch.GetEntry().GetGeneration() != c.Generation) {
				c.stale = true
				x.byID[ch.GetId()] = c
			}
		case flarefsv1.ChangeKind_CHANGE_KIND_UNLINKED:
			delete(x.byID, ch.GetId())
			delete(x.asking, ch.GetId())
		}
	}
}

// Reset drops everything, for a reconnect that couldn't catch up. Nothing
// is kept as stale: the Volume may have been rolled back meanwhile, and a
// Generation's number then used again for other content (ADR 0022).
func (x *ExtentCache) Reset() {
	x.mu.Lock()
	defer x.mu.Unlock()
	x.epoch++
	x.resets++
	x.byID = map[uint64]cachedContent{}
	x.asking = map[uint64]*asking{}
}
