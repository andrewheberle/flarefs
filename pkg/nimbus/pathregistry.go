package nimbus

import (
	"errors"
	"fmt"
	gopath "path"
	"sync"

	"github.com/andrewheberle/flarefs/pkg/locker"
)

type PathRegistry interface {
	Get(path string) (MetadataManager, error)
	Create(path string) error
	Delete(path string) error
}

type MemoryPathRegistry struct {
	mu       sync.RWMutex
	locker   *locker.LocalLocker
	registry map[string]*MemoryMetadataManager
}

func NewMemoryPathRegistry() (*MemoryPathRegistry, error) {
	registry := make(map[string]*MemoryMetadataManager)
	registry["/"] = &MemoryMetadataManager{
		children: make([]*Metadata, 0),
	}
	return &MemoryPathRegistry{registry: registry}, nil
}

func (m *MemoryPathRegistry) Get(path string) (MetadataManager, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	manager, found := m.registry[path]
	if found {
		return manager, nil
	}

	return nil, fmt.Errorf("not found")
}

func (m *MemoryPathRegistry) Create(path string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	return m.create(path)
}

func (m *MemoryPathRegistry) create(path string) error {
	if _, found := m.registry[path]; found {
		return fmt.Errorf("path already exists")
	}

	parentpath := gopath.Dir(path)
	if parentpath == path {
		return errors.New("parent path is same as path")
	}

	if _, found := m.registry[parentpath]; found {
		return errors.New("parent path not found")
	}

	m.registry[path] = NewMemoryMetadataManager()

	return nil
}

func (m *MemoryPathRegistry) Delete(path string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	return m.delete(path)
}

func (m *MemoryPathRegistry) delete(path string) error {
	dir, found := m.registry[path]
	if !found {
		return fmt.Errorf("path does not exist")
	}

	for _, child := range dir.Children() {
		if !child.IsDir {
			// check for locks
			if err := m.locker.Lock(child.Name()); err != nil {
				return fmt.Errorf("path in use: %s", child.Name())
			}
			m.locker.Unlock(child.Name())

			continue
		}

		// descend into subdir and try delete there
		if err := m.delete(child.Name()); err != nil {
			return err
		}
	}

	delete(m.registry, path)

	return nil
}
