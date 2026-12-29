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

// The methods that record what a reply says (Created, CreatedFolder,
// Updated, Saved, Removed, Moved, Renamed) must be called as the reply
// arrives, through session.WithRecord. Called once the call has returned,
// they could overwrite a newer push, and nothing would correct it (#611).

// EntryOf converts an entry from a reply.
func EntryOf(e *flarefsv1.Entry) vfs.Entry { return toEntry(e) }

// Path returns the names from the root down to the file or folder, as Open
// takes them. A name a push left unknown is found by listing its folder
// again.
func (c *Cache) Path(ctx context.Context, id uint64) ([]string, error) {
	return c.path(id, func(folder uint64) error {
		_, err := c.readDir(ctx, folder)
		return err
	})
}

// PathWith is Path, making any call it needs with call, which can fail where
// the Cache's own calls wait for a reconnect.
func (c *Cache) PathWith(ctx context.Context, id uint64, call func(context.Context, *flarefsv1.ClientMessage) (*flarefsv1.Reply, error)) ([]string, error) {
	return c.path(id, func(folder uint64) error {
		c.mu.Lock()
		epoch := c.epoch
		c.mu.Unlock()
		entries, err := fetchListing(ctx, call, folder)
		if err != nil {
			return fmt.Errorf("listing folder %d: %w", folder, err)
		}
		c.mu.Lock()
		defer c.mu.Unlock()
		if c.epoch == epoch { // or it's fetched again, as in readDir
			c.storeListing(folder, entries)
		}
		return nil
	})
}

// path is Path, with list to fetch a folder's listing into the cache.
func (c *Cache) path(id uint64, list func(folder uint64) error) ([]string, error) {
	// Each pass fills in at least one unknown name, or fails.
	for range 64 {
		path, missing, err := c.pathCached(id)
		if err != nil {
			return nil, err
		}
		if missing == 0 {
			return path, nil
		}
		if err := list(missing); err != nil {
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

// CreatedFolder records a folder this Session just created, as Created
// does, with an empty listing, so a lookup in it is answered without
// listing it (#514). Nothing can be in the folder before the reply, and a
// push about a name put in it since is applied after this.
func (c *Cache) CreatedFolder(e vfs.Entry) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.epoch++
	c.place(e)
	if e.Folder && c.dirs[e.ID] == nil {
		l := &listing{byKey: map[string]uint64{}}
		c.useLocked(l)
		c.dirs[e.ID] = l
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

// Amend has change set what this Session knows of the entry with the ID ahead
// of the server's word on it, and leaves the rest of it as it is by now. One
// whose attributes are no longer valid is left for the server to answer,
// unless it's open and has no name to ask by.
func (c *Cache) Amend(id uint64, change func(*vfs.Entry)) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.epoch++
	n := c.nodes[id]
	if n == nil {
		return
	}
	if n.entry != nil {
		e := *n.entry
		change(&e)
		n.entry = &e
		c.noteLocked(e)
		return
	}
	if h := c.held[id]; h != nil && c.goneLocked(id, n) {
		change(&h.entry)
	}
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
// describes it, replacing whatever had the new name. A folder keeps its
// listing, as in Renamed.
func (c *Cache) Moved(from uint64, fromName string, e vfs.Entry) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.epoch++
	l := c.dirs[e.ID]
	c.unplace(from, fromName)
	c.unplace(e.Parent, e.Name)
	c.place(e)
	if l != nil && e.Folder {
		c.dirs[e.ID] = l
	}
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

// Stale drops the entry with the ID, so it's asked for again: for a change
// the server made without saying, such as removing a Delete pending file
// when its last Handle went. The listing of the folder it's in is kept, as
// nothing else in it changed: a lookup of another name there is still
// answered from the cache, and one of its name asks again (#509).
func (c *Cache) Stale(id uint64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.epoch++
	if n := c.nodes[id]; n != nil {
		n.entry = nil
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
	}
}

// Deleted records that the server removed the file or folder with the ID, as
// it does a Delete pending one at the release of its last Handle, without
// telling the Session that released it. It goes by ID, not by name, as
// another file may have taken the name since. It's for one this Session
// alone held, so it knows the release was the last (#509); otherwise Stale
// asks the server. It returns the folder the file was in, for StaleListing
// if the release turns out not to have reached the server, and ok false if
// the cache had nothing of it to remove.
func (c *Cache) Deleted(id uint64) (folder uint64, ok bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	n := c.nodes[id]
	if n == nil || n.parent == 0 {
		return 0, false // removed already, or the root
	}
	c.epoch++
	folder = n.parent
	if l := c.dirs[folder]; l != nil {
		for key, x := range l.byKey {
			if x == id {
				delete(l.byKey, key)
				l.order = slices.DeleteFunc(l.order, func(x uint64) bool { return x == id })
				break
			}
		}
	}
	c.forget(id)
	return folder, true
}

// StaleListing drops the listing of the folder with the ID, so it's asked
// for again: what Deleted took from it may still be there.
func (c *Cache) StaleListing(folder uint64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.epoch++
	delete(c.dirs, folder)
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
