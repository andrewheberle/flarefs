package meta

import (
	"fmt"

	"github.com/andrewheberle/flarefs/client/internal/names"
	"github.com/andrewheberle/flarefs/client/internal/vfs"
)

// held is a file kept by Hold.
type held struct {
	opens int
	// entry is the file as last known.
	entry vfs.Entry
}

// Hold keeps the attributes of the open file e, so GetInfo still answers for
// it once its name has gone: POSIX keeps an unlinked file usable through its
// open file descriptors (#402), and no listing has it to ask for. Each Hold
// needs an Unhold, when the file is closed.
func (c *Cache) Hold(e vfs.Entry) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if h := c.held[e.ID]; h != nil {
		h.opens++
		return
	}
	c.held[e.ID] = &held{opens: 1, entry: e}
}

// Known returns the attributes of the file or folder id as they were last
// known, if they are: unlike GetInfo, it never asks the server.
func (c *Cache) Known(id uint64) (vfs.Entry, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if n := c.nodes[id]; n != nil && n.entry != nil {
		return *n.entry, true
	}
	if h := c.held[id]; h != nil {
		return h.entry, true
	}
	return vfs.Entry{}, false
}

// CachedInfo is GetInfo from the cache alone, making no call: ok is false if
// only the server can say. Unlike Known, it never gives an entry that has been
// invalidated. It isn't counted in Stats.
func (c *Cache) CachedInfo(id uint64) (_ vfs.Entry, ok bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	n := c.nodes[id]
	if n == nil {
		return vfs.Entry{}, false
	}
	if n.entry != nil {
		return *n.entry, true
	}
	if h := c.held[id]; h != nil && c.goneLocked(id, n) {
		return h.nameless(), true
	}
	return vfs.Entry{}, false
}

// Unhold undoes a Hold. After the last, a file without a name is forgotten.
func (c *Cache) Unhold(id uint64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	h := c.held[id]
	if h == nil {
		return
	}
	if h.opens--; h.opens > 0 {
		return
	}
	delete(c.held, id)
	if n := c.nodes[id]; n != nil && n.parent == 0 && id != vfs.RootID {
		delete(c.nodes, id)
	}
}

// noteLocked keeps a held file's attributes current. c.mu is held.
func (c *Cache) noteLocked(e vfs.Entry) {
	if h := c.held[e.ID]; h != nil {
		h.entry = e
	}
}

// goneLocked reports whether the file or folder is known to have no name
// where it was: it was removed, or its folder's listing doesn't have it.
// c.mu is held.
func (c *Cache) goneLocked(id uint64, n *node) bool {
	if n.parent == 0 {
		return true
	}
	l := c.dirs[n.parent]
	return l != nil && l.byKey[names.Key(n.name)] != id
}

// nameless answers GetInfo for a file or folder that has lost its name: as
// last known, without one, if it's held.
func (c *Cache) nameless(id uint64) (vfs.Entry, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	h := c.held[id]
	if h == nil {
		return vfs.Entry{}, notExist(fmt.Sprintf("ID %d", id))
	}
	return h.nameless(), nil
}

// nameless returns the file as last known, without a name.
func (h *held) nameless() vfs.Entry {
	e := h.entry
	e.Parent, e.Name = 0, ""
	return e
}
