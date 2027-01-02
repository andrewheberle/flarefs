// Package vfs is the platform-neutral file system the adapters call: go-fuse
// on Linux and WinFsp on Windows (design review §4.5). It's modelled on
// Windows semantics, which POSIX maps onto. FileSystem covers what a mount
// needs on Linux: reading, writing, opens and changes to the namespace.
// Classic adds Windows' opens, with access, Share modes and dispositions,
// and its deletes and renames through an open.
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

// ErrNotFolder is returned for opening a file as a folder.
var ErrNotFolder = errors.New("not a folder")

// ErrPathNotFound is returned for a path with a folder on it that doesn't
// exist, or is a file. It wraps the error saying what's missing.
var ErrPathNotFound = errors.New("a folder on the path doesn't exist")

// ErrDeletePending is returned for opening a file or folder that's Delete
// pending.
var ErrDeletePending = errors.New("delete pending")

// ErrNoSpace is returned for a write or size change that would take the
// Volume past its size (ADR 0037). A save the server refuses for the same
// reason wraps it too.
var ErrNoSpace = errors.New("the Volume is full")

// ErrTooLarge is returned for a write or size change that would give a file
// more chunks than a Volume allows, and for a save of one that has more.
var ErrTooLarge = errors.New("the file is too large for a Volume")

// ErrNameTooLong is returned for a name longer than a Volume allows: 255
// UTF-16 code units (ADR 0011), checked before any call.
var ErrNameTooLong = errors.New("the name is longer than 255 UTF-16 code units")

// ErrChangedElsewhere is returned for reading or writing through a file
// open for writing whose content another Session changed while it was
// open, and for the flush that found it so, which saved the changes as a
// Conflicted copy. The application must open the file again (#434).
var ErrChangedElsewhere = errors.New("another machine changed the file while it was open for writing: open it again")

// ErrRolledBack is returned for a file or folder known, or opened, before
// the Volume was rolled back (ADR 0027), whose ID may now be another's. The
// application must find and open it again, by its path.
var ErrRolledBack = errors.New("the Volume was rolled back: open the file again")

// ErrSignedOut is returned for every call while the mount is Signed out: its
// sign-in ended, and it waits for its user to sign in again (ADR 0044).
var ErrSignedOut = errors.New("signed out: sign in again to use the Volume")

// ErrNoAccess is returned for every call while the mount has No access: the
// server refuses it, where signing in again wouldn't help, and it waits for
// the server to let it in (ADR 0044).
var ErrNoAccess = errors.New("no access: the server refused this mount, and the operator may need to put its user on the Volume's users list")

// ErrKeyRefused is returned for every call once the server has refused the
// mount's service key, which nothing changes: the mount unmounts as soon as
// its files are closed (ADR 0044).
var ErrKeyRefused = errors.New("the server refused the mount's service key: it unmounts once its files are closed, and the operator may need to issue a new key")

// ErrSignInLapsed is returned for every call once the mount's sign-in expired
// too long ago without being renewed, as while it can't reach the server
// (ADR 0041). To a program it's a lost connection, and it ends by itself once
// the sign-in is renewed.
var ErrSignInLapsed = errors.New("offline: the sign-in expired more than a day ago and couldn't be renewed")

// IsShutOut reports whether err is a call refused because the mount is
// Signed out, has No access, had its service key refused or has a sign-in that
// lapsed.
func IsShutOut(err error) bool {
	return errors.Is(err, ErrSignedOut) || errors.Is(err, ErrNoAccess) || errors.Is(err, ErrKeyRefused) || errors.Is(err, ErrSignInLapsed)
}

// Space is a mounted Volume's size and free space, in bytes, as the
// adapters report them.
type Space struct {
	Total, Free uint64
}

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
	// The File reads what this machine's programs then write to it too, but
	// not what another Session does (ADR 0043).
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

