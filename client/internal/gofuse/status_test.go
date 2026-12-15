//go:build linux

package gofuse

import (
	"bytes"
	"errors"
	"fmt"
	"log/slog"
	"syscall"
	"testing"

	"github.com/andrewheberle/flarefs/client/internal/data"
	"github.com/andrewheberle/flarefs/client/internal/vfs"
	"github.com/hanwen/go-fuse/v2/fuse"
)

// TestStatusLogs checks which I/O errors the adapter logs. A corrupt chunk
// is logged once, by the Store, so the adapter leaves it out.
func TestStatusLogs(t *testing.T) {
	tests := []struct {
		name    string
		err     error
		want    fuse.Status
		wantLog bool
	}{
		{"a corrupt chunk", fmt.Errorf("reading: %w", data.ErrCorruptChunk), fuse.EIO, false},
		{"any other I/O error", errors.New("disk full"), fuse.EIO, true},
		// The volume package logs a save the server refused (ADR 0037).
		{"a full Volume", fmt.Errorf("writing: %w", vfs.ErrNoSpace), fuse.Status(syscall.ENOSPC), false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var logs bytes.Buffer
			r := &rawFS{opts: Options{Logger: slog.New(slog.NewTextHandler(&logs, nil))}}
			if st := r.status("read", tt.err); st != tt.want {
				t.Errorf("status = %v, want %v", st, tt.want)
			}
			if got := logs.Len() > 0; got != tt.wantLog {
				t.Errorf("logged %v, want %v:\n%s", got, tt.wantLog, logs.String())
			}
		})
	}
}
