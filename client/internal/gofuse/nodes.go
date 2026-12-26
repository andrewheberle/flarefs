//go:build linux

package gofuse

import (
	"math"
	"slices"
	"sync"

	"github.com/andrewheberle/flarefs/client/internal/vfs"
)

// nodes knows which node the kernel has for each file, where that isn't the
// file's own ID.
//
// The kernel keeps one set of cached pages and one size for each node, which
// every open of it shares. An open keeps to one version of its file, though
// (ADR 0043), so opens of two versions can't share a node: each would read
// what the kernel cached for the other (#619).
//
// So while a node is open, it's one version's. A file's node is its own ID,
// until another Session saves the file while it's open here. That node is
// then left to the opens it has, and the file gets another, with an ID made
// up for it (ADR 0049). The kernel finds it by looking the name up again,
// which it does when a request that reached the older node by its name is
// answered with ESTALE.
type nodes struct {
	mu sync.Mutex
	// current has the node of each file whose node isn't its ID.
	current map[uint64]uint64
	// made has the nodes whose IDs were made up, until the kernel is done
	// with them. count is how many there have been: their IDs count down
	// from firstMade.
	made  map[uint64]*madeNode
	count uint64
	// left has the nodes left to opens of an older version. A file's own ID
	// stays here for good, so that it's never a second node's.
	left map[uint64]bool
	// opens has each node's open files, all on one version.
	opens map[uint64][]*openFile
}

// firstMade is the first node ID made up. The rest count down from it, far
// from the server's IDs, which count up. go-fuse keeps the largest ID there
// is for itself, and answers requests for it without asking the adapter.
const firstMade = math.MaxUint64 - 1

// madeNode is a node whose ID was made up.
type madeNode struct {
	file uint64
	// lookups is how many replies have given the kernel the node, less those
	// it has forgotten.
	lookups uint64
}

// file returns the ID of the file the node is of.
func (n *nodes) file(node uint64) uint64 {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.fileLocked(node)
}

func (n *nodes) fileLocked(node uint64) uint64 {
	if m := n.made[node]; m != nil {
		return m.file
	}
	return node
}

// node returns the node of the file or folder id.
func (n *nodes) node(id uint64) uint64 {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.nodeLocked(id)
}

func (n *nodes) nodeLocked(id uint64) uint64 {
	if node, ok := n.current[id]; ok {
		return node
	}
	return id
}

// openLocked returns one of the node's open files, which stands for them
// all, or nil. n.mu is held.
func (n *nodes) openLocked(node uint64) *openFile {
	if opens := n.opens[node]; len(opens) > 0 {
		return opens[0]
	}
	return nil
}

// state returns one of the node's open files, or nil, and whether the node
// has been left to them.
func (n *nodes) state(node uint64) (open *openFile, left bool) {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.openLocked(node), n.left[node]
}

// has reports whether open is still one of the node's open files. Release
// takes it off the node before it closes it, so what open said before this
// was said while it was open.
func (n *nodes) has(node uint64, open *openFile) bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	return slices.Contains(n.opens[node], open)
}

// older reports whether the node is of an older version than e, its file as
// it is now. open is one of its open files, or nil.
//
// The kernel's close doesn't wait for the release, so open can close while
// it's asked. With its Working copy dropped, it says it's superseded even if
// it was on the newest version. So its answer doesn't count, and it's worked
// out again from the opens that are left (#726).
func (n *nodes) older(node uint64, e vfs.Entry) (open *openFile, older bool) {
	for {
		open, left := n.state(node)
		if open == nil {
			return nil, left
		}
		// Asked without the lock, as it can wait for a save.
		older := left || superseded(open.File, e.Generation)
		if n.has(node, open) {
			return open, older
		}
	}
}

// attributes returns e, the node's file as it is now, as the node shows it:
// an older version has a size and times of its own. ok is false if that
// version has gone, with the last of the opens the node was left to.
func (n *nodes) attributes(node uint64, e vfs.Entry) (shown vfs.Entry, ok bool) {
	for {
		open, older := n.older(node, e)
		if !older {
			return e, true
		}
		if open == nil {
			return e, false
		}
		versioned, isVersioned := open.File.(vfs.Versioned)
		if !isVersioned {
			return e, true
		}
		// As in older: once closed, it has the size from when it was opened.
		if shown = versioned.At(e); n.has(node, open) {
			return shown, true
		}
	}
}

