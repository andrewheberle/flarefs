package meta

import (
	"context"
	"fmt"
	"slices"
	"strings"

	flarefsv1 "github.com/andrewheberle/flarefs/client/internal/gen/flarefs/v1"
	"github.com/andrewheberle/flarefs/client/internal/names"
	"github.com/andrewheberle/flarefs/client/internal/vfs"
)

// EntryOf converts an entry from a reply.
func EntryOf(e *flarefsv1.Entry) vfs.Entry { return toEntry(e) }

// Path returns the names from the root down to the file or folder, as Open
// takes them. A name a push left unknown is found by listing its folder
// again.
func (c *Cache) Path(ctx context.Context, id uint64) ([]string, error) {
	// Each pass fills in at least one unknown name, or fails.
	for range 64 {
		path, missing, err := c.pathCached(id)
		if err != nil {
			return nil, err
		}
		if missing == 0 {
			return path, nil
		}
		if _, err := c.readDir(ctx, missing); err != nil {
			return nil, err
		}
	}
	return nil, fmt.Errorf("finding the path of %d: names keep changing", id)
}

// pathCached builds the path from the cache. If a name on it is unknown,
// it returns the folder whose listing would give it.
func (c *Cache) pathCached(id uint64) (path []string, missing uint64, err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.pathLocked(id)
}

// pathLocked is pathCached with c.mu held.
func (c *Cache) pathLocked(id uint64) (path []string, missing uint64, err error) {
	for cur := id; cur != vfs.RootID; {
		n := c.nodes[cur]
		if n == nil || n.parent == 0 {
			return nil, 0, notExist(fmt.Sprintf("ID %d", id))
		}
		if n.name == "" {
			if _, listed := c.dirs[n.parent]; listed {
				// Listed, and not in it: it's gone from there.
				return nil, 0, notExist(fmt.Sprintf("ID %d", id))
			}
			return nil, n.parent, nil
		}
		path = append(path, n.name)
		cur = n.parent
		if len(path) > 4096 {
			return nil, 0, fmt.Errorf("the path of %d loops", id)
		}
	}
	slices.Reverse(path)
	return path, 0, nil
}

// Created records an entry this Session created, or found by opening a
// path, from the server's reply. Other Sessions are told by a push; this
// one isn't, so the cache updates itself.
func (c *Cache) Created(e vfs.Entry) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.epoch++
	c.place(e)
}

// Moves returns how many changes to where names are the cache has
// recorded, for CreatedFolder.
func (c *Cache) Moves() uint64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.moves
}

// CreatedFolder records a folder this Session just created, as Created
// does, with an empty listing, so a lookup in it is answered without
// listing it (#514). since is Moves from before the call that made it.
// Nothing can be in the folder before the reply, but a push about a name
// put in it since, a reconnect, or another of this Session's calls may be
// recorded before this runs. So the listing is left unknown if any name
// moved since.
func (c *Cache) CreatedFolder(e vfs.Entry, since uint64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	moved := c.moves != since
	c.epoch++
	c.place(e)
	if e.Folder && !moved && c.dirs[e.ID] == nil {
		c.dirs[e.ID] = &listing{byKey: map[string]uint64{}}
	}
}

// Updated records new attributes for an entry from the server's reply.
func (c *Cache) Updated(e vfs.Entry) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.epoch++
	if n := c.nodes[e.ID]; n != nil && n.name != "" && n.parent == e.Parent {
		n.entry = &e
		c.noteLocked(e)
		return
	}
	c.place(e)
}

// Saved records the entry a Commit of this Session's returned, and tells
// the kernel to forget the file's attributes: it may hold ones from before
// the Commit, from the reply to a write or a size change, for as long as
// their timeout (#407).
func (c *Cache) Saved(e vfs.Entry) {
	c.Updated(e)
	c.mu.Lock()
	inv := c.inval
	c.mu.Unlock()
	if inv != nil {
		inv.InvalidateAttributes(e.ID)
	}
}

// Folders records the folders a call of this Session's added a name to or
// took one from, as its reply gives them: their written and changed times
// moved with their names, and the Session isn't pushed its own changes
// (#406). Like Apply, it takes them in the order the server sent them, on
// the Session's reading goroutine, so a later push isn't overwritten.
func (c *Cache) Folders(folders []*flarefsv1.Entry) {
	if len(folders) == 0 {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.epoch++
	for _, f := range folders {
		c.folderLocked(f)
	}
}

// Removed records that this Session removed a name.
func (c *Cache) Removed(parent uint64, name string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.epoch++
	c.unplace(parent, name)
}

// Moved records that this Session renamed an entry, as the server's reply
// describes it, replacing whatever had the new name.
func (c *Cache) Moved(from uint64, fromName string, e vfs.Entry) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.epoch++
	c.unplace(from, fromName)
	c.unplace(e.Parent, e.Name)
	c.place(e)
}

