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
	type test struct {
		name string
		err  error
		want bool
	}
	tests := []test{
		{"no error", nil, false},
		{"an error that isn't the system's", errors.New("disk full"), false},
	}
	for _, errno := range full {
		tests = append(tests, test{errno.Error(), errno, true}, test{errno.Error() + ", wrapped", wrapped(errno), true})
	}
	for _, errno := range other {
		tests = append(tests, test{errno.Error(), wrapped(errno), false})
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Is(tt.err); got != tt.want {
				t.Errorf("Is(%v) = %v, want %v", tt.err, got, tt.want)
			}
		})
	}
}
