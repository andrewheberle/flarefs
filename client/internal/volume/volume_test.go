package volume

import (
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"io/fs"
	"sync"
	"testing"
	"time"

	"github.com/andrewheberle/flarefs/client/internal/data"
	flarefsv1 "github.com/andrewheberle/flarefs/client/internal/gen/flarefs/v1"
	"github.com/andrewheberle/flarefs/client/internal/meta"
	"github.com/andrewheberle/flarefs/client/internal/vfs"
	"github.com/andrewheberle/flarefs/client/internal/work"
)

// fakeServer is a Volume holding one folder and one file, whose content can
// be replaced, and the chunks of every version of it.
type fakeServer struct {
	mu      sync.Mutex
	content []byte
	gen     uint64
	chunks  map[[32]byte][]byte
	extents int // GetExtents calls
	fetches int // chunk downloads
}

func newFakeServer(content string) *fakeServer {
	s := &fakeServer{chunks: map[[32]byte][]byte{}}
	s.set(content)
	return s
}

// set commits new content.
func (s *fakeServer) set(content string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.content = []byte(content)
	s.gen++
	s.chunks[sha256.Sum256(s.content)] = s.content
}

func (s *fakeServer) Call(_ context.Context, m *flarefsv1.ClientMessage) (*flarefsv1.Reply, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	switch call := m.GetCall().(type) {
	case *flarefsv1.ClientMessage_ReadDir:
		return &flarefsv1.Reply{Result: &flarefsv1.Reply_ReadDir{ReadDir: &flarefsv1.ReadDirResult{Entries: []*flarefsv1.Entry{
			{Id: 2, Parent: 1, Name: "Docs", Kind: flarefsv1.Kind_KIND_FOLDER},
			{Id: 3, Parent: 1, Name: "a.txt", Kind: flarefsv1.Kind_KIND_FILE, Size: uint64(len(s.content)), Generation: s.gen},
		}}}}, nil
	case *flarefsv1.ClientMessage_GetExtents:
		s.extents++
		h := sha256.Sum256(s.content)
		r := &flarefsv1.GetExtentsResult{Generation: s.gen, Size: uint64(len(s.content))}
		if len(s.content) > 0 {
			r.Extents = []*flarefsv1.Extent{{Sha256: h[:], Length: uint32(len(s.content))}}
		}
		if call.GetExtents.GetId() != 3 {
			return nil, errors.New("not a file")
		}
		return &flarefsv1.Reply{Result: &flarefsv1.Reply_GetExtents{GetExtents: r}}, nil
	}
	return nil, errors.New("unexpected call")
}

func (s *fakeServer) Send(ctx context.Context, m *flarefsv1.ClientMessage) (func(context.Context) (*flarefsv1.Reply, error), error) {
	return sendByCall(ctx, s, m)
}

// sendByCall is a Send for fakes that answer at once: it makes the call,
// and wait gives its reply.
func sendByCall(ctx context.Context, c meta.Caller, m *flarefsv1.ClientMessage) (func(context.Context) (*flarefsv1.Reply, error), error) {
	r, err := c.Call(ctx, m)
	return func(context.Context) (*flarefsv1.Reply, error) { return r, err }, nil
}

func (s *fakeServer) Fetch(_ context.Context, hash [32]byte) ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.fetches++
	b, ok := s.chunks[hash]
	if !ok {
		return nil, data.ErrNoChunk
	}
	return b, nil
}

func (s *fakeServer) fetchCalls() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.fetches
}

func (s *fakeServer) extentCalls() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.extents
}

func newFS(t *testing.T, s *fakeServer) *FS {
	t.Helper()
	store, err := data.OpenStore(t.Context(), t.TempDir(), 1<<20, s, nil)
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
	// The kernel looks names up before it opens them.
	if _, err := fsys.Lookup(t.Context(), vfs.RootID, "a.txt"); err != nil {
		t.Fatal(err)
	}
	return fsys
}

func read(t *testing.T, f vfs.File) string {
	t.Helper()
	p := make([]byte, 100)
	n, err := f.ReadAt(t.Context(), p, 0)
	if err != nil && !errors.Is(err, io.EOF) {
		t.Fatal(err)
	}
	return string(p[:n])
}

