package winfsp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/andrewheberle/flarefs/client/internal/fserr"
	flarefsv1 "github.com/andrewheberle/flarefs/client/internal/gen/flarefs/v1"
	"github.com/andrewheberle/flarefs/client/internal/session"
	"github.com/andrewheberle/flarefs/client/internal/tracing"
	"github.com/andrewheberle/flarefs/client/internal/vfs"
)

// Windows values the tests use.
const (
	fileOpen            = 1
	fileCreate          = 2
	fileOpenIf          = 3
	fileReadAttributes  = 0x80
	synchronize         = 0x00100000
	attributeReadOnly   = 0x1
	attributeArchive    = 0x20
	statusSharingFailed = 0xC0000043
)

var when = time.Date(2026, 12, 4, 9, 30, 0, 0, time.UTC)

// fakeFS is a vfs.Classic holding a root, a folder Docs (2), and a file
// a.txt (3) in it. It logs what it's asked, in order, with its Handles'
// calls.
type fakeFS struct {
	vfs.Classic // the rest are unused: calling one panics

	mu      sync.Mutex
	entries map[uint64]vfs.Entry
	log     []string
	opens   []vfs.OpenRequest
	openErr error
	infos   []vfs.Info
	handles []*fakeHandle
	// unplaced are IDs Path fails to place.
	unplaced []uint64
	// version, if set, is the version new opens are on (vfs.Versioned).
	version any
}

func newFakeFS() *fakeFS {
	return &fakeFS{entries: map[uint64]vfs.Entry{
		1: {ID: 1, Folder: true},
		2: {ID: 2, Parent: 1, Name: "Docs", Folder: true, Written: when},
		3: {ID: 3, Parent: 2, Name: "a.txt", Size: 10, Attributes: attributeArchive, Created: when, Written: when, Changed: when},
	}}
}

func (f *fakeFS) record(s string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.log = append(f.log, s)
}

func (f *fakeFS) calls() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.log)
}

func (f *fakeFS) find(path []string) (vfs.Entry, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	cur := f.entries[1]
	for _, name := range path {
		found := false
		for _, e := range f.entries {
			if e.Parent == cur.ID && e.ID != 1 && strings.EqualFold(e.Name, name) {
				cur, found = e, true
				break
			}
		}
		if !found {
			return vfs.Entry{}, fmt.Errorf("%q: %w", name, fs.ErrNotExist)
		}
	}
	return cur, nil
}

// Path implements pathFinder.
func (f *fakeFS) Path(_ context.Context, id uint64) ([]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if slices.Contains(f.unplaced, id) {
		return nil, fs.ErrNotExist
	}
	var path []string
	for cur := id; cur != 1; {
		e, ok := f.entries[cur]
		if !ok {
			return nil, fs.ErrNotExist
		}
		path = append([]string{e.Name}, path...)
		cur = e.Parent
	}
	return path, nil
}

func (f *fakeFS) Resolve(_ context.Context, path []string) (vfs.Entry, error) {
	return f.find(path)
}

func (f *fakeFS) Open(_ context.Context, req vfs.OpenRequest) (vfs.Entry, vfs.Handle, error) {
	f.mu.Lock()
	f.opens = append(f.opens, req)
	err := f.openErr
	f.mu.Unlock()
	if err != nil {
		return vfs.Entry{}, nil, err
	}
	e, err := f.find(req.Path)
	if errors.Is(err, fs.ErrNotExist) && req.Disposition == vfs.DispositionCreate {
		parent, perr := f.find(req.Path[:len(req.Path)-1])
		if perr != nil {
			return vfs.Entry{}, nil, perr
		}
		e = vfs.Entry{ID: 50, Parent: parent.ID, Name: req.Path[len(req.Path)-1], Folder: req.Want == vfs.WantFolder, Attributes: req.Attributes}
		f.mu.Lock()
		f.entries[50] = e
		f.mu.Unlock()
		err = nil
	}
	if err != nil {
		return vfs.Entry{}, nil, err
	}
	h := &fakeHandle{fs: f, id: e.ID}
	f.mu.Lock()
	f.handles = append(f.handles, h)
	version := f.version
	f.mu.Unlock()
	if version != nil {
		return e, &versionedHandle{fakeHandle: h, version: version}, nil
	}
	return e, h, nil
}

