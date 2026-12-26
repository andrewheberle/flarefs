package volume

import (
	"context"
	"errors"
	"io/fs"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/andrewheberle/flarefs/client/internal/data"
	flarefsv1 "github.com/andrewheberle/flarefs/client/internal/gen/flarefs/v1"
	"github.com/andrewheberle/flarefs/client/internal/session"
	"github.com/andrewheberle/flarefs/client/internal/vfs"
	"github.com/andrewheberle/flarefs/client/internal/work"
	"google.golang.org/protobuf/proto"
)

// recordingSession lists the root (Docs, holding a.txt) and answers every
// other call with the reply set for its kind, recording the calls.
type recordingSession struct {
	mu      sync.Mutex
	replies map[string]*flarefsv1.Reply
	errs    map[string]error
	calls   []*flarefsv1.ClientMessage
	// listed are the folders ReadDir was asked for, which it answers
	// without recording them as calls.
	listed []uint64
}

var (
	docs = &flarefsv1.Entry{Id: 2, Parent: 1, Name: "Docs", Kind: flarefsv1.Kind_KIND_FOLDER}
	aTxt = &flarefsv1.Entry{Id: 3, Parent: 2, Name: "a.txt", Kind: flarefsv1.Kind_KIND_FILE, Size: 5, Generation: 4}
)

func (s *recordingSession) Call(ctx context.Context, m *flarefsv1.ClientMessage) (*flarefsv1.Reply, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	switch c := m.GetCall().(type) {
	case *flarefsv1.ClientMessage_ReadDir:
		s.listed = append(s.listed, c.ReadDir.GetFolder())
		var entries []*flarefsv1.Entry
		switch c.ReadDir.GetFolder() {
		case 1:
			entries = []*flarefsv1.Entry{docs}
		case 2:
			entries = []*flarefsv1.Entry{aTxt}
		}
		return &flarefsv1.Reply{Result: &flarefsv1.Reply_ReadDir{ReadDir: &flarefsv1.ReadDirResult{Entries: entries}}}, nil
	}
	s.calls = append(s.calls, m)
	kind := string(m.ProtoReflect().WhichOneof(m.ProtoReflect().Descriptor().Oneofs().ByName("call")).Name())
	if err := s.errs[kind]; err != nil {
		return nil, err
	}
	if r := s.replies[kind]; r != nil {
		session.Record(ctx, r)
		return r, nil
	}
	return nil, errors.New("no reply set for " + kind)
}

func (s *recordingSession) Send(ctx context.Context, m *flarefsv1.ClientMessage) (func(context.Context) (*flarefsv1.Reply, error), error) {
	return sendByCall(ctx, s, m)
}

func (s *recordingSession) took() []*flarefsv1.ClientMessage {
	s.mu.Lock()
	defer s.mu.Unlock()
	c := s.calls
	s.calls = nil
	return c
}

func openReply(e *flarefsv1.Entry, handle uint64, created bool) *flarefsv1.Reply {
	return &flarefsv1.Reply{Result: &flarefsv1.Reply_Open{Open: &flarefsv1.OpenResult{Entry: e, Handle: handle, Created: created}}}
}

var released = &flarefsv1.Reply{Result: &flarefsv1.Reply_Release{Release: &flarefsv1.ReleaseResult{}}}

func call(c isCall) *flarefsv1.ClientMessage {
	m := &flarefsv1.ClientMessage{}
	switch c := c.(type) {
	case *flarefsv1.Open:
		m.Call = &flarefsv1.ClientMessage_Open{Open: c}
	case *flarefsv1.Release:
		m.Call = &flarefsv1.ClientMessage_Release{Release: c}
	case *flarefsv1.Unlink:
		m.Call = &flarefsv1.ClientMessage_Unlink{Unlink: c}
	case *flarefsv1.PosixRename:
		m.Call = &flarefsv1.ClientMessage_PosixRename{PosixRename: c}
	case *flarefsv1.SetInfo:
		m.Call = &flarefsv1.ClientMessage_SetInfo{SetInfo: c}
	}
	return m
}

type isCall interface{ proto.Message }

