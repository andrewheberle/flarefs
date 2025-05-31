package chunked

import (
	"errors"
	"fmt"
	"io"
	"os"
	"sync"
	"time"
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
	Init() error
	Close() error
	Put(hash string, length int64, data []byte) error
	Get(hash string) ([]byte, error)
}

// --- File Metadata ---
type Chunk struct {
	Offset uint
	Length uint
	Hash   string
}

type File struct {
	mu            sync.RWMutex
	store         Store
	chunks        []Chunk
	closed        bool
	currentOffset int64

	Name  string
	Size  int64
	Atime time.Time
	Ctime time.Time
	Mtime time.Time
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

func NewFile(name string, chunks []Chunk, store Store) *File {
	return &File{Name: name, chunks: chunks, store: store, closed: false, currentOffset: 0, Size: int64(chunks[len(chunks)-1].Offset + chunks[len(chunks)-1].Length)}
}

// Read reads up to len(b) bytes into b from the File.
func (f *File) Read(b []byte) (n int, err error) {
	if f.closed {
		return 0, os.ErrClosed
	}

	f.mu.RLock()
	defer f.mu.RUnlock()

	n, err = f.ReadAt(b, f.currentOffset)
	f.currentOffset += int64(n)

	return n, err
}

// ReadAt reads len(b) bytes into b starting at offset off.
func (f *File) ReadAt(b []byte, off int64) (n int, err error) {
	if f.closed {
		return 0, os.ErrClosed
	}

	f.mu.RLock()
	defer f.mu.RUnlock()

	if off < 0 {
		return 0, errors.New("ReadAt: negative offset")
	}
	if len(b) == 0 {
		return 0, nil // Nothing to read
	}

	if off > f.Size {
		return 0, io.EOF
	}

	var bytesRead int // Total bytes read into p

	// Iterate through chunks to find the relevant ones
	for _, chunk := range f.chunks {
		// Check if the current chunk is relevant to the requested read range
		chunkEnd := chunk.Offset + chunk.Length
		readEnd := off + int64(len(b))

		// If the chunk is entirely before the read offset, skip it
		if chunkEnd <= uint(off) {
			continue
		}

		// If the chunk is entirely after the read range, we've gone too far
		if chunk.Offset >= uint(readEnd) {
			break // No more relevant chunks
		}

		// Calculate the intersection of the read range and the current chunk
		overlapStart := max(off, int64(chunk.Offset))
		overlapEnd := min(readEnd, int64(chunkEnd))

		// If there's no overlap, continue (shouldn't happen if the above logic is correct)
		if overlapStart >= overlapEnd {
			continue
		}

		// Get the chunk data from the store
		chunkData, err := f.store.Get(chunk.Hash)
		if err != nil {
			return bytesRead, err // Propagate error from store
		}

		// Calculate the offset within the chunk data
		offsetInChunk := overlapStart - int64(chunk.Offset)
		bytesToCopy := overlapEnd - overlapStart

		// Ensure we don't read beyond the available chunk data
		if offsetInChunk < 0 || offsetInChunk+bytesToCopy > int64(len(chunkData)) {
			// This indicates an inconsistency, likely in chunk definitions
			return bytesRead, errors.New("ReadAt: internal error: invalid chunk data access")
		}

		// Calculate the destination offset in the buffer 'p'
		destOffset := overlapStart - off
		if destOffset < 0 || destOffset+bytesToCopy > int64(len(b)) {
			// This also indicates an inconsistency
			return bytesRead, errors.New("ReadAt: internal error: invalid buffer write access")
		}

		// Copy the relevant part of the chunk data into the buffer 'p'
		copy(b[destOffset:destOffset+bytesToCopy], chunkData[offsetInChunk:offsetInChunk+bytesToCopy])
		bytesRead += int(bytesToCopy)

		// If we've read enough bytes to fill 'p', we're done
		if bytesRead == len(b) {
			break
		}
	}

	// Check if we reached the end of the file before filling 'p'
	if bytesRead < len(b) && bytesRead > 0 {
		return bytesRead, io.EOF // Partial read before EOF
	} else if bytesRead == 0 && int64(len(b)) > 0 {
		// If no bytes were read and 'p' is not empty, it implies we tried to read beyond EOF
		// or starting at an offset past the end of the file.
		fileSize := f.Size
		if off >= fileSize {
			return 0, io.EOF
		}
	}

	return bytesRead, nil
}

// Close closes the File, flushing any pending writes.
func (f *File) Close() error {
	if f.closed {
		return os.ErrClosed
	}

	f.mu.Lock()
	defer f.mu.Unlock()

	// signal things are properly closed
	f.closed = true

	return nil
}