func (f *fakeFS) GetInfo(_ context.Context, id uint64) (vfs.Entry, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	e, ok := f.entries[id]
	if !ok {
		return vfs.Entry{}, fs.ErrNotExist
	}
	return e, nil
}

func (f *fakeFS) ReadDir(_ context.Context, id uint64) ([]vfs.Entry, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []vfs.Entry
	for _, e := range f.entries {
		if e.Parent == id && e.ID != 1 {
			out = append(out, e)
		}
	}
	slices.SortFunc(out, func(a, b vfs.Entry) int { return strings.Compare(a.Name, b.Name) })
	return out, nil
}

func (f *fakeFS) SetInfo(_ context.Context, id uint64, info vfs.Info) (vfs.Entry, error) {
	f.mu.Lock()
	f.infos = append(f.infos, info)
	f.mu.Unlock()
	f.record("set info")
	return f.GetInfo(context.Background(), id)
}

// fakeHandle logs its calls to its fakeFS, and fails as it's told to.
type fakeHandle struct {
	vfs.Handle

	fs *fakeFS
	id uint64
	// content is what reads return.
	content      string
	cleanupErr   error
	flushErr     error
	setDeleteErr error
}

// versionedHandle is a fakeHandle on a version of its file.
type versionedHandle struct {
	*fakeHandle
	version any
}

func (h *versionedHandle) Version() any             { return h.version }
func (h *versionedHandle) Superseded(uint64) bool   { return false }
func (h *versionedHandle) At(e vfs.Entry) vfs.Entry { return e }

func (h *fakeHandle) ReadAt(_ context.Context, p []byte, off int64) (int, error) {
	if off >= int64(len(h.content)) {
		return 0, io.EOF
	}
	n := copy(p, h.content[off:])
	if int(off)+n == len(h.content) {
		return n, io.EOF
	}
	return n, nil
}

func (h *fakeHandle) WriteAt(_ context.Context, p []byte, off int64) (int, error) {
	h.fs.record(fmt.Sprintf("write %q at %d", p, off))
	return len(p), nil
}

func (h *fakeHandle) Truncate(_ context.Context, size int64) error {
	h.fs.record(fmt.Sprintf("truncate %d", size))
	return nil
}

func (h *fakeHandle) Flush(context.Context) error {
	h.fs.record("flush")
	return h.flushErr
}

func (h *fakeHandle) Close() error {
	h.fs.record("close")
	return nil
}

func (h *fakeHandle) Cleanup(_ context.Context, del bool) error {
	h.fs.record(fmt.Sprintf("cleanup %t", del))
	return h.cleanupErr
}

func (h *fakeHandle) Keep() {}

func (h *fakeHandle) SetDelete(_ context.Context, pending bool) (vfs.Entry, error) {
	h.fs.record(fmt.Sprintf("set delete %t", pending))
	if h.setDeleteErr != nil {
		return vfs.Entry{}, h.setDeleteErr
	}
	h.fs.mu.Lock()
	if e, ok := h.fs.entries[h.id]; ok {
		e.DeletePending = pending
		h.fs.entries[h.id] = e
	}
	h.fs.mu.Unlock()
	return h.fs.GetInfo(context.Background(), h.id)
}

func (h *fakeHandle) Rename(_ context.Context, to []string, replace bool) (vfs.Entry, uint64, error) {
	h.fs.record(fmt.Sprintf("rename to %q %t", to, replace))
	e, err := h.fs.GetInfo(context.Background(), h.id)
	return e, 0, err
}

