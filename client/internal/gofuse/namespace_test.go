//go:build linux

package gofuse

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"syscall"
	"testing"
	"time"

	flarefsv1 "github.com/andrewheberle/flarefs/client/internal/gen/flarefs/v1"
	"github.com/andrewheberle/flarefs/client/internal/session"
	"github.com/andrewheberle/flarefs/client/internal/vfs"
	"golang.org/x/sys/unix"
)

func refuse(code flarefsv1.Code) error { return &session.RefusalError{Code: code} }

// find returns the entry named name in parent. f.mu is held.
func (f *fakeFS) find(parent uint64, name string) (vfs.Entry, bool) {
	for _, e := range f.entries {
		if e.Parent == parent && e.ID != vfs.RootID && e.Name == name {
			return e, true
		}
	}
	return vfs.Entry{}, false
}

func (f *fakeFS) logf(format string, args ...any) {
	f.log = append(f.log, fmt.Sprintf(format, args...))
}

func (f *fakeFS) OpenWrite(_ context.Context, id uint64, read bool) (vfs.File, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.entries[id]; !ok {
		return nil, fs.ErrNotExist
	}
	f.logf("open-write %d read=%v", id, read)
	return f.newFile(id, true), nil
}

func (f *fakeFS) Create(_ context.Context, parent uint64, name string, opts vfs.CreateOptions) (vfs.Entry, vfs.File, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.logf("create %d/%s exclusive=%v read=%v attributes=%d", parent, name, opts.Exclusive, opts.Read, opts.Attributes)
	e, ok := f.find(parent, name)
	switch {
	case ok && opts.Exclusive:
		return vfs.Entry{}, nil, refuse(flarefsv1.Code_CODE_EXISTS)
	case ok && e.Folder:
		return vfs.Entry{}, nil, refuse(flarefsv1.Code_CODE_IS_A_FOLDER)
	case !ok:
		f.nextID++
		e = vfs.Entry{ID: f.nextID, Parent: parent, Name: name, Attributes: opts.Attributes, Written: time.Now(), Changed: time.Now()}
		f.entries[e.ID] = e
	}
	return e, f.newFile(e.ID, true), nil
}

func (f *fakeFS) Mkdir(_ context.Context, parent uint64, name string) (vfs.Entry, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.logf("mkdir %d/%s", parent, name)
	if _, ok := f.find(parent, name); ok {
		return vfs.Entry{}, refuse(flarefsv1.Code_CODE_EXISTS)
	}
	f.nextID++
	e := vfs.Entry{ID: f.nextID, Parent: parent, Name: name, Folder: true, Written: time.Now(), Changed: time.Now()}
	f.entries[e.ID] = e
	return e, nil
}

func (f *fakeFS) Unlink(_ context.Context, parent uint64, name string, folder bool) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.logf("unlink %d/%s folder=%v", parent, name, folder)
	e, ok := f.find(parent, name)
	switch {
	case !ok:
		return refuse(flarefsv1.Code_CODE_NOT_FOUND)
	case e.Folder && !folder:
		return refuse(flarefsv1.Code_CODE_IS_A_FOLDER)
	case !e.Folder && folder:
		return refuse(flarefsv1.Code_CODE_NOT_A_FOLDER)
	}
	for _, c := range f.entries {
		if c.Parent == e.ID {
			return refuse(flarefsv1.Code_CODE_NOT_EMPTY)
		}
	}
	delete(f.entries, e.ID)
	return nil
}

func (f *fakeFS) Rename(_ context.Context, parent uint64, name string, newParent uint64, newName string) (vfs.Entry, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.logf("rename %d/%s %d/%s", parent, name, newParent, newName)
	e, ok := f.find(parent, name)
	if !ok {
		return vfs.Entry{}, refuse(flarefsv1.Code_CODE_NOT_FOUND)
	}
	if old, ok := f.find(newParent, newName); ok {
		delete(f.entries, old.ID)
	}
	e.Parent, e.Name = newParent, newName
	f.entries[e.ID] = e
	return e, nil
}

func (f *fakeFS) SetInfo(_ context.Context, id uint64, info vfs.Info) (vfs.Entry, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	e, ok := f.entries[id]
	if !ok {
		return vfs.Entry{}, fs.ErrNotExist
	}
	msg := fmt.Sprintf("setinfo %d", id)
	if info.Attributes != nil {
		e.Attributes = *info.Attributes
		msg += fmt.Sprintf(" attributes=%d", e.Attributes)
	}
	if info.Written != nil {
		e.Written = *info.Written
		msg += " written=" + e.Written.UTC().Format(time.RFC3339)
	}
	if info.Changed != nil {
		e.Changed = *info.Changed
	}
	f.entries[id] = e
	f.logf("%s", msg)
	return e, nil
}

// Truncate truncates through a file open for writing, as volume.FS does,
// or else at once.
func (f *fakeFS) Truncate(ctx context.Context, id uint64, size int64) error {
	f.mu.Lock()
	for _, w := range f.writers {
		if w.id == id {
			f.logf("truncate %d %d", id, size)
			f.mu.Unlock()
			return w.Truncate(ctx, size)
		}
	}
	defer f.mu.Unlock()
	b := f.contents[id]
	b = append(b, make([]byte, max(0, int(size)-len(b)))...)[:size]
	f.contents[id] = b
	e := f.entries[id]
	e.Size = uint64(size)
	f.entries[id] = e
	f.logf("truncate %d %d", id, size)
	return nil
}

// takeLog returns the changes logged since it was last called.
func (f *fakeFS) takeLog() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	l := f.log
	f.log = nil
	return l
}

