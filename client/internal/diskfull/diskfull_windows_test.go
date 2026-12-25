//go:build windows

package diskfull

import (
	"syscall"

	"golang.org/x/sys/windows"
)

var (
	full  = []syscall.Errno{windows.ERROR_DISK_FULL, windows.ERROR_HANDLE_DISK_FULL, windows.ERROR_DISK_QUOTA_EXCEEDED}
	other = []syscall.Errno{windows.ERROR_ACCESS_DENIED, windows.ERROR_IO_DEVICE}
)
