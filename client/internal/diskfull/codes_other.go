//go:build !windows

package diskfull

import "syscall"

var codes = []error{syscall.ENOSPC, syscall.EDQUOT}
