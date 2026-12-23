package meta

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"slices"
	"sync"
	"testing"
	"time"

	flarefsv1 "github.com/andrewheberle/flarefs/client/internal/gen/flarefs/v1"
	"github.com/andrewheberle/flarefs/client/internal/session"
	"github.com/andrewheberle/flarefs/client/internal/vfs"
)

// fakeVolume answers ReadDir and Lookup of the root from a tree it holds,
// and counts the calls.
type fakeVolume struct {
	mu       sync.Mutex
	folders  map[uint64][]*flarefsv1.Entry
	root     *flarefsv1.Entry
	calls    int
	block    chan struct{} // if set, each call waits for it
	started  chan struct{} // if set, told as each call starts
	duringFn func()        // if set, runs during each call
}

func newFakeVolume() *fakeVolume {
	return &fakeVolume{
		root: &flarefsv1.Entry{Id: 1, Kind: flarefsv1.Kind_KIND_FOLDER},
		folders: map[uint64][]*flarefsv1.Entry{
			1: {
				{Id: 2, Parent: 1, Name: "Docs", Kind: flarefsv1.Kind_KIND_FOLDER},
				{Id: 3, Parent: 1, Name: "Report.docx", Kind: flarefsv1.Kind_KIND_FILE, Size: 100},
			},
			2: {
				{Id: 4, Parent: 2, Name: "notes.txt", Kind: flarefsv1.Kind_KIND_FILE, Size: 5},
			},
		},
	}
}

func (v *fakeVolume) set(folder uint64, entries ...*flarefsv1.Entry) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.folders[folder] = entries
}

func (v *fakeVolume) callCount() int {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.calls
}

func (v *fakeVolume) Call(ctx context.Context, m *flarefsv1.ClientMessage) (*flarefsv1.Reply, error) {
	v.mu.Lock()
	v.calls++
	block, started, during := v.block, v.started, v.duringFn
	v.mu.Unlock()
	if started != nil {
		started <- struct{}{}
	}
	if block != nil {
		select {
		case <-block:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	if during != nil {
		during()
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	switch call := m.GetCall().(type) {
	case *flarefsv1.ClientMessage_ReadDir:
		entries, ok := v.folders[call.ReadDir.GetFolder()]
		if !ok {
			return nil, &session.RefusalError{Code: flarefsv1.Code_CODE_NOT_FOUND}
		}
		return &flarefsv1.Reply{Result: &flarefsv1.Reply_ReadDir{ReadDir: &flarefsv1.ReadDirResult{Entries: entries}}}, nil
	case *flarefsv1.ClientMessage_Lookup:
		return &flarefsv1.Reply{Result: &flarefsv1.Reply_Lookup{Lookup: &flarefsv1.LookupResult{Entry: v.root}}}, nil
	}
	return nil, errors.New("unexpected call")
}

// recorder is an Invalidator that records what it's told.
type recorder struct {
	mu      sync.Mutex
	entries []string
	inodes  []uint64
	attrs   []uint64
}

func (r *recorder) InvalidateEntry(parent uint64, name string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.entries = append(r.entries, name)
}

func (r *recorder) InvalidateInode(id uint64) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.inodes = append(r.inodes, id)
}

func (r *recorder) InvalidateAttributes(id uint64) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.attrs = append(r.attrs, id)
}

func change(kind flarefsv1.ChangeKind, id, parent uint64) []*flarefsv1.Change {
	return []*flarefsv1.Change{{Id: id, Parent: parent, Kind: kind}}
}

func TestLookup(t *testing.T) {
	tests := []struct {
		name      string
		parent    uint64
		lookup    string
		wantID    uint64
		wantErr   error
		wantCalls int
	}{
		{"found", 1, "Report.docx", 3, nil, 1},
		{"found in another case", 1, "REPORT.DOCX", 3, nil, 1},
		{"not found", 1, "Thumbs.db", 0, fs.ErrNotExist, 1},
		{"in a subfolder", 2, "notes.txt", 4, nil, 1},
	}
	// The first lookup asks the server; the other two are answered from
	// the cache.
	wantStats := func(err error) Stats {
		if err != nil {
			return Stats{NotFound: 2, Misses: 1}
		}
		return Stats{Hits: 2, Misses: 1}
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			v := newFakeVolume()
			c := New(v)
			for range 3 { // the second and third come from the cache
				e, err := c.Lookup(context.Background(), tt.parent, tt.lookup)
				if !errors.Is(err, tt.wantErr) {
					t.Fatalf("err = %v, want %v", err, tt.wantErr)
				}
				if e.ID != tt.wantID {
					t.Fatalf("ID = %d, want %d", e.ID, tt.wantID)
				}
			}
			if got := v.callCount(); got != tt.wantCalls {
				t.Errorf("%d calls, want %d", got, tt.wantCalls)
			}
			if got, want := c.Stats(), wantStats(tt.wantErr); got != want {
				t.Errorf("Stats() = %+v, want %+v", got, want)
			}
		})
	}
}

