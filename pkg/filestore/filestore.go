package filestore

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
)

// FileChunkStore is a simple, file based implementation of ChunkStore
type FileChunkStore struct {
	path string
}

// NewFileChunkStore creates a new FileChunkStore.
func NewFileChunkStore(path string) (*FileChunkStore, error) {
	stat, err := os.Stat(path)
	if err == nil && stat.IsDir() {
		return &FileChunkStore{path: path}, nil
	}

	if !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}

	if err := os.MkdirAll(path, 0700); err != nil {
		return nil, err
	}

	return &FileChunkStore{path: path}, nil
}

// Put stores a chunk in the in-memory map.
func (s *FileChunkStore) Put(hash string, data []byte) error {
	return os.WriteFile(filepath.Join(s.path, hash), data, 0600)
}

// Get retrieves a chunk from the in-memory map.
func (s *FileChunkStore) Get(hash string) ([]byte, error) {
	return os.ReadFile(filepath.Join(s.path, hash))
}
