//go:build integration && windows

package integration

import (
	"testing"

	"golang.org/x/sys/windows"
)

// errDiskFull is the error a write past a Volume's size fails with: the
// Win32 error STATUS_DISK_FULL becomes.
var errDiskFull error = windows.ERROR_DISK_FULL

// errFileTooLarge is the error a file with too many chunks fails with: the
// Win32 error STATUS_FILE_TOO_LARGE becomes.
var errFileTooLarge error = windows.ERROR_FILE_TOO_LARGE

// statSpace returns the total and free bytes Windows reports for dir.
func statSpace(t *testing.T, dir string) (total, free uint64) {
	t.Helper()
	p, err := windows.UTF16PtrFromString(dir)
	if err != nil {
		t.Fatal(err)
	}
	var avail, all, allFree uint64
	if err := windows.GetDiskFreeSpaceEx(p, &avail, &all, &allFree); err != nil {
		t.Fatal(err)
	}
	return all, avail
}