func TestLookupAnswersSiblingsFromOneListing(t *testing.T) {
	v := newFakeVolume()
	c := New(v)
	ctx := context.Background()
	if _, err := c.Lookup(ctx, 1, "Docs"); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Lookup(ctx, 1, "report.docx"); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Lookup(ctx, 1, "missing"); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal(err)
	}
	if entries, err := c.ReadDir(ctx, 1); err != nil || len(entries) != 2 {
		t.Fatalf("ReadDir = %v, %v", entries, err)
	}
	if e, err := c.GetInfo(ctx, 3); err != nil || e.Size != 100 {
		t.Fatalf("GetInfo = %v, %v", e, err)
	}
	if got := v.callCount(); got != 1 {
		t.Errorf("%d calls, want 1", got)
	}
}

func TestGetInfo(t *testing.T) {
	v := newFakeVolume()
	c := New(v)
	ctx := context.Background()

	root, err := c.GetInfo(ctx, vfs.RootID)
	if err != nil || !root.Folder || root.ID != 1 {
		t.Fatalf("root = %v, %v", root, err)
	}
	if _, err := c.GetInfo(ctx, 99); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("unknown ID: err = %v", err)
	}
	// After a lookup, an entry's attributes are refreshed by listing its
	// folder once they've been invalidated.
	if _, err := c.Lookup(ctx, 1, "Report.docx"); err != nil {
		t.Fatal(err)
	}
	v.set(1, &flarefsv1.Entry{Id: 3, Parent: 1, Name: "Report.docx", Size: 200})
	c.Apply(change(flarefsv1.ChangeKind_CHANGE_KIND_CONTENT, 3, 1))
	if e, err := c.GetInfo(ctx, 3); err != nil || e.Size != 200 {
		t.Fatalf("GetInfo after a push = %v, %v", e, err)
	}
	// A file that has gone from its folder is reported as not existing.
	v.set(1)
	c.Apply(change(flarefsv1.ChangeKind_CHANGE_KIND_INFO, 3, 1))
	if _, err := c.GetInfo(ctx, 3); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("GetInfo of a removed file: err = %v", err)
	}
}

