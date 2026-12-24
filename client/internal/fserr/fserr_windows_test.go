//go:build windows

package fserr

import (
	"fmt"
	"io/fs"
	"syscall"
	"testing"

	"golang.org/x/sys/windows"
)

// TestOfFullLocalDisk checks that programs are told the disk is full when
// it's this machine's (#681).
func TestOfFullLocalDisk(t *testing.T) {
	tests := []struct {
		name  string
		errno syscall.Errno
	}{
		{"ERROR_DISK_FULL", windows.ERROR_DISK_FULL},
		{"ERROR_HANDLE_DISK_FULL", windows.ERROR_HANDLE_DISK_FULL},
		{"ERROR_DISK_QUOTA_EXCEEDED", windows.ERROR_DISK_QUOTA_EXCEEDED},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// As a failed write, and a read whose chunk can't be cached,
			// return it.
			for _, doing := range []string{"writing Working copy 7", "caching chunk 0a"} {
				err := fmt.Errorf("%s: %w", doing, &fs.PathError{Op: "write", Path: `C:\cache\7`, Err: tt.errno})
				if got := Of(err).NTStatus; got != StatusDiskFull {
					t.Errorf("Of(%v).NTStatus = %#x, want STATUS_DISK_FULL", err, got)
				}
			}
		})
	}
}
