//go:build !windows

package backup

import (
	"errors"
	"syscall"
)

// isBadName reports whether err is the file system refusing a name, as one
// that's too long, or has a character it can't hold.
func isBadName(err error) bool {
	return errors.Is(err, syscall.ENAMETOOLONG) || errors.Is(err, syscall.EINVAL) || errors.Is(err, syscall.EILSEQ)
}
