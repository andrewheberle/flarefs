//go:build windows

package work

import (
	"os"

	"golang.org/x/sys/windows"
)

// setSparse marks f sparse, so NTFS keeps the ranges never written as
// holes rather than zeros on disk.
func setSparse(f *os.File) error {
	var n uint32
	return windows.DeviceIoControl(windows.Handle(f.Fd()), windows.FSCTL_SET_SPARSE, nil, 0, nil, 0, &n, nil)
}