func TestApply(t *testing.T) {
	tests := []struct {
		name        string
		change      []*flarefsv1.Change
		after       func(v *fakeVolume)
		lookup      string
		wantFound   bool
		wantSize    uint64
		wantEntries []string
		wantInodes  []uint64
	}{
		{
			name:   "created: the folder's listing is fetched again",
			change: change(flarefsv1.ChangeKind_CHANGE_KIND_CREATED, 9, 1),
			after: func(v *fakeVolume) {
				v.folders[1] = append(v.folders[1], &flarefsv1.Entry{Id: 9, Parent: 1, Name: "new.txt"})
			},
			lookup:      "new.txt",
			wantFound:   true,
			wantInodes:  []uint64{9, 1},
			wantEntries: nil,
		},
		{
			name:        "unlinked: the old name goes",
			change:      change(flarefsv1.ChangeKind_CHANGE_KIND_UNLINKED, 3, 1),
			after:       func(v *fakeVolume) { v.folders[1] = v.folders[1][:1] },
			lookup:      "Report.docx",
			wantFound:   false,
			wantEntries: []string{"Report.docx"},
			wantInodes:  []uint64{3, 1, 1},
		},
		{
			name: "renamed away: the old name goes",
			change: []*flarefsv1.Change{
				{Id: 3, Parent: 1, Kind: flarefsv1.ChangeKind_CHANGE_KIND_RENAMED_FROM},
				{Id: 3, Parent: 2, Kind: flarefsv1.ChangeKind_CHANGE_KIND_RENAMED_TO},
			},
			after: func(v *fakeVolume) {
				v.folders[1] = v.folders[1][:1]
				v.folders[2] = append(v.folders[2], &flarefsv1.Entry{Id: 3, Parent: 2, Name: "Final.docx"})
			},
			lookup:      "Report.docx",
			wantFound:   false,
			wantEntries: []string{"Report.docx"},
			wantInodes:  []uint64{3, 1, 1, 3, 2},
		},
		{
			name:   "content: the attributes are fetched again, and the name is looked up again",
			change: change(flarefsv1.ChangeKind_CHANGE_KIND_CONTENT, 3, 1),
			after: func(v *fakeVolume) {
				v.folders[1][1] = &flarefsv1.Entry{Id: 3, Parent: 1, Name: "Report.docx", Size: 300}
			},
			lookup:      "Report.docx",
			wantFound:   true,
			wantSize:    300,
			wantEntries: []string{"Report.docx"},
			wantInodes:  []uint64{3},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			v := newFakeVolume()
			c := New(v)
			rec := &recorder{}
			c.SetInvalidator(rec)
			ctx := context.Background()
			if _, err := c.Lookup(ctx, 1, "Report.docx"); err != nil {
				t.Fatal(err)
			}
			if _, err := c.ReadDir(ctx, 2); err != nil {
				t.Fatal(err)
			}
			v.mu.Lock()
			tt.after(v)
			v.mu.Unlock()
			c.Apply(tt.change)

			e, err := c.Lookup(ctx, 1, tt.lookup)
			if found := err == nil; found != tt.wantFound {
				t.Fatalf("Lookup(%q): %v, %v", tt.lookup, e, err)
			}
			if tt.wantSize != 0 && e.Size != tt.wantSize {
				t.Errorf("size = %d, want %d", e.Size, tt.wantSize)
			}
			if !slices.Equal(rec.entries, tt.wantEntries) {
				t.Errorf("entries invalidated = %v, want %v", rec.entries, tt.wantEntries)
			}
			if !slices.Equal(rec.inodes, tt.wantInodes) {
				t.Errorf("inodes invalidated = %v, want %v", rec.inodes, tt.wantInodes)
			}
		})
	}
}

func TestResetFetchesEverythingAgain(t *testing.T) {
	v := newFakeVolume()
	c := New(v)
	ctx := context.Background()
	if _, err := c.Lookup(ctx, 1, "Report.docx"); err != nil {
		t.Fatal(err)
	}
	c.Reset()
	v.set(1, &flarefsv1.Entry{Id: 3, Parent: 1, Name: "Report.docx", Size: 7})
	if e, err := c.GetInfo(ctx, 3); err != nil || e.Size != 7 {
		t.Fatalf("GetInfo after Reset = %v, %v", e, err)
	}
	if got := v.callCount(); got != 2 {
		t.Errorf("%d calls, want 2", got)
	}
}

// TestListingFetchedDuringAPushIsFetchedAgain checks that a listing whose
// fetch a push crossed, so it may predate the change, isn't stored, and is
// fetched again and stored.
func TestListingFetchedDuringAPushIsFetchedAgain(t *testing.T) {
	created := &flarefsv1.Change{Id: 9, Parent: 1, Kind: flarefsv1.ChangeKind_CHANGE_KIND_CREATED}
	withEntry := &flarefsv1.Change{Id: 9, Parent: 1, Kind: flarefsv1.ChangeKind_CHANGE_KIND_CREATED,
		Entry: &flarefsv1.Entry{Id: 9, Parent: 1, Name: "new.txt"}}
	for name, ch := range map[string]*flarefsv1.Change{"without an entry": created, "with an entry": withEntry} {
		t.Run(name, func(t *testing.T) {
			v := newFakeVolume()
			c := New(v)
			// The push arrives while the first ReadDir is in flight, so its
			// reply may predate the change.
			var once sync.Once
			v.duringFn = func() { once.Do(func() { c.Apply([]*flarefsv1.Change{ch}) }) }
			for range 2 {
				if _, err := c.Lookup(context.Background(), 1, "Report.docx"); err != nil {
					t.Fatal(err)
				}
			}
			if got := v.callCount(); got != 2 {
				t.Errorf("%d calls, want 2: the listing fetched again should have been cached", got)
			}
		})
	}
}

