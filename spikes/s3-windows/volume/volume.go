// Package volume holds a single Volume in memory: its files and folders,
// each with a stable ID, and the Sessions connected to it.
package volume

import (
	"errors"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/andrewheberle/flarefs/spikes/s3-windows/api"
)

// Lookup errors, mapped by the server to api error codes.
var (
	ErrNameNotFound  = errors.New("name not found")
	ErrPathNotFound  = errors.New("path not found")
	ErrNotADirectory = errors.New("not a directory")
	ErrIsADirectory  = errors.New("is a directory")
	ErrExists        = errors.New("name already exists")
)

// nominalSize is the Volume size reported to Windows.
const nominalSize = 1 << 40 // 1 TiB

type node struct {
	id         uint64
	name       string
	dir        bool
	attributes uint32
	created    time.Time
	accessed   time.Time
	written    time.Time
	changed    time.Time
	data       []byte

	parent   *node
	children map[string]*node // keyed by fold(name)

	handles         map[uint64]*handleRec // open Handles, by Handle ID
	deletePending   bool                  // marked for deletion; opens fail
	markedBy        string                // the Session that marked it
	deleteOnRelease bool                  // deleted: remove when the last Handle goes
}

func (n *node) entry() api.Entry {
	attrs := n.attributes
	if n.dir {
		attrs |= api.AttrDirectory
	} else {
		attrs &^= api.AttrDirectory
	}
	return api.Entry{
		ID:         n.id,
		Name:       n.name,
		Dir:        n.dir,
		Attributes: attrs,
		Size:       int64(len(n.data)),
		Created:    n.created.UnixNano(),
		Accessed:   n.accessed.UnixNano(),
		Written:    n.written.UnixNano(),
		Changed:    n.changed.UnixNano(),
	}
}

// fold gives the case-insensitive lookup key for a name.
func fold(name string) string { return strings.ToUpper(name) }

// Volume is one in-memory Volume. It is safe for concurrent use.
type Volume struct {
	mu       sync.RWMutex
	label    string
	root     *node
	byID     map[uint64]*node
	nextID   uint64
	used     uint64
	sessions map[string]time.Time // Session name -> registered at

	handles    map[uint64]*handleRec // every Handle, by ID
	nextHandle uint64
}

// New returns an empty Volume.
func New(label string) *Volume {
	now := time.Now()
	root := &node{
		id: 1, name: "", dir: true, attributes: api.AttrDirectory,
		created: now, accessed: now, written: now, changed: now,
		children: map[string]*node{},
	}
	return &Volume{
		label:    label,
		root:     root,
		byID:     map[uint64]*node{1: root},
		nextID:   2,
		sessions: map[string]time.Time{},

		handles:    map[uint64]*handleRec{},
		nextHandle: 1,
	}
}

// Info returns the Volume's label and sizes.
func (v *Volume) Info() api.VolumeInfo {
	v.mu.RLock()
	defer v.mu.RUnlock()
	free := uint64(0)
	if v.used < nominalSize {
		free = nominalSize - v.used
	}
	return api.VolumeInfo{Label: v.label, TotalSize: nominalSize, FreeSize: free}
}

// lookup walks a path. A missing or non-folder intermediate component gives
// ErrPathNotFound; a missing last component gives ErrNameNotFound, matching
// how Windows distinguishes the two.
func (v *Volume) lookup(path string) (*node, error) {
	n := v.root
	parts := api.SplitPath(path)
	for i, part := range parts {
		if !n.dir {
			return nil, ErrPathNotFound
		}
		child, ok := n.children[fold(part)]
		if !ok {
			if i == len(parts)-1 {
				return nil, ErrNameNotFound
			}
			return nil, ErrPathNotFound
		}
		n = child
	}
	return n, nil
}

// Stat looks up a path. A file marked for deletion can't be looked up, as on
// NTFS, where opening it for any access fails.
func (v *Volume) Stat(path string) (api.Entry, error) {
	v.mu.RLock()
	defer v.mu.RUnlock()
	n, err := v.lookup(path)
	if err != nil {
		return api.Entry{}, err
	}
	if n.deletePending {
		return api.Entry{}, ErrDeletePending
	}
	return n.entry(), nil
}

// List returns the entries of a folder, sorted by name.
func (v *Volume) List(id uint64) ([]api.Entry, error) {
	v.mu.RLock()
	defer v.mu.RUnlock()
	n, ok := v.byID[id]
	if !ok {
		return nil, ErrNameNotFound
	}
	if !n.dir {
		return nil, ErrNotADirectory
	}
	out := make([]api.Entry, 0, len(n.children))
	for _, c := range n.children {
		out = append(out, c.entry())
	}
	sort.Slice(out, func(i, j int) bool { return fold(out[i].Name) < fold(out[j].Name) })
	return out, nil
}

// Content returns a copy of a file's whole content.
func (v *Volume) Content(id uint64) ([]byte, error) {
	v.mu.RLock()
	defer v.mu.RUnlock()
	n, ok := v.byID[id]
	if !ok {
		return nil, ErrNameNotFound
	}
	if n.dir {
		return nil, ErrIsADirectory
	}
	return append([]byte(nil), n.data...), nil
}

// Meta is the metadata for adding an entry.
type Meta struct {
	Attributes                          uint32
	Created, Accessed, Written, Changed time.Time
}

// add creates a child of parent. The caller holds v.mu.
func (v *Volume) add(parent *node, name string, dir bool, meta Meta, data []byte) (*node, error) {
	if !parent.dir {
		return nil, ErrNotADirectory
	}
	key := fold(name)
	if _, exists := parent.children[key]; exists {
		return nil, ErrExists
	}
	n := &node{
		id: v.nextID, name: name, dir: dir, attributes: meta.Attributes,
		created: meta.Created, accessed: meta.Accessed, written: meta.Written, changed: meta.Changed,
		data: data, parent: parent,
	}
	if dir {
		n.children = map[string]*node{}
		n.data = nil
	}
	v.nextID++
	parent.children[key] = n
	v.byID[n.id] = n
	v.used += uint64(len(n.data))
	return n, nil
}

// RegisterSession records a Session, replacing any with the same name. A
// replaced Session is a restarted client on the same machine and mount, so
// its old Handles are dropped. It reports whether a Session was replaced and
// how many Handles were dropped.
func (v *Volume) RegisterSession(name string) (replaced bool, dropped int) {
	v.mu.Lock()
	defer v.mu.Unlock()
	_, replaced = v.sessions[name]
	dropped = v.dropSessionLocked(name)
	v.sessions[name] = time.Now()
	return replaced, dropped
}

// DropSession removes a Session and its Handles, reporting whether it
// existed and how many Handles were dropped.
func (v *Volume) DropSession(name string) (existed bool, dropped int) {
	v.mu.Lock()
	defer v.mu.Unlock()
	_, existed = v.sessions[name]
	delete(v.sessions, name)
	return existed, v.dropSessionLocked(name)
}
