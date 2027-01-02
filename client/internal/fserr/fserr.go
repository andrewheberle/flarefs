// Package fserr turns the errors of a Session's calls into what the file
// system adapters return: an errno for go-fuse on Linux, and an NTSTATUS for
// WinFsp on Windows. Both adapters use the one table, so they can't drift.
package fserr

import (
	"context"
	"errors"
	"io/fs"
	"syscall"

	"github.com/andrewheberle/flarefs/client/internal/data"
	"github.com/andrewheberle/flarefs/client/internal/diskfull"
	flarefsv1 "github.com/andrewheberle/flarefs/client/internal/gen/flarefs/v1"
	"github.com/andrewheberle/flarefs/client/internal/session"
	"github.com/andrewheberle/flarefs/client/internal/vfs"
)

// NTSTATUS values, from the Windows SDK's ntstatus.h.
const (
	StatusSuccess                = 0x00000000
	StatusInvalidHandle          = 0xC0000008
	StatusInvalidParameter       = 0xC000000D
	StatusNotImplemented         = 0xC0000002
	StatusAccessDenied           = 0xC0000022
	StatusObjectNameInvalid      = 0xC0000033
	StatusObjectNameNotFound     = 0xC0000034
	StatusObjectNameCollision    = 0xC0000035
	StatusObjectPathNotFound     = 0xC000003A
	StatusSharingViolation       = 0xC0000043
	StatusDeletePending          = 0xC0000056
	StatusFileIsADirectory       = 0xC00000BA
	StatusNotSupported           = 0xC00000BB
	StatusUnexpectedNetworkError = 0xC00000C4
	StatusUnexpectedIOError      = 0xC00000E9
	StatusCancelled              = 0xC0000120
	StatusDirectoryNotEmpty      = 0xC0000101
	StatusNotADirectory          = 0xC0000103
	StatusCannotDelete           = 0xC0000121
	StatusIOTimeout              = 0xC00000B5
	StatusDiskFull               = 0xC000007F
	StatusFileInvalid            = 0xC0000098
	StatusFileTooLarge           = 0xC0000904
)

// Status is what an adapter returns for an error.
type Status struct {
	Errno    syscall.Errno
	NTStatus uint32
}

// codes maps each refusal to its Status. A test checks that every Code in
// the proto is here.
var codes = map[flarefsv1.Code]Status{
	// Codes no well-behaved call gets; they point to a bug in one end.
	flarefsv1.Code_CODE_UNSPECIFIED:    {syscall.EIO, StatusUnexpectedIOError},
	flarefsv1.Code_CODE_BAD_MESSAGE:    {syscall.EIO, StatusUnexpectedIOError},
	flarefsv1.Code_CODE_NO_SESSION:     {syscall.EIO, StatusUnexpectedNetworkError},
	flarefsv1.Code_CODE_SESSION_EXISTS: {syscall.EIO, StatusUnexpectedNetworkError},
	// A call the client couldn't renew the sign-in for fails as a lost
	// connection does (ADR 0041).
	flarefsv1.Code_CODE_SIGN_IN_EXPIRED: {syscall.EIO, StatusUnexpectedNetworkError},

	flarefsv1.Code_CODE_UNIMPLEMENTED:        {syscall.ENOSYS, StatusNotImplemented},
	flarefsv1.Code_CODE_UNSUPPORTED_PROTOCOL: {syscall.EPROTO, StatusNotSupported},
	flarefsv1.Code_CODE_INVALID_ARGUMENT:     {syscall.EINVAL, StatusInvalidParameter},
	flarefsv1.Code_CODE_INVALID_NAME:         {syscall.EINVAL, StatusObjectNameInvalid},
	flarefsv1.Code_CODE_NOT_FOUND:            {syscall.ENOENT, StatusObjectNameNotFound},
	flarefsv1.Code_CODE_PATH_NOT_FOUND:       {syscall.ENOENT, StatusObjectPathNotFound},
	flarefsv1.Code_CODE_EXISTS:               {syscall.EEXIST, StatusObjectNameCollision},
	flarefsv1.Code_CODE_IS_A_FOLDER:          {syscall.EISDIR, StatusFileIsADirectory},
	flarefsv1.Code_CODE_NOT_A_FOLDER:         {syscall.ENOTDIR, StatusNotADirectory},
	// Office looks for exactly STATUS_SHARING_VIOLATION (design review §4.4).
	flarefsv1.Code_CODE_SHARING_VIOLATION: {syscall.EBUSY, StatusSharingViolation},
	// The Handle is gone, for example after a reconnect failed to register it
	// again.
	flarefsv1.Code_CODE_NO_HANDLE:      {syscall.EIO, StatusInvalidHandle},
	flarefsv1.Code_CODE_ACCESS_DENIED:  {syscall.EACCES, StatusAccessDenied},
	flarefsv1.Code_CODE_DELETE_PENDING: {syscall.ENOENT, StatusDeletePending},
	flarefsv1.Code_CODE_NOT_EMPTY:      {syscall.ENOTEMPTY, StatusDirectoryNotEmpty},
	flarefsv1.Code_CODE_CANNOT_DELETE:  {syscall.EACCES, StatusCannotDelete},
	// The client handles these two itself, with a Conflicted copy and an
	// upload, so an adapter sees them only if that fails.
	flarefsv1.Code_CODE_STALE_GENERATION: {syscall.EIO, StatusUnexpectedIOError},
	flarefsv1.Code_CODE_MISSING_CHUNK:    {syscall.EIO, StatusUnexpectedIOError},
	// The Volume is full (ADR 0037).
	flarefsv1.Code_CODE_NO_SPACE: {syscall.ENOSPC, StatusDiskFull},
}