func newNamespaceFS(t *testing.T, s *recordingSession) *FS {
	t.Helper()
	store, err := data.OpenStore(t.Context(), t.TempDir(), 1<<20, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	// Close stops the prefetches a push starts, before the folder goes.
	t.Cleanup(store.Close)
	if err := store.SetKey(make([]byte, data.KeyLength)); err != nil {
		t.Fatal(err)
	}
	wd, err := work.OpenDir(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := wd.SetKey(make([]byte, work.KeyLength)); err != nil {
		t.Fatal(err)
	}
	fsys := New(s, Options{Chunks: store, Work: wd})
	// The kernel looks up each level before it uses a name.
	if _, err := fsys.Lookup(t.Context(), 1, "Docs"); err != nil {
		t.Fatal(err)
	}
	if _, err := fsys.Lookup(t.Context(), 2, "a.txt"); err != nil {
		t.Fatal(err)
	}
	return fsys
}

func TestNamespaceCalls(t *testing.T) {
	newFile := &flarefsv1.Entry{Id: 9, Parent: 2, Name: "b.txt", Kind: flarefsv1.Kind_KIND_FILE}
	newFolder := &flarefsv1.Entry{Id: 10, Parent: 1, Name: "New", Kind: flarefsv1.Kind_KIND_FOLDER}
	moved := &flarefsv1.Entry{Id: 3, Parent: 1, Name: "c.txt", Kind: flarefsv1.Kind_KIND_FILE}
	ro := uint32(vfs.AttributeReadOnly)
	when := time.Unix(1700000000, 5)
	whenNs := when.UnixNano()
	posix := func(o *flarefsv1.Open) *flarefsv1.Open { o.Posix = true; return o }

	tests := []struct {
		name    string
		replies map[string]*flarefsv1.Reply
		do      func(ctx context.Context, f *FS) error
		want    []*flarefsv1.ClientMessage
		// check runs afterwards, against the cache alone.
		check func(t *testing.T, f *FS)
	}{
		{
			name:    "open for writing, then close",
			replies: map[string]*flarefsv1.Reply{"open": openReply(aTxt, 77, false), "release": released},
			do: func(ctx context.Context, f *FS) error {
				h, err := f.OpenWrite(ctx, 3, false)
				if err != nil {
					return err
				}
				return h.Close()
			},
			want: []*flarefsv1.ClientMessage{
				call(posix(&flarefsv1.Open{Path: []string{"Docs", "a.txt"}, Disposition: flarefsv1.Disposition_DISPOSITION_OPEN, Want: flarefsv1.Want_WANT_FILE, Access: &flarefsv1.Access{Write: true}})),
				call(&flarefsv1.Release{Handle: 77}),
			},
		},
		{
			name:    "open for reading and writing",
			replies: map[string]*flarefsv1.Reply{"open": openReply(aTxt, 77, false)},
			do: func(ctx context.Context, f *FS) error {
				_, err := f.OpenWrite(ctx, 3, true)
				return err
			},
			want: []*flarefsv1.ClientMessage{
				call(posix(&flarefsv1.Open{Path: []string{"Docs", "a.txt"}, Disposition: flarefsv1.Disposition_DISPOSITION_OPEN, Want: flarefsv1.Want_WANT_FILE, Access: &flarefsv1.Access{Read: true, Write: true}})),
			},
		},
		{
			name: "open for writing finds another file at the path",
			replies: map[string]*flarefsv1.Reply{
				"open":    openReply(&flarefsv1.Entry{Id: 8, Parent: 2, Name: "a.txt", Kind: flarefsv1.Kind_KIND_FILE}, 77, false),
				"release": released,
			},
			do: func(ctx context.Context, f *FS) error {
				if _, err := f.OpenWrite(ctx, 3, false); !errors.Is(err, fs.ErrNotExist) {
					return errors.New("want not found, got " + errString(err))
				}
				return nil
			},
			want: []*flarefsv1.ClientMessage{
				call(posix(&flarefsv1.Open{Path: []string{"Docs", "a.txt"}, Disposition: flarefsv1.Disposition_DISPOSITION_OPEN, Want: flarefsv1.Want_WANT_FILE, Access: &flarefsv1.Access{Write: true}})),
				call(&flarefsv1.Release{Handle: 77}),
			},
			check: func(t *testing.T, f *FS) {
				if e, err := f.Lookup(t.Context(), 2, "a.txt"); err != nil || e.ID != 8 {
					t.Errorf("a.txt is %v, %v: want the new file", e, err)
				}
			},
		},
		{
			name:    "create",
			replies: map[string]*flarefsv1.Reply{"open": openReply(newFile, 78, true)},
			do: func(ctx context.Context, f *FS) error {
				e, h, err := f.Create(ctx, 2, "b.txt", vfs.CreateOptions{Exclusive: true, Read: true, Attributes: vfs.AttributeReadOnly})
				if err != nil {
					return err
				}
				if e.ID != 9 {
					return errors.New("wrong entry")
				}
				// A new file is empty: reading it needs no call.
				n, err := h.ReadAt(ctx, make([]byte, 4), 0)
				if n != 0 || err == nil {
					return errors.New("read something from a new file")
				}
				return nil
			},
			want: []*flarefsv1.ClientMessage{
				call(posix(&flarefsv1.Open{Path: []string{"Docs", "b.txt"}, Disposition: flarefsv1.Disposition_DISPOSITION_CREATE, Want: flarefsv1.Want_WANT_FILE, Attributes: 1, Access: &flarefsv1.Access{Read: true, Write: true}})),
			},
			check: func(t *testing.T, f *FS) {
				if e, err := f.Lookup(t.Context(), 2, "B.TXT"); err != nil || e.ID != 9 {
					t.Errorf("b.txt is %v, %v", e, err)
				}
			},
		},
		{
			name:    "create or open",
			replies: map[string]*flarefsv1.Reply{"open": openReply(aTxt, 78, false)},
			do: func(ctx context.Context, f *FS) error {
				_, _, err := f.Create(ctx, 2, "a.txt", vfs.CreateOptions{})
				return err
			},
			want: []*flarefsv1.ClientMessage{
				call(posix(&flarefsv1.Open{Path: []string{"Docs", "a.txt"}, Disposition: flarefsv1.Disposition_DISPOSITION_OPEN_IF, Want: flarefsv1.Want_WANT_FILE, Access: &flarefsv1.Access{Write: true}})),
			},
		},
		{
			name:    "mkdir",
			replies: map[string]*flarefsv1.Reply{"open": openReply(newFolder, 0, true)},
			do: func(ctx context.Context, f *FS) error {
				_, err := f.Mkdir(ctx, 1, "New")
				return err
			},
			want: []*flarefsv1.ClientMessage{
				call(posix(&flarefsv1.Open{Path: []string{"New"}, Disposition: flarefsv1.Disposition_DISPOSITION_CREATE, Want: flarefsv1.Want_WANT_FOLDER, Access: &flarefsv1.Access{}})),
			},
			check: func(t *testing.T, f *FS) {
				if e, err := f.Lookup(t.Context(), 1, "new"); err != nil || e.ID != 10 || !e.Folder {
					t.Errorf("New is %v, %v", e, err)
				}
				// A folder just made is empty: a lookup in it needs no
				// listing (#514).
				s := f.call.(*recordingSession)
				if _, err := f.Lookup(t.Context(), 10, "a.txt"); !errors.Is(err, fs.ErrNotExist) {
					t.Errorf("a.txt in New: err = %v, want not found", err)
				}
				s.mu.Lock()
				defer s.mu.Unlock()
				if slices.Contains(s.listed, 10) {
					t.Error("listed New: want its empty listing from the cache")
				}
			},
		},
		{
			name:    "unlink",
			replies: map[string]*flarefsv1.Reply{"unlink": {Result: &flarefsv1.Reply_Unlink{Unlink: &flarefsv1.UnlinkResult{}}}},
			do:      func(ctx context.Context, f *FS) error { return f.Unlink(ctx, 2, "a.txt", false) },
			want:    []*flarefsv1.ClientMessage{call(&flarefsv1.Unlink{Folder: 2, Name: "a.txt"})},
			check: func(t *testing.T, f *FS) {
				if _, err := f.Lookup(t.Context(), 2, "a.txt"); !errors.Is(err, fs.ErrNotExist) {
					t.Errorf("a.txt: err = %v", err)
				}
			},
		},
		{
			name:    "rmdir",
			replies: map[string]*flarefsv1.Reply{"unlink": {Result: &flarefsv1.Reply_Unlink{Unlink: &flarefsv1.UnlinkResult{}}}},
			do:      func(ctx context.Context, f *FS) error { return f.Unlink(ctx, 1, "Docs", true) },
			want:    []*flarefsv1.ClientMessage{call(&flarefsv1.Unlink{Folder: 1, Name: "Docs", IsFolder: true})},
		},
		{
			name:    "rename",
			replies: map[string]*flarefsv1.Reply{"posix_rename": {Result: &flarefsv1.Reply_PosixRename{PosixRename: moved}}},
			do: func(ctx context.Context, f *FS) error {
				_, err := f.Rename(ctx, 2, "a.txt", 1, "c.txt")
				return err
			},
			want: []*flarefsv1.ClientMessage{call(&flarefsv1.PosixRename{Folder: 2, Name: "a.txt", ToFolder: 1, ToName: "c.txt"})},
			check: func(t *testing.T, f *FS) {
				if _, err := f.Lookup(t.Context(), 2, "a.txt"); !errors.Is(err, fs.ErrNotExist) {
					t.Errorf("a.txt: err = %v", err)
				}
				if p, err := f.Path(t.Context(), 3); err != nil || len(p) != 1 || p[0] != "c.txt" {
					t.Errorf("path %q, %v", p, err)
				}
			},
		},
		{
			name:    "set info",
			replies: map[string]*flarefsv1.Reply{"set_info": {Result: &flarefsv1.Reply_SetInfo{SetInfo: aTxt}}},
			do: func(ctx context.Context, f *FS) error {
				_, err := f.SetInfo(ctx, 3, vfs.Info{Attributes: &ro, Written: &when})
				return err
			},
			want: []*flarefsv1.ClientMessage{call(&flarefsv1.SetInfo{Id: 3, Attributes: &ro, WrittenNs: &whenNs})},
		},
		{
			name:    "set the creation time",
			replies: map[string]*flarefsv1.Reply{"set_info": {Result: &flarefsv1.Reply_SetInfo{SetInfo: aTxt}}},
			do: func(ctx context.Context, f *FS) error {
				_, err := f.SetInfo(ctx, 3, vfs.Info{Created: &when})
				return err
			},
			want: []*flarefsv1.ClientMessage{call(&flarefsv1.SetInfo{Id: 3, CreatedNs: &whenNs})},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := &recordingSession{replies: tt.replies}
			f := newNamespaceFS(t, s)
			if err := tt.do(t.Context(), f); err != nil {
				t.Fatal(err)
			}
			got := s.took()
			if len(got) != len(tt.want) {
				t.Fatalf("calls %v, want %v", got, tt.want)
			}
			for i := range got {
				if !proto.Equal(got[i], tt.want[i]) {
					t.Errorf("call %d is %v, want %v", i, got[i], tt.want[i])
				}
			}
			if tt.check != nil {
				tt.check(t, f)
				if extra := s.took(); len(extra) != 0 {
					t.Errorf("checking made calls %v: the cache should answer", extra)
				}
			}
		})
	}
}

func TestNamespaceRefusals(t *testing.T) {
	refusal := &session.RefusalError{Code: flarefsv1.Code_CODE_NOT_EMPTY}
	s := &recordingSession{errs: map[string]error{"unlink": refusal, "open": refusal}}
	f := newNamespaceFS(t, s)
	if err := f.Unlink(t.Context(), 1, "Docs", true); !errors.Is(err, refusal) {
		t.Errorf("Unlink: err = %v", err)
	}
	if _, err := f.Lookup(t.Context(), 1, "Docs"); err != nil {
		t.Errorf("a refused unlink removed the name: %v", err)
	}
	if _, _, err := f.Create(t.Context(), 2, "x", vfs.CreateOptions{}); !errors.Is(err, refusal) {
		t.Errorf("Create: err = %v", err)
	}
	if _, err := f.Path(t.Context(), 99); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("Path of an unknown ID: err = %v", err)
	}
}

