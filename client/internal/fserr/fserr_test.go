package fserr

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"syscall"
	"testing"

	"github.com/andrewheberle/flarefs/client/internal/data"
	flarefsv1 "github.com/andrewheberle/flarefs/client/internal/gen/flarefs/v1"
	"github.com/andrewheberle/flarefs/client/internal/session"
	"github.com/andrewheberle/flarefs/client/internal/vfs"
)

func TestEveryCodeIsMapped(t *testing.T) {
	for n, name := range flarefsv1.Code_name {
		if _, ok := codes[flarefsv1.Code(n)]; !ok {
			t.Errorf("%s has no Status: add it to codes", name)
		}
	}
	for code := range codes {
		if _, ok := flarefsv1.Code_name[int32(code)]; !ok {
			t.Errorf("codes maps %d, which isn't in the proto", code)
		}
	}
}

func TestOf(t *testing.T) {
	refusal := func(c flarefsv1.Code) error {
		return fmt.Errorf("opening: %w", &session.RefusalError{Code: c, Detail: "x"})
	}
	tests := []struct {
		name string
		err  error
		want Status
	}{
		{"nil", nil, Status{0, StatusSuccess}},
		{"sharing violation", refusal(flarefsv1.Code_CODE_SHARING_VIOLATION), Status{syscall.EBUSY, StatusSharingViolation}},
		{"delete pending", refusal(flarefsv1.Code_CODE_DELETE_PENDING), Status{syscall.ENOENT, StatusDeletePending}},
		{"cannot delete", refusal(flarefsv1.Code_CODE_CANNOT_DELETE), Status{syscall.EACCES, StatusCannotDelete}},
		{"not found", refusal(flarefsv1.Code_CODE_NOT_FOUND), Status{syscall.ENOENT, StatusObjectNameNotFound}},
		{"no space", refusal(flarefsv1.Code_CODE_NO_SPACE), Status{syscall.ENOSPC, StatusDiskFull}},
		{"no space, refused early", fmt.Errorf("writing: %w", vfs.ErrNoSpace), Status{syscall.ENOSPC, StatusDiskFull}},
		{"a file too large for a Volume", fmt.Errorf("writing: %w", vfs.ErrTooLarge), Status{syscall.EFBIG, StatusFileTooLarge}},
		{"unknown code", refusal(flarefsv1.Code(999)), Status{syscall.EIO, StatusUnexpectedIOError}},
		{"disconnected", fmt.Errorf("lookup: %w", session.ErrDisconnected), Status{syscall.EIO, StatusUnexpectedNetworkError}},
		{"connection lost", session.ErrConnectionLost, Status{syscall.EIO, StatusUnexpectedNetworkError}},
		{"rejected", session.ErrRejected, Status{syscall.EIO, StatusUnexpectedNetworkError}},
		{"closed", session.ErrClosed, Status{syscall.EIO, StatusUnexpectedNetworkError}},
		{"a chunk transfer failed", fmt.Errorf("committing: %w", data.ErrTransferFailed), Status{syscall.EIO, StatusUnexpectedNetworkError}},
		{"cancelled", context.Canceled, Status{syscall.EINTR, StatusCancelled}},
		{"timed out", context.DeadlineExceeded, Status{syscall.ETIMEDOUT, StatusIOTimeout}},
		{"not in the cache", fmt.Errorf("x: %w", fs.ErrNotExist), Status{syscall.ENOENT, StatusObjectNameNotFound}},
		{"opening a folder", fmt.Errorf("x: %w", vfs.ErrIsFolder), Status{syscall.EISDIR, StatusFileIsADirectory}},
		{"writing a file open for reading", fmt.Errorf("x: %w", vfs.ErrNotWritable), Status{syscall.EBADF, StatusAccessDenied}},
		{"a file another machine changed while open for writing", fmt.Errorf("x: %w", vfs.ErrChangedElsewhere), Status{syscall.EIO, StatusUnexpectedNetworkError}},
		{"a file from before the Volume was rolled back", fmt.Errorf("x: %w", vfs.ErrRolledBack), Status{syscall.ESTALE, StatusFileInvalid}},
		{"signed out", fmt.Errorf("x: %w", vfs.ErrSignedOut), Status{syscall.EACCES, StatusAccessDenied}},
		{"no access", fmt.Errorf("x: %w: %w", vfs.ErrNoAccess, session.ErrRejected), Status{syscall.EACCES, StatusAccessDenied}},
		{"a lapsed sign-in", fmt.Errorf("x: %w (%v)", vfs.ErrSignInLapsed, session.ErrDisconnected), Status{syscall.EIO, StatusUnexpectedNetworkError}},
		{"a refused service key", fmt.Errorf("x: %w", vfs.ErrKeyRefused), Status{syscall.EACCES, StatusAccessDenied}},
		{"opening a file as a folder", fmt.Errorf("x: %w", vfs.ErrNotFolder), Status{syscall.ENOTDIR, StatusNotADirectory}},
		{"a folder on the path not in the cache", fmt.Errorf("x: %w: %w", vfs.ErrPathNotFound, fs.ErrNotExist),
			Status{syscall.ENOENT, StatusObjectPathNotFound}},
		{"opening a file Delete pending", fmt.Errorf("x: %w", vfs.ErrDeletePending), Status{syscall.ENOENT, StatusDeletePending}},
		{"a chunk the server holds is corrupt", fmt.Errorf("reading: %w", data.ErrCorruptChunk), Status{syscall.EIO, StatusUnexpectedIOError}},
		{"anything else", errors.New("disk full"), Status{syscall.EIO, StatusUnexpectedIOError}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Of(tt.err); got != tt.want {
				t.Errorf("Of(%v) = %+v, want %+v", tt.err, got, tt.want)
			}
		})
	}
}
