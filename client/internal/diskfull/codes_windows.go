//go:build windows

package diskfull

import "golang.org/x/sys/windows"

// codes are Windows' own, as syscall.ENOSPC and syscall.EDQUOT are values Go
// made up there, which the system never returns.
var codes = []error{windows.ERROR_DISK_FULL, windows.ERROR_HANDLE_DISK_FULL, windows.ERROR_DISK_QUOTA_EXCEEDED}
