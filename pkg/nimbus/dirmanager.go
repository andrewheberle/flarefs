package nimbus

import "sync"

type MetadataManager interface {
	Children() []*Metadata
	Has(name string) (*Metadata, bool)
	Update(children []*Metadata)
}

type MemoryMetadataManager struct {
	mu       sync.RWMutex
	children []*Metadata
}

func NewMemoryMetadataManager() *MemoryMetadataManager {
	return &MemoryMetadataManager{
		children: make([]*Metadata, 0)}
}

func (m *MemoryMetadataManager) Children() []*Metadata {
	m.mu.RLock()
	defer m.mu.RUnlock()

	return m.children
}

func (m *MemoryMetadataManager) Update(children []*Metadata) {
	m.mu.Lock()
	defer m.mu.Unlock()

	m.children = children
}

func (m *MemoryMetadataManager) Has(name string) (*Metadata, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	for _, child := range m.children {
		if name == child.name {
			return child, true
		}
	}

	return nil, false
}
