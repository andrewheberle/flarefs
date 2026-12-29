// Package meta is the client's metadata cache: it answers lookups,
// attributes and listings, including "not found", from what the server last
// said, until the change feed says otherwise (design review §4.3).
package meta

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	flarefsv1 "github.com/andrewheberle/flarefs/client/internal/gen/flarefs/v1"
	"github.com/andrewheberle/flarefs/client/internal/names"
	"github.com/andrewheberle/flarefs/client/internal/tracing"
	"github.com/andrewheberle/flarefs/client/internal/vfs"
)

// Caller makes calls on the Session.
type Caller interface {
	Call(ctx context.Context, msg *flarefsv1.ClientMessage) (*flarefsv1.Reply, error)
}

// Cache implements vfs.FileSystem's reads over a Session. A folder's listing
// is fetched whole by ReadDir on the first lookup in it, so every name in it,
// present or not, is answered locally after that. Entries stay valid while
// the Session is up: a push from another Session updates or invalidates
// what it changed, and a reconnect applies the changes it missed, or
// invalidates everything if it can't be sent them (ADR 0048).
type Cache struct {
	call Caller

	hits, notFound, misses atomic.Uint64

	mu sync.Mutex
	// epoch counts invalidations, so a reply fetched before one isn't
	// cached after it.
	epoch uint64
	// clock counts the uses of listings, so the most recently used can be
	// kept (ADR 0048).
	clock uint64
	nodes map[uint64]*node
	dirs  map[uint64]*listing
	// fetches are the ReadDirs in flight, so concurrent lookups in one
	// folder share one call.
	fetches map[uint64]*fetch
	// held are the files open through Hold, by ID.
	held     map[uint64]*held
	inval    vfs.Invalidator
	observer vfs.ChangeObserver
}

// node is what's known of a file or folder: always where it is, and its
// attributes while they're valid.
type node struct {
	// entry is nil when its attributes are no longer valid.
	entry *vfs.Entry
	// parent and name place it. name is empty when it's unknown, after a
	// rename, until the parent's listing is fetched again. Both are empty
	// once it's removed.
	parent uint64
	name   string
}

// listing is a folder's complete list of names.
type listing struct {
	byKey map[string]uint64
	order []uint64
	// used is the Cache's clock when it was last used.
	used uint64
}

// useLocked notes that l is being used. c.mu is held.
func (c *Cache) useLocked(l *listing) {
	c.clock++
	l.used = c.clock
}

type fetch struct {
	done    chan struct{}
	entries []vfs.Entry
	err     error
}

// New returns an empty Cache that calls c.
func New(c Caller) *Cache {
	return &Cache{
		call:    c,
		nodes:   map[uint64]*node{vfs.RootID: {}},
		dirs:    map[uint64]*listing{},
		fetches: map[uint64]*fetch{},
		held:    map[uint64]*held{},
	}
}

// Stats counts how a Cache answered lookups, listings and attribute reads.
type Stats struct {
	// Hits counts those answered from the cache, NotFound the lookups it
	// answered "not found", and Misses those that asked the server.
	Hits, NotFound, Misses uint64
}

// Stats returns the Cache's counts.
func (c *Cache) Stats() Stats {
	return Stats{Hits: c.hits.Load(), NotFound: c.notFound.Load(), Misses: c.misses.Load()}
}

// SetInvalidator sets who is told about invalidations, such as the kernel
// through an adapter.
func (c *Cache) SetInvalidator(inv vfs.Invalidator) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.inval = inv
}

// SetObserver sets who is told of each push of changes, with what the
// cache knew of them, such as an adapter that reports changes by path.
func (c *Cache) SetObserver(o vfs.ChangeObserver) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.observer = o
}

// Lookup implements vfs.FileSystem.
func (c *Cache) Lookup(ctx context.Context, parent uint64, name string) (vfs.Entry, error) {
	key := names.Key(name)
	if e, ok, err := c.lookupCached(parent, key, name); ok {
		if err != nil {
			c.notFound.Add(1)
		} else {
			c.hits.Add(1)
		}
		return e, err
	}
	c.misses.Add(1)
	entries, err := c.readDir(ctx, parent)
	if err != nil {
		return vfs.Entry{}, err
	}
	for _, e := range entries {
		if names.Key(e.Name) == key {
			return e, nil
		}
	}
	return vfs.Entry{}, notExist(name)
}

