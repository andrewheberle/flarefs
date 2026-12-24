//go:build linux

package fserr

import (
	"fmt"
	"io/fs"
	"syscall"
	"testing"
)

// TestOfFullLocalDisk checks that a full disk and a user's quota on it each
// keep their own errno (#681).
func TestOfFullLocalDisk(t *testing.T) {
	for _, errno := range []syscall.Errno{syscall.ENOSPC, syscall.EDQUOT} {
		t.Run(errno.Error(), func(t *testing.T) {
			err := fmt.Errorf("writing Working copy 7: %w", &fs.PathError{Op: "write", Path: "/cache/7", Err: errno})
			if got, want := Of(err), (Status{errno, StatusDiskFull}); got != want {
				t.Errorf("Of(%v) = %+v, want %+v", err, got, want)
			}
		})
	}
}
