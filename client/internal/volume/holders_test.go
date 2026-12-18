package volume

import (
	"context"
	"log/slog"
	"strings"
	"testing"
	"time"

	flarefsv1 "github.com/andrewheberle/flarefs/client/internal/gen/flarefs/v1"
	"github.com/andrewheberle/flarefs/client/internal/vfs"
)

// refusedOpens are opens for writing of the file a, as each platform makes
// them.
var refusedOpens = []struct {
	name string
	open func(ctx context.Context, fsys *FS) error
}{
	{"Linux", func(ctx context.Context, fsys *FS) error {
		_, err := fsys.OpenWrite(ctx, 3, true)
		return err
	}},
	{"Windows", func(ctx context.Context, fsys *FS) error {
		_, _, err := fsys.Open(ctx, vfs.OpenRequest{Path: aPath, Disposition: vfs.DispositionOpen,
			Access: vfs.Access{Read: true, Write: true}, Share: vfs.ShareAll})
		return err
	}},
}

// TestRefusedWriterLogsTheHolder checks that an open for writing refused
// with a Sharing violation logs who has the file open for writing, for a
// Linux and a Windows open, at most once a minute per file (ADR 0043),
// with no lookup at all for one refused again within the minute.
func TestRefusedWriterLogsTheHolder(t *testing.T) {
	for _, tt := range refusedOpens {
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

			if err := tt.open(t.Context(), fsys); code(err) != flarefsv1.Code_CODE_SHARING_VIOLATION {
				t.Fatalf("open = %v, want a Sharing violation", err)
			}
			waitFor(t, func() bool {
				out := logged.String()
				return strings.Contains(out, "principal=writer@example.com machine=WRITER open_for=writing") &&
					strings.Contains(out, "principal=reader@example.com machine=READER open_for=reading")
			}, "each holder to be logged, with its access")
			readDirs := countOf(s.callKinds(), "read_dir")
			_ = tt.open(t.Context(), fsys)
			if n := lists(); n != 1 {
				t.Errorf("%d ListHolders within the minute, want 1", n)
			}
			if n := countOf(s.callKinds(), "read_dir") - readDirs; n != 0 {
				t.Errorf("%d folder listings for the open refused again within the minute, want none", n)
			}
			now = now.Add(holdersEvery)
			_ = tt.open(t.Context(), fsys)
			waitFor(t, func() bool { return lists() == 2 }, "a second ListHolders a minute later")
		})
	}
}

// TestRefusedWriterDoesNotWaitForTheHolders checks that a refused open
// returns while the lookup of who has the file open is still waiting for
// its reply, and that they're logged once it comes, though the open's
// context has been cancelled (#472).
func TestRefusedWriterDoesNotWaitForTheHolders(t *testing.T) {
	for _, tt := range refusedOpens {
		t.Run(tt.name, func(t *testing.T) {
			s := newServer()
			var logged logBuffer
			fsys := newWriteFS(t, s, t.TempDir(), func(o *Options) { o.Logger = slog.New(slog.NewTextHandler(&logged, nil)) })
			s.setOnOpen(func(*flarefsv1.Open) error { return refusal(flarefsv1.Code_CODE_SHARING_VIOLATION) })
			asked, reply := make(chan struct{}), make(chan struct{})
			s.mu.Lock()
			s.holders = map[uint64][]*flarefsv1.Holder{3: {
				{Principal: "writer@example.com", Machine: "WRITER", Access: &flarefsv1.Access{Write: true}},
			}}
			s.onListHolders = func(ctx context.Context) error {
				close(asked)
				<-reply
				return ctx.Err()
			}
			s.mu.Unlock()

			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			opened := make(chan error, 1)
			go func() { opened <- tt.open(ctx, fsys) }()
			select {
			case err := <-opened:
				if code(err) != flarefsv1.Code_CODE_SHARING_VIOLATION {
					t.Errorf("open = %v, want a Sharing violation", err)
				}
			case <-time.After(5 * time.Second):
				t.Error("the refused open waited for who has the file open")
			}
			cancel()
			select {
			case <-asked:
			case <-time.After(5 * time.Second):
				t.Error("nothing asked who has the file open")
			}
			close(reply)
			waitFor(t, func() bool { return strings.Contains(logged.String(), "machine=WRITER") }, "the holder to be logged")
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
