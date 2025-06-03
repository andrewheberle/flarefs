package chunked

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"sync"
	"time"

	"github.com/tigerwill90/fastcdc"
	"github.com/zeebo/blake3"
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

type FileInterface interface {
	IsWritable() bool
	Size() int64
	Read(b []byte) (n int, err error)
	ReadAt(b []byte, off int64) (n int, err error)
	Write(b []byte) (n int, err error)
	WriteAt(b []byte, off int64) (n int, err error)
	Close() error
}

type Metadata interface {
	Name() string
	Atime() time.Time
	Ctime() time.Time
	Mtime() time.Time
	Chunks() []Chunk
	Update(chunks []Chunk)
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
	closed        bool
	currentOffset int64
	writable      bool
	metadata      Metadata
}

type WritableFile struct {
	*File

	chunker  *fastcdc.FastCDC
	tempFile *os.File
}

type SortedChunks []Chunk

func (c SortedChunks) Len() int {
	return len(c)
}

func (c SortedChunks) Less(a, b int) bool {
	return c[a].Offset < c[b].Offset
}

func (c SortedChunks) Swap(a, b int) {
	c[a], c[b] = c[b], c[a]
}

func NewFile(metadata Metadata, store Store) *File {
	return &File{
		store:         store,
		closed:        false,
		currentOffset: 0,
		metadata:      metadata,
		writable:      false,
	}
}

func (f *File) Writable() (*WritableFile, error) {
	chunker, err := fastcdc.NewChunker(context.Background(), fastcdc.With64kChunks(), fastcdc.WithStreamMode())
	if err != nil {
		return nil, err
	}

	temp, err := os.CreateTemp("", "")
	if err != nil {
		return nil, err
	}

	for _, chunk := range f.metadata.Chunks() {
		b, err := f.store.Get(chunk.Hash)
		if err != nil {
			return nil, err
		}

		n, err := temp.Write(b)
		if err != nil {
			return nil, err
		}

		if n < int(chunk.Length) {
			return nil, io.ErrShortWrite
		}
	}
	temp.Seek(0, 0)

	// mark as writable
	f.writable = true

	return &WritableFile{
		f,
		chunker,
		temp,
	}, nil
}

func (f *File) Size() int64 {
	chunks := f.metadata.Chunks()
	return int64(chunks[len(chunks)-1].Offset + chunks[len(chunks)-1].Length)
}

func (f *File) IsWritable() bool {
	return f.writable
}

// Read reads up to len(b) bytes into b from the File.
func (f *File) Read(b []byte) (n int, err error) {
	if f.closed {
		return 0, os.ErrClosed
	}

	n, err = f.ReadAt(b, f.currentOffset)
	f.currentOffset += int64(n)

	return n, err
}

// ReadAt reads len(b) bytes into b starting at offset off.
func (f *File) ReadAt(b []byte, off int64) (n int, err error) {
	if f.closed {
		return 0, os.ErrClosed
	}

	if off < 0 {
		return 0, errors.New("ReadAt: negative offset")
	}
	if len(b) == 0 {
		return 0, nil // Nothing to read
	}

	if off > f.Size() {
		return 0, io.EOF
	}

	var bytesRead int // Total bytes read into p

	// Iterate through chunks to find the relevant ones
	for _, chunk := range f.metadata.Chunks() {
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
		fileSize := f.Size()
		if off >= fileSize {
			return 0, io.EOF
		}
	}

	return bytesRead, nil
}

func (f *File) WriteAt(b []byte, off int64) (n int, err error) {
	return 0, os.ErrInvalid
}

func (f *File) Write(b []byte) (n int, err error) {
	return 0, os.ErrInvalid
}

// Close closes the File, flushing any pending writes.
func (f *File) Close() error {
	if f.closed {
		return os.ErrClosed
	}

	// signal things are properly closed
	f.closed = true

	return nil
}

// Read
func (f *WritableFile) Read(b []byte) (n int, err error) {
	if f.closed {
		return 0, os.ErrClosed
	}

	return f.tempFile.Read(b)
}

// ReadAt
func (f *WritableFile) ReadAt(b []byte, off int64) (n int, err error) {
	if f.closed {
		return 0, os.ErrClosed
	}

	return f.tempFile.ReadAt(b, off)
}

// Read
func (f *WritableFile) Write(b []byte) (n int, err error) {
	if f.closed {
		return 0, os.ErrClosed
	}

	return f.tempFile.Write(b)
}

// WriteAt
func (f *WritableFile) WriteAt(b []byte, off int64) (n int, err error) {
	if f.closed {
		return 0, os.ErrClosed
	}

	return f.tempFile.WriteAt(b, off)
}

// Close closes the File, flushing any pending writes.
func (f *WritableFile) Close() error {
	if f.closed {
		return os.ErrClosed
	}

	f.tempFile.Seek(0, 0)

	chunks := make([]Chunk, 0)
	if err := f.chunker.Split(f.tempFile, func(offset, length uint, chunk []byte) error {
		// hash chunk data and add to list
		hash := fmt.Sprintf("%x", blake3.Sum256(chunk))
		chunks = append(chunks, Chunk{Offset: offset, Length: length, Hash: hash})
		return f.store.Put(hash, int64(length), chunk)
	}); err != nil {
		return err
	}

	if err := f.chunker.Finalize(func(offset, length uint, chunk []byte) error {
		// hash chunk data and add to list
		hash := fmt.Sprintf("%x", blake3.Sum256(chunk))
		chunks = append(chunks, Chunk{Offset: offset, Length: length, Hash: hash})
		return f.store.Put(hash, int64(length), chunk)
	}); err != nil {
		return err
	}

	if err := f.tempFile.Close(); err != nil {
		return err
	}

	// signal things are properly closed
	f.closed = true

	// update chunks in file and parent
	f.metadata.Update(chunks)

	return nil
}