// TestFileFoundAcrossAResetCanBeOpened looks up a file the cache doesn't
// know while the cache is reset, as a reconnect does when a lookup is sent
// again after the connection dropped (#144). The listing is fetched again,
// so the file's attributes can be got, as an open does next.
func TestFileFoundAcrossAResetCanBeOpened(t *testing.T) {
	v := newFakeVolume()
	v.set(1, &flarefsv1.Entry{Id: 9, Parent: 1, Name: "new.txt", Kind: flarefsv1.Kind_KIND_FILE, Size: 3})
	c := New(v)
	var once sync.Once
	v.duringFn = func() { once.Do(c.Reset) }
	e, err := c.Lookup(context.Background(), 1, "new.txt")
	if err != nil {
		t.Fatalf("Lookup: %v", err)
	}
	if got, err := c.GetInfo(context.Background(), e.ID); err != nil || got.Size != 3 {
		t.Fatalf("GetInfo of the file found = %v, %v", got, err)
	}
	if got := v.callCount(); got != 2 {
		t.Errorf("%d calls, want 2", got)
	}
}

// TestListingFetchesAreBounded checks that pushes crossing every fetch of a
// listing stop the fetching after maxListingFetches, returning the last
// listing without storing it.
func TestListingFetchesAreBounded(t *testing.T) {
	v := newFakeVolume()
	c := New(v)
	v.duringFn = func() { c.Apply(change(flarefsv1.ChangeKind_CHANGE_KIND_CREATED, 9, 1)) }
	if _, err := c.Lookup(context.Background(), 1, "Report.docx"); err != nil {
		t.Fatalf("Lookup: %v", err)
	}
	if got := v.callCount(); got != maxListingFetches {
		t.Errorf("%d calls, want %d", got, maxListingFetches)
	}
}

