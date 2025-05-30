package locker

import (
	"fmt"
	"os"
	"sync"
)

type Lock struct {
	mu sync.RWMutex
}

type Locker struct {
	mu    sync.Mutex
	locks map[string]*Lock
}

func NewLocker() *Locker {
	return &Locker{locks: map[string]*Lock{}}
}

func (l *Locker) Lock(name string) error {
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

func (l *Locker) Unlock(name string) error {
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

func (l *Locker) RLock(name string) error {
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

func (l *Locker) RUnlock(name string) error {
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

type FileHandle struct {
	Path string
	File *os.File
}

// FileHandleAllocator manages the allocation and deallocation of file handles.
type FileHandleAllocator struct {
	mu          sync.RWMutex           // Protects access to the maps and slice
	nextFH      uint64                 // The next available file handle ID
	activeFHs   map[uint64]*FileHandle // Map of active FHs to their internal state
	recycledFHs []uint64
}

// New creates a new Allocator.
func NewFileHandleAllocator() *FileHandleAllocator {
	return &FileHandleAllocator{
		nextFH:      1, // Start with 1, as 0 can sometimes be special or a default error value
		activeFHs:   make(map[uint64]*FileHandle),
		recycledFHs: make([]uint64, 0),
	}
}

// Allocate allocates a new file handle.
// It tries to reuse a recycled handle first, otherwise generates a new one.
// It returns the allocated FH ID and a pointer to the FileHandle object.
func (fha *FileHandleAllocator) Allocate(path string) (uint64, *FileHandle) {
	fha.mu.Lock()
	defer fha.mu.Unlock()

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
	}

	fha.activeFHs[newFHID] = fh
	return newFHID, fh
}

func (fha *FileHandleAllocator) AllocateFile(path string, f *os.File) (uint64, *FileHandle) {
	fha.mu.Lock()
	defer fha.mu.Unlock()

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
		File: f,
	}

	fha.activeFHs[newFHID] = fh
	return newFHID, fh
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
		if handle.File != nil {
			if err := handle.File.Close(); err != nil {
				return false
			}
			defer os.Remove(handle.File.Name())
		}
		delete(fha.activeFHs, fh)
		fha.recycledFHs = append(fha.recycledFHs, fh) // Push onto stack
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
