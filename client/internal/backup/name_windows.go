//go:build windows

package backup

import (
	"errors"

	"golang.org/x/sys/windows"
)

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
