//go:build linux

package gofuse

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/andrewheberle/flarefs/client/internal/vfs"
	"github.com/hanwen/go-fuse/v2/fuse"
)

// flushCountingFile counts its flushes, each of which returns the next of
// errs, or nil once they've run out.
type flushCountingFile struct {
	vfs.File
	errs    []error
	flushes int
}

func (f *flushCountingFile) Flush(ctx context.Context) error {
	f.flushes++
	if len(f.errs) >= f.flushes && f.errs[f.flushes-1] != nil {
		return f.errs[f.flushes-1]
	}
	return f.File.Flush(ctx)
}

// TestReleaseCommitsWritesAfterTheLastFlush sends the requests the kernel
// does for a file that's mapped, closed and written through the mapping:
// the writes come between the Flush its close sends and the Release its
// unmapping does, and only the Release can commit them (#585). An open
// with nothing written since its last flush isn't flushed again, so a
// failed close isn't tried again behind the application's back.
func TestReleaseCommitsWritesAfterTheLastFlush(t *testing.T) {
	broken := errors.New("broken")
	tests := []struct {
		name     string
		requests string
		errs     []error
		flushes  int
		content  string
		wantErr  error // what Release is observed as
		logged   bool  // whether Release logs an error
	}{
		{"nothing written", "flush release", nil, 1, "original", nil, false},
		{"written, then closed", "write flush release", nil, 1, "Xriginal", nil, false},
		{"written after the close", "flush write release", nil, 2, "Xriginal", nil, false},
		{"written before and after the close", "write flush write release", nil, 2, "Xriginal", nil, false},
		{"synced after the close", "flush write fsync release", nil, 2, "Xriginal", nil, false},
		{"written again after the sync", "flush write fsync write release", nil, 3, "Xriginal", nil, false},
		{"the close failed", "write flush release", []error{broken}, 1, "original", nil, false},
		{"the commit at Release fails", "flush write release", []error{nil, broken}, 2, "original", broken, true},
		// The commit has logged these itself, and a Conflicted copy holds
		// the changes.
		{"no space at Release", "flush write release", []error{nil, fmt.Errorf("x: %w", vfs.ErrNoSpace)}, 2, "original", vfs.ErrNoSpace, false},
		{"a Conflicted copy at Release", "flush write release", []error{nil, fmt.Errorf("x: %w", vfs.ErrChangedElsewhere)}, 2, "original", vfs.ErrChangedElsewhere, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fsys := newFakeFS()
			fsys.setContent(3, []byte("original"))
			obs := &recordingObserver{}
			var log bytes.Buffer
			r := &rawFS{
				RawFileSystem: fuse.NewDefaultRawFileSystem(),
				fsys:          fsys,
				opts:          Options{Timeout: time.Second, Logger: slog.New(slog.NewTextHandler(&log, nil)), Observer: obs},
				dirs:          map[uint64]*dir{},
				files:         map[uint64]*openFile{},
			}
			f := &flushCountingFile{File: fsys.newFile(3, true), errs: tt.errs}
			fh := r.addFile(f)
			in := fuse.InHeader{NodeId: 3}
			for _, req := range strings.Fields(tt.requests) {
				switch req {
				case "write":
					if n, st := r.Write(nil, &fuse.WriteIn{InHeader: in, Fh: fh}, []byte("X")); n != 1 || st != fuse.OK {
						t.Fatalf("Write = %d, %v", n, st)
					}
				case "flush":
					r.Flush(nil, &fuse.FlushIn{InHeader: in, Fh: fh})
				case "fsync":
					r.Fsync(nil, &fuse.FsyncIn{InHeader: in, Fh: fh})
				case "release":
					r.Release(nil, &fuse.ReleaseIn{InHeader: in, Fh: fh})
				}
			}
			if f.flushes != tt.flushes {
				t.Errorf("flushed %d times, want %d", f.flushes, tt.flushes)
			}
			if got := string(fsys.contents[3]); got != tt.content {
				t.Errorf("content = %q, want %q", got, tt.content)
			}
			if _, open := fsys.openCount(); open != 0 {
				t.Errorf("%d files open after Release, want 0", open)
			}
			if got := obs.ops[len(obs.ops)-1]; got.op != "release" || !errors.Is(got.err, tt.wantErr) {
				t.Errorf("Release observed as %s with %v, want %v", got.op, got.err, tt.wantErr)
			}
			if got := strings.Contains(log.String(), "level=ERROR"); got != tt.logged {
				t.Errorf("logged an error: %t, want %t; the log: %s", got, tt.logged, &log)
			}
		})
	}
}
