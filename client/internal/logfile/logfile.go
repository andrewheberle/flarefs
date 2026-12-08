// Package logfile writes the client's log to a file, rotated by size.
//
// A client started by the WinFsp Launcher has no console, so its log goes
// to a file instead of standard error (ADR 0032).
package logfile

import (
	"fmt"
	"os"
	"sync"
)

// DefaultMaxSize is the size at which the log file is rotated: 10 MiB.
const DefaultMaxSize = 10 << 20

// File is a log file that moves to <path>.1 once it would grow past its
// maximum size, replacing any older one, and starts again. It's safe for
// concurrent use.
type File struct {
	path    string
	maxSize int64

	mu   sync.Mutex
	f    *os.File
	size int64
}

// Open opens the log file at path for appending, creating it if it doesn't
// exist. It's rotated before a write would take it past maxSize bytes.
func Open(path string, maxSize int64) (*File, error) {
	if maxSize <= 0 {
		return nil, fmt.Errorf("log file size %d must be positive", maxSize)
	}
	l := &File{path: path, maxSize: maxSize}
	if err := l.open(); err != nil {
		return nil, err
	}
	return l, nil
}

// open opens l.path for appending and records its size. l.mu is held, or l
// isn't shared yet.
func (l *File) open() error {
	f, err := os.OpenFile(l.path, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o600)
	if err != nil {
		return fmt.Errorf("opening the log file: %w", err)
	}
	info, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return fmt.Errorf("reading the log file's size: %w", err)
	}
	l.f, l.size = f, info.Size()
	return nil
}

// Write appends p, rotating the file first if p would take it past the
// maximum size. A write is never split across files, so a log record
// larger than the maximum goes whole into a file of its own.
func (l *File) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.f == nil {
		return 0, os.ErrClosed
	}
	if l.size > 0 && l.size+int64(len(p)) > l.maxSize {
		if err := l.rotate(); err != nil {
			return 0, err
		}
	}
	n, err := l.f.Write(p)
	l.size += int64(n)
	if err != nil {
		return n, fmt.Errorf("writing the log file: %w", err)
	}
	return n, nil
}

// rotate moves the file to <path>.1 and opens a new one. If the move fails,
// as it does on Windows while another program has the file open without
// sharing delete, the log carries on in the same file, and the next write
// tries again. l.mu is held.
func (l *File) rotate() error {
	// Windows can't rename a file this process has open.
	if err := l.f.Close(); err != nil {
		l.f = nil
		return fmt.Errorf("closing the log file to rotate it: %w", err)
	}
	l.f = nil
	_ = os.Rename(l.path, l.path+".1")
	return l.open()
}

// Close closes the file. Writes after it fail.
func (l *File) Close() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.f == nil {
		return nil
	}
	err := l.f.Close()
	l.f = nil
	if err != nil {
		return fmt.Errorf("closing the log file: %w", err)
	}
	return nil
}
