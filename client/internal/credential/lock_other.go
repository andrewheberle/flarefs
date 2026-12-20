//go:build !windows

package credential

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"
)

// lockFile takes an exclusive lock on the file at path, making it and its
// folder if they're missing. While another process holds it, it tries again
// every [lockRetry] until ctx ends.
// The file stays, as removing it would let a third process take a lock on
// a new one while the second holds the old.
func lockFile(ctx context.Context, path string) (unlock func(), err error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, fmt.Errorf("making the credentials folder: %w", err)
	}
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, fmt.Errorf("opening the credentials lock: %w", err)
	}
	fd := int(f.Fd()) //nolint:gosec // a file descriptor fits in an int.
	for {
		err := unix.Flock(fd, unix.LOCK_EX|unix.LOCK_NB)
		if err == nil {
			break
		}
		if !errors.Is(err, unix.EWOULDBLOCK) {
			_ = f.Close()
			return nil, fmt.Errorf("locking the credentials: %w", err)
		}
		if err := waitToRetry(ctx); err != nil {
			_ = f.Close()
			return nil, err
		}
	}
	return func() {
		_ = unix.Flock(fd, unix.LOCK_UN)
		_ = f.Close()
	}, nil
}
