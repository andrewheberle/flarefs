package volume

import (
	"errors"
	"time"

	"github.com/andrewheberle/flarefs/spikes/s3-windows/api"
)

// Errors for write operations, mapped by the server to api error codes.
var (
	ErrDirNotEmpty  = errors.New("directory not empty")
	ErrAccessDenied = errors.New("access denied")
	ErrInvalid      = errors.New("invalid operation")
)

// splitParent returns the parent folder of path and the last component.
// The caller holds v.mu.
func (v *Volume) splitParent(path string) (*node, string, error) {
	parts := api.SplitPath(path)
	if len(parts) == 0 {
		return nil, "", ErrInvalid // the root has no parent
	}
	parent := v.root
	for _, part := range parts[:len(parts)-1] {
		child, ok := parent.children[fold(part)]
		if !ok || !child.dir {
			return nil, "", ErrPathNotFound
		}
		parent = child
	}
	return parent, parts[len(parts)-1], nil
}

// touchFolder records that a folder's entries changed. The caller holds v.mu.
func touchFolder(n *node, now time.Time) {
	n.written, n.changed = now, now
}

// Create makes an empty file or folder. Files get the archive attribute, as
// on NTFS.
func (v *Volume) Create(path string, dir bool, attributes uint32) (api.Entry, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	parent, name, err := v.splitParent(path)
	if err != nil {
		return api.Entry{}, err
	}
	attributes &^= api.AttrDirectory | api.AttrNormal
	if !dir {
		attributes |= api.AttrArchive
	}
	now := time.Now()
	n, err := v.add(parent, name, dir, Meta{Attributes: attributes, Created: now, Accessed: now, Written: now, Changed: now}, nil)
	if err != nil {
		return api.Entry{}, err
	}
	touchFolder(parent, now)
	return n.entry(), nil
}

// Commit replaces a file's whole content. "Written" and "changed" are stamped
// with the server's clock, and the archive attribute is set.
func (v *Volume) Commit(id uint64, data []byte) (api.Entry, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	n, ok := v.byID[id]
	if !ok {
		return api.Entry{}, ErrNameNotFound
	}
	if n.dir {
		return api.Entry{}, ErrIsADirectory
	}
	v.used = v.used - uint64(len(n.data)) + uint64(len(data))
	n.data = append([]byte(nil), data...)
	now := time.Now()
	n.written, n.changed = now, now
	n.attributes |= api.AttrArchive
	return n.entry(), nil
}

// SetMeta changes attributes and timestamps. Explicit times are stored as
// given; Touch stamps the named times with the server's clock.
func (v *Volume) SetMeta(id uint64, req api.MetaRequest) (api.Entry, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	n, ok := v.byID[id]
	if !ok {
		return api.Entry{}, ErrNameNotFound
	}
	if req.Attributes != nil {
		n.attributes = *req.Attributes &^ (api.AttrDirectory | api.AttrNormal)
	}
	set := func(dst *time.Time, ns *int64) {
		if ns != nil {
			*dst = time.Unix(0, *ns)
		}
	}
	set(&n.created, req.Created)
	set(&n.accessed, req.Accessed)
	set(&n.written, req.Written)
	set(&n.changed, req.Changed)
	now := time.Now()
	for _, t := range req.Touch {
		switch t {
		case api.TouchAccessed:
			n.accessed = now
		case api.TouchWritten:
			n.written = now
		case api.TouchChanged:
			n.changed = now
		case api.TouchArchive:
			if !n.dir {
				n.attributes |= api.AttrArchive
			}
		}
	}
	return n.entry(), nil
}

// Rename moves or renames an entry, keeping its stable ID. It follows NTFS:
// a case-only rename works, replacing an existing file needs replace, a
// folder is never replaced, and a folder can't move inside itself.
func (v *Volume) Rename(from, to string, replace bool) (api.Entry, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	src, err := v.lookup(from)
	if err != nil {
		return api.Entry{}, err
	}
	if src == v.root {
		return api.Entry{}, ErrInvalid
	}
	dstParent, name, err := v.splitParent(to)
	if err != nil {
		return api.Entry{}, err
	}
	for p := dstParent; p != nil; p = p.parent {
		if p == src {
			return api.Entry{}, ErrInvalid // a folder can't move inside itself
		}
	}

	key := fold(name)
	if existing, ok := dstParent.children[key]; ok && existing != src {
		if !replace {
			return api.Entry{}, ErrExists
		}
		if existing.dir || src.dir {
			return api.Entry{}, ErrAccessDenied // NTFS never replaces a folder, or replaces with one
		}
		delete(dstParent.children, key)
		delete(v.byID, existing.id)
		v.used -= uint64(len(existing.data))
	}

	now := time.Now()
	delete(src.parent.children, fold(src.name))
	touchFolder(src.parent, now)
	src.name = name
	src.parent = dstParent
	dstParent.children[key] = src
	touchFolder(dstParent, now)
	src.changed = now
	return src.entry(), nil
}

// Delete removes a file or an empty folder.
func (v *Volume) Delete(id uint64) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	n, ok := v.byID[id]
	if !ok {
		return ErrNameNotFound
	}
	if n == v.root {
		return ErrInvalid
	}
	if n.dir && len(n.children) > 0 {
		return ErrDirNotEmpty
	}
	delete(n.parent.children, fold(n.name))
	delete(v.byID, n.id)
	v.used -= uint64(len(n.data))
	touchFolder(n.parent, time.Now())
	return nil
}