// Classic is what the Windows adapter calls besides FileSystem: opens by
// path, with access, a Share mode and a disposition, as Windows makes them,
// and deletes and renames through the open (ADR 0007).
type Classic interface {
	FileSystem
	// Resolve finds the file or folder at path, from the root.
	Resolve(ctx context.Context, path []string) (Entry, error)
	// Open opens, creates, overwrites or supersedes the file or folder at
	// path, as req says. A Sharing violation is an error with
	// CODE_SHARING_VIOLATION.
	Open(ctx context.Context, req OpenRequest) (Entry, Handle, error)
}

// Access is read, write and delete: what an open asks for, or what its
// Share mode lets other opens do. Windows' FILE_READ_DATA and FILE_EXECUTE
// count as read, FILE_WRITE_DATA and FILE_APPEND_DATA as write, and DELETE
// as delete.
type Access struct {
	Read, Write, Delete bool
}

// ShareAll shares read, write and delete.
var ShareAll = Access{Read: true, Write: true, Delete: true}

// Disposition is what Open does when the name does or doesn't exist, as
// Windows defines it.
type Disposition int

// The dispositions. Each is Windows' FILE_* value plus one, so the zero
// value is none, which Open refuses.
const (
	// Exists: replace it. Missing: create it.
	DispositionSupersede Disposition = iota + 1
	// Exists: open it. Missing: refuse.
	DispositionOpen
	// Exists: refuse. Missing: create it.
	DispositionCreate
	// Exists: open it. Missing: create it.
	DispositionOpenIf
	// Exists: overwrite it. Missing: refuse.
	DispositionOverwrite
	// Exists: overwrite it. Missing: create it.
	DispositionOverwriteIf
)

// Want is what Open's caller needs the entry to be.
type Want int

const (
	// WantAny opens either, and creates a file.
	WantAny Want = iota
	WantFile
	WantFolder
)

// OpenRequest is a classic open.
type OpenRequest struct {
	// Path is the names from the root down.
	Path        []string
	Disposition Disposition
	Want        Want
	Access      Access
	// Implied is what of Access the open asks for only because it
	// overwrites or supersedes the file, beyond the access the kernel
	// granted it. The kernel checks a new open's Share mode with it, but
	// keeps only the granted access as the open's.
	Implied Access
	// Share is the open's Share mode.
	Share Access
	// Attributes are a created, overwritten or superseded file's Windows
	// attributes.
	Attributes uint32
}

// Handle is a classic open of a file or folder. A folder's refuses reads
// and writes with ErrIsFolder.
type Handle interface {
	File
	// SetDelete marks the file or folder Delete pending, or unmarks it (a
	// classic delete, ADR 0007). The open needs delete access.
	SetDelete(ctx context.Context, pending bool) (Entry, error)
	// Rename moves the file or folder to the path to, replacing a file
	// there if replace is set (a classic rename, ADR 0007). The open needs
	// delete access.
	Rename(ctx context.Context, to []string, replace bool) (Entry, error)
	// Overwrite empties the file and gives it new attributes, for an open
	// that overwrites, or with supersede set supersedes, once the kernel has
	// let the open through. Until then, it opens the file as it is.
	Overwrite(ctx context.Context, supersede bool, attributes uint32) (Entry, error)
	// Cleanup is for the application closing the open: it commits what's
	// been written (ADR 0009), and releases the Handle, so other Sessions
	// can open the file at once. If the commit fails, the Handle stays, so
	// a Flush can try again before Close. A view can still write to the
	// file after Cleanup, and a Flush then opens it again to commit that
	// (ADR 0047). With delete set, which is only for a file or folder that's
	// Delete pending or gone, what's been written is dropped instead, and
	// the server removes it once no Session has it open. Close after Cleanup
	// only lets go; Close with no Cleanup also releases the Handle (ADR
	// 0006).
	Cleanup(ctx context.Context, delete bool) error
	// Keep is for the application closing an open that's to delete the file,
	// while others here still have it open: the Handle stays, for a Cleanup
	// once they've closed (ADR 0007), but the open's Share mode no longer
	// counts against this machine's later opens.
	Keep()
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
	Created    *time.Time
	Written    *time.Time
	Changed    *time.Time
}