// Renamed records that this Session renamed an entry through a Handle, as
// the server's reply describes it, replacing whatever had the new name. A
// folder keeps its listing: what's in it hasn't changed.
func (c *Cache) Renamed(e vfs.Entry) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.epoch++
	l := c.dirs[e.ID]
	c.unplace(e.Parent, e.Name)
	c.place(e)
	if l != nil && e.Folder {
		c.dirs[e.ID] = l
	}
}

// Stale drops the entry with the ID, and the listing of the folder it's
// in, so both are asked for again: for a change the server made without
// saying, such as removing a Delete pending file when its last Handle went.
func (c *Cache) Stale(id uint64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.epoch++
	if n := c.nodes[id]; n != nil {
		n.entry = nil
		delete(c.dirs, n.parent)
	}
}

// StaleIfDeletePending drops what's cached of id, as Stale does, if it says
// id is Delete pending. A release by this Session may have been the last,
// and so removed it, and the server tells only the other Sessions.
func (c *Cache) StaleIfDeletePending(id uint64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if n := c.nodes[id]; n != nil && n.entry != nil && n.entry.DeletePending {
		c.epoch++
		n.entry = nil
		delete(c.dirs, n.parent)
	}
}

// StaleFolder drops the listing of the folder at path, and the attributes
// of everything in it, so they're asked for again. It makes no calls: a
// folder the cache can't find has nothing cached to drop.
func (c *Cache) StaleFolder(path []string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	id, ok := c.cachedID(path)
	if !ok {
		return
	}
	c.epoch++
	delete(c.dirs, id)
	for _, n := range c.nodes {
		if n.parent == id {
			n.entry = nil
		}
	}
}

// cachedID finds the ID at path from what's cached. c.mu is held.
func (c *Cache) cachedID(path []string) (uint64, bool) {
	cur := uint64(vfs.RootID)
	for _, name := range path {
		next, ok := c.childID(cur, names.Key(name))
		if !ok {
			return 0, false
		}
		cur = next
	}
	return cur, true
}

// childID finds the ID of the name with the key in the folder, from its
// listing or, without one, from the names known. c.mu is held.
func (c *Cache) childID(folder uint64, key string) (uint64, bool) {
	if l := c.dirs[folder]; l != nil {
		id, ok := l.byKey[key]
		return id, ok
	}
	for id, n := range c.nodes {
		if n.parent == folder && n.name != "" && names.Key(n.name) == key {
			return id, true
		}
	}
	return 0, false
}

// place puts e under its name in its folder. c.mu is held.
func (c *Cache) place(e vfs.Entry) {
	c.moves++
	if old := c.nodes[e.ID]; old != nil && old.name != "" && (old.parent != e.Parent || old.name != e.Name) {
		c.unplace(old.parent, old.name)
	}
	c.nodes[e.ID] = &node{entry: &e, parent: e.Parent, name: e.Name}
	c.noteLocked(e)
	l := c.dirs[e.Parent]
	if l == nil {
		return
	}
	key := names.Key(e.Name)
	if prev, ok := l.byKey[key]; ok && prev != e.ID {
		c.dropFrom(l, prev)
	}
	if _, ok := l.byKey[key]; ok {
		return
	}
	l.byKey[key] = e.ID
	// Keep the server's order: by name key, compared byte by byte.
	i, _ := slices.BinarySearchFunc(l.order, key, func(id uint64, k string) int {
		return strings.Compare(names.Key(c.nodes[id].name), k)
	})
	l.order = slices.Insert(l.order, i, e.ID)
}

// unplace removes the name from its folder. c.mu is held.
func (c *Cache) unplace(parent uint64, name string) {
	c.moves++
	key := names.Key(name)
	if l := c.dirs[parent]; l != nil {
		if id, ok := l.byKey[key]; ok {
			c.dropFrom(l, id)
			return
		}
	}
	// Not listed: find the node by its place.
	for id, n := range c.nodes {
		if n.parent == parent && n.name != "" && names.Key(n.name) == key {
			c.forget(id)
			return
		}
	}
}

// dropFrom removes id from the listing l, and forgets where it was.
// c.mu is held.
func (c *Cache) dropFrom(l *listing, id uint64) {
	if n := c.nodes[id]; n != nil {
		delete(l.byKey, names.Key(n.name))
	}
	l.order = slices.DeleteFunc(l.order, func(x uint64) bool { return x == id })
	c.forget(id)
}

// forget marks a node as removed: it's nowhere, and has no valid attributes.
// A file open elsewhere in this Session can still be read by its ID, and one
// it holds keeps its attributes (Hold). c.mu is held.
func (c *Cache) forget(id uint64) {
	if n := c.nodes[id]; n != nil {
		n.entry = nil
		n.parent, n.name = 0, ""
	}
	delete(c.dirs, id)
}