func (h *fakeHandle) Overwrite(_ context.Context, supersede bool, attributes uint32) (vfs.Entry, error) {
	h.fs.record(fmt.Sprintf("overwrite %t %#x", supersede, attributes))
	e, err := h.fs.GetInfo(context.Background(), h.id)
	e.Size, e.Attributes = 0, attributes
	return e, err
}

func newTestFS(t *testing.T) (*FS, *fakeFS) {
	t.Helper()
	fake := newFakeFS()
	return NewFS(t.Context(), fake, nil, nil), fake
}

// openA opens a.txt for reading and writing, and returns its file context
// and Handle.
func openA(t *testing.T, f *FS, fake *fakeFS) (uintptr, *fakeHandle) {
	t.Helper()
	fc, _, err := f.Open(`\Docs\a.txt`, fileOpen<<24, fileReadData|fileWriteData|accessDelete, fileShareRead)
	if err != nil {
		t.Fatal(err)
	}
	return fc, fake.handles[len(fake.handles)-1]
}

func TestOpenAsks(t *testing.T) {
	all := vfs.ShareAll
	tests := []struct {
		name                  string
		path                  string
		createOptions, access uint32
		share                 uint32
		want                  vfs.OpenRequest
	}{
		{"reads, sharing all", `\Docs\a.txt`, fileOpen << 24, fileReadData | synchronize, 7,
			vfs.OpenRequest{Path: []string{"Docs", "a.txt"}, Disposition: vfs.DispositionOpen, Access: vfs.Access{Read: true}, Share: all}},
		{"a folder", `\Docs`, fileOpen<<24 | fileDirectoryFile, fileReadData, fileShareRead | fileShareWrite,
			vfs.OpenRequest{Path: []string{"Docs"}, Disposition: vfs.DispositionOpen, Want: vfs.WantFolder, Access: vfs.Access{Read: true},
				Share: vfs.Access{Read: true, Write: true}}},
		{"the root", `\`, fileOpen<<24 | fileDirectoryFile, fileReadData, 7,
			vfs.OpenRequest{Disposition: vfs.DispositionOpen, Want: vfs.WantFolder, Access: vfs.Access{Read: true}, Share: all}},
		{"not a folder", `\Docs\a.txt`, fileOpen<<24 | fileNonDirectoryFile, fileExecute, 0,
			vfs.OpenRequest{Path: []string{"Docs", "a.txt"}, Disposition: vfs.DispositionOpen, Want: vfs.WantFile, Access: vfs.Access{Read: true}}},
		{"attributes only", `\Docs\a.txt`, fileOpen << 24, fileReadAttributes | synchronize, 0,
			vfs.OpenRequest{Path: []string{"Docs", "a.txt"}, Disposition: vfs.DispositionOpen}},
		{"appends and deletes", `\Docs\a.txt`, fileOpenIf << 24, fileAppendData | accessDelete, fileShareDelete,
			vfs.OpenRequest{Path: []string{"Docs", "a.txt"}, Disposition: vfs.DispositionOpen, Access: vfs.Access{Write: true, Delete: true},
				Share: vfs.Access{Delete: true}}},
		{"to overwrite", `\Docs\a.txt`, fileOverwrite << 24, fileReadData, 0,
			vfs.OpenRequest{Path: []string{"Docs", "a.txt"}, Disposition: vfs.DispositionOpen, Access: vfs.Access{Read: true, Write: true},
				Implied: vfs.Access{Write: true}}},
		{"to overwrite if it exists", `\Docs\a.txt`, fileOverwriteIf << 24, fileWriteData, 0,
			vfs.OpenRequest{Path: []string{"Docs", "a.txt"}, Disposition: vfs.DispositionOpen, Access: vfs.Access{Write: true}}},
		{"to supersede", `\Docs\a.txt`, fileSupersede << 24, fileWriteData, 0,
			vfs.OpenRequest{Path: []string{"Docs", "a.txt"}, Disposition: vfs.DispositionOpen, Access: vfs.Access{Write: true, Delete: true},
				Implied: vfs.Access{Delete: true}}},
		{"to supersede, granted delete", `\Docs\a.txt`, fileSupersede << 24, accessDelete, 0,
			vfs.OpenRequest{Path: []string{"Docs", "a.txt"}, Disposition: vfs.DispositionOpen, Access: vfs.Access{Delete: true}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f, fake := newTestFS(t)
			fc, info, err := f.Open(tt.path, tt.createOptions, tt.access, tt.share)
			if err != nil {
				t.Fatal(err)
			}
			if fc == 0 {
				t.Error("file context 0")
			}
			if got := fake.opens[0]; !equalRequests(got, tt.want) {
				t.Errorf("asked %+v, want %+v", got, tt.want)
			}
			if e, _ := fake.find(tt.want.Path); info.IndexNumber != e.ID {
				t.Errorf("info %+v: want the entry's", info)
			}
		})
	}
}

func equalRequests(a, b vfs.OpenRequest) bool {
	return slices.Equal(a.Path, b.Path) && a.Disposition == b.Disposition && a.Want == b.Want &&
		a.Access == b.Access && a.Implied == b.Implied && a.Share == b.Share && a.Attributes == b.Attributes
}

func TestCreateAsks(t *testing.T) {
	tests := []struct {
		name                         string
		createOptions, attributes    uint32
		want                         vfs.Want
		wantAttributes, wantInfoAttr uint32
	}{
		{"a file", fileCreate<<24 | fileNonDirectoryFile, attributeNormal, vfs.WantFile, 0, attributeNormal},
		{"a hidden file", fileOpenIf << 24, attributeHidden | attributeArchive, vfs.WantFile,
			attributeHidden | attributeArchive, attributeHidden | attributeArchive},
		{"a folder", fileCreate<<24 | fileDirectoryFile, attributeDirectory, vfs.WantFolder, 0, attributeDirectory},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f, fake := newTestFS(t)
			_, info, err := f.Create(`\Docs\new`, tt.createOptions, fileWriteData, tt.attributes, fileShareRead, 0)
			if err != nil {
				t.Fatal(err)
			}
			want := vfs.OpenRequest{Path: []string{"Docs", "new"}, Disposition: vfs.DispositionCreate, Want: tt.want,
				Access: vfs.Access{Write: true}, Share: vfs.Access{Read: true}, Attributes: tt.wantAttributes}
			if got := fake.opens[0]; !equalRequests(got, want) {
				t.Errorf("asked %+v, want %+v", got, want)
			}
			if info.Attributes != tt.wantInfoAttr {
				t.Errorf("attributes %#x, want %#x", info.Attributes, tt.wantInfoAttr)
			}
		})
	}
}

func TestStatus(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want uint32
	}{
		{"success", nil, fserr.StatusSuccess},
		{"the end of the file", io.EOF, statusEndOfFile},
		{"an unknown file context", errNoFile, fserr.StatusInvalidHandle},
		{"a Sharing violation", fmt.Errorf("x: %w", &session.RefusalError{Code: flarefsv1.Code_CODE_SHARING_VIOLATION}), statusSharingFailed},
		{"a folder on the path not found", fmt.Errorf("x: %w: %w", vfs.ErrPathNotFound, fs.ErrNotExist), fserr.StatusObjectPathNotFound},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Status(tt.err); got != tt.want {
				t.Errorf("Status(%v) = %#x, want %#x", tt.err, got, tt.want)
			}
		})
	}
}

func TestOpenRefused(t *testing.T) {
	f, fake := newTestFS(t)
	fake.openErr = &session.RefusalError{Code: flarefsv1.Code_CODE_SHARING_VIOLATION}
	_, _, err := f.Open(`\Docs\a.txt`, fileOpen<<24, fileWriteData, 0)
	if Status(err) != statusSharingFailed {
		t.Errorf("Status = %#x, want STATUS_SHARING_VIOLATION", Status(err))
	}
	if _, err := f.Read(1, make([]byte, 1), 0); Status(err) != fserr.StatusInvalidHandle {
		t.Errorf("reading a refused open = %v", err)
	}
}

func TestInfoOf(t *testing.T) {
	ft := filetime(when)
	tests := []struct {
		name string
		e    vfs.Entry
		want Info
	}{
		{"a file", vfs.Entry{ID: 3, Size: 5000, Attributes: attributeArchive, Created: when, Written: when, Changed: when},
			Info{Attributes: attributeArchive, AllocationSize: 8192, FileSize: 5000, CreationTime: ft, LastAccessTime: ft,
				LastWriteTime: ft, ChangeTime: ft, IndexNumber: 3}},
		{"a file with no attributes", vfs.Entry{ID: 3}, Info{Attributes: attributeNormal, IndexNumber: 3}},
		{"a folder", vfs.Entry{ID: 2, Folder: true, Size: 99, Attributes: attributeHidden},
			Info{Attributes: attributeDirectory | attributeHidden, IndexNumber: 2}},
		{"a dotfile", vfs.Entry{ID: 3, Name: ".env", Attributes: attributeArchive},
			Info{Attributes: attributeArchive | attributeHidden, IndexNumber: 3}},
		{"a dotfile with no attributes", vfs.Entry{ID: 3, Name: ".env"}, Info{Attributes: attributeHidden, IndexNumber: 3}},
		{"a dot folder", vfs.Entry{ID: 2, Name: ".git", Folder: true},
			Info{Attributes: attributeDirectory | attributeHidden, IndexNumber: 2}},
		{"a dot later in the name", vfs.Entry{ID: 3, Name: "a.env"}, Info{Attributes: attributeNormal, IndexNumber: 3}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := infoOf(tt.e); got != tt.want {
				t.Errorf("infoOf = %+v, want %+v", got, tt.want)
			}
		})
	}
	if back, ok := timeOf(ft); !ok || !back.Equal(when) {
		t.Errorf("timeOf(filetime(t)) = %v, %t", back, ok)
	}
	for _, unset := range []uint64{0, ^uint64(0), ^uint64(1)} {
		if _, ok := timeOf(unset); ok {
			t.Errorf("timeOf(%#x) is a time: want it left as it is", unset)
		}
	}
}

func TestSecurityByName(t *testing.T) {
	f, _ := newTestFS(t)
	tests := []struct {
		name  string
		attrs uint32
		err   uint32
	}{
		{`\`, attributeDirectory, 0},
		{`\Docs`, attributeDirectory, 0},
		{`\docs\A.TXT`, attributeArchive, 0},
		{`\Docs\Thumbs.db`, 0, fserr.StatusObjectNameNotFound},
	}
	for _, tt := range tests {
		attrs, err := f.SecurityByName(tt.name)
		if attrs != tt.attrs || Status(err) != tt.err {
			t.Errorf("SecurityByName(%s) = %#x, %#x; want %#x, %#x", tt.name, attrs, Status(err), tt.attrs, tt.err)
		}
	}
}

func TestCleanupAndClose(t *testing.T) {
	tests := []struct {
		name       string
		flags      uint32
		setWritten bool
		cleanupErr error
		want       []string
	}{
		{"saves", 0, false, nil, []string{"cleanup false", "close"}},
		{"deletes", cleanupDelete, false, nil, []string{"set delete true", "cleanup true", "close"}},
		// The file system holds a time set on a file with changes for
		// its Commit (#135): Cleanup doesn't set it again.
		{"sets a last write time once", 0, true, nil, []string{"set info", "cleanup false", "close"}},
		{"or when deleting", cleanupDelete, true, nil, []string{"set info", "set delete true", "cleanup true", "close"}},
		{"tries the save again at Close", 0, false, errors.New("offline"), []string{"cleanup false", "flush", "close"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f, fake := newTestFS(t)
			fc, h := openA(t, f, fake)
			h.cleanupErr = tt.cleanupErr
			if tt.setWritten {
				if _, err := f.SetBasicInfo(fc, nil, 0, filetime(when), 0); err != nil {
					t.Fatal(err)
				}
			}
			if tt.flags&cleanupDelete != 0 {
				if err := f.SetDelete(fc, true); err != nil {
					t.Fatal(err)
				}
			}
			f.Cleanup(fc, `\Docs\a.txt`, tt.flags)
			f.Close(fc)
			if got := fake.calls(); !slices.Equal(got, tt.want) {
				t.Errorf("calls %q, want %q", got, tt.want)
			}
			if _, err := f.GetFileInfo(fc); Status(err) != fserr.StatusInvalidHandle {
				t.Errorf("after Close, GetFileInfo = %v: want the file context gone", err)
			}
		})
	}
}

func TestReadAndWrite(t *testing.T) {
	f, fake := newTestFS(t)
	fc, h := openA(t, f, fake)
	h.content = "0123456789"
	buf := make([]byte, 4)
	if n, err := f.Read(fc, buf, 8); n != 2 || err != nil {
		t.Errorf("Read at 8 = %d, %v: want 2 and no error", n, err)
	}
	if n, err := f.Read(fc, buf, 10); n != 0 || Status(err) != statusEndOfFile {
		t.Errorf("Read at the end = %d, %v: want STATUS_END_OF_FILE", n, err)
	}

	tests := []struct {
		name               string
		data               string
		off                uint64
		toEnd, constrained bool
		want               []string
		wantN              int
	}{
		{"at an offset", "ab", 3, false, false, []string{`write "ab" at 3`}, 2},
		{"at the end", "ab", 0, true, false, []string{`write "ab" at 10`}, 2},
		{"constrained, inside", "ab", 4, false, true, []string{`write "ab" at 4`}, 2},
		{"constrained, across the end", "abcd", 8, false, true, []string{`write "ab" at 8`}, 2},
		{"constrained, past the end", "ab", 10, false, true, nil, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fake.mu.Lock()
			fake.log = nil
			fake.mu.Unlock()
			n, _, err := f.Write(fc, []byte(tt.data), tt.off, tt.toEnd, tt.constrained)
			if err != nil || n != tt.wantN {
				t.Errorf("Write = %d, %v; want %d", n, err, tt.wantN)
			}
			if got := fake.calls(); !slices.Equal(got, tt.want) {
				t.Errorf("calls %q, want %q", got, tt.want)
			}
		})
	}
}

func TestSetBasicInfo(t *testing.T) {
	ro := uint32(attributeReadOnly | attributeNormal)
	tests := []struct {
		name                      string
		attributes                *uint32
		created, written, changed uint64
		want                      vfs.Info
		call                      bool
	}{
		{"attributes", &ro, 0, 0, 0, vfs.Info{Attributes: ptr(uint32(attributeReadOnly))}, true},
		{"times", nil, filetime(when), filetime(when), filetime(when), vfs.Info{Created: &when, Written: &when, Changed: &when}, true},
		{"nothing", nil, 0, ^uint64(0), ^uint64(1), vfs.Info{}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f, fake := newTestFS(t)
			fc, _ := openA(t, f, fake)
			if _, err := f.SetBasicInfo(fc, tt.attributes, tt.created, tt.written, tt.changed); err != nil {
				t.Fatal(err)
			}
			if !tt.call {
				if len(fake.infos) != 0 {
					t.Errorf("set %+v: want no call", fake.infos)
				}
				return
			}
			if len(fake.infos) != 1 || !equalInfo(fake.infos[0], tt.want) {
				t.Errorf("set %+v, want %+v", fake.infos, tt.want)
			}
		})
	}
}

func ptr[T any](v T) *T { return &v }

func equalInfo(a, b vfs.Info) bool {
	eqTime := func(x, y *time.Time) bool { return (x == nil) == (y == nil) && (x == nil || x.Equal(*y)) }
	return (a.Attributes == nil) == (b.Attributes == nil) && (a.Attributes == nil || *a.Attributes == *b.Attributes) &&
		eqTime(a.Created, b.Created) && eqTime(a.Written, b.Written) && eqTime(a.Changed, b.Changed)
}

func TestSetFileSize(t *testing.T) {
	tests := []struct {
		name       string
		size       uint64
		allocation bool
		want       []string
	}{
		{"the size", 4, false, []string{"truncate 4"}},
		{"a larger allocation", 4096, true, nil},
		{"a smaller allocation", 4, true, []string{"truncate 4"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f, fake := newTestFS(t)
			fc, _ := openA(t, f, fake)
			if _, err := f.SetFileSize(fc, tt.size, tt.allocation); err != nil {
				t.Fatal(err)
			}
			if got := fake.calls(); !slices.Equal(got, tt.want) {
				t.Errorf("calls %q, want %q", got, tt.want)
			}
		})
	}
}

func TestOverwrite(t *testing.T) {
	tests := []struct {
		name       string
		attributes uint32
		replace    bool
		want       string
	}{
		{"adds to the attributes", attributeHidden, false, "overwrite false 0x22"},
		{"replaces them", attributeHidden | attributeNormal, true, "overwrite true 0x2"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f, fake := newTestFS(t)
			fc, _ := openA(t, f, fake)
			info, err := f.Overwrite(fc, tt.attributes, tt.replace, 0)
			if err != nil {
				t.Fatal(err)
			}
			if got := fake.calls(); !slices.Equal(got, []string{tt.want}) {
				t.Errorf("calls %q, want %q", got, tt.want)
			}
			if info.FileSize != 0 {
				t.Errorf("size %d after, want 0", info.FileSize)
			}
		})
	}
}

func TestDeleteAndRename(t *testing.T) {
	f, fake := newTestFS(t)
	fc, _ := openA(t, f, fake)
	if err := f.SetDelete(fc, true); err != nil {
		t.Fatal(err)
	}
	if err := f.SetDelete(fc, false); err != nil {
		t.Fatal(err)
	}
	if err := f.Rename(fc, `\Docs\b.txt`, true); err != nil {
		t.Fatal(err)
	}
	want := []string{"set delete true", "set delete false", `rename to ["Docs" "b.txt"] true`}
	if got := fake.calls(); !slices.Equal(got, want) {
		t.Errorf("calls %q, want %q", got, want)
	}
}

func TestReadDir(t *testing.T) {
	tests := []struct {
		name string
		path string
		want []string
	}{
		{"the root", `\`, []string{"Docs"}},
		{"a folder", `\Docs`, []string{".", "..", "a.txt"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f, _ := newTestFS(t)
			fc, _, err := f.Open(tt.path, fileOpen<<24|fileDirectoryFile, fileReadData, 7)
			if err != nil {
				t.Fatal(err)
			}
			entries, err := f.ReadDir(fc)
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, e := range entries {
				got = append(got, e.Name)
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("listed %q, want %q", got, tt.want)
			}
		})
	}
	f, fake := newTestFS(t)
	fc, _ := openA(t, f, fake)
	if _, err := f.ReadDir(fc); Status(err) != fserr.StatusNotADirectory {
		t.Errorf("listing a file = %v, want STATUS_NOT_A_DIRECTORY", err)
	}
}

// recordingObserver records the callbacks it's told of.
type recordingObserver struct {
	mu   sync.Mutex
	ops  []string
	errs []error
}

func (o *recordingObserver) ObserveOp(_ context.Context, op string, _ time.Duration, err error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.ops = append(o.ops, op)
	o.errs = append(o.errs, err)
}

func TestCallbacksAreObserved(t *testing.T) {
	obs := &recordingObserver{}
	f := NewFS(t.Context(), newFakeFS(), nil, obs)
	if _, err := f.SecurityByName(`\Docs\a.txt`); err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.Open(`\Docs\missing.txt`, fileOpen<<24, fileReadData, fileShareRead); err == nil {
		t.Fatal("opened a missing file")
	}
	f.Cleanup(12345, `\Docs\a.txt`, 0) // no such file context

	obs.mu.Lock()
	defer obs.mu.Unlock()
	if want := []string{"GetSecurityByName", "Open", "Cleanup"}; !slices.Equal(obs.ops, want) {
		t.Fatalf("observed %q, want %q", obs.ops, want)
	}
	if obs.errs[0] != nil {
		t.Errorf("GetSecurityByName observed with %v, want no error", obs.errs[0])
	}
	if !errors.Is(obs.errs[1], fs.ErrNotExist) {
		t.Errorf("Open observed with %v, want not found", obs.errs[1])
	}
	if obs.errs[2] == nil {
		t.Error("Cleanup of an unknown file context observed with no error")
	}
}

func TestSetBasicInfoTracesWhatWasSet(t *testing.T) {
	var out bytes.Buffer
	shutdown, err := tracing.Setup(t.Context(), tracing.Options{File: "-", Stdout: &out})
	if err != nil {
		t.Fatal(err)
	}
	f, fake := newTestFS(t)
	fc, _ := openA(t, f, fake)
	ro := uint32(attributeReadOnly)
	if _, err := f.SetBasicInfo(fc, &ro, 0, filetime(when), 0); err != nil {
		t.Fatal(err)
	}
	if err := shutdown(t.Context()); err != nil {
		t.Fatal(err)
	}
	// span is the part of the exporter's JSON this test reads.
	type span struct {
		Name       string
		Attributes []map[string]any
	}
	raw := out.String()
	for dec := json.NewDecoder(strings.NewReader(raw)); ; {
		var s span
		if err := dec.Decode(&s); err != nil {
			t.Fatalf("no SetBasicInfo span: %v", err)
		}
		if s.Name != "SetBasicInfo" {
			continue
		}
		for _, a := range s.Attributes {
			if v, ok := a["flarefs.set"]; ok {
				if got := fmt.Sprint(v); got != "[attributes written]" {
					t.Errorf("flarefs.set = %s, want [attributes written]", got)
				}
				return
			}
		}
		t.Fatalf("the SetBasicInfo span has no flarefs.set: %s", raw)
	}
}

func TestNamesTooLongAreInvalid(t *testing.T) {
	f, fake := newTestFS(t)
	fc, _ := openA(t, f, fake)
	before := len(fake.calls())
	long := strings.Repeat("a", 256)
	tests := []struct {
		name string
		call func() error
	}{
		{"SecurityByName", func() error { _, err := f.SecurityByName(`\Docs\` + long); return err }},
		{"Open", func() error {
			_, _, err := f.Open(`\Docs\`+long, fileOpen<<24, fileReadData, fileShareRead)
			return err
		}},
		{"Open below a long folder", func() error {
			_, _, err := f.Open(`\`+long+`\a.txt`, fileOpen<<24, fileReadData, fileShareRead)
			return err
		}},
		{"Create", func() error {
			_, _, err := f.Create(`\Docs\`+long, fileCreate<<24, fileWriteData, 0, fileShareRead, 0)
			return err
		}},
		{"Rename", func() error { return f.Rename(fc, `\Docs\`+long, false) }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Status(tt.call()); got != fserr.StatusObjectNameInvalid {
				t.Errorf("status %#x, want STATUS_OBJECT_NAME_INVALID", got)
			}
		})
	}
	if got := fake.calls()[before:]; len(got) != 0 {
		t.Errorf("calls %q reached the file system", got)
	}
}
