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
	// An ExtentCache sets it on those it holds.
	ID         uint64
	Generation uint64
	Size       int64
	Extents    []Extent
}

// newContent checks a result that carries the whole list, and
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
	// The count is the server's word, so what's held and what the message
	// carries bound it: the splices can't make more than both.
	most := len(c.Extents)
	for _, sp := range d.GetSplices() {
		most += len(sp.GetInsert())
	}
	out := Content{Generation: r.GetGeneration(), Extents: make([]Extent, 0, min(int(d.GetExtents()), most))}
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

// since is the Generation to ask for changes to c since, or 0, for the whole
// list, if c has no extents.
func (c Content) since() uint64 {
	if len(c.Extents) == 0 {
		return 0
	}
	return c.Generation
}

// locate returns the index of the extent holding byte off, or
// len(c.Extents) if off is at or past the end.
func (c Content) locate(off int64) int {
	return sort.Search(len(c.Extents), func(i int) bool {
		e := c.Extents[i]
		return e.Offset+int64(e.Length) > off
	})
}

// ExtentCacheLimit is the most an ExtentCache holds by its estimate
// (listCost), besides the lists of open files, which it keeps whatever their
// size (#703).
const ExtentCacheLimit = 64 << 20

// listCost estimates the memory a list of n extents takes in an
// ExtentCache: what's measured of a file's entry, and of each extent.
func listCost(n int) int64 { return 128 + 48*int64(n) }

// ExtentCache keeps each file's current extents until a push says its
// content changed, so opening a file again costs no call. It then keeps
// them as stale, to ask the server only for what changed since (ADR 0039).
// Past ExtentCacheLimit, it drops the least recently used lists, except
// those of files that are open (SetOpen); the next Get of one asks for the
// whole list again.
type ExtentCache struct {
	call Caller
	log  *slog.Logger

	mu sync.Mutex
	// limit is ExtentCacheLimit, which tests lower.
	limit int64
	// used is the estimate of what the lists held take, by listCost.
	used int64
	// recent holds the lists that may be dropped, the most recently used
	// first, and aside those that were open when room was last needed,
	// until Closed or a use puts them back in recent.
	recent, aside ring
	// open reports whether a file is open here, from SetOpen.
	open func(id uint64) bool
	// uses counts the uses of lists, to stamp each with its last.
	uses  uint64
	epoch uint64
	// resets counts the calls to Reset, after which no extents held before
	// may be used to ask from.
	resets uint64
	byID   map[uint64]*cachedContent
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
	// cost is listCost of the extents.
	cost int64
	// prev and next place it in the cache's recent or aside ring, which
	// aside says.
	prev, next *cachedContent
	aside      bool
	// lastUse is the cache's count of uses at this one's last.
	lastUse uint64
}

// ring is a list of cachedContents, linked through a sentinel, which takes
// constant time to add to and remove from.
type ring struct{ head cachedContent }

func (r *ring) init() { r.head.prev, r.head.next = &r.head, &r.head }

// pushFront puts c first.
func (r *ring) pushFront(c *cachedContent) { link(&r.head, c, r.head.next) }

// back returns the last, or nil if r is empty.
func (r *ring) back() *cachedContent {
	if r.head.prev == &r.head {
		return nil
	}
	return r.head.prev
}

func link(prev, c, next *cachedContent) {
	c.prev, c.next = prev, next
	prev.next, next.prev = c, c
}

// unlink takes c out of whichever ring holds it.
func (c *cachedContent) unlink() {
	c.prev.next, c.next.prev = c.next, c.prev
	c.prev, c.next = nil, nil
}

// NewExtentCache returns an empty ExtentCache that calls c. log may be nil.
func NewExtentCache(c Caller, log *slog.Logger) *ExtentCache {
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	x := &ExtentCache{call: c, log: log, limit: ExtentCacheLimit}
	x.clear()
	return x
}

// SetOpen has the cache keep the lists of files open reports open, which it
// asks before dropping one. Call it before any other method.
//
// open is called with the cache's lock held, so the order is the cache's
// lock, then the locks open takes. Nothing may call the cache while holding
// one of those, and open must not wait on a call to the server.
func (x *ExtentCache) SetOpen(open func(id uint64) bool) {
	x.mu.Lock()
	defer x.mu.Unlock()
	x.open = open
}

// Closed tells the cache that the file id may no longer be open, so its
// list can go if room is needed, without waiting for another to be stored.
// It may be called whether or not the file was open. A list set aside while
// its file was open goes back among those that can be dropped only here, or
// at its next use, so the caller tells it of every way a file stops being
// open.
func (x *ExtentCache) Closed(id uint64) {
	x.mu.Lock()
	defer x.mu.Unlock()
	if c := x.byID[id]; c != nil && c.aside && !x.isOpen(id) {
		c.unlink()
		c.aside = false
		// Every list in recent was used since it was set aside, as the
		// least recently used, but those set aside and put back before it.
		// So it goes in front of the older of those, at the old end.
		at := x.recent.head.prev
		for at != &x.recent.head && at.lastUse < c.lastUse {
			at = at.prev
		}
		link(at, c, at.next)
	}
	x.trim()
}

// isOpen reports whether the file id is open. x.mu is held.
func (x *ExtentCache) isOpen(id uint64) bool { return x.open != nil && x.open(id) }

// clear empties the cache. x.mu is held, or x is new.
func (x *ExtentCache) clear() {
	x.byID = map[uint64]*cachedContent{}
	x.asking = map[uint64]*asking{}
	x.used = 0
	x.recent.init()
	x.aside.init()
}

