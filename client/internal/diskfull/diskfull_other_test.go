//go:build !windows

package diskfull

import "syscall"

var (
	full  = []syscall.Errno{syscall.ENOSPC, syscall.EDQUOT}
	other = []syscall.Errno{syscall.EACCES, syscall.EIO}
)
