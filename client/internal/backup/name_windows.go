//go:build windows

package backup

import (
	"errors"
	"os"

	"golang.org/x/sys/windows"
)

// rename renames a file, replacing what's there, and returns once that's
// durable, as Windows has no way to sync a folder's names.
func rename(from, to string) error {
	failed := func(err error) error { return &os.LinkError{Op: "rename", Old: from, New: to, Err: err} }
	old, err := windows.UTF16PtrFromString(from)
	if err != nil {
		return failed(err)
	}
	place, err := windows.UTF16PtrFromString(to)
	if err != nil {
		return failed(err)
	}
	if err := windows.MoveFileEx(old, place, windows.MOVEFILE_REPLACE_EXISTING|windows.MOVEFILE_WRITE_THROUGH); err != nil {
		return failed(err)
	}
	return nil
}

// isBadName reports whether err is the file system refusing a name, as one
// that's too long, or has a character it can't hold.
func isBadName(err error) bool {
	return errors.Is(err, windows.ERROR_INVALID_NAME) || errors.Is(err, windows.ERROR_FILENAME_EXCED_RANGE)
}

// isDiskFault reports whether err is the disk being full or failing.
func isDiskFault(err error) bool {
	for _, fault := range []error{windows.ERROR_DISK_FULL, windows.ERROR_HANDLE_DISK_FULL, windows.ERROR_DISK_QUOTA_EXCEEDED, windows.ERROR_IO_DEVICE, windows.ERROR_CRC, windows.ERROR_WRITE_PROTECT} {
		if errors.Is(err, fault) {
			return true
		}
	}
	return false
}
