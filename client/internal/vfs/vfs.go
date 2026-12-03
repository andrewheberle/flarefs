// Package vfs is the platform-neutral file system the adapters call: go-fuse
// on Linux and WinFsp on Windows (design review §4.5). It's modelled on
// Windows semantics, which POSIX maps onto. This first part covers what a
// mount needs on Linux: reading, writing, opens and changes to the
// namespace.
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

// ErrNotWritable is returned for writing to a file opened only for reading.
var ErrNotWritable = errors.New("the file isn't open for writing")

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
	// OpenWrite opens the file with the ID for writing, and for reading too
	// if read is set. It registers a Handle, which Close releases.
	OpenWrite(ctx context.Context, id uint64, read bool) (File, error)
	// Create creates a file named name in parent and opens it, or with
	// exclusive unset opens the file already there; the Entry says which.
	// The File is opened as OpenWrite opens one.
	Create(ctx context.Context, parent uint64, name string, opts CreateOptions) (Entry, File, error)
	// Mkdir creates a folder.
	Mkdir(ctx context.Context, parent uint64, name string) (Entry, error)
	// Unlink removes the name at once (a POSIX delete, ADR 0007): a file,
	// or with folder set an empty folder.
	Unlink(ctx context.Context, parent uint64, name string, folder bool) error
	// Rename moves a name (a POSIX rename, ADR 0007), replacing a file, or
	// an empty folder, that has the new name.
	Rename(ctx context.Context, parent uint64, name string, newParent uint64, newName string) (Entry, error)
	// SetInfo changes attributes and times. Unset fields don't change.
	SetInfo(ctx context.Context, id uint64, info Info) (Entry, error)
	// Truncate changes a file's size without an open file, and commits it.
	Truncate(ctx context.Context, id uint64, size int64) error
}

// CreateOptions say how Create creates a file.
type CreateOptions struct {
	// Exclusive refuses a name that exists.
	Exclusive bool
	// Read opens the file for reading as well as writing.
	Read bool
	// Attributes are the new file's Windows attributes.
	Attributes uint32
}

// Info is a change to a file's or folder's attributes or times.
type Info struct {
	Attributes *uint32
	Written    *time.Time
	Changed    *time.Time
}

// File is an open file. One opened only for reading refuses writes with
// ErrNotWritable.
type File interface {
	// ReadAt reads as io.ReaderAt does: a read cut short by the end of the
	// file returns io.EOF.
	ReadAt(ctx context.Context, p []byte, off int64) (int, error)
	// WriteAt writes p at off.
	WriteAt(ctx context.Context, p []byte, off int64) (int, error)
	// Truncate changes the file's size.
	Truncate(ctx context.Context, size int64) error
	// Flush commits what's been written, if anything has (ADR 0009). It's
	// called at each close, and for fsync.
	Flush(ctx context.Context) error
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
