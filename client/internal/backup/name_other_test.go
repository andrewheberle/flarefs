//go:build !windows

package backup

import "syscall"

// diskFull is the system's error for a full disk.
const diskFull = syscall.ENOSPC