func TestOpenRead(t *testing.T) {
	commit := []*flarefsv1.Change{{Id: 3, Parent: 1, Kind: flarefsv1.ChangeKind_CHANGE_KIND_CONTENT}}
	tests := []struct {
		name string
		// between runs after the first open, which read "first".
		between     func(fsys *FS, s *fakeServer)
		want        string
		wantExtents int
	}{
		{"opens again from the cache", func(*FS, *fakeServer) {}, "first", 1},
		{"a push brings the new content", func(fsys *FS, s *fakeServer) { s.set("second"); fsys.Apply(commit) }, "second", 2},
		{"a reconnect brings the new content", func(fsys *FS, s *fakeServer) { s.set("second"); fsys.Reset() }, "second", 2},
		{"emptied", func(fsys *FS, s *fakeServer) { s.set(""); fsys.Apply(commit) }, "", 2},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := newFakeServer("first")
			fsys := newFS(t, s)
			first, err := fsys.OpenRead(t.Context(), 3)
			if err != nil {
				t.Fatal(err)
			}
			if got := read(t, first); got != "first" {
				t.Fatalf("read %q", got)
			}
			tt.between(fsys, s)
			again, err := fsys.OpenRead(t.Context(), 3)
			if err != nil {
				t.Fatal(err)
			}
			if got := read(t, again); got != tt.want {
				t.Errorf("reopened, read %q, want %q", got, tt.want)
			}
			if got := read(t, first); got != "first" {
				t.Errorf("the first open now reads %q: it should keep its content", got)
			}
			if n := s.extentCalls(); n != tt.wantExtents {
				t.Errorf("%d GetExtents calls, want %d", n, tt.wantExtents)
			}
			if err := first.Close(); err != nil {
				t.Error(err)
			}
		})
	}
}

// serverCounts are the GetExtents calls and chunk downloads a fakeServer
// answered.
type serverCounts struct{ extents, fetches int }

// TestPushPrefetchesOpenFile checks that a push of another Session's change
// to a file open here brings its extents and new chunks in the background,
// so reading it again makes no call and downloads nothing (#508). A file
// that isn't open is left until it's read.
func TestPushPrefetchesOpenFile(t *testing.T) {
	tests := []struct {
		name string
		// open keeps the file open across the push of content.
		open    bool
		content string
		// before is what the server was asked for once the push is
		// handled, and after once the file is read again.
		before, after serverCounts
	}{
		{"open here", true, "second", serverCounts{extents: 2, fetches: 2}, serverCounts{extents: 2, fetches: 2}},
		{"closed", false, "second", serverCounts{extents: 1, fetches: 1}, serverCounts{extents: 2, fetches: 2}},
		// As Windows truncates a file it overwrites, before the Commit's
		// push: there's nothing to prefetch.
		{"emptied", true, "", serverCounts{extents: 1, fetches: 1}, serverCounts{extents: 2, fetches: 1}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := newFakeServer("first")
			fsys := newFS(t, s)
			first, err := fsys.OpenRead(t.Context(), 3)
			if err != nil {
				t.Fatal(err)
			}
			read(t, first)
			if !tt.open {
				if err := first.Close(); err != nil {
					t.Fatal(err)
				}
			}
			s.set(tt.content)
			fsys.Apply([]*flarefsv1.Change{{Id: 3, Parent: 1, Kind: flarefsv1.ChangeKind_CHANGE_KIND_CONTENT, Entry: &flarefsv1.Entry{
				Id: 3, Parent: 1, Name: "a.txt", Kind: flarefsv1.Kind_KIND_FILE, Size: uint64(len(tt.content)), Generation: 2,
			}}})
			fsys.refreshes.Wait()
			counts := func() serverCounts { return serverCounts{extents: s.extentCalls(), fetches: s.fetchCalls()} }
			// The prefetch runs in the Store's background.
			for deadline := time.Now().Add(5 * time.Second); counts() != tt.before && time.Now().Before(deadline); {
				time.Sleep(time.Millisecond)
			}
			if got := counts(); got != tt.before {
				t.Errorf("after the push, %+v, want %+v", got, tt.before)
			}
			again, err := fsys.OpenRead(t.Context(), 3)
			if err != nil {
				t.Fatal(err)
			}
			if got := read(t, again); got != tt.content {
				t.Errorf("read %q again, want %q", got, tt.content)
			}
			if got := counts(); got != tt.after {
				t.Errorf("after reading again, %+v, want %+v", got, tt.after)
			}
			if err := again.Close(); err != nil {
				t.Error(err)
			}
			if tt.open {
				if err := first.Close(); err != nil {
					t.Error(err)
				}
			}
		})
	}
}