// TestApplyWithEntries checks that changes carrying the file's entry update
// the cached listings and entries, so nothing is fetched again, and that the
// kernel is told the same as for changes without.
func TestApplyWithEntries(t *testing.T) {
	file := func(id, parent uint64, name string, size uint64) *flarefsv1.Entry {
		return &flarefsv1.Entry{Id: id, Parent: parent, Name: name, Kind: flarefsv1.Kind_KIND_FILE, Size: size}
	}
	ch := func(kind flarefsv1.ChangeKind, id, parent uint64, e *flarefsv1.Entry) *flarefsv1.Change {
		return &flarefsv1.Change{Id: id, Parent: parent, Kind: kind, Entry: e}
	}
	const (
		created = flarefsv1.ChangeKind_CHANGE_KIND_CREATED
		info    = flarefsv1.ChangeKind_CHANGE_KIND_INFO
		content = flarefsv1.ChangeKind_CHANGE_KIND_CONTENT
		from    = flarefsv1.ChangeKind_CHANGE_KIND_RENAMED_FROM
		to      = flarefsv1.ChangeKind_CHANGE_KIND_RENAMED_TO
		unlink  = flarefsv1.ChangeKind_CHANGE_KIND_UNLINKED
	)
	papers := &flarefsv1.Entry{Id: 2, Parent: 1, Name: "Papers", Kind: flarefsv1.Kind_KIND_FOLDER}
	tests := []struct {
		name    string
		changes []*flarefsv1.Change
		// root and docs are the listings of the root and of Docs (2)
		// afterwards, as name and size.
		root, docs []string
	}{
		{"created", []*flarefsv1.Change{ch(created, 9, 1, file(9, 1, "Budget.xlsx", 1))},
			[]string{"Budget.xlsx 1", "Docs 0", "Report.docx 100"}, []string{"notes.txt 5"}},
		{"created last", []*flarefsv1.Change{ch(created, 9, 1, file(9, 1, "zz.txt", 1))},
			[]string{"Docs 0", "Report.docx 100", "zz.txt 1"}, []string{"notes.txt 5"}},
		{"info", []*flarefsv1.Change{ch(info, 3, 1, file(3, 1, "Report.docx", 100))},
			[]string{"Docs 0", "Report.docx 100"}, []string{"notes.txt 5"}},
		{"content", []*flarefsv1.Change{ch(content, 3, 1, file(3, 1, "Report.docx", 300))},
			[]string{"Docs 0", "Report.docx 300"}, []string{"notes.txt 5"}},
		{"renamed in place", []*flarefsv1.Change{ch(from, 3, 1, nil), ch(to, 3, 1, file(3, 1, "Answer.docx", 100))},
			[]string{"Answer.docx 100", "Docs 0"}, []string{"notes.txt 5"}},
		{"moved to another folder", []*flarefsv1.Change{ch(from, 3, 1, nil), ch(to, 3, 2, file(3, 2, "Report.docx", 100))},
			[]string{"Docs 0"}, []string{"notes.txt 5", "Report.docx 100"}},
		{"unlinked", []*flarefsv1.Change{ch(unlink, 3, 1, nil)},
			[]string{"Docs 0"}, []string{"notes.txt 5"}},
		{"a folder renamed keeps its listing", []*flarefsv1.Change{ch(from, 2, 1, nil), ch(to, 2, 1, papers)},
			[]string{"Papers 0", "Report.docx 100"}, []string{"notes.txt 5"}},
		{
			// As Office saves, in one push, so the server's entries are all
			// as the file is at the end.
			"a temporary file renamed over the document",
			[]*flarefsv1.Change{
				ch(created, 9, 1, file(9, 1, "Report.docx", 200)),
				ch(from, 9, 1, nil),
				ch(to, 9, 1, file(9, 1, "Report.docx", 200)),
				ch(unlink, 3, 1, nil),
			},
			[]string{"Docs 0", "Report.docx 200"}, []string{"notes.txt 5"},
		},
		{
			"an entry newer than its change",
			[]*flarefsv1.Change{
				ch(created, 9, 1, file(9, 2, "x.txt", 1)),
				ch(from, 9, 1, nil),
				ch(to, 9, 2, file(9, 2, "x.txt", 1)),
			},
			[]string{"Docs 0", "Report.docx 100"}, []string{"notes.txt 5", "x.txt 1"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			listed := func(c *Cache, rec *recorder, changes []*flarefsv1.Change) {
				ctx := context.Background()
				c.SetInvalidator(rec)
				for _, folder := range []uint64{1, 2} {
					if _, err := c.ReadDir(ctx, folder); err != nil {
						t.Fatal(err)
					}
				}
				c.Apply(changes)
			}
			v := newFakeVolume()
			c := New(v)
			rec := &recorder{}
			listed(c, rec, tt.changes)
			for folder, want := range map[uint64][]string{1: tt.root, 2: tt.docs} {
				entries, err := c.ReadDir(context.Background(), folder)
				if err != nil {
					t.Fatal(err)
				}
				var got []string
				for _, e := range entries {
					got = append(got, fmt.Sprintf("%s %d", e.Name, e.Size))
				}
				if !slices.Equal(got, want) {
					t.Errorf("listing of %d = %q, want %q", folder, got, want)
				}
			}
			for _, e := range tt.changes {
				if e.GetEntry() == nil {
					continue
				}
				got, err := c.GetInfo(context.Background(), e.GetId())
				if err != nil || got.Name != e.GetEntry().GetName() || got.Size != e.GetEntry().GetSize() {
					t.Errorf("GetInfo(%d) = %+v, %v, want the pushed entry", e.GetId(), got, err)
				}
			}
			if _, err := c.Lookup(context.Background(), 1, "gone.txt"); !errors.Is(err, fs.ErrNotExist) {
				t.Errorf("Lookup of a missing name = %v, want not found", err)
			}
			if got := v.callCount(); got != 2 {
				t.Errorf("%d calls, want only the 2 first listings", got)
			}

			// The kernel is told at least what it's told for the changes
			// without their entries. It can be told more: the cache still
			// knows the names that later changes in a push are about.
			var bare []*flarefsv1.Change
			for _, e := range tt.changes {
				bare = append(bare, &flarefsv1.Change{Id: e.GetId(), Parent: e.GetParent(), Kind: e.GetKind()})
			}
			want := &recorder{}
			listed(New(newFakeVolume()), want, bare)
			for _, name := range want.entries {
				if !slices.Contains(rec.entries, name) {
					t.Errorf("entries invalidated = %v, want %q among them", rec.entries, name)
				}
			}
			for _, id := range want.inodes {
				if !slices.Contains(rec.inodes, id) {
					t.Errorf("inodes invalidated = %v, want %d among them", rec.inodes, id)
				}
			}
		})
	}
}

