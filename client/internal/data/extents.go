// Package data is the client's file content: which chunks a file is made of,
// fetching them, and caching them on disk (design review §3.2.6).
package data

import (
	"context"
	"errors"
	"fmt"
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
	Generation uint64
	Size       int64
	Extents    []Extent
}

// newContent checks a GetExtents result and works out each extent's offset.
func newContent(r *flarefsv1.GetExtentsResult) (Content, error) {
	c := Content{Generation: r.GetGeneration(), Extents: make([]Extent, 0, len(r.GetExtents()))}
	for i, e := range r.GetExtents() {
		if len(e.GetSha256()) != 32 {
			return Content{}, fmt.Errorf("extent %d has a %d-byte hash", i, len(e.GetSha256()))
		}
		if e.GetLength() == 0 || e.GetLength() > MaxChunkLength {
			return Content{}, fmt.Errorf("extent %d is %d bytes long", i, e.GetLength())
		}
		x := Extent{Offset: c.Size, Length: e.GetLength()}
		copy(x.Hash[:], e.GetSha256())
		c.Extents = append(c.Extents, x)
		c.Size += int64(e.GetLength())
	}
	if uint64(c.Size) != r.GetSize() {
		return Content{}, fmt.Errorf("the extents add up to %d bytes, not the size %d", c.Size, r.GetSize())
	}
	return c, nil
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
// content changed, so opening a file again costs no call.
type ExtentCache struct {
	call Caller

	mu    sync.Mutex
	epoch uint64
	byID  map[uint64]Content
}

// NewExtentCache returns an empty ExtentCache that calls c.
func NewExtentCache(c Caller) *ExtentCache {
	return &ExtentCache{call: c, byID: map[uint64]Content{}}
}

// Get returns the file's current content.
func (x *ExtentCache) Get(ctx context.Context, id uint64) (Content, error) {
	x.mu.Lock()
	c, ok := x.byID[id]
	epoch := x.epoch
	x.mu.Unlock()
	if ok {
		return c, nil
	}
	reply, err := x.call.Call(ctx, &flarefsv1.ClientMessage{
		Call: &flarefsv1.ClientMessage_GetExtents{GetExtents: &flarefsv1.GetExtents{Id: id}},
	})
	if err != nil {
		return Content{}, fmt.Errorf("getting the extents of %d: %w", id, err)
	}
	r := reply.GetGetExtents()
	if r == nil {
		return Content{}, errors.New("the server answered GetExtents with something else")
	}
	c, err = newContent(r)
	if err != nil {
		return Content{}, fmt.Errorf("the extents of %d: %w", id, err)
	}
	x.mu.Lock()
	if x.epoch == epoch {
		x.byID[id] = c
	}
	x.mu.Unlock()
	return c, nil
}

// Peek returns the file's current content if it's cached, without a call.
func (x *ExtentCache) Peek(id uint64) (Content, bool) {
	x.mu.Lock()
	defer x.mu.Unlock()
	c, ok := x.byID[id]
	return c, ok
}

// Put records a file's content after this Session committed it: the server
// doesn't push a Session its own changes.
func (x *ExtentCache) Put(id uint64, c Content) {
	x.mu.Lock()
	defer x.mu.Unlock()
	x.epoch++
	x.byID[id] = c
}

// Apply drops the extents of files whose content a push changed, or that
// were removed. It doesn't block.
func (x *ExtentCache) Apply(changes []*flarefsv1.Change) {
	x.mu.Lock()
	defer x.mu.Unlock()
	x.epoch++
	for _, ch := range changes {
		switch ch.GetKind() {
		case flarefsv1.ChangeKind_CHANGE_KIND_CONTENT, flarefsv1.ChangeKind_CHANGE_KIND_UNLINKED:
			delete(x.byID, ch.GetId())
		}
	}
}

// Reset drops everything, for a reconnect.
func (x *ExtentCache) Reset() {
	x.mu.Lock()
	defer x.mu.Unlock()
	x.epoch++
	x.byID = map[uint64]Content{}
}
