package volume

import (
	"log/slog"
	"strings"
	"testing"
	"time"

	flarefsv1 "github.com/andrewheberle/flarefs/client/internal/gen/flarefs/v1"
	"github.com/andrewheberle/flarefs/client/internal/vfs"
)

// TestRefusedWriterLogsTheHolder checks that an open for writing refused
// with a Sharing violation logs who has the file open for writing, for a
// Linux and a Windows open, at most once a minute per file (ADR 0043),
// with no lookup at all for one refused again within the minute.
func TestRefusedWriterLogsTheHolder(t *testing.T) {
	tests := []struct {
		name string
		open func(t *testing.T, fsys *FS) error
	}{
		{"Linux", func(t *testing.T, fsys *FS) error {
			_, err := fsys.OpenWrite(t.Context(), 3, true)
			return err
		}},
		{"Windows", func(t *testing.T, fsys *FS) error {
			_, _, err := fsys.Open(t.Context(), vfs.OpenRequest{Path: aPath, Disposition: vfs.DispositionOpen,
				Access: vfs.Access{Read: true, Write: true}, Share: vfs.ShareAll})
			return err
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := newServer()
			var logged logBuffer
			now := testTime
			fsys := newWriteFS(t, s, t.TempDir(), func(o *Options) {
				o.Logger = slog.New(slog.NewTextHandler(&logged, nil))
				o.Now = func() time.Time { return now }
			})
			s.mu.Lock()
			s.holders = map[uint64][]*flarefsv1.Holder{3: {
				{Principal: "reader@example.com", Machine: "READER", Access: &flarefsv1.Access{Read: true}},
				{Principal: "writer@example.com", Machine: "WRITER", Access: &flarefsv1.Access{Read: true, Write: true}},
			}}
			s.mu.Unlock()
			s.setOnOpen(func(*flarefsv1.Open) error { return refusal(flarefsv1.Code_CODE_SHARING_VIOLATION) })
			lists := func() int {
				n := 0
				for _, k := range s.callKinds() {
					if k == "list_holders" {
						n++
					}
				}
				return n
			}

			if err := tt.open(t, fsys); code(err) != flarefsv1.Code_CODE_SHARING_VIOLATION {
				t.Fatalf("open = %v, want a Sharing violation", err)
			}
			out := logged.String()
			if !strings.Contains(out, "principal=writer@example.com machine=WRITER open_for=writing") ||
				!strings.Contains(out, "principal=reader@example.com machine=READER open_for=reading") {
				t.Errorf("logged %q: want each holder named, with its access", out)
			}
			readDirs := countOf(s.callKinds(), "read_dir")
			_ = tt.open(t, fsys)
			if n := lists(); n != 1 {
				t.Errorf("%d ListHolders within the minute, want 1", n)
			}
			if n := countOf(s.callKinds(), "read_dir") - readDirs; n != 0 {
				t.Errorf("%d folder listings for the open refused again within the minute, want none", n)
			}
			now = now.Add(holdersEvery)
			_ = tt.open(t, fsys)
			if n := lists(); n != 2 {
				t.Errorf("%d ListHolders a minute later, want 2", n)
			}
		})
	}
}

// TestRefusedReaderLogsNothing checks that an open only for reading that's
// refused doesn't look up the holders.
func TestRefusedReaderLogsNothing(t *testing.T) {
	s := newServer()
	fsys := newWriteFS(t, s, t.TempDir())
	s.setOnOpen(func(*flarefsv1.Open) error { return refusal(flarefsv1.Code_CODE_SHARING_VIOLATION) })
	_, _, err := fsys.Open(t.Context(), vfs.OpenRequest{Path: aPath, Disposition: vfs.DispositionOpen,
		Access: vfs.Access{Read: true}, Share: shareRead})
	if code(err) != flarefsv1.Code_CODE_SHARING_VIOLATION {
		t.Fatalf("open = %v, want a Sharing violation", err)
	}
	for _, k := range s.callKinds() {
		if k == "list_holders" {
			t.Error("looked up the holders")
		}
	}
}
