package locker

import (
	"fmt"
	"sync"

	"github.com/andrewheberle/flarefs/pkg/chunked"
)

type Lock struct {
	mu sync.RWMutex
}

type Locker interface {
	Lock(name string) error
	Unlock(name string) error
	RLock(name string) error
	RUnlock(name string) error
}

type LocalLocker struct {
	mu    sync.Mutex
	locks map[string]*Lock
}

func NewLocalLocker() *LocalLocker {
	return &LocalLocker{locks: map[string]*Lock{}}
}

func (l *LocalLocker) Lock(name string) error {
	l.mu.Lock()
	defer l.mu.Unlock()

	// ensure lock is initialised if not found
	if _, found := l.locks[name]; !found {
		l.locks[name] = &Lock{}
	}

	// try to take lock
	if !l.locks[name].mu.TryLock() {
		return fmt.Errorf("could not Lock()")
	}

	// take exclusive lock
	l.locks[name].mu.Lock()

	return nil
}

func (l *LocalLocker) Unlock(name string) error {
	l.mu.Lock()
	defer l.mu.Unlock()

	// make sure lock exists and exit if not
	if _, found := l.locks[name]; !found {
		return fmt.Errorf("lock not found")
	}

	// unlock then delete
	l.locks[name].mu.Unlock()
	delete(l.locks, name)

	return nil
}

func (l *LocalLocker) RLock(name string) error {
	l.mu.Lock()
	defer l.mu.Unlock()

	// ensure lock is initialised if not found
	if _, found := l.locks[name]; !found {
		l.locks[name] = &Lock{}
	}

	// try to take read lock
	if !l.locks[name].mu.TryRLock() {
		return fmt.Errorf("could not RLock()")
	}

	// take read lock
	l.locks[name].mu.RLock()

	return nil
}

func (l *LocalLocker) RUnlock(name string) error {
	l.mu.Lock()
	defer l.mu.Unlock()

	if _, found := l.locks[name]; !found {
		return fmt.Errorf("lock not found")
	}

	// unlock
	l.locks[name].mu.RUnlock()

	// delete if we can take exclusive lock (ie no other read locks)
	if l.locks[name].mu.TryLock() {
		delete(l.locks, name)
	}

	return nil
}

type LockMode int

const (
	LockModeRead = iota
	LockModeWrite
	LockModeReadWrite
	LockModeExclusive
	LockModeDir = iota << 1
)

func (mode LockMode) String() string {
	switch mode {
	case LockModeRead:
		return "read"
	case LockModeWrite:
		return "write"
	case LockModeReadWrite:
		return "read/write"
	case LockModeExclusive:
		return "exclusive"
	case LockModeDir:
		return "directory"
	}

	return "invalid"
}

type FileHandle struct {
	Path string
	File chunked.FileInterface
}

// FileHandleAllocator manages the allocation and deallocation of file handles.
type FileHandleAllocator struct {
	mu          sync.RWMutex           // Protects access to the maps and slice
	nextFH      uint64                 // The next available file handle ID
	activeFHs   map[uint64]*FileHandle // Map of active FHs to their internal state
	recycledFHs []uint64
	locker      Locker
}

// New creates a new Allocator.
func NewFileHandleAllocator(locker Locker) *FileHandleAllocator {
	return &FileHandleAllocator{
		nextFH:      1, // Start with 1, as 0 can sometimes be special or a default error value
		activeFHs:   make(map[uint64]*FileHandle),
		recycledFHs: make([]uint64, 0),
		locker:      locker,
	}
}

// Allocate allocates a new file handle.
// It tries to reuse a recycled handle first, otherwise generates a new one.
// It returns the allocated FH ID and a pointer to the FileHandle object.
func (fha *FileHandleAllocator) Allocate(path string, mode LockMode, file chunked.FileInterface) (uint64, error) {
	fha.mu.Lock()
	defer fha.mu.Unlock()

	if fha.locker != nil {
		switch mode {
		case LockModeRead:
			if err := fha.locker.RLock(path); err != nil {
				return ^uint64(0), err
			}
		case LockModeReadWrite, LockModeWrite, LockModeExclusive:
			fmt.Printf("fha.Allocate(\"%s\", %s, %v) ", path, mode, file)
			if err := fha.locker.Lock(path); err != nil {
				fmt.Printf("(%d, %v): error = %s\n", ^uint64(0), nil, err)
				return ^uint64(0), err
			}
		}
	}

	var newFHID uint64
	if len(fha.recycledFHs) > 0 {
		// Reuse a recycled handle
		lastIdx := len(fha.recycledFHs) - 1
		newFHID = fha.recycledFHs[lastIdx]
		fha.recycledFHs = fha.recycledFHs[:lastIdx] // Pop from stack
	} else {
		// No recycled handles, generate a new one
		newFHID = fha.nextFH
		fha.nextFH++
	}

	fh := &FileHandle{
		Path: path,
		File: file,
	}

	fha.activeFHs[newFHID] = fh

	return newFHID, nil
}

// Get retrieves an active FileHandle by its ID.
// Returns nil if the FH is not found (e.g., already released or invalid).
func (fha *FileHandleAllocator) Get(fh uint64) *FileHandle {
	fha.mu.RLock()
	defer fha.mu.RUnlock()

	return fha.activeFHs[fh]
}

// Release releases a file handle, making it available for reuse.
// It removes the handle from activeFHs and adds it to the recycled pool.
// Returns true if the FH was successfully released, false if not found.
func (fha *FileHandleAllocator) Release(fh uint64) bool {
	fha.mu.Lock()
	defer fha.mu.Unlock()

	if handle, exists := fha.activeFHs[fh]; exists {
		// close open file
		if handle.File != nil {
			if err := handle.File.Close(); err != nil {
				return false
			}
		}

		// release lock on file
		if fha.locker != nil {
			if handle.File.IsWritable() {
				if err := fha.locker.Unlock(handle.Path); err != nil {
					return false
				}
			} else {
				if err := fha.locker.RUnlock(handle.Path); err != nil {
					return false
				}
			}
		}

		// delete from list of file handles
		delete(fha.activeFHs, fh)

		// Push onto stack of recyclable handles
		fha.recycledFHs = append(fha.recycledFHs, fh)
		return true
	}

	return false // FH not found in active list
}

// Count returns the number of currently active file handles.
func (fha *FileHandleAllocator) Count() int {
	fha.mu.RLock()
	defer fha.mu.RUnlock()

	return len(fha.activeFHs)
}
