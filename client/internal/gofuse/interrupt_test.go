//go:build linux

package gofuse

import (
	"context"
	"log/slog"
	"testing"
	"time"

	"github.com/andrewheberle/flarefs/client/internal/vfs"
	"github.com/hanwen/go-fuse/v2/fuse"
)

// cancelCheckingFS fails a Lookup or Mkdir whose context is done, as the
// Session does before it sends a call.
type cancelCheckingFS struct{ *fakeFS }

func (f cancelCheckingFS) Lookup(ctx context.Context, parent uint64, name string) (vfs.Entry, error) {
	if err := ctx.Err(); err != nil {
		return vfs.Entry{}, err
	}
	return f.fakeFS.Lookup(ctx, parent, name)
}

func (f cancelCheckingFS) Mkdir(ctx context.Context, parent uint64, name string) (vfs.Entry, error) {
	if err := ctx.Err(); err != nil {
		return vfs.Entry{}, err
	}
	return f.fakeFS.Mkdir(ctx, parent, name)
}

// TestInterruptsAreIgnored sends requests the kernel has interrupted, as
// it does when the calling thread takes a signal: Go's runtime signals its
// own threads to preempt goroutines. They're answered as if they weren't,
// so the caller has nothing to retry, which would repeat the request and
// its server calls.
func TestInterruptsAreIgnored(t *testing.T) {
	r := &rawFS{
		RawFileSystem: fuse.NewDefaultRawFileSystem(),
		fsys:          cancelCheckingFS{newFakeFS()},
		opts:          Options{Timeout: time.Second, Logger: slog.New(slog.DiscardHandler)},
		dirs:          map[uint64][]vfs.Entry{},
		files:         map[uint64]vfs.File{},
	}
	interrupted := make(chan struct{})
	close(interrupted)
	var out fuse.EntryOut
	if st := r.Lookup(interrupted, &fuse.InHeader{NodeId: 1}, "Report.docx", &out); st != fuse.OK || out.NodeId != 3 {
		t.Errorf("an interrupted Lookup = %v, node %d; want OK, node 3", st, out.NodeId)
	}
	out = fuse.EntryOut{}
	if st := r.Mkdir(interrupted, &fuse.MkdirIn{InHeader: fuse.InHeader{NodeId: 1}}, "New", &out); st != fuse.OK || out.NodeId == 0 {
		t.Errorf("an interrupted Mkdir = %v, node %d; want OK and a new folder", st, out.NodeId)
	}
}