// TestApplyWithoutAnEntry checks that a change to a name or a file that
// carries no entry, as from an older server, drops what it changed, so it's
// fetched again.
func TestApplyWithoutAnEntry(t *testing.T) {
	for _, kind := range []flarefsv1.ChangeKind{
		flarefsv1.ChangeKind_CHANGE_KIND_CREATED,
		flarefsv1.ChangeKind_CHANGE_KIND_INFO,
		flarefsv1.ChangeKind_CHANGE_KIND_CONTENT,
		flarefsv1.ChangeKind_CHANGE_KIND_RENAMED_TO,
	} {
		t.Run(kind.String(), func(t *testing.T) {
			v := newFakeVolume()
			c := New(v)
			ctx := context.Background()
			if _, err := c.ReadDir(ctx, 1); err != nil {
				t.Fatal(err)
			}
			v.set(1,
				&flarefsv1.Entry{Id: 2, Parent: 1, Name: "Docs", Kind: flarefsv1.Kind_KIND_FOLDER},
				&flarefsv1.Entry{Id: 3, Parent: 1, Name: "Report.docx", Size: 7})
			c.Apply(change(kind, 3, 1))
			e, err := c.GetInfo(ctx, 3)
			if err != nil || e.Size != 7 {
				t.Errorf("GetInfo = %+v, %v, want the server's new entry", e, err)
			}
			if got := v.callCount(); got != 2 {
				t.Errorf("%d calls, want the folder listed again", got)
			}
		})
	}
}

func TestConcurrentLookupsShareOneListing(t *testing.T) {
	v := newFakeVolume()
	v.block = make(chan struct{})
	v.started = make(chan struct{}, 10)
	c := New(v)
	var wg sync.WaitGroup
	for _, name := range []string{"Docs", "Report.docx", "missing", "docs"} {
		wg.Go(func() { _, _ = c.Lookup(context.Background(), 1, name) })
	}
	<-v.started
	time.Sleep(20 * time.Millisecond) // let the others join the fetch
	close(v.block)
	wg.Wait()
	if got := v.callCount(); got != 1 {
		t.Errorf("%d calls, want 1", got)
	}
}

func TestErrorsPassThrough(t *testing.T) {
	v := newFakeVolume()
	c := New(v)
	_, err := c.ReadDir(context.Background(), 42)
	var r *session.RefusalError
	if !errors.As(err, &r) || r.Code != flarefsv1.Code_CODE_NOT_FOUND {
		t.Fatalf("err = %v", err)
	}
	// A failed listing isn't cached.
	v.set(42, &flarefsv1.Entry{Id: 5, Parent: 42, Name: "x"})
	if entries, err := c.ReadDir(context.Background(), 42); err != nil || len(entries) != 1 {
		t.Fatalf("second ReadDir = %v, %v", entries, err)
	}
}

func TestResolve(t *testing.T) {
	tests := []struct {
		name    string
		path    []string
		wantID  uint64
		wantErr error
	}{
		{"the root", nil, 1, nil},
		{"a folder", []string{"Docs"}, 2, nil},
		{"a file", []string{"Docs", "notes.txt"}, 4, nil},
		{"in another case", []string{"DOCS", "Notes.TXT"}, 4, nil},
		{"a name not found", []string{"Docs", "Thumbs.db"}, 0, fs.ErrNotExist},
		{"a folder not found", []string{"Nope", "x.txt"}, 0, vfs.ErrPathNotFound},
		{"a file as a folder", []string{"Report.docx", "x.txt"}, 0, vfs.ErrPathNotFound},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			v := newFakeVolume()
			c := New(v)
			calls := 0
			for i := range 2 { // the second comes from the cache
				e, err := c.Resolve(context.Background(), tt.path)
				if !errors.Is(err, tt.wantErr) || (tt.wantErr == nil) != (err == nil) {
					t.Fatalf("err = %v, want %v", err, tt.wantErr)
				}
				if tt.wantErr == fs.ErrNotExist && errors.Is(err, vfs.ErrPathNotFound) {
					t.Fatalf("err = %v: the folder exists", err)
				}
				if e.ID != tt.wantID {
					t.Fatalf("ID = %d, want %d", e.ID, tt.wantID)
				}
				if i == 0 {
					calls = v.callCount()
				}
			}
			if v.callCount() != calls {
				t.Error("resolving again made calls: want it answered from the cache")
			}
		})
	}
}

