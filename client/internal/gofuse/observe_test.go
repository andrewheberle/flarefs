//go:build linux

package gofuse

import (
	"context"
	"errors"
	"io/fs"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/andrewheberle/flarefs/client/internal/vfs"
	"github.com/hanwen/go-fuse/v2/fuse"
)

// observed is one request an Observer was told of.
type observed struct {
	op  string
	err error
}

// recordingObserver records the requests it's told of.
type recordingObserver struct {
	mu  sync.Mutex
	ops []observed
}

func (o *recordingObserver) ObserveOp(_ context.Context, op string, d time.Duration, err error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if d < 0 {
		err = errors.New("negative duration")
	}
	o.ops = append(o.ops, observed{op, err})
}

func TestRequestsAreObserved(t *testing.T) {
	obs := &recordingObserver{}
	r := &rawFS{
		RawFileSystem: fuse.NewDefaultRawFileSystem(),
		fsys:          newFakeFS(),
		opts:          Options{Timeout: time.Second, Logger: slog.New(slog.DiscardHandler), Observer: obs},
		dirs:          map[uint64][]vfs.Entry{},
		files:         map[uint64]vfs.File{},
	}
	var out fuse.EntryOut
	r.Lookup(nil, &fuse.InHeader{NodeId: 1}, "Report.docx", &out)
	// Answered OK, with a negative entry, but observed as not found.
	if st := r.Lookup(nil, &fuse.InHeader{NodeId: 1}, "missing.txt", &out); st != fuse.OK {
		t.Fatalf("Lookup of a missing name = %v, want OK with a negative entry", st)
	}
	r.Release(nil, &fuse.ReleaseIn{Fh: 99})

	want := []struct {
		op      string
		wantErr error
	}{
		{"lookup", nil},
		{"lookup", fs.ErrNotExist},
		{"release", nil},
	}
	obs.mu.Lock()
	defer obs.mu.Unlock()
	if len(obs.ops) != len(want) {
		t.Fatalf("observed %+v, want %d requests", obs.ops, len(want))
	}
	for i, w := range want {
		got := obs.ops[i]
		if got.op != w.op || (w.wantErr == nil) != (got.err == nil) || (w.wantErr != nil && !errors.Is(got.err, w.wantErr)) {
			t.Errorf("request %d observed as %s with %v, want %s with %v", i, got.op, got.err, w.op, w.wantErr)
		}
	}
}