// lookup returns the node of the file or folder e, for a reply that gives it
// to the kernel. It's another than before if that one is open at a version
// from before e.
func (n *nodes) lookup(e vfs.Entry) uint64 {
	if e.Folder {
		return e.ID
	}
	for {
		node := n.node(e.ID)
		open, older := n.older(node, e)
		n.mu.Lock()
		if n.nodeLocked(e.ID) != node {
			n.mu.Unlock()
			continue // another request has seen to it
		}
		if older && !slices.Contains(n.opens[node], open) && len(n.opens[node]) > 0 {
			n.mu.Unlock()
			continue // the open has closed, so another has to stand for the rest
		}
		// With none left, the node is free again.
		if older && len(n.opens[node]) > 0 {
			n.leaveLocked(node)
			node = n.nodeLocked(e.ID)
		}
		if m := n.made[node]; m != nil {
			m.lookups++
		}
		n.mu.Unlock()
		return node
	}
}

// forget takes back lookups replies that gave the kernel the node.
func (n *nodes) forget(node, lookups uint64) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if m := n.made[node]; m != nil {
		m.lookups -= min(m.lookups, lookups)
		n.dropLocked(node)
	}
}

// leaveLocked leaves the node, its file's until now, to the opens it has, and
// gives the file another. n.mu is held.
func (n *nodes) leaveLocked(node uint64) {
	id := n.fileLocked(node)
	next := n.makeLocked(id)
	n.left[node] = true
	n.current[id] = next
}

// makeLocked returns a new node of the file id. n.mu is held.
func (n *nodes) makeLocked(id uint64) uint64 {
	if n.made == nil {
		n.current, n.made, n.left = map[uint64]uint64{}, map[uint64]*madeNode{}, map[uint64]bool{}
	}
	node := firstMade - n.count
	n.count++
	n.made[node] = &madeNode{file: id}
	return node
}

// dropLocked drops what's known of a node left to an older version, once the
// kernel is done with it. n.mu is held.
func (n *nodes) dropLocked(node uint64) {
	if m := n.made[node]; m != nil && m.lookups == 0 && n.left[node] && len(n.opens[node]) == 0 {
		delete(n.made, node)
		delete(n.left, node)
	}
}

// open adds f to the node's open files, and reports whether it could: not if
// the node is an older version's, or its other opens are on another version
// than f. If theirs is the older one, the node is then left to them. f's can
// be, if they opened the file after f did, but got here first. The node stays
// the file's then: this machine's programs can write the newest version, and
// have to see each other's changes, so all its opens are on one node.
func (n *nodes) open(node uint64, f *openFile) bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	for !n.left[node] {
		other := n.openLocked(node)
		if other == nil || sameVersion(other.File, f.File) {
			n.addLocked(node, f)
			return true
		}
		// Asked without the lock, as in older.
		n.mu.Unlock()
		older := superseded(f.File, 0)
		n.mu.Lock()
		if older {
			return false
		}
		if !n.left[node] && slices.Contains(n.opens[node], other) {
			n.leaveLocked(node)
		} // else it's been left, or other has closed and another stands for the rest
	}
	return false
}

// addLocked adds f to the node's open files. n.mu is held.
func (n *nodes) addLocked(node uint64, f *openFile) {
	if n.opens == nil {
		n.opens = map[uint64][]*openFile{}
	}
	f.node = node
	n.opens[node] = append(n.opens[node], f)
}

// create adds f, an open of the file e, to a node's open files, and returns
// the node, for a reply that gives it to the kernel. It's the file's own
// unless f turns out to be on an older version. The file may just have been
// created, so unlike an open, f can't be refused then: it gets a node that's
// an older version's from the start.
func (n *nodes) create(e vfs.Entry, f *openFile) uint64 {
	for {
		node := n.lookup(e)
		if n.open(node, f) {
			return node
		}
		n.forget(node, 1) // the kernel isn't given it after all
		if superseded(f.File, 0) {
			n.mu.Lock()
			defer n.mu.Unlock()
			node = n.makeLocked(e.ID)
			n.left[node] = true
			n.made[node].lookups++
			n.addLocked(node, f)
			return node
		}
	}
}

// close removes f from its node's open files.
func (n *nodes) close(f *openFile) {
	n.mu.Lock()
	defer n.mu.Unlock()
	opens := slices.DeleteFunc(n.opens[f.node], func(o *openFile) bool { return o == f })
	if len(opens) > 0 {
		n.opens[f.node] = opens
		return
	}
	delete(n.opens, f.node)
	n.dropLocked(f.node)
}

// superseded reports whether another Session has saved f's file since the
// version f is on, gen being the file's Generation now, or 0 to go by the
// other opens alone.
func superseded(f vfs.File, gen uint64) bool {
	v, ok := f.(vfs.Versioned)
	return ok && v.Superseded(gen)
}

// sameVersion reports whether a and b, opens of one file, are on the same
// version of it.
func sameVersion(a, b vfs.File) bool {
	va, ok := a.(vfs.Versioned)
	if !ok {
		return true
	}
	vb, ok := b.(vfs.Versioned)
	return !ok || va.Version() == vb.Version()
}