// Resolve finds the file or folder at path from the root, from the cache
// where it can. A folder on the path that doesn't exist, or is a file, is
// an error wrapping vfs.ErrPathNotFound; a last name that doesn't exist is
// an error wrapping fs.ErrNotExist alone.
func (c *Cache) Resolve(ctx context.Context, path []string) (vfs.Entry, error) {
	e, err := c.GetInfo(ctx, vfs.RootID)
	if err != nil {
		return vfs.Entry{}, err
	}
	for i, name := range path {
		if !e.Folder {
			return vfs.Entry{}, fmt.Errorf("%w: %s is a file", vfs.ErrPathNotFound, tracing.Quote(e.Name))
		}
		e, err = c.Lookup(ctx, e.ID, name)
		if err != nil && i < len(path)-1 && errors.Is(err, fs.ErrNotExist) {
			return vfs.Entry{}, fmt.Errorf("%w: %w", vfs.ErrPathNotFound, err)
		}
		if err != nil {
			return vfs.Entry{}, err
		}
	}
	return e, nil
}

// Cached finds the file or folder at path from the root in the cache
// alone, making no call: ok is false if the cache doesn't hold its entry.
// Unlike Resolve, it isn't counted in Stats.
func (c *Cache) Cached(path []string) (_ vfs.Entry, ok bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	id := uint64(vfs.RootID)
	for _, name := range path {
		// Only a folder has a listing, so a path through a file isn't found.
		l := c.dirs[id]
		if l == nil {
			return vfs.Entry{}, false
		}
		c.useLocked(l)
		if id, ok = l.byKey[names.Key(name)]; !ok {
			return vfs.Entry{}, false
		}
	}
	if n := c.nodes[id]; n != nil && n.entry != nil {
		return *n.entry, true
	}
	return vfs.Entry{}, false
}

// lookupCached answers from the cache, if it can: ok is false if it can't.
func (c *Cache) lookupCached(parent uint64, key, name string) (vfs.Entry, bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	l := c.dirs[parent]
	if l == nil {
		return vfs.Entry{}, false, nil
	}
	c.useLocked(l)
	id, found := l.byKey[key]
	if !found {
		return vfs.Entry{}, true, notExist(name)
	}
	if n := c.nodes[id]; n != nil && n.entry != nil {
		return *n.entry, true, nil
	}
	return vfs.Entry{}, false, nil
}

// GetInfo implements vfs.FileSystem. There's no call to get one entry by
// ID, so a file's attributes are refreshed by listing its folder, and the
// root's by looking up the empty path.
func (c *Cache) GetInfo(ctx context.Context, id uint64) (vfs.Entry, error) {
	c.mu.Lock()
	n := c.nodes[id]
	if n != nil && n.entry != nil {
		e := *n.entry
		c.mu.Unlock()
		c.hits.Add(1)
		return e, nil
	}
	c.mu.Unlock()
	if n == nil {
		c.notFound.Add(1)
		return vfs.Entry{}, notExist(fmt.Sprintf("ID %d", id))
	}
	c.misses.Add(1)
	if id == vfs.RootID {
		return c.fetchRoot(ctx)
	}
	c.mu.Lock()
	parent, gone := n.parent, c.goneLocked(id, n)
	c.mu.Unlock()
	if gone {
		return c.nameless(id)
	}
	entries, err := c.readDir(ctx, parent)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return vfs.Entry{}, err
	}
	for _, e := range entries {
		if e.ID == id {
			return e, nil
		}
	}
	return c.nameless(id)
}

// ReadDir implements vfs.FileSystem.
func (c *Cache) ReadDir(ctx context.Context, folder uint64) ([]vfs.Entry, error) {
	if entries, ok := c.readDirCached(folder); ok {
		c.hits.Add(1)
		return entries, nil
	}
	c.misses.Add(1)
	return c.readDir(ctx, folder)
}

// readDirCached returns the folder's listing if it, and every entry in it,
// is valid.
func (c *Cache) readDirCached(folder uint64) ([]vfs.Entry, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	l := c.dirs[folder]
	if l == nil {
		return nil, false
	}
	c.useLocked(l)
	entries := make([]vfs.Entry, 0, len(l.order))
	for _, id := range l.order {
		n := c.nodes[id]
		if n == nil || n.entry == nil {
			return nil, false
		}
		entries = append(entries, *n.entry)
	}
	return entries, true
}

