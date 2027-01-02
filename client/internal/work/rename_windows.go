//go:build windows

package work

import (
	"os"

	"golang.org/x/sys/windows"
)

// renameDurably renames a file, replacing what's there, and returns once a
// power cut can't undo that, as Windows has no way to sync a folder's names.
func renameDurably(from, to string) error {
	failed := func(err error) error { return &os.LinkError{Op: "rename", Old: from, New: to, Err: err} }
	old, err := windows.UTF16PtrFromString(from)
	if err != nil {
		return failed(err)
	}
	place, err := windows.UTF16PtrFromString(to)
	if err != nil {
		return failed(err)
	}
	if err := windows.MoveFileEx(old, place, windows.MOVEFILE_REPLACE_EXISTING|windows.MOVEFILE_WRITE_THROUGH); err != nil {
		return failed(err)
	}
	return nil
}