// store caches c as the file's current content, the most recently used,
// and makes room for it. x.mu is held.
func (x *ExtentCache) store(id uint64, c Content) {
	c.ID = id
	held := x.byID[id]
	if held == nil {
		held = &cachedContent{}
		x.byID[id] = held
	} else {
		held.unlink()
		x.used -= held.cost
	}
	held.Content, held.stale, held.aside = c, false, false
	held.cost = listCost(len(c.Extents))
	x.used += held.cost
	x.uses++
	held.lastUse = x.uses
	x.recent.pushFront(held)
	x.trim()
}

// touch makes c the most recently used. x.mu is held.
func (x *ExtentCache) touch(c *cachedContent) {
	c.unlink()
	c.aside = false
	x.uses++
	c.lastUse = x.uses
	x.recent.pushFront(c)
}

// drop forgets c. x.mu is held.
func (x *ExtentCache) drop(c *cachedContent) {
	c.unlink()
	x.used -= c.cost
	delete(x.byID, c.ID)
}

// trim drops the least recently used lists until the cache is within its
// limit, setting aside those of open files, which stay however far past it
// they take the cache. Each step drops a list or sets one aside, so it
// walks no more than it takes. x.mu is held.
func (x *ExtentCache) trim() {
	for x.used > x.limit {
		c := x.recent.back()
		if c == nil {
			return
		}
		if x.isOpen(c.ID) {
			c.unlink()
			c.aside = true
			x.aside.pushFront(c)
			continue
		}
		x.drop(c)
	}
}

// estimate returns what the cache estimates its lists take.
func (x *ExtentCache) estimate() int64 {
	x.mu.Lock()
	defer x.mu.Unlock()
	return x.used
}

// Get returns the file's current content. While another Get asks the
// server for it, it waits for that call's answer rather than making its own,
// unless that call fails, as when its caller gives up.
func (x *ExtentCache) Get(ctx context.Context, id uint64) (Content, error) {
	for {
		x.mu.Lock()
		var base Content
		if held := x.byID[id]; held != nil {
			if !held.stale {
				x.touch(held)
				c := held.Content
				x.mu.Unlock()
				return c, nil
			}
			base = held.Content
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

		a.c, a.err = x.fetch(ctx, id, base, resets)
		a.c.ID = id
		x.mu.Lock()
		if a.err == nil && x.epoch == epoch {
			x.store(id, a.c)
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
	if c := x.byID[id]; c != nil {
		return c.Content
	}
	return Content{}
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
	since := held.since()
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
	c := x.byID[id]
	if c == nil || c.stale {
		return Content{}, false
	}
	x.touch(c)
	return c.Content, true
}

// Holding is what an ExtentCache holds of a file as an Open that asks for
// the file's extents is sent (Opening).
type Holding struct {
	id      uint64
	content Content
	// resets is the cache's resets then.
	resets uint64
}

// Since is the Generation for the Open to ask for changes since, or 0 for
// the whole list.
func (h Holding) Since() uint64 {
	return h.content.since()
}

// Opening returns what the cache holds of the file an Open is expected to
// find, even if a push has said it changed since; nothing for an id of 0,
// for a file not known yet.
func (x *ExtentCache) Opening(id uint64) Holding {
	x.mu.Lock()
	defer x.mu.Unlock()
	h := Holding{id: id, resets: x.resets}
	if c := x.byID[id]; c != nil {
		h.content = c.Content
	}
	return h
}

// Opened records the extents r that an Open's reply gave of the file id, as
// the file's current content. from is what Opening returned for the call.
// It's called as the reply arrives, in order with the pushes given to Apply,
// so r can't be older than what the cache holds, and it makes no call. If r
// is changes that don't fit what's held, as when the path named another file
// than expected, it's dropped, and the next Get asks the server.
func (x *ExtentCache) Opened(id uint64, from Holding, r *flarefsv1.GetExtentsResult) {
	var c Content
	var err error
	switch {
	case r.GetDelta() == nil:
		c, err = newContent(r)
	case from.Since() == 0 || from.id != id || x.resetSince(from.resets):
		return
	default:
		c, err = from.content.changed(r)
	}
	if err != nil {
		x.log.Warn("the extents that came with a file's Open can't be used: they're asked for when they're needed",
			slog.Uint64("id", id), slog.Uint64("since", from.Since()), slog.Any("err", err))
		return
	}
	x.mu.Lock()
	defer x.mu.Unlock()
	// The epoch stays, unlike in Put: a Get under way asked for content that
	// only a push, which moves the epoch itself, can have made older than c.
	// Moving it at every open would keep other files' Gets out of the cache.
	x.store(id, c)
}

// Put records a file's content after this Session committed it: the server
// doesn't push a Session its own changes.
func (x *ExtentCache) Put(id uint64, c Content) {
	x.mu.Lock()
	defer x.mu.Unlock()
	x.epoch++
	delete(x.asking, id)
	x.store(id, c)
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
			// Not a use: the list stays where it was among the recent.
			if c := x.byID[ch.GetId()]; c != nil && (ch.GetEntry() == nil || ch.GetEntry().GetGeneration() != c.Generation) {
				c.stale = true
			}
		case flarefsv1.ChangeKind_CHANGE_KIND_UNLINKED:
			if c := x.byID[ch.GetId()]; c != nil {
				x.drop(c)
			}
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
	x.clear()
}
