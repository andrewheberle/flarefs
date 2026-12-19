package backup

import (
	"fmt"
	"os"

	"golang.org/x/sys/unix"
)

// syncEach is whether each chunk is synced as it's written. Here syncAll
// does them together, which is far faster on a hard disk.
const syncEach = false

// syncAll makes every file written on dir's file system durable.
func syncAll(dir string) error {
	f, err := os.Open(dir)
	if err != nil {
		return fmt.Errorf("syncing the folder: %w", err)
	}
	defer func() { _ = f.Close() }()
	if err := unix.Syncfs(int(f.Fd())); err != nil { //nolint:gosec // a file descriptor fits in an int.
		return fmt.Errorf("syncing the folder: %w", err)
	}
	return nil
}

// syncDir makes the names in dir durable.
func syncDir(dir string) error {
	f, err := os.Open(dir)
	if err != nil {
		return fmt.Errorf("syncing a folder: %w", err)
	}
	defer func() { _ = f.Close() }()
	if err := f.Sync(); err != nil {
		return fmt.Errorf("syncing a folder: %w", err)
	}
	return nil
}
