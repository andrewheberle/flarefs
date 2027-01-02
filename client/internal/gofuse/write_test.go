//go:build linux

package gofuse

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"syscall"
	"testing"
	"time"

	"github.com/andrewheberle/flarefs/client/internal/vfs"
	"github.com/hanwen/go-fuse/v2/fuse"
)

func TestWrites(t *testing.T) {
	f := newFakeFS()
	dir, _ := mount(t, f, time.Minute)
	p := func(name string) string { return filepath.Join(dir, name) }

	tests := []struct {
		name    string
		do      func() error
		wantErr error
		wantLog []string
		want    string // Report.docx's content afterwards, if set
	}{
		{"write and close commits", func() error {
			return os.WriteFile(p("new.txt"), []byte("hello"), 0o644)
		}, nil, []string{
			"create 1/new.txt exclusive=false read=false attributes=0",
			`commit 101 "hello"`,
		}, ""},
		{"open and close without writing commits nothing", func() error {
			fh, err := os.OpenFile(p("new.txt"), os.O_WRONLY, 0)
			if err != nil {
				return err
			}
			return fh.Close()
		}, nil, []string{"open-write 101 read=false"}, ""},
		{"each close commits, and fsync too", func() error {
			fh, err := os.OpenFile(p("new.txt"), os.O_RDWR, 0)
			if err != nil {
				return err
			}
			if _, err := fh.WriteAt([]byte("J"), 0); err != nil {
				return err
			}
			if err := fh.Sync(); err != nil {
				return err
			}
			if _, err := fh.WriteAt([]byte("!"), 5); err != nil {
				return err
			}
			return fh.Close()
		}, nil, []string{"open-write 101 read=true", `commit 101 "Jello"`, `commit 101 "Jello!"`}, ""},
		{"O_TRUNC truncates through the open file", func() error {
			fh, err := os.OpenFile(p("new.txt"), os.O_WRONLY|os.O_TRUNC, 0)
			if err != nil {
				return err
			}
			if _, err := fh.Write([]byte("bye")); err != nil {
				return err
			}
			return fh.Close()
		}, nil, []string{"open-write 101 read=false", "truncate 101 0", `commit 101 "bye"`}, ""},
		{"truncate by path", func() error { return os.Truncate(p("new.txt"), 1) }, nil, []string{"truncate 101 1"}, ""},
		{"append writes after the end, and commits", func() error {
			fh, err := os.OpenFile(p("new.txt"), os.O_WRONLY|os.O_APPEND, 0)
			if err != nil {
				return err
			}
			if _, err := fh.Write([]byte("ye")); err != nil {
				return err
			}
			return fh.Close()
		}, nil, []string{"open-write 101 read=false", `commit 101 "bye"`}, ""},
		{"writing a file open for reading", func() error {
			fh, err := os.Open(p("new.txt"))
			if err != nil {
				return err
			}
			defer func() { _ = fh.Close() }()
			_, err = fh.Write([]byte("x"))
			return err
		}, syscall.EBADF, nil, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f.takeLog()
			err := tt.do()
			if tt.wantErr == nil && err != nil || tt.wantErr != nil && !errors.Is(err, tt.wantErr) {
				t.Fatalf("err = %v, want %v", err, tt.wantErr)
			}
			waitClosed(t, f)
			if got := f.takeLog(); !slices.Equal(got, tt.wantLog) {
				t.Errorf("calls %q, want %q", got, tt.wantLog)
			}
		})
	}
	t.Run("reads back", func(t *testing.T) {
		got, err := os.ReadFile(p("new.txt"))
		if err != nil || string(got) != "bye" {
			t.Errorf("read %q, %v", got, err)
		}
	})
}

// contextFile keeps the context of the last write.
type contextFile struct {
	vfs.File
	ctx context.Context
}

func (f *contextFile) WriteAt(ctx context.Context, p []byte, _ int64) (int, error) {
	f.ctx = ctx
	return len(p), nil
}

// TestWriteFromAMapping checks that the file is told which writes are the
// kernel's, of what a program wrote through a mapping.
func TestWriteFromAMapping(t *testing.T) {
	r := &rawFS{RawFileSystem: fuse.NewDefaultRawFileSystem(), fsys: newFakeFS(), opts: Options{Logger: slog.New(slog.DiscardHandler)}, files: map[uint64]*openFile{}}
	f := &contextFile{}
	fh := r.addFile(&openFile{File: f})
	for flags, want := range map[uint32]bool{0: false, fuse.WRITE_CACHE: true} {
		if _, st := r.Write(nil, &fuse.WriteIn{InHeader: fuse.InHeader{NodeId: 3}, Fh: fh, WriteFlags: flags}, []byte("X")); st != fuse.OK {
			t.Fatalf("Write = %v", st)
		}
		if got := vfs.Mapped(f.ctx); got != want {
			t.Errorf("with the flags %d, Mapped = %t, want %t", flags, got, want)
		}
	}
}
