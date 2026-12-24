package session

import (
	"bytes"
	"sync"
	"time"

	flarefsv1 "github.com/andrewheberle/flarefs/client/internal/gen/flarefs/v1"
)

// maxCacheAge is how long after the caches last started empty a reconnect
// still catches them up. Past it they're reset, so that a mistake in them
// can't last (ADR 0048).
const maxCacheAge = 7 * 24 * time.Hour

// cursor is how far through the Volume's changes the caches kept over a
// Session reflect it (ADR 0048), so a reconnect asks only for what came
// after. It starts at the seq a HelloResult gives, and each push applied
// moves it on. It can lag behind what the caches reflect, as a Session isn't
// pushed its own changes: applying a change twice does no harm. It must
// never be ahead.
type cursor struct {
	now func() time.Time

	mu sync.Mutex
	// at is where it is, or nil when it isn't known.
	at *position
	// emptied is when the caches last started empty.
	emptied time.Time
}

// position is a change's seq, in one Incarnation of the Volume.
type position struct {
	seq         uint64
	incarnation []byte
}

// Cursor is how far through the Volume's changes caches kept on disk
// reflect it (ADR 0048), so a later mount's first Hello asks only for what
// came after.
type Cursor struct {
	// Seq is the last change's they reflect, in the Incarnation.
	Seq         uint64
	Incarnation []byte
	// Emptied is when the caches last started empty.
	Emptied time.Time
}

// start puts the cursor where k, caches kept on disk, left it.
func (c *cursor) start(k Cursor) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.at = &position{seq: k.Seq, incarnation: k.Incarnation}
	c.emptied = k.Emptied
}

// toKeep returns the Cursor to keep the caches on disk with, or nil if
// they're not to be kept, as a Hello wouldn't catch them up.
func (c *cursor) toKeep() *Cursor {
	c.mu.Lock()
	defer c.mu.Unlock()
	p := c.sinceLocked()
	if p == nil {
		return nil
	}
	return &Cursor{Seq: p.seq, Incarnation: p.incarnation, Emptied: c.emptied}
}

// since returns where a Hello is to catch up from, or nil if the caches
// are to start empty instead.
func (c *cursor) since() *position {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.sinceLocked()
}

// sinceLocked is since with c.mu held.
func (c *cursor) sinceLocked() *position {
	if c.at == nil {
		return nil
	}
	// By the wall clock, as the monotonic one can stop while the machine
	// sleeps. If it was set back, the age isn't known.
	age := c.now().Round(0).Sub(c.emptied)
	if age < 0 || age > maxCacheAge {
		return nil
	}
	p := *c.at
	return &p
}

// greeted moves the cursor to where h, a Hello's answer, says the log is,
// and reports whether the caches are caught up to there from asked, which
// the Hello asked for. If not, they must start empty.
func (c *cursor) greeted(h *flarefsv1.HelloResult, asked *position) bool {
	caughtUp := asked != nil && h.Seq != nil && !h.GetCachesStale() && bytes.Equal(asked.incarnation, h.GetIncarnation())
	c.mu.Lock()
	defer c.mu.Unlock()
	c.at = nil
	if h.Seq != nil {
		c.at = &position{seq: h.GetSeq(), incarnation: h.GetIncarnation()}
	}
	if !caughtUp {
		c.emptied = c.now().Round(0)
	}
	return caughtUp
}

// applied moves the cursor on to seq, the last of a push's.
func (c *cursor) applied(seq uint64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.at != nil && seq > c.at.seq {
		c.at.seq = seq
	}
}

// restarted records that the caches were emptied while connected.
func (c *cursor) restarted() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.emptied = c.now().Round(0)
}

// forget drops the cursor, so the next reconnect resets the caches: a call
// that may have changed the Volume got no reply, so a push may move the
// cursor past a change the caches don't have.
func (c *cursor) forget() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.at = nil
}

// changesNothing reports whether a call of the kind leaves the Volume's
// changes log as it is, so one without a reply says nothing about it.
func changesNothing(kind string) bool {
	return resent[kind] || kind == "list_holders" || kind == "hello" || kind == "renew"
}