func errString(err error) string {
	if err == nil {
		return "nil"
	}
	return err.Error()
}

// removals are the calls that take the name of Docs\a.txt: a delete, and a
// POSIX rename of new.txt over it. now is what the name holds afterwards, or
// empty if it's gone.
var removals = []struct {
	name, kind, now string
	do              func(ctx context.Context, f *FS) error
}{
	{"deleted", "unlink", "", func(ctx context.Context, f *FS) error {
		return f.Unlink(ctx, 2, "a.txt", false)
	}},
	{"replaced", "posix_rename", "new", func(ctx context.Context, f *FS) error {
		_, err := f.Rename(ctx, 2, "new.txt", 2, "a.txt")
		return err
	}},
}

// newUnsaved is a file system on a server that has a new.txt beside a.txt,
// and a.txt open here with changes not yet saved.
func newUnsaved(t *testing.T) (*server, *FS, vfs.File) {
	t.Helper()
	s := newServer()
	s.files[50] = &sfile{parent: 2, name: "new.txt", gen: 1, content: []byte("new")}
	fsys := newWriteFS(t, s, t.TempDir())
	f, err := fsys.OpenWrite(t.Context(), 3, false)
	if err != nil {
		t.Fatal(err)
	}
	mustWrite(t, f, "unsaved", 0)
	return s, fsys, f
}

