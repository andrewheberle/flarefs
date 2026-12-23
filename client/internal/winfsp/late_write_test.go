package winfsp

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"slices"
	"strings"
	"syscall"
	"testing"

	"github.com/andrewheberle/flarefs/client/internal/logattr"
	"github.com/andrewheberle/flarefs/client/internal/vfs"
)

// TestCloseSavesWritesAfterCleanup makes the callbacks WinFsp does for a
// file that's mapped, closed and written through the view: the writes come
// after Cleanup, so only Close can save them (ADR 0047). A file with
// nothing written since Cleanup isn't saved again.
func TestCloseSavesWritesAfterCleanup(t *testing.T) {
	tests := []struct {
		name       string
		callbacks  string
		cleanupErr error
		want       []string
	}{
		{"nothing written", "cleanup close", nil, []string{"cleanup false", "close"}},
		{"written before", "write cleanup close", nil, []string{`write "ab" at 0`, "cleanup false", "close"}},
		{"written after", "cleanup write close", nil, []string{"cleanup false", `write "ab" at 0`, "flush", "close"}},
		{"written before and after", "write cleanup write close", nil,
			[]string{`write "ab" at 0`, "cleanup false", `write "ab" at 0`, "flush", "close"}},
		{"written past the end after", "cleanup past close", nil, []string{"cleanup false", "close"}},
		// What Cleanup couldn't save and what came since go together.
		{"written after Cleanup failed", "write cleanup write close", errors.New("offline"),
			[]string{`write "ab" at 0`, "cleanup false", `write "ab" at 0`, "flush", "close"}},
		// The file is gone, or going: there's nothing to save to.
		{"written after a delete", "delete write close", nil, []string{"set delete true", "cleanup true", `write "ab" at 0`, "close"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f, fake := newTestFS(t)
			fc, h := openA(t, f, fake)
			h.cleanupErr = tt.cleanupErr
			for _, c := range strings.Fields(tt.callbacks) {
				switch c {
				case "write", "past":
					off := uint64(0)
					if c == "past" {
						off = 10
					}
					if _, _, err := f.Write(fc, []byte("ab"), off, false, true); err != nil {
						t.Fatal(err)
					}
				case "cleanup":
					f.Cleanup(fc, `\Docs\a.txt`, 0)
				case "delete":
					if err := f.SetDelete(fc, true); err != nil {
						t.Fatal(err)
					}
					f.Cleanup(fc, `\Docs\a.txt`, cleanupDelete)
				case "close":
					f.Close(fc)
				}
			}
			if got := fake.calls(); !slices.Equal(got, tt.want) {
				t.Errorf("calls %q, want %q", got, tt.want)
			}
		})
	}
}

// TestFailedSavesAreLogged checks what a save that fails at Cleanup or
// Close logs. The error can name a file in the cache folder, which only
// this machine's own log may show (ADR 0029). A full Volume and a
// Conflicted copy, which holds the changes, have been logged by the time
// Close hears of them.
func TestFailedSavesAreLogged(t *testing.T) {
	const path = "/home/someone/.cache/flarefs/work/snapshot-1"
	local := fmt.Errorf("creating a snapshot of Working copy 3: %w", &fs.PathError{Op: "open", Path: path, Err: syscall.EMFILE})
	tests := []struct {
		name                 string
		cleanupErr, flushErr error
		level                string // of the line that's logged; "" for none
	}{
		{"at Cleanup", local, nil, "level=WARN"},
		{"at Close", nil, local, "level=ERROR"},
		{"no space at Close", nil, fmt.Errorf("x: %w", vfs.ErrNoSpace), ""},
		{"a Conflicted copy at Close", nil, fmt.Errorf("x: %w", vfs.ErrChangedElsewhere), ""},
	}
	for _, tt := range tests {
		for _, pushed := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, pushed=%t", tt.name, pushed), func(t *testing.T) {
				var log bytes.Buffer
				var handler slog.Handler = slog.NewTextHandler(&log, nil)
				if pushed {
					handler = logattr.Redacting(handler)
				}
				fake := newFakeFS()
				f := NewFS(t.Context(), fake, slog.New(handler), nil)
				fc, h := openA(t, f, fake)
				h.cleanupErr, h.flushErr = tt.cleanupErr, tt.flushErr
				f.Cleanup(fc, `\Docs\a.txt`, 0)
				if _, _, err := f.Write(fc, []byte("ab"), 0, false, true); err != nil {
					t.Fatal(err)
				}
				f.Close(fc)
				got := log.String()
				if tt.level == "" {
					if got != "" {
						t.Errorf("logged %s, want nothing", got)
					}
					return
				}
				if !strings.Contains(got, tt.level) {
					t.Errorf("logged %q, want a line at %s", got, tt.level)
				}
				if shown := strings.Contains(got, path); shown == pushed {
					t.Errorf("the log shows the path: %t, want %t; the log: %s", shown, !pushed, got)
				}
			})
		}
	}
}