// Of returns the Status for err: nil gives success, and a refusal its
// code's Status. The vfs errors for what the cache knows, such as an entry
// that doesn't exist or is Delete pending, give the Status of the refusal
// the server would make. Writing a file open only for reading gives EBADF;
// a file another machine changed while it was open for writing, a lost or
// ended connection, a sign-in that lapsed meanwhile, or a chunk transfer that
// kept failing, EIO and STATUS_UNEXPECTED_NETWORK_ERROR; a file from before the Volume was rolled
// back, ESTALE and STATUS_FILE_INVALID; a file with more chunks than a Volume
// allows, EFBIG and STATUS_FILE_TOO_LARGE; a mount that's Signed out, has No
// access or had its service key refused, EACCES and STATUS_ACCESS_DENIED; this
// machine's own disk being full, ENOSPC, or EDQUOT for a quota, and
// STATUS_DISK_FULL; and anything else EIO.
func Of(err error) Status {
	if err == nil {
		return Status{0, StatusSuccess}
	}
	if errors.Is(err, vfs.ErrRolledBack) {
		// On ESTALE, Linux looks a path up again from the root, and tries
		// once more, so only what was already open fails (ADR 0027).
		return Status{syscall.ESTALE, StatusFileInvalid}
	}
	if errors.Is(err, vfs.ErrSignInLapsed) {
		// Before the rest of IsShutOut, as the mount is only offline.
		return Status{syscall.EIO, StatusUnexpectedNetworkError}
	}
	if vfs.IsShutOut(err) {
		return codes[flarefsv1.Code_CODE_ACCESS_DENIED]
	}
	var r *session.RefusalError
	if errors.As(err, &r) {
		if s, ok := codes[r.Code]; ok {
			return s
		}
		return Status{syscall.EIO, StatusUnexpectedIOError}
	}
	switch {
	case errors.Is(err, vfs.ErrPathNotFound):
		return codes[flarefsv1.Code_CODE_PATH_NOT_FOUND]
	case errors.Is(err, fs.ErrNotExist):
		return Status{syscall.ENOENT, StatusObjectNameNotFound}
	case errors.Is(err, vfs.ErrIsFolder):
		return codes[flarefsv1.Code_CODE_IS_A_FOLDER]
	case errors.Is(err, vfs.ErrNotFolder):
		return codes[flarefsv1.Code_CODE_NOT_A_FOLDER]
	case errors.Is(err, vfs.ErrDeletePending):
		return codes[flarefsv1.Code_CODE_DELETE_PENDING]
	case errors.Is(err, vfs.ErrNoSpace):
		return codes[flarefsv1.Code_CODE_NO_SPACE]
	case errors.Is(err, vfs.ErrTooLarge):
		return Status{syscall.EFBIG, StatusFileTooLarge}
	case diskfull.Is(err):
		// This machine's disk, not the Volume. Windows reports a user's
		// quota on a disk as a full one, and Linux as itself.
		if errors.Is(err, syscall.EDQUOT) {
			return Status{syscall.EDQUOT, StatusDiskFull}
		}
		return Status{syscall.ENOSPC, StatusDiskFull}
	case errors.Is(err, vfs.ErrNameTooLong):
		// What Linux and NTFS return for a name that's too long (#404).
		return Status{syscall.ENAMETOOLONG, StatusObjectNameInvalid}
	case errors.Is(err, vfs.ErrNotWritable):
		return Status{syscall.EBADF, StatusAccessDenied}
	case errors.Is(err, vfs.ErrChangedElsewhere):
		// What Windows reports for a file on a network share that went
		// away under an open (#434).
		return Status{syscall.EIO, StatusUnexpectedNetworkError}
	case errors.Is(err, session.ErrDisconnected),
		errors.Is(err, session.ErrConnectionLost),
		errors.Is(err, session.ErrRejected),
		errors.Is(err, session.ErrClosed),
		errors.Is(err, data.ErrTransferFailed):
		return Status{syscall.EIO, StatusUnexpectedNetworkError}
	case errors.Is(err, context.Canceled):
		return Status{syscall.EINTR, StatusCancelled}
	case errors.Is(err, context.DeadlineExceeded):
		return Status{syscall.ETIMEDOUT, StatusIOTimeout}
	}
	return Status{syscall.EIO, StatusUnexpectedIOError}
}
