package memory

import (
	"sync"

	"github.com/andrewheberle/flarefs/pkg/nimbus/metadata"
)

var _ metadata.Manager = (*DirectoryManager)(nil)

type DirectoryManager struct {
	mu       sync.RWMutex
	children []*metadata.Metadata
}

func NewMemoryDirectoryManager() *DirectoryManager {
	return &DirectoryManager{
		children: make([]*metadata.Metadata, 0)}
}

func (m *DirectoryManager) Children() []*metadata.Metadata {
	m.mu.RLock()
	defer m.mu.RUnlock()

	return m.children
}

func (m *DirectoryManager) Update(children []*metadata.Metadata) {
	m.mu.Lock()
	defer m.mu.Unlock()

	m.children = children
}

func (m *DirectoryManager) Has(name string) (*metadata.Metadata, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	for _, child := range m.children {
		if name == child.Name() {
			return child, true
		}
	}

	return nil, false
}
