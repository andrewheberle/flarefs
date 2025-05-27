package chunked

import (
	"fmt"
	"io"
	"os"
	"sync"
)

// Hasher defines an interface for hashing data.
type Hasher interface {
	Hash(data []byte) string
}

// Chunker defines the interface for an active chunking process over an io.Reader.
// It's meant to be created once for a continuous stream of data.
type Chunker interface {
	// Next returns the next chunk from the underlying stream.
	// It returns io.EOF when no more chunks are available.
	Split(io.Reader, func(offset, length uint, chunk []byte) error) error
	Finalize(func(offset, length uint, chunk []byte) error) error
}

// Store defines the interface for storing and retrieving data chunks.
type Store interface {
	Put(hash string, data []byte) error
	Get(hash string) ([]byte, error)
}

// --- File Metadata ---
type Chunk struct {
	Offset uint
	Length uint
	Hash   string
}

type Metadata interface {
	Save() error
	SetSize(uint64)
	Size() uint64
	Chunks() []Chunk
	SetChunks([]Chunk)
	IsDir() bool
}

type LocalMetdata struct {
	mu     sync.RWMutex
	chunks []Chunk
	size   uint64
	isDir  bool
}

func (m *LocalMetdata) Save() error {
	for _, chunk := range m.chunks {
		fmt.Printf("%d:%d:%s\n", chunk.Offset, chunk.Length, chunk.Hash)
	}

	return nil
}

func (m *LocalMetdata) SetSize(size uint64) {
	m.mu.Lock()
	defer m.mu.Unlock()

	m.size = size
}

func (m *LocalMetdata) Size() uint64 {
	m.mu.RLock()
	defer m.mu.Unlock()

	return m.size
}

func (m *LocalMetdata) SetChunks(chunks []Chunk) {
	m.mu.Lock()
	defer m.mu.Unlock()

	m.chunks = chunks
}

func (m *LocalMetdata) Chunks() []Chunk {
	m.mu.RLock()
	defer m.mu.Unlock()

	return m.chunks
}

func (m *LocalMetdata) IsDir() bool {
	return m.isDir
}

// The FS interface is our filesystem
type FS interface {
	Open(name string) (*File, error)
	Create(name string) (*File, error)
	Mkdir(name string, perm os.FileMode) error
	MkdirAll(path string, perm os.FileMode) error
	Remove(name string) error
	ReadDir(name string) ([]os.DirEntry, error)
	ReadFile(name string) ([]byte, error)
}

// File represents a file whose content is stored in chunks,
// with writes buffered to a temporary store and committed on Flush/Close.
type File struct {
	mu       sync.RWMutex
	metadata Metadata
	chunker  Chunker
	store    Store
	hasher   Hasher
	tempFile *os.File
	closed   bool
}

func NewChunkedFile(metadata Metadata, chunker Chunker, store Store, hasher Hasher) *File {
	return &File{metadata: metadata, chunker: chunker, store: store, hasher: hasher, closed: false}
}

// Read reads up to len(b) bytes into b from the File.
func (f *File) Read(b []byte) (n int, err error) {
	if f.closed {
		return 0, os.ErrClosed
	}

	f.mu.Lock() // Lock for Read/Write operations
	defer f.mu.Unlock()

	return f.tempFile.Read(b)
}

// ReadAt reads len(b) bytes into b starting at offset off.
func (f *File) ReadAt(b []byte, off int64) (n int, err error) {
	if f.closed {
		return 0, os.ErrClosed
	}

	f.mu.RLock() // Use RLock for ReadAt
	defer f.mu.RUnlock()

	return f.tempFile.ReadAt(b, off)
}

// Write writes len(b) bytes from b to the File.
func (f *File) Write(b []byte) (n int, err error) {
	if f.closed {
		return 0, os.ErrClosed
	}

	f.mu.Lock()
	defer f.mu.Unlock()

	return f.tempFile.Write(b)
}

// WriteAt writes len(p) bytes from p to the File starting at offset off.
func (f *File) WriteAt(b []byte, off int64) (n int, err error) {
	if f.closed {
		return 0, os.ErrClosed
	}

	f.mu.Lock()
	defer f.mu.Unlock()

	return f.tempFile.WriteAt(b, off)
}

// Seek sets the offset for the next Read or Write.
func (f *File) Seek(offset int64, whence int) (int64, error) {
	if f.closed {
		return 0, os.ErrClosed
	}

	f.mu.Lock()
	defer f.mu.Unlock()

	return f.tempFile.Seek(offset, whence)
}

// Truncate changes the logical size of the file.
func (f *File) Truncate(size int64) error {
	if f.closed {
		return os.ErrClosed
	}

	f.mu.Lock()
	defer f.mu.Unlock()

	return f.tempFile.Truncate(size)
}

// Flush performs the actual chunking, hashing, and storing of buffered data.
func (f *File) Flush() error {
	if f.closed {
		return os.ErrClosed
	}

	f.mu.Lock()
	defer f.mu.Unlock()

	return f.tempFile.Sync()
}

// Close closes the File, flushing any pending writes.
func (f *File) Close() error {
	if f.closed {
		return os.ErrClosed
	}

	f.mu.Lock()
	defer f.mu.Unlock()

	if err := f.Flush(); err != nil {
		return fmt.Errorf("failed to flush on close: %w", err)
	}

	// seek back to start of file
	f.tempFile.Seek(0, 0)

	chunks := make([]Chunk, 0)
	if err := f.chunker.Split(f.tempFile, func(offset, length uint, chunk []byte) error {
		hash := f.hasher.Hash(chunk)
		chunks = append(chunks, Chunk{Offset: offset, Length: length, Hash: hash})
		return f.store.Put(hash, chunk)
	}); err != nil {
		return err
	}

	if err := f.chunker.Finalize(func(offset uint, length uint, chunk []byte) error {
		hash := f.hasher.Hash(chunk)
		chunks = append(chunks, Chunk{Offset: offset, Length: length, Hash: hash})

		// update size based on length and offset of last chunk
		f.metadata.SetSize(uint64(offset) + uint64(length))

		return f.store.Put(hash, chunk)
	}); err != nil {
		return err
	}

	// update chunks list in metadata
	f.metadata.SetChunks(chunks)

	// update metadata
	f.metadata.Save()

	// Clean up temporary resources (e.g., close the underlying tempFile if it was os.File)
	if err := f.tempFile.Close(); err != nil {
		return err
	}

	// signal things are properly closed
	f.closed = true

	return nil
}
