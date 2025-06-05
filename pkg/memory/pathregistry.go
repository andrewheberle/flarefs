package memory

import (
	"errors"
	"fmt"
	gopath "path"
	"sync"

	"github.com/andrewheberle/flarefs/pkg/locker"
	"github.com/andrewheberle/flarefs/pkg/nimbus/metadata"
	"github.com/andrewheberle/flarefs/pkg/nimbus/registry"
)

var _ registry.Registry = (*MemoryRegistry)(nil)

type MemoryRegistry struct {
	mu       sync.RWMutex
	locker   *locker.LocalLocker
	registry map[string]*DirectoryManager
}

func NewMemoryPathRegistry() (*MemoryRegistry, error) {
	registry := make(map[string]*DirectoryManager)
	registry["/"] = &DirectoryManager{
		children: make([]*metadata.Metadata, 0),
	}
	return &MemoryRegistry{registry: registry}, nil
}

func (m *MemoryRegistry) Get(path string) (metadata.Manager, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	return m.get(path)
}

func (m *MemoryRegistry) get(path string) (metadata.Manager, error) {
	manager, found := m.registry[path]
	if found {
		return manager, nil
	}

	return nil, registry.ErrNotFound
}

func (m *MemoryRegistry) Create(path string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	return m.create(path)
}

func (m *MemoryRegistry) create(path string) error {
	if _, err := m.get(path); err == nil {
		return registry.ErrExists
	}

	parentpath := gopath.Dir(path)
	if parentpath == path {
		return errors.New("parent path is same as path")
	}

	// get parent
	parent, err := m.get(parentpath)
	if err != nil {
		if errors.Is(err, registry.ErrNotFound) {
			return registry.ErrParentNotFound
		}

		return err
	}

	// check that a file does not already exist
	name := gopath.Base(path)
	if _, found := parent.Has(name); found {
		return registry.ErrFileExists
	}

	// add new registry entry
	m.registry[path] = NewMemoryDirectoryManager()

	// add metadata to parent
	parent.Update(append(parent.Children(), metadata.NewMetadata(name, nil)))

	return nil
}

func (m *MemoryRegistry) Delete(path string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	return m.delete(path)
}

func (m *MemoryRegistry) delete(path string) error {
	dir, err := m.get(path)
	if err != nil {
		return err
	}

	for _, child := range dir.Children() {
		if !child.IsDir() {
			// check for locks
			if err := m.locker.Lock(child.Name()); err != nil {
				return fmt.Errorf("path in use: %s", child.Name())
			}
			m.locker.Unlock(child.Name())

			continue
		}

		// descend into subdir and try delete there
		if err := m.delete(gopath.Join(path, child.Name())); err != nil {
			return err
		}
	}

	delete(m.registry, path)

	return nil
}
