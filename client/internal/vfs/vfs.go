// Package vfs is the platform-neutral file system the adapters call: go-fuse
// on Linux and WinFsp on Windows (design review §4.5). It's modelled on
// Windows semantics, which POSIX maps onto. This first part covers what a
// read-only mount needs; Handles and changes come later.
package vfs

import (
	"context"
	"errors"
	"time"
)

// RootID is the root folder's ID in every Volume, as FUSE's root node ID
// also is.
const RootID = 1

// ErrIsFolder is returned for opening a folder as a file.
var ErrIsFolder = errors.New("is a folder")

// Windows file attributes (FILE_ATTRIBUTE_*) that adapters act on.
const (
	AttributeReadOnly = 0x1
)

// Entry is a file or folder, as the server last described it.
type Entry struct {
	// ID is stable for the file's life and never reused (ADR 0002).
	ID uint64
	// Parent is the folder holding it, 0 for the root.
	Parent uint64
	// Name is as typed when it was created or last renamed.
	Name       string
	Folder     bool
	Size       uint64
	Generation uint64
	// Attributes are Windows attributes, without FILE_ATTRIBUTE_DIRECTORY.
	Attributes    uint32
	Created       time.Time
	Written       time.Time
	Changed       time.Time
	DeletePending bool
}

// FileSystem is what the adapters call. An entry that doesn't exist is an
// error wrapping fs.ErrNotExist.
type FileSystem interface {
	// Lookup finds name in the folder parent.
	Lookup(ctx context.Context, parent uint64, name string) (Entry, error)
	// GetInfo returns the file or folder with the ID.
	GetInfo(ctx context.Context, id uint64) (Entry, error)
	// ReadDir lists the folder, ordered by name as the server orders it.
	ReadDir(ctx context.Context, folder uint64) ([]Entry, error)
	// OpenRead opens the file with the ID for reading its current content.
	// The File keeps reading that content, whatever happens to the file
	// after it's opened.
	OpenRead(ctx context.Context, id uint64) (File, error)
}

// File is a file opened for reading.
type File interface {
	// ReadAt reads as io.ReaderAt does: a read cut short by the end of the
	// file returns io.EOF.
	ReadAt(ctx context.Context, p []byte, off int64) (int, error)
	// Close releases the File.
	Close() error
}

// Invalidator is told when something an adapter's kernel may have cached
// has changed elsewhere. Its methods must not block.
type Invalidator interface {
	// InvalidateEntry says the name in parent may now name something else,
	// or nothing.
	InvalidateEntry(parent uint64, name string)
	// InvalidateInode says the attributes, the content or, for a folder,
	// the listing of id may have changed.
	InvalidateInode(id uint64)
}
