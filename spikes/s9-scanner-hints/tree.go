package main

import (
	"errors"
	"sort"
	"strings"
	"sync"
	"time"
)

var (
	errNotFound  = errors.New("not found")
	errNoParent  = errors.New("no such folder")
	errExists    = errors.New("exists")
	errNotEmpty  = errors.New("folder not empty")
	errForbidden = errors.New("not allowed")
)

// node is a file or folder. The tree's lock guards it.
type node struct {
	id       uint64
	name     string
	label    string // the harness's own name for it, or "" for anything else
	dir      bool
	attrs    uint32 // what programs set on it
	data     []byte
	created  time.Time
	written  time.Time
	parent   *node
	children map[string]*node // by upper-case name
}

// tree is a file system in memory. Names are matched without case, and
// paths are WinFsp's: `\Documents\a.docx`.
type tree struct {
	mu   sync.Mutex
	root *node
	last uint64
}

func newTree() *tree {
	t := &tree{}
	t.root = t.newNode("", true)
	t.root.label = "(root)"
	return t
}

func (t *tree) newNode(name string, dir bool) *node {
	t.last++
	now := time.Now()
	n := &node{id: t.last, name: name, dir: dir, created: now, written: now}
	if dir {
		n.children = map[string]*node{}
	}
	return n
}

func split(path string) []string {
	return strings.FieldsFunc(path, func(r rune) bool { return r == '\\' || r == '/' })
}

func (t *tree) findLocked(parts []string) (*node, error) {
	n := t.root
	for i, p := range parts {
		c := n.children[strings.ToUpper(p)]
		if c == nil {
			if i < len(parts)-1 {
				return nil, errNoParent
			}
			return nil, errNotFound
		}
		n = c
	}
	return n, nil
}

func (t *tree) find(path string) (*node, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.findLocked(split(path))
}

func (t *tree) mustFind(path string) *node {
	n, err := t.find(path)
	if err != nil {
		panic(path + ": " + err.Error())
	}
	return n
}

func (t *tree) createLocked(parts []string, dir bool) (*node, error) {
	if len(parts) == 0 {
		return nil, errExists
	}
	parent, err := t.findLocked(parts[:len(parts)-1])
	if err != nil || !parent.dir {
		return nil, errNoParent
	}
	name := parts[len(parts)-1]
	key := strings.ToUpper(name)
	if parent.children[key] != nil {
		return nil, errExists
	}
	n := t.newNode(name, dir)
	n.parent = parent
	parent.children[key] = n
	return n, nil
}

func (t *tree) create(path string, dir bool) (*node, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.createLocked(split(path), dir)
}

// add puts one of the harness's own files in the tree, with its folders.
// Only these are named in the log.
func (t *tree) add(path string, data []byte) *node {
	t.mu.Lock()
	defer t.mu.Unlock()
	parts := split(path)
	for i := 1; i < len(parts); i++ {
		if d, err := t.createLocked(parts[:i], true); err == nil {
			d.label = strings.Join(parts[:i], `\`)
		}
	}
	n, err := t.createLocked(parts, false)
	if err != nil {
		panic(path + ": " + err.Error())
	}
	n.label = strings.Join(parts, `\`)
	n.data = data
	return n
}

func (t *tree) remove(n *node) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.removeLocked(n)
}

func (t *tree) removeLocked(n *node) error {
	if n.parent == nil {
		return errForbidden
	}
	if len(n.children) > 0 {
		return errNotEmpty
	}
	key := strings.ToUpper(n.name)
	if n.parent.children[key] == n {
		delete(n.parent.children, key)
	}
	return nil
}

func (t *tree) rename(n *node, target string, replace bool) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	parts := split(target)
	if n.parent == nil || len(parts) == 0 {
		return errForbidden
	}
	parent, err := t.findLocked(parts[:len(parts)-1])
	if err != nil || !parent.dir {
		return errNoParent
	}
	for p := parent; p != nil; p = p.parent {
		if p == n {
			return errForbidden
		}
	}
	name := parts[len(parts)-1]
	if old := parent.children[strings.ToUpper(name)]; old != nil && old != n {
		if !replace {
			return errExists
		}
		if old.dir {
			return errForbidden
		}
		if err := t.removeLocked(old); err != nil {
			return err
		}
	}
	delete(n.parent.children, strings.ToUpper(n.name))
	n.name, n.parent = name, parent
	parent.children[strings.ToUpper(name)] = n
	return nil
}

func (t *tree) read(n *node, buf []byte, off uint64) int {
	t.mu.Lock()
	defer t.mu.Unlock()
	if off >= uint64(len(n.data)) {
		return 0
	}
	return copy(buf, n.data[off:])
}

func (t *tree) write(n *node, buf []byte, off uint64) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if end := off + uint64(len(buf)); end > uint64(len(n.data)) {
		t.resizeLocked(n, end)
	}
	copy(n.data[off:], buf)
	n.written = time.Now()
}

func (t *tree) resizeLocked(n *node, size uint64) {
	if size <= uint64(len(n.data)) {
		n.data = n.data[:size]
		return
	}
	n.data = append(n.data, make([]byte, size-uint64(len(n.data)))...)
}

func (t *tree) resize(n *node, size uint64) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.resizeLocked(n, size)
	n.written = time.Now()
}

func (t *tree) list(n *node) []*node {
	t.mu.Lock()
	defer t.mu.Unlock()
	out := make([]*node, 0, len(n.children))
	for _, c := range n.children {
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool { return strings.ToUpper(out[i].name) < strings.ToUpper(out[j].name) })
	return out
}
