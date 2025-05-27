package memoryfs

import (
	"os"
	"sync"

	"github.com/andrewheberle/flarefs/pkg/blake3hash"
	"github.com/andrewheberle/flarefs/pkg/chunked"
	"github.com/andrewheberle/flarefs/pkg/fcdcchunker"
	"github.com/andrewheberle/flarefs/pkg/memorystore"
)

type MemoryFS struct {
	mu      sync.RWMutex
	chunker chunked.Chunker
	files   map[string]*chunked.LocalMetdata
	store   *memorystore.InMemoryChunkStore
	hasher  *blake3hash.Hasher
}

func NewMemoryFS() (*MemoryFS, error) {
	chunker, err := fcdcchunker.New()
	if err != nil {
		return nil, err
	}

	return &MemoryFS{
		files:   make(map[string]*chunked.LocalMetdata),
		store:   memorystore.NewInMemoryChunkStore(),
		chunker: chunker,
	}, nil
}

func (fs *MemoryFS) Open(name string) (*chunked.File, error) {
	fs.mu.RLock()
	defer fs.mu.RUnlock()

	metadata, ok := fs.files[name]
	if !ok {
		return nil, &os.PathError{Op: "open", Path: name, Err: os.ErrNotExist}
	}

	return chunked.NewChunkedFile(metadata, fs.chunker, fs.store, fs.hasher), nil
}