// readDir fetches the folder's listing and caches it, sharing a fetch
// already in flight.
func (c *Cache) readDir(ctx context.Context, folder uint64) ([]vfs.Entry, error) {
	c.mu.Lock()
	f, inFlight := c.fetches[folder]
	if !inFlight {
		f = &fetch{done: make(chan struct{})}
		c.fetches[folder] = f
	}
	epoch := c.epoch
	c.mu.Unlock()

	if inFlight {
		select {
		case <-f.done:
			return f.entries, f.err
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}

	// A listing fetched across an invalidation, such as a push or the reset
	// at a reconnect, may predate it, so it isn't stored. Its entries can't
	// be returned unstored either: a file in it that the cache doesn't know
	// would then have no node, and the caller's next GetInfo of it would
	// fail. So it's fetched again, under the new epoch. A call sent again
	// after a dropped connection (#144) always crosses the reconnect's
	// reset. Pushes arriving faster than listings return could keep moving
	// the epoch, so after maxListingFetches the last listing is returned
	// unstored, as before.
	var entries []vfs.Entry
	var err error
	for attempt := 1; ; attempt++ {
		// The fetch is shared, so one caller's cancellation mustn't end it for
		// the others.
		entries, err = fetchListing(context.WithoutCancel(ctx), c.call.Call, folder)
		c.mu.Lock()
		if err == nil && c.epoch == epoch {
			c.storeListing(folder, entries)
		}
		if err != nil || c.epoch == epoch || attempt == maxListingFetches {
			break // with c.mu held
		}
		epoch = c.epoch
		c.mu.Unlock()
	}
	delete(c.fetches, folder)
	c.mu.Unlock()
	f.entries, f.err = entries, err
	close(f.done)
	if err != nil {
		return nil, fmt.Errorf("listing folder %d: %w", folder, err)
	}
	return entries, nil
}

// maxListingFetches bounds the fetches of one listing that each cross an
// invalidation.
const maxListingFetches = 3

// fetchListing asks the server for a folder's listing, with call.
func fetchListing(ctx context.Context, call func(context.Context, *flarefsv1.ClientMessage) (*flarefsv1.Reply, error), folder uint64) ([]vfs.Entry, error) {
	reply, err := call(ctx, &flarefsv1.ClientMessage{
		Call: &flarefsv1.ClientMessage_ReadDir{ReadDir: &flarefsv1.ReadDir{Folder: folder}},
	})
	if err != nil {
		return nil, err
	}
	r := reply.GetReadDir()
	if r == nil {
		return nil, errors.New("the server answered ReadDir with something else")
	}
	entries := make([]vfs.Entry, 0, len(r.GetEntries()))
	for _, e := range r.GetEntries() {
		entries = append(entries, toEntry(e))
	}
	return entries, nil
}

// storeListing caches a folder's listing and its entries. c.mu is held.
func (c *Cache) storeListing(folder uint64, entries []vfs.Entry) {
	l := &listing{byKey: make(map[string]uint64, len(entries)), order: make([]uint64, 0, len(entries))}
	for i := range entries {
		e := entries[i]
		l.byKey[names.Key(e.Name)] = e.ID
		l.order = append(l.order, e.ID)
		c.nodes[e.ID] = &node{entry: &e, parent: folder, name: e.Name}
		c.noteLocked(e)
	}
	c.useLocked(l)
	c.dirs[folder] = l
}

// fetchRoot looks up the root's attributes.
func (c *Cache) fetchRoot(ctx context.Context) (vfs.Entry, error) {
	c.mu.Lock()
	epoch := c.epoch
	c.mu.Unlock()
	reply, err := c.call.Call(ctx, &flarefsv1.ClientMessage{
		Call: &flarefsv1.ClientMessage_Lookup{Lookup: &flarefsv1.Lookup{}},
	})
	if err != nil {
		return vfs.Entry{}, fmt.Errorf("looking up the root: %w", err)
	}
	r := reply.GetLookup()
	if r == nil || r.GetEntry() == nil {
		return vfs.Entry{}, errors.New("the server answered Lookup with something else")
	}
	e := toEntry(r.GetEntry())
	c.mu.Lock()
	if c.epoch == epoch {
		c.nodes[vfs.RootID] = &node{entry: &e}
	}
	c.mu.Unlock()
	return e, nil
}

// Apply brings the cache up to date with a push from another Session, or
// with the changes a reconnect missed, which can include this one's own. A
// change that carries the file's entry updates the cached entry and moves
// its name between the cached listings, and a removal takes the name out of
// its folder's listing; any other change drops what it changed. It doesn't
// block, so it can run on the Session's reading goroutine.
func (c *Cache) Apply(changes []*flarefsv1.Change) {
	type entryRef struct {
		parent uint64
		name   string
	}
	var entries []entryRef
	var inodes []uint64
	var observed []vfs.Change

	c.mu.Lock()
	// A listing fetched before the push mustn't be stored over what it
	// patches.
	c.epoch++
	observer := c.observer
	for _, ch := range changes {
		id, parent, kind := ch.GetId(), ch.GetParent(), ch.GetKind()
		inodes = append(inodes, id)
		n := c.nodes[id]
		if observer != nil {
			observed = append(observed, c.observedLocked(ch, n))
		}
		if kind == flarefsv1.ChangeKind_CHANGE_KIND_CONTENT && n != nil && n.name != "" {
			// An open keeps to the version it opened, so the name may now
			// be another node's (ADR 0049).
			entries = append(entries, entryRef{n.parent, n.name})
		}
		nameChanged := kind != flarefsv1.ChangeKind_CHANGE_KIND_INFO && kind != flarefsv1.ChangeKind_CHANGE_KIND_CONTENT
		if nameChanged {
			// Tell the kernel to forget the old name, and the folders'
			// listings.
			if n != nil && n.name != "" {
				entries = append(entries, entryRef{n.parent, n.name})
				inodes = append(inodes, n.parent)
			}
			if parent != 0 {
				inodes = append(inodes, parent)
			}
		}
		switch {
		case c.applyEntryLocked(ch):
		case kind == flarefsv1.ChangeKind_CHANGE_KIND_RENAMED_FROM || kind == flarefsv1.ChangeKind_CHANGE_KIND_UNLINKED:
			c.applyRemovalLocked(ch, n)
		default:
			c.dropLocked(ch, n, nameChanged)
		}
		c.folderLocked(ch.GetFolder())
	}
	inv := c.inval
	c.mu.Unlock()

	if observer != nil {
		// A catch-up can bring tens of thousands, and an observer may
		// compare each with the rest it's told of at once.
		for part := range slices.Chunk(observed, maxObserved) {
			observer.Changed(part)
		}
	}
	if inv == nil {
		return
	}
	for _, e := range entries {
		inv.InvalidateEntry(e.parent, e.name)
	}
	for _, id := range inodes {
		inv.InvalidateInode(id)
	}
}

// maxObserved is the most changes an observer is told of at once.
const maxObserved = 1000

// folderLocked records the entry of a folder whose names changed, as the
// server sent it with the change or the reply to the call that made it
// (#406), if the cache has the folder where the entry places it. Each is
// applied in the order the server sent it, so it's the newest. c.mu is
// held.
func (c *Cache) folderLocked(pb *flarefsv1.Entry) {
	if pb == nil || pb.GetKind() != flarefsv1.Kind_KIND_FOLDER {
		return
	}
	e := toEntry(pb)
	n := c.nodes[e.ID]
	if n == nil || (e.ID != vfs.RootID && (n.parent != e.Parent || n.name != e.Name)) {
		return
	}
	n.entry = &e
	c.noteLocked(e)
}

// applyEntryLocked records the entry ch carries, as the file is now, and
// reports whether it had one. The entry may be newer than ch, as the server
// reads it when it sends the push. c.mu is held.
func (c *Cache) applyEntryLocked(ch *flarefsv1.Change) bool {
	switch ch.GetKind() {
	case flarefsv1.ChangeKind_CHANGE_KIND_CREATED,
		flarefsv1.ChangeKind_CHANGE_KIND_INFO,
		flarefsv1.ChangeKind_CHANGE_KIND_RENAMED_TO,
		flarefsv1.ChangeKind_CHANGE_KIND_CONTENT:
	default:
		return false
	}
	pushed := ch.GetEntry()
	if pushed == nil || pushed.GetId() != ch.GetId() || pushed.GetName() == "" || pushed.GetParent() == 0 {
		return false
	}
	e := toEntry(pushed)
	// A folder renamed keeps its listing: what's in it hasn't changed.
	l := c.dirs[e.ID]
	c.place(e)
	if l != nil && e.Folder {
		c.dirs[e.ID] = l
	}
	return true
}

// applyRemovalLocked takes the name ch removed out of its folder's listing.
// A name the cache has elsewhere is left: a later change in the push moved
// it there. c.mu is held.
func (c *Cache) applyRemovalLocked(ch *flarefsv1.Change, n *node) {
	removed := ch.GetKind() == flarefsv1.ChangeKind_CHANGE_KIND_UNLINKED
	if removed {
		defer delete(c.dirs, ch.GetId()) // a folder that's gone has no listing
	}
	if n == nil {
		return
	}
	if n.name == "" || n.parent != ch.GetParent() {
		if n.name == "" {
			n.entry = nil
			if removed && n.parent == ch.GetParent() {
				n.parent = 0
			}
		}
		return
	}
	// A folder renamed keeps its listing until the change that names it.
	kept := c.dirs[ch.GetId()]
	if l := c.dirs[n.parent]; l != nil {
		c.dropFrom(l, ch.GetId())
	} else {
		c.forget(ch.GetId())
	}
	if !removed {
		n.parent = ch.GetParent() // renamed, not gone
	}
	if kept != nil {
		c.dirs[ch.GetId()] = kept
	}
}

// dropLocked drops what ch changed, for a change that carries no entry: the
// file's cached entry, and for a change to a name, the listings that held
// it and hold it now. c.mu is held.
func (c *Cache) dropLocked(ch *flarefsv1.Change, n *node, nameChanged bool) {
	if n != nil {
		n.entry = nil
	}
	if !nameChanged {
		return
	}
	if n != nil && n.name != "" {
		delete(c.dirs, n.parent)
	}
	if parent := ch.GetParent(); parent != 0 {
		delete(c.dirs, parent)
	}
	if n != nil {
		n.name = ""
		if ch.GetKind() == flarefsv1.ChangeKind_CHANGE_KIND_RENAMED_TO && ch.GetParent() != 0 {
			n.parent = ch.GetParent()
		}
	}
	if ch.GetKind() == flarefsv1.ChangeKind_CHANGE_KIND_UNLINKED {
		delete(c.dirs, ch.GetId())
	}
}

// Reset invalidates everything, for a reconnect that couldn't be sent the
// changes made while the Session was down. Where each file is stays known, so
// its attributes can be fetched again.
func (c *Cache) Reset() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.epoch++
	for _, n := range c.nodes {
		n.entry = nil
	}
	c.dirs = map[uint64]*listing{}
}

