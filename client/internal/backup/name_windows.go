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
