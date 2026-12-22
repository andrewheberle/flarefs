package winfsp

import (
	"bytes"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"testing"

	"github.com/andrewheberle/flarefs/client/internal/vfs"
)

// spaceFS is a file system that knows the Volume's space.
type spaceFS struct {
	*fakeFS
	space vfs.Space
}

func (s spaceFS) Space() vfs.Space { return s.space }

// TestFullVolumeSaveLogsOnce checks that a save refused at Cleanup and
// again at Close because the Volume is full isn't logged as a failure to
// save at Close: the volume package has logged that the Volume is full
// (ADR 0037). Any other failure is.
func TestFullVolumeSaveLogsOnce(t *testing.T) {
	tests := []struct {
		name    string
		err     error
		wantLog bool
	}{
		{"a full Volume", fmt.Errorf("committing: %w", vfs.ErrNoSpace), false},
		{"another failure", errors.New("offline"), true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var logs bytes.Buffer
			fake := newFakeFS()
			f := NewFS(t.Context(), fake, slog.New(slog.NewTextHandler(&logs, nil)), nil)
			fc, h := openA(t, f, fake)
			h.cleanupErr, h.flushErr = tt.err, tt.err
			f.Cleanup(fc, "a.txt", 0)
			f.Close(fc)
			if got := strings.Contains(logs.String(), "committing a file's changes at its final close"); got != tt.wantLog {
				t.Errorf("logged the failure to save: %v, want %v:\n%s", got, tt.wantLog, logs.String())
			}
		})
	}
}

func TestSpace(t *testing.T) {
	tests := []struct {
		name string
		fsys vfs.Classic
		want vfs.Space
	}{
		{"the file system's figures", spaceFS{newFakeFS(), vfs.Space{Total: 1000, Free: 600}}, vfs.Space{Total: 1000, Free: 600}},
		{"a full Volume", spaceFS{newFakeFS(), vfs.Space{Total: 1000}}, vfs.Space{Total: 1000}},
		{"a file system that doesn't know", newFakeFS(), vfs.Space{Total: 1 << 50, Free: 1 << 50}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := NewFS(t.Context(), tt.fsys, nil, nil).Space(); got != tt.want {
				t.Errorf("Space() = %+v, want %+v", got, tt.want)
			}
		})
	}
}
