//go:build !windows

package backup

import (
	"errors"
	"os"
	"syscall"
)

// rename renames a file, replacing what's there. syncDir makes it durable.
func rename(from, to string) error { return os.Rename(from, to) }

// isBadName reports whether err is the file system refusing a name, as one
// that's too long, or has a character it can't hold.
func isBadName(err error) bool {
	return errors.Is(err, syscall.ENAMETOOLONG) || errors.Is(err, syscall.EINVAL) || errors.Is(err, syscall.EILSEQ)
}

// isDiskFault reports whether err is the disk being full or failing.
func isDiskFault(err error) bool {
	return errors.Is(err, syscall.ENOSPC) || errors.Is(err, syscall.EDQUOT) || errors.Is(err, syscall.EIO) || errors.Is(err, syscall.EROFS)
}