// TestPrefetchLimit checks that a push prefetches the new chunks that
// aren't cached, in the file's order, up to prefetchLimit, and leaves the
// rest from the first that would pass it.
func TestPrefetchLimit(t *testing.T) {
	const mib = 1 << 20
	tests := []struct {
		name    string
		lengths []uint32
		// cached says which chunks are cached already.
		cached []bool
		want   int
	}{
		{"none", nil, nil, 0},
		{"under", []uint32{mib, 2 * mib}, nil, 2},
		{"exactly", []uint32{4 * mib, 4 * mib}, nil, 2},
		{"over", []uint32{4 * mib, 3 * mib, 2 * mib, 1}, nil, 2},
		{"the first over", []uint32{4 * mib, 4 * mib, 1}, nil, 2},
		{"cached chunks don't count", []uint32{4 * mib, 4 * mib, 4 * mib}, []bool{false, true, false}, 2},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var fresh []data.Extent
			cached := map[[32]byte]bool{}
			var off int64
			for i, n := range tt.lengths {
				e := data.Extent{Hash: [32]byte{byte(i + 1)}, Offset: off, Length: n}
				fresh = append(fresh, e)
				cached[e.Hash] = i < len(tt.cached) && tt.cached[i]
				off += int64(n)
			}
			got := toPrefetch(fresh, func(h [32]byte) bool { return cached[h] }, prefetchLimit)
			if len(got) != tt.want {
				t.Errorf("prefetches %d chunks, want %d", len(got), tt.want)
			}
		})
	}
}

func TestOpenReadFolder(t *testing.T) {
	fsys := newFS(t, newFakeServer("x"))
	if _, err := fsys.Lookup(t.Context(), vfs.RootID, "Docs"); err != nil {
		t.Fatal(err)
	}
	if _, err := fsys.OpenRead(t.Context(), 2); !errors.Is(err, vfs.ErrIsFolder) {
		t.Errorf("err = %v, want ErrIsFolder", err)
	}
}

// TestOpenReadDeletePending checks that a read, which makes no call, still
// refuses a file another Session has marked Delete pending, as the server
// refuses every other open of it (ADR 0007).
func TestOpenReadDeletePending(t *testing.T) {
	tests := []struct {
		name    string
		pending bool
		wantErr error
	}{
		{"not pending", false, nil},
		{"Delete pending", true, vfs.ErrDeletePending},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := newServer()
			s.files[3].deletePending = tt.pending
			fsys := newWriteFS(t, s, t.TempDir())
			if _, err := fsys.Resolve(t.Context(), aPath); err != nil {
				t.Fatal(err)
			}
			r, err := fsys.OpenRead(t.Context(), 3)
			if !errors.Is(err, tt.wantErr) {
				t.Errorf("err = %v, want %v", err, tt.wantErr)
			}
			if err == nil {
				_ = r.Close()
			}
		})
	}
}

// TestCloseDropsWhatTheLastReleaseRemoved checks that closing a Linux open
// of a file another Session has marked Delete pending drops the file from
// the cache: that release was the last, so the server removed the file,
// and it tells only the other Sessions.
func TestCloseDropsWhatTheLastReleaseRemoved(t *testing.T) {
	s := newServer()
	fsys := newWriteFS(t, s, t.TempDir())
	ctx := t.Context()
	if _, err := fsys.Resolve(ctx, aPath); err != nil {
		t.Fatal(err)
	}
	h, err := fsys.OpenWrite(ctx, 3, true)
	if err != nil {
		t.Fatal(err)
	}
	// Another Session marks it, and the cache hears of it.
	s.mu.Lock()
	s.files[3].deletePending = true
	s.mu.Unlock()
	fsys.Stale(3)
	if e, err := fsys.GetInfo(ctx, 3); err != nil || !e.DeletePending {
		t.Fatalf("GetInfo = %+v, %v: want it Delete pending", e, err)
	}
	if err := h.Close(); err != nil {
		t.Fatal(err)
	}
	if _, ok := s.named(2, "a.txt"); ok {
		t.Fatal("the file is still on the server")
	}
	if e, err := fsys.Lookup(ctx, 2, "a.txt"); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("Lookup = %+v, %v: want not found", e, err)
	}
	entries, err := fsys.ReadDir(ctx, 2)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if e.Name == "a.txt" {
			t.Errorf("ReadDir still lists %+v", e)
		}
	}
}