// mappedKey is the context key of WithMapped.
type mappedKey struct{}

// WithMapped returns ctx for a WriteAt of what a program wrote through a
// mapping of the file, as the system writes it back. No program may hear of an
// error then, and the system can drop what wasn't taken.
func WithMapped(ctx context.Context) context.Context {
	return context.WithValue(ctx, mappedKey{}, true)
}

// Mapped says whether ctx is from WithMapped.
func Mapped(ctx context.Context) bool { return ctx.Value(mappedKey{}) != nil }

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
	// called at each close, for fsync, and when the system lets go of an
	// open written through a mapping since its last close (ADR 0047).
	Flush(ctx context.Context) error
	// Close releases the File.
	Close() error
}

// Versioned is a File that keeps to one version of its file while it's open
// (ADR 0043), for an adapter whose kernel would mix versions.
type Versioned interface {
	// Version is equal for opens of a file that read the same version, and
	// that this machine's own saves take to the next one together.
	Version() any
	// Superseded reports whether another Session has saved the file since
	// the open's version, given the file's Generation as it is now. It's
	// true whatever gen is once there has been an open of a later version.
	// It can wait for a save of this machine's that's under way, whose
	// Generation gen may be. The answer means nothing once the open has
	// closed, even if it was asked before: check that it's still open after.
	Superseded(gen uint64) bool
	// At returns e, the file as it is now, with the size and times it has in
	// the open's version. Like Superseded's, the answer means nothing once
	// the open has closed.
	At(e Entry) Entry
}

// ChangeKind is what another Session changed.
type ChangeKind int

// The kinds of change, as the server pushes them.
const (
	// ChangeCreated: it was created in Parent.
	ChangeCreated ChangeKind = iota + 1
	// ChangeInfo: its attributes, times, size or Delete pending mark.
	ChangeInfo
	// ChangeContent: its content, and with it its size and times.
	ChangeContent
	// ChangeRenamedFrom: it was renamed out of Parent.
	ChangeRenamedFrom
	// ChangeRenamedTo: it was renamed into Parent.
	ChangeRenamedTo
	// ChangeUnlinked: its name was removed from Parent.
	ChangeUnlinked
)

// Change is a change another Session made, for an adapter that reports
// changes by path rather than by ID, as Windows does.
type Change struct {
	Kind   ChangeKind
	ID     uint64
	Parent uint64
	// OldPath is where the cache last knew the file or folder to be, from
	// the root, before the change; nil if it didn't know.
	OldPath []string
	// Folder is set if the cache knew it to be a folder.
	Folder bool
}

// ChangeObserver is told of each push of changes from other Sessions,
// after the cache has dropped what they changed. Its method must not
// block.
type ChangeObserver interface {
	Changed(changes []Change)
}

// ContentDropper is an [Invalidator] whose kernel can go on answering reads
// of an open file with content it has cached.
type ContentDropper interface {
	// DropContent has the kernel forget the content of every open file, so
	// the next read of any reaches the FileSystem. It doesn't block.
	DropContent()
}

// Invalidator is told when something an adapter's kernel may have cached
// has changed elsewhere. Its methods must not block.
type Invalidator interface {
	// InvalidateEntry says the name in parent may now name something else,
	// or nothing, or another version of the file it did.
	InvalidateEntry(parent uint64, name string)
	// InvalidateInode says the attributes, the content or, for a folder,
	// the listing of id may have changed.
	InvalidateInode(id uint64)
	// InvalidateAttributes says the attributes of id may have changed,
	// but not its content.
	InvalidateAttributes(id uint64)
}