// TestClosedAsItsRemovalReturns has a program close a file once the reply to
// the call that removes it has arrived, and before the call returns. Its
// changes are given up by then, so nothing is saved, even where the save
// would have gone to a Conflicted copy (#727).
func TestClosedAsItsRemovalReturns(t *testing.T) {
	for _, tt := range removals {
		for _, save := range []struct {
			name string
			// before is what happens to the file before it's removed.
			before func(s *server)
		}{
			{"nothing else happened", func(*server) {}},
			{"another Session saved first", func(s *server) {
				s.mu.Lock()
				defer s.mu.Unlock()
				s.files[3].gen++
			}},
		} {
			t.Run(tt.name+", "+save.name, func(t *testing.T) {
				s, fsys, f := newUnsaved(t)
				save.before(s)
				p := &pushedBehind{server: s, kind: tt.kind}
				fsys.call = p
				closed := false
				p.arm(func() bool {
					closed = true
					if err := errors.Join(f.Flush(t.Context()), f.Close()); err != nil {
						t.Errorf("closing the file: %v", err)
					}
					return true
				}, nil)
				if err := tt.do(t.Context(), fsys); err != nil {
					t.Fatal(err)
				}
				if !closed {
					t.Fatal("the file wasn't closed during the call")
				}
				if got, _ := s.named(2, "a.txt"); got != tt.now {
					t.Errorf("a.txt has %q, want %q", got, tt.now)
				}
				if got := s.copies(" (test-host's "); len(got) != 0 {
					t.Errorf("the server has %q, want no Conflicted or Recovered copy", got)
				}
				if commits, uploads, _ := s.counts(); commits != 0 || uploads != 0 {
					t.Errorf("%d Commits and %d uploads, want none", commits, uploads)
				}
				// One left here would be recovered at the next start.
				if n := fsys.work.Len(); n != 0 {
					t.Errorf("%d Working copies left, want none", n)
				}
			})
		}
	}
}

// refusing is the server, refusing every call of a kind.
type refusing struct {
	*server
	kind string
}

func (r refusing) Call(ctx context.Context, m *flarefsv1.ClientMessage) (*flarefsv1.Reply, error) {
	if session.CallKind(m) == r.kind {
		return nil, refusal(flarefsv1.Code_CODE_SHARING_VIOLATION)
	}
	return r.server.Call(ctx, m)
}

// TestRefusedRemovalKeepsUnsavedChanges checks that a file the server won't
// remove keeps its unsaved changes, which its close then saves.
func TestRefusedRemovalKeepsUnsavedChanges(t *testing.T) {
	for _, tt := range removals {
		t.Run(tt.name, func(t *testing.T) {
			s, fsys, f := newUnsaved(t)
			fsys.call = refusing{server: s, kind: tt.kind}
			if err := tt.do(t.Context(), fsys); err == nil {
				t.Fatal("the call went through, want it refused")
			}
			if err := errors.Join(f.Flush(t.Context()), f.Close()); err != nil {
				t.Fatal(err)
			}
			if got, _ := s.named(2, "a.txt"); !strings.HasPrefix(got, "unsaved") {
				t.Errorf("a.txt has %q, want the changes saved", got)
			}
		})
	}
}