func TestNamespace(t *testing.T) {
	f := newFakeFS()
	dir, _ := mount(t, f, time.Minute)
	p := func(parts ...string) string { return filepath.Join(append([]string{dir}, parts...)...) }
	when := time.Date(2025, 6, 1, 12, 0, 0, 0, time.UTC)

	tests := []struct {
		name    string
		do      func() error
		wantErr error
		wantLog []string
	}{
		{"mkdir", func() error { return os.Mkdir(p("New"), 0o755) }, nil, []string{"mkdir 1/New"}},
		{"mkdir over a file", func() error { return os.Mkdir(p("Report.docx"), 0o755) }, syscall.EEXIST, nil},
		{"create", func() error {
			fh, err := os.OpenFile(p("New", "a.txt"), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
			if err == nil {
				err = fh.Close()
			}
			return err
		}, nil, []string{"create 101/a.txt exclusive=true read=false attributes=0"}},
		{"create read-only", func() error {
			fh, err := os.OpenFile(p("New", "ro.txt"), os.O_RDWR|os.O_CREATE, 0o444)
			if err == nil {
				err = fh.Close()
			}
			return err
		}, nil, []string{"create 101/ro.txt exclusive=false read=true attributes=1"}},
		{"open for writing", func() error {
			fh, err := os.OpenFile(p("Report.docx"), os.O_WRONLY, 0)
			if err == nil {
				err = fh.Close()
			}
			return err
		}, nil, []string{"open-write 3 read=false"}},
		{"open for reading and writing", func() error {
			fh, err := os.OpenFile(p("Report.docx"), os.O_RDWR, 0)
			if err == nil {
				err = fh.Close()
			}
			return err
		}, nil, []string{"open-write 3 read=true"}},
		{"open for reading makes no call", func() error {
			_, err := os.ReadFile(p("Report.docx"))
			return err
		}, nil, nil},
		{"touch sets the written time", func() error { return os.Chtimes(p("New", "a.txt"), when, when) }, nil,
			[]string{"setinfo 102 written=2025-06-01T12:00:00Z"}},
		{"chmod -w sets read-only", func() error { return os.Chmod(p("New", "a.txt"), 0o444) }, nil,
			[]string{"setinfo 102 attributes=1"}},
		{"a read-only file can't be opened for writing", func() error {
			_, err := os.OpenFile(p("New", "a.txt"), os.O_WRONLY, 0)
			return err
		}, syscall.EACCES, nil},
		{"chmod that keeps the write bit makes no call", func() error { return os.Chmod(p("Report.docx"), 0o600) }, nil, nil},
		{"chmod +w clears read-only", func() error { return os.Chmod(p("New", "a.txt"), 0o644) }, nil,
			[]string{"setinfo 102 attributes=0"}},
		{"chmod on a folder is ignored", func() error { return os.Chmod(p("New"), 0o555) }, nil, nil},
		{"chown to self", func() error { return os.Chown(p("Report.docx"), os.Getuid(), os.Getgid()) }, nil, nil},
		{"chown to another user", func() error { return os.Chown(p("Report.docx"), os.Getuid()+1, -1) }, syscall.EPERM, nil},
		{"rename", func() error { return os.Rename(p("New", "a.txt"), p("b.txt")) }, nil, []string{"rename 101/a.txt 1/b.txt"}},
		{"rename onto a file", func() error { return os.Rename(p("b.txt"), p("Report.docx")) }, nil, []string{"rename 1/b.txt 1/Report.docx"}},
		{"rename with flags", func() error {
			return unix.Renameat2(unix.AT_FDCWD, p("Report.docx"), unix.AT_FDCWD, p("c.txt"), unix.RENAME_NOREPLACE)
		}, syscall.EINVAL, nil},
		{"rmdir a folder with files", func() error { return syscall.Rmdir(p("New")) }, syscall.ENOTEMPTY, []string{"unlink 1/New folder=true"}},
		{"rm", func() error { return os.Remove(p("New", "ro.txt")) }, nil, []string{"unlink 101/ro.txt folder=false"}},
		{"rmdir", func() error { return syscall.Rmdir(p("New")) }, nil, []string{"unlink 1/New folder=true"}},
		{"symlink", func() error { return os.Symlink("Report.docx", p("link")) }, syscall.EPERM, nil},
		{"hard link", func() error { return os.Link(p("Report.docx"), p("link")) }, syscall.EPERM, nil},
		{"fifo", func() error { return unix.Mkfifo(p("fifo"), 0o644) }, syscall.EPERM, nil},
		{"extended attribute", func() error { return unix.Setxattr(p("Report.docx"), "user.x", []byte("1"), 0) }, syscall.ENOTSUP, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f.takeLog()
			err := tt.do()
			if tt.wantErr == nil && err != nil || tt.wantErr != nil && !errors.Is(err, tt.wantErr) {
				t.Fatalf("err = %v, want %v", err, tt.wantErr)
			}
			// The kernel releases a file after close returns.
			waitClosed(t, f)
			if got := f.takeLog(); !slices.Equal(got, tt.wantLog) {
				t.Errorf("calls %q, want %q", got, tt.wantLog)
			}
		})
	}

	t.Run("the result", func(t *testing.T) {
		entries, err := os.ReadDir(dir)
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, e := range entries {
			got = append(got, e.Name())
		}
		if want := []string{"Docs", "Report.docx"}; !slices.Equal(got, want) {
			t.Errorf("root lists %v, want %v", got, want)
		}
		fi, err := os.Stat(p("Report.docx"))
		if err != nil || fi.Mode() != 0o644 || fi.Size() != 0 || !fi.ModTime().Equal(when) {
			t.Errorf("Report.docx is now %v, %v: want what was b.txt, written %v", fi, err, when)
		}
	})
}

func waitClosed(t *testing.T, f *fakeFS) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		if _, open := f.openCount(); open == 0 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("a file is still open")
		}
	}
}