func TestCached(t *testing.T) {
	tests := []struct {
		name string
		path []string
		// resolved is what's resolved first, to cache it.
		resolved []string
		stale    uint64
		wantID   uint64
		wantOK   bool
	}{
		{"the root", nil, nil, 0, 1, true},
		{"a file resolved", []string{"Docs", "notes.txt"}, []string{"Docs", "notes.txt"}, 0, 4, true},
		{"in another case", []string{"DOCS", "Notes.TXT"}, []string{"Docs", "notes.txt"}, 0, 4, true},
		{"a folder not listed", []string{"Docs", "notes.txt"}, []string{"Docs"}, 0, 0, false},
		{"nothing resolved", []string{"Docs"}, nil, 0, 0, false},
		{"a name not found", []string{"Docs", "Thumbs.db"}, []string{"Docs", "notes.txt"}, 0, 0, false},
		{"a file as a folder", []string{"Report.docx", "x.txt"}, []string{"Report.docx"}, 0, 0, false},
		{"attributes no longer valid", []string{"Docs", "notes.txt"}, []string{"Docs", "notes.txt"}, 4, 0, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			v := newFakeVolume()
			c := New(v)
			if _, err := c.Resolve(context.Background(), tt.resolved); err != nil {
				t.Fatal(err)
			}
			if tt.stale != 0 {
				c.Stale(tt.stale)
			}
			calls := v.callCount()
			e, ok := c.Cached(tt.path)
			if ok != tt.wantOK || e.ID != tt.wantID {
				t.Errorf("Cached(%q) = %d, %t, want %d, %t", tt.path, e.ID, ok, tt.wantID, tt.wantOK)
			}
			if v.callCount() != calls {
				t.Error("made a call: want the cache alone")
			}
		})
	}
}

// observer records what a ChangeObserver is told.
type observer struct{ changes []vfs.Change }

func (o *observer) Changed(changes []vfs.Change) { o.changes = append(o.changes, changes...) }

func TestApplyTellsTheObserver(t *testing.T) {
	tests := []struct {
		name   string
		change []*flarefsv1.Change
		want   []vfs.Change
	}{
		{
			name:   "unlinked: with its old path",
			change: change(flarefsv1.ChangeKind_CHANGE_KIND_UNLINKED, 3, 1),
			want:   []vfs.Change{{Kind: vfs.ChangeUnlinked, ID: 3, Parent: 1, OldPath: []string{"Report.docx"}}},
		},
		{
			name: "a folder renamed: the old path, then none once it's gone",
			change: []*flarefsv1.Change{
				{Id: 2, Parent: 1, Kind: flarefsv1.ChangeKind_CHANGE_KIND_RENAMED_FROM},
				{Id: 2, Parent: 1, Kind: flarefsv1.ChangeKind_CHANGE_KIND_RENAMED_TO},
			},
			want: []vfs.Change{
				{Kind: vfs.ChangeRenamedFrom, ID: 2, Parent: 1, OldPath: []string{"Docs"}, Folder: true},
				{Kind: vfs.ChangeRenamedTo, ID: 2, Parent: 1, Folder: true},
			},
		},
		{
			name:   "content of a file in a folder",
			change: change(flarefsv1.ChangeKind_CHANGE_KIND_CONTENT, 4, 2),
			want:   []vfs.Change{{Kind: vfs.ChangeContent, ID: 4, Parent: 2, OldPath: []string{"Docs", "notes.txt"}}},
		},
		{
			name:   "created: nothing known of it",
			change: change(flarefsv1.ChangeKind_CHANGE_KIND_CREATED, 9, 1),
			want:   []vfs.Change{{Kind: vfs.ChangeCreated, ID: 9, Parent: 1}},
		},
		{
			name:   "a kind this client doesn't know",
			change: change(flarefsv1.ChangeKind(99), 3, 1),
			want:   []vfs.Change{{ID: 3, Parent: 1, OldPath: []string{"Report.docx"}}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := New(newFakeVolume())
			ctx := context.Background()
			if _, err := c.Lookup(ctx, 1, "Report.docx"); err != nil {
				t.Fatal(err)
			}
			if _, err := c.ReadDir(ctx, 2); err != nil {
				t.Fatal(err)
			}
			o := &observer{}
			c.SetObserver(o)
			c.Apply(tt.change)
			if !slices.EqualFunc(o.changes, tt.want, func(a, b vfs.Change) bool {
				return a.Kind == b.Kind && a.ID == b.ID && a.Parent == b.Parent &&
					slices.Equal(a.OldPath, b.OldPath) && a.Folder == b.Folder
			}) {
				t.Errorf("observed %+v, want %+v", o.changes, tt.want)
			}
		})
	}
}

// batches records how many changes a ChangeObserver is told of at once.
type batches []int

func (b *batches) Changed(changes []vfs.Change) { *b = append(*b, len(changes)) }

// TestApplyTellsTheObserverInParts checks that a catch-up of many changes
// (ADR 0048) isn't handed to an observer whole.
func TestApplyTellsTheObserverInParts(t *testing.T) {
	c := New(newFakeVolume())
	var got batches
	c.SetObserver(&got)
	c.Apply(slices.Repeat(change(flarefsv1.ChangeKind_CHANGE_KIND_INFO, 3, 1), 2*maxObserved+1))
	if want := (batches{maxObserved, maxObserved, 1}); !slices.Equal(got, want) {
		t.Errorf("told of %v at a time, want %v", got, want)
	}
}