func notExist(name string) error {
	return fmt.Errorf("%s: %w", tracing.Quote(name), fs.ErrNotExist)
}

func toEntry(e *flarefsv1.Entry) vfs.Entry {
	return vfs.Entry{
		ID:            e.GetId(),
		Parent:        e.GetParent(),
		Name:          e.GetName(),
		Folder:        e.GetKind() == flarefsv1.Kind_KIND_FOLDER,
		Size:          e.GetSize(),
		Generation:    e.GetGeneration(),
		Attributes:    e.GetAttributes(),
		Created:       time.Unix(0, e.GetCreatedNs()),
		Written:       time.Unix(0, e.GetWrittenNs()),
		Changed:       time.Unix(0, e.GetChangedNs()),
		DeletePending: e.GetDeletePending(),
	}
}

// changeKinds maps the server's change kinds to vfs's.
var changeKinds = map[flarefsv1.ChangeKind]vfs.ChangeKind{
	flarefsv1.ChangeKind_CHANGE_KIND_CREATED:      vfs.ChangeCreated,
	flarefsv1.ChangeKind_CHANGE_KIND_INFO:         vfs.ChangeInfo,
	flarefsv1.ChangeKind_CHANGE_KIND_CONTENT:      vfs.ChangeContent,
	flarefsv1.ChangeKind_CHANGE_KIND_RENAMED_FROM: vfs.ChangeRenamedFrom,
	flarefsv1.ChangeKind_CHANGE_KIND_RENAMED_TO:   vfs.ChangeRenamedTo,
	flarefsv1.ChangeKind_CHANGE_KIND_UNLINKED:     vfs.ChangeUnlinked,
}

// observedLocked describes ch for an observer, with where n, the cache's
// node for it if any, was before the change. c.mu is held.
func (c *Cache) observedLocked(ch *flarefsv1.Change, n *node) vfs.Change {
	o := vfs.Change{Kind: changeKinds[ch.GetKind()], ID: ch.GetId(), Parent: ch.GetParent()}
	if n == nil {
		return o
	}
	if path, missing, err := c.pathLocked(ch.GetId()); err == nil && missing == 0 {
		o.OldPath = path
	}
	_, listed := c.dirs[ch.GetId()]
	o.Folder = listed || (n.entry != nil && n.entry.Folder)
	return o
}
