package memorystore

import (
	"fmt"
	"sync"
)

// InMemoryChunkStore is a simple, in-memory implementation of ChunkStore for demonstration purposes.
type InMemoryChunkStore struct {
	mu    sync.RWMutex
	store map[string][]byte
}

// NewInMemoryChunkStore creates a new InMemoryChunkStore.
func NewInMemoryChunkStore() *InMemoryChunkStore {
	return &InMemoryChunkStore{
		store: make(map[string][]byte),
	}
}

// Put stores a chunk in the in-memory map.
func (s *InMemoryChunkStore) Put(hash string, _ int64, data []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.store[hash] = data
	// log.Printf("ChunkStore: Stored chunk %s (size: %d)\n", hash[:8], len(data))
	return nil
}

// Get retrieves a chunk from the in-memory map.
func (s *InMemoryChunkStore) Get(hash string) ([]byte, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	data, ok := s.store[hash]
	if !ok {
		return nil, fmt.Errorf("chunk not found: %s", hash)
	}
	// log.Printf("ChunkStore: Retrieved chunk %s (size: %d)\n", hash[:8], len(data))
	return data, nil
}

func (s *InMemoryChunkStore) Init() error {
	return nil
}

func (s *InMemoryChunkStore) Close() error {
	return nil
}
