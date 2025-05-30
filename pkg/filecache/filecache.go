package filecache

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

type FileCache struct {
	path string
}

func New(path string) (*FileCache, error) {
	if err := os.MkdirAll(path, 0700); err != nil {
		return nil, err
	}

	return &FileCache{path}, nil
}

func (cache *FileCache) Init() error {
	stat, err := os.Stat(cache.path)
	if err != nil {
		return fmt.Errorf("chunk cache location missing: %w", err)
	}

	if !stat.IsDir() {
		return fmt.Errorf("chunk cache location must be a directory: %s", cache.path)
	}

	return nil
}

func (cache *FileCache) Put(hash string, length uint, data []byte) error {
	chunkPath := filepath.Join(cache.path, chunkName(hash))

	// skip re-writing chunks that already exist and have the correct size
	if stat, err := os.Stat(chunkPath); err == nil && !stat.IsDir() && stat.Size() == int64(length) {
		fmt.Printf("Chunk %s already existed in cache. Skipping...\n", hash)
		return nil
	}

	// check parent dir exists
	if _, err := os.Stat(filepath.Dir(chunkPath)); errors.Is(err, fs.ErrNotExist) {
		fmt.Printf("Creating cache dir: %s\n", filepath.Dir(chunkPath))
		if err := os.MkdirAll(filepath.Dir(chunkPath), 0700); err != nil {
			return err
		}
	}

	// write chunk
	fmt.Printf("Writing new chunk: %s\n", hash)
	return os.WriteFile(chunkPath, data, 0600)
}

func (cache *FileCache) Get(hash string) ([]byte, error) {
	chunkPath := filepath.Join(cache.path, chunkName(hash))

	return os.ReadFile(chunkPath)
}

func (cache *FileCache) Close() error {
	return nil
}

func chunkName(name string) string {
	if len(name) < 4 {
		return name
	}

	return filepath.Join(name[:2], name[2:4], name)
}
