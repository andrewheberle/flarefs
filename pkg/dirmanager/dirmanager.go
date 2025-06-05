package dirmanager

import (
	"errors"
	"path"
	"sync"
	"time"

	"github.com/andrewheberle/flarefs/pkg/chunked"
)

var _ Manager = (*MemoryManager)(nil)

var (
	ErrFound               = errors.New("found")
	ErrNotFound            = errors.New("not found")
	ErrMissingData         = errors.New("data was missing")
	ErrInvalidData         = errors.New("data was invalid")
	ErrUnexpectedCondition = errors.New("unexpected condition")
)

type Metadata struct {
	Chunks []chunked.Chunk

	Atime *time.Time
	Ctime *time.Time
	Mtime *time.Time
}

func (d *Metadata) Size() int64 {
	if len(d.Chunks) == 0 {
		return 0
	}

	return int64(d.Chunks[len(d.Chunks)-1].Offset + d.Chunks[len(d.Chunks)-1].Length)
}

type Node struct {
	mu       sync.RWMutex
	Children map[string]*Metadata
	Metadata *Metadata
}

func (node *Node) IsDir() bool {
	node.mu.RLock()
	defer node.mu.RUnlock()

	return node.Metadata.Chunks == nil && node.Children != nil
}

func (node *Node) Has(name string) (*Metadata, error) {
	node.mu.RLock()
	defer node.mu.RUnlock()

	for n, v := range node.Children {
		if n == name {
			return v, nil
		}
	}

	return nil, ErrNotFound
}

type Manager interface {
	Create(name string, chunks []chunked.Chunk) error
	Delete(name string) error
	Get(name string) (*Node, error)
	Update(name string, data *Node) error
}

type MemoryManager struct {
	mu sync.RWMutex

	node map[string]*Node
}

func NewMemoryManager() *MemoryManager {
	now := time.Now()
	return &MemoryManager{
		node: map[string]*Node{
			"/": {
				Metadata: &Metadata{
					Atime: &now,
					Ctime: &now,
					Mtime: &now,
				},
				Children: make(map[string]*Metadata),
			},
		},
	}
}

func (m *MemoryManager) Delete(name string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if _, found := m.node[name]; !found {
		return ErrNotFound
	}

	delete(m.node, name)

	return nil
}

func (m *MemoryManager) Get(name string) (*Node, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	return m.get(name)
}

func (m *MemoryManager) get(name string) (*Node, error) {
	data, found := m.node[name]
	if !found {
		return nil, ErrNotFound
	}

	return data, nil
}

func (m *MemoryManager) Create(name string, chunks []chunked.Chunk) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	// check if it exists
	if _, err := m.get(name); err == nil {
		return ErrFound
	}

	// ensure parent path exists
	parentpath := path.Dir(name)
	parent, err := m.get(parentpath)
	if err != nil {
		return err
	}

	// check if parent contains this name (should not occur)
	filename := path.Base(name)
	if _, err := parent.Has(filename); err == nil {
		return ErrUnexpectedCondition
	}

	// create metadata object for parent
	now := time.Now()
	metadata := &Metadata{
		Atime:  &now,
		Ctime:  &now,
		Mtime:  &now,
		Chunks: chunks,
	}

	// add to parent
	parent.mu.Lock()
	defer parent.mu.Unlock()

	parent.Children[filename] = metadata

	node := &Node{
		Metadata: metadata,
	}

	// with no chunks this is a directory so create map for children
	if chunks == nil {
		node.Children = make(map[string]*Metadata)
	}

	// add to manager
	m.node[name] = node

	return nil

}

func (m *MemoryManager) Update(name string, data *Node) error {
	if data == nil {
		return nil
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	// look up current value (if any)
	current, found := m.node[name]
	if !found {
		return ErrNotFound
	}

	if data.Metadata == nil {
		data.Metadata = &Metadata{}
	}

	if data.Metadata.Chunks != nil && current.Metadata.Chunks != nil {
		// update chunks if chunks already existed and we had chunks (i.e. this is a file)
		current.Metadata.Chunks = data.Metadata.Chunks
	} else if data.Children != nil {
		// update children if set
		current.Children = data.Children
	}

	// update times if not nil

	if data.Metadata.Atime != nil {
		current.Metadata.Atime = data.Metadata.Atime
	}

	if data.Metadata.Ctime != nil {
		current.Metadata.Ctime = data.Metadata.Ctime
	}

	if data.Metadata.Mtime != nil {
		current.Metadata.Mtime = data.Metadata.Mtime
	}

	// update based on new data
	m.node[name] = current

	return nil
}
