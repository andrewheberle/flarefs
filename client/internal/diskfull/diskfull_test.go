package diskfull

import (
	"errors"
	"fmt"
	"io/fs"
	"syscall"
	"testing"
)

// wrapped is errno as a failed write to a Working copy returns it.
func wrapped(errno syscall.Errno) error {
	return fmt.Errorf("writing Working copy 7: %w", &fs.PathError{Op: "write", Path: "work/home/7", Err: errno})
}

func TestIs(t *testing.T) {
	for _, errno := range full {
		if !Is(errno) || !Is(wrapped(errno)) {
			t.Errorf("Is(%d, %v) = false, want true, plain and wrapped", uint(errno), errno)
		}
	}
	for _, errno := range other {
		if Is(wrapped(errno)) {
			t.Errorf("Is(%d, %v) = true, want false", uint(errno), errno)
		}
	}
	for _, err := range []error{nil, errors.New("disk full")} {
		if Is(err) {
			t.Errorf("Is(%v) = true, want false", err)
		}
	}
}