func TestSavedInvalidatesAttributes(t *testing.T) {
	c := New(newFakeVolume())
	rec := &recorder{}
	c.SetInvalidator(rec)
	c.Saved(vfs.Entry{ID: 7, Parent: 1, Name: "a.txt"})
	if !slices.Equal(rec.attrs, []uint64{7}) || len(rec.inodes) != 0 {
		t.Errorf("attributes %v and inodes %v invalidated, want attributes of 7 alone", rec.attrs, rec.inodes)
	}
}

// TestFolderTimes checks a folder's entry, sent with a change to its names
// in a push or in the reply to this Session's own call, updates the cached
// folder, so GetInfo gives its new times without a call (#406).
func TestFolderTimes(t *testing.T) {
	ctx := context.Background()
	t1, t2, t3 := int64(1e18), int64(2e18), int64(3e18)
	docs := func(changed int64) *flarefsv1.Entry {
		return &flarefsv1.Entry{Id: 2, Parent: 1, Name: "Docs", Kind: flarefsv1.Kind_KIND_FOLDER, WrittenNs: changed, ChangedNs: changed}
	}
	root := func(changed int64) *flarefsv1.Entry {
		return &flarefsv1.Entry{Id: 1, Kind: flarefsv1.Kind_KIND_FOLDER, WrittenNs: changed, ChangedNs: changed}
	}
	created := func(folder *flarefsv1.Entry) func(c *Cache) {
		return func(c *Cache) {
			c.Apply([]*flarefsv1.Change{{Id: 9, Parent: folder.GetId(), Kind: flarefsv1.ChangeKind_CHANGE_KIND_CREATED, Folder: folder}})
		}
	}
	replied := func(folders ...*flarefsv1.Entry) func(c *Cache) {
		return func(c *Cache) { c.Folders(folders) }
	}
	tests := []struct {
		name string
		do   []func(c *Cache)
		id   uint64
		want int64
	}{
		{"pushed", []func(c *Cache){created(docs(t2))}, 2, t2},
		{"pushed for the root", []func(c *Cache){created(root(t2))}, 1, t2},
		{"in a reply", []func(c *Cache){replied(docs(t2))}, 2, t2},
		// What the server sent later wins, whatever its times: they can be
		// set by hand.
		{"a push after a reply", []func(c *Cache){replied(docs(t3)), created(docs(t2))}, 2, t2},
		{"a reply after a push", []func(c *Cache){created(docs(t3)), replied(docs(t2))}, 2, t2},
		// The cache has Docs under the root; this places it elsewhere.
		{"one placed elsewhere", []func(c *Cache){replied(&flarefsv1.Entry{Id: 2, Parent: 5, Name: "Docs", Kind: flarefsv1.Kind_KIND_FOLDER, ChangedNs: t2, WrittenNs: t2})}, 2, t1},
		{"a file's", []func(c *Cache){replied(&flarefsv1.Entry{Id: 3, Parent: 1, Name: "Report.docx", Kind: flarefsv1.Kind_KIND_FILE, ChangedNs: t2, WrittenNs: t2})}, 3, t1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			v := newFakeVolume()
			v.root = root(t1)
			v.set(1, docs(t1), &flarefsv1.Entry{Id: 3, Parent: 1, Name: "Report.docx", Kind: flarefsv1.Kind_KIND_FILE, WrittenNs: t1, ChangedNs: t1})
			c := New(v)
			if _, err := c.GetInfo(ctx, 1); err != nil {
				t.Fatal(err)
			}
			if _, err := c.Lookup(ctx, 1, "Docs"); err != nil {
				t.Fatal(err)
			}
			for _, do := range tt.do {
				do(c)
			}
			calls := v.callCount()
			e, err := c.GetInfo(ctx, tt.id)
			if err != nil {
				t.Fatal(err)
			}
			if got := e.Written.UnixNano(); got != tt.want || e.Changed.UnixNano() != tt.want {
				t.Errorf("written %d, changed %d; want %d", got, e.Changed.UnixNano(), tt.want)
			}
			if v.callCount() != calls {
				t.Errorf("GetInfo made %d calls, want none", v.callCount()-calls)
			}
		})
	}
}
