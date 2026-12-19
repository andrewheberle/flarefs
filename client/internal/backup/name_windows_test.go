//go:build windows

package backup

import "golang.org/x/sys/windows"

// diskFull is the system's error for a full disk.
const diskFull = windows.ERROR_DISK_FULL
