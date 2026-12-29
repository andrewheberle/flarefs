package meta

import (
	"context"
	"errors"
	"io/fs"
	"slices"
	"testing"

	flarefsv1 "github.com/andrewheberle/flarefs/client/internal/gen/flarefs/v1"
	"github.com/andrewheberle/flarefs/client/internal/vfs"
)

func TestPath(t *testing.T) {
	tests := []struct {
		name string
		// before runs after notes.txt has been looked up.
		before    func(c *Cache, v *fakeVolume)
		id        uint64
		want      []string
		wantErr   error
		wantCalls int
	}{
		{"the root", func(*Cache, *fakeVolume) {}, vfs.RootID, nil, nil, 2},
		{"a file", func(*Cache, *fakeVolume) {}, 4, []string{"Docs", "notes.txt"}, nil, 2},
		{"a folder", func(*Cache, *fakeVolume) {}, 2, []string{"Docs"}, nil, 2},
		{"never seen", func(*Cache, *fakeVolume) {}, 99, nil, fs.ErrNotExist, 2},
		{"after a reconnect the names stay known", func(c *Cache, _ *fakeVolume) { c.Reset() }, 4, []string{"Docs", "notes.txt"}, nil, 2},
		{"renamed elsewhere: its folder is listed again", func(c *Cache, v *fakeVolume) {
			v.set(1,
				&flarefsv1.Entry{Id: 2, Parent: 1, Name: "Papers", Kind: flarefsv1.Kind_KIND_FOLDER},
				&flarefsv1.Entry{Id: 3, Parent: 1, Name: "Report.docx", Kind: flarefsv1.Kind_KIND_FILE})
			c.Apply(change(flarefsv1.ChangeKind_CHANGE_KIND_RENAMED_TO, 2, 1))
		}, 4, []string{"Papers", "notes.txt"}, nil, 3},
		{"removed elsewhere: its folder's listing says so", func(c *Cache, v *fakeVolume) {
			v.set(2)
			c.Apply(change(flarefsv1.ChangeKind_CHANGE_KIND_UNLINKED, 4, 2))
		}, 4, nil, fs.ErrNotExist, 2},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			v := newFakeVolume()
			c := New(v)
			ctx := context.Background()
			if _, err := c.Lookup(ctx, 1, "Docs"); err != nil {
				t.Fatal(err)
			}
			if _, err := c.Lookup(ctx, 2, "notes.txt"); err != nil {
				t.Fatal(err)
			}
			tt.before(c, v)
			got, err := c.Path(ctx, tt.id)
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("err = %v, want %v", err, tt.wantErr)
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("Path = %q, want %q", got, tt.want)
			}
			if n := v.callCount(); n != tt.wantCalls {
				t.Errorf("%d calls, want %d", n, tt.wantCalls)
			}
		})
	}
}

// TestPathWith checks that PathWith makes its calls with the function it's
// given, fails as that does, and lists a folder again if a push came after the
// listing was read, which may predate it.
func TestPathWith(t *testing.T) {
	v := newFakeVolume()
	c := New(v)
	if _, err := c.Lookup(t.Context(), 1, "Docs"); err != nil {
		t.Fatal(err)
	}
	rename := func(name string) {
		v.set(1, &flarefsv1.Entry{Id: 2, Parent: 1, Name: name, Kind: flarefsv1.Kind_KIND_FOLDER})
		c.Apply(change(flarefsv1.ChangeKind_CHANGE_KIND_RENAMED_TO, 2, 1))
	}
	rename("Papers")
	before := v.callCount()
	refused := errors.New("the connection is down")
	if _, err := c.PathWith(t.Context(), 2, func(context.Context, *flarefsv1.ClientMessage) (*flarefsv1.Reply, error) {
		return nil, refused
	}); !errors.Is(err, refused) || v.callCount() != before {
		t.Errorf("err = %v after %d other calls, want %v after none", err, v.callCount()-before, refused)
	}
	calls := 0
	got, err := c.PathWith(t.Context(), 2, func(ctx context.Context, m *flarefsv1.ClientMessage) (*flarefsv1.Reply, error) {
		calls++
		reply, err := v.Call(ctx, m)
		if calls == 1 {
			rename("Archive")
		}
		return reply, err
	})
	if err != nil || !slices.Equal(got, []string{"Archive"}) || calls != 2 {
		t.Errorf("PathWith = %q, %v after %d calls, want Archive after 2", got, err, calls)
	}
}

func TestOwnChanges(t *testing.T) {
	file := func(id, parent uint64, name string) vfs.Entry {
		return vfs.Entry{ID: id, Parent: parent, Name: name}
	}
	tests := []struct {
		name   string
		change func(c *Cache)
		// want is the root's listing afterwards, answered from the cache.
		want []string
		// gone are names that must now be not found.
		gone []string
	}{
		{"created", func(c *Cache) { c.Created(file(9, 1, "Budget.xlsx")) }, []string{"Budget.xlsx", "Docs", "Report.docx"}, nil},
		{"created last", func(c *Cache) { c.Created(file(9, 1, "zz.txt")) }, []string{"Docs", "Report.docx", "zz.txt"}, nil},
		{"created elsewhere", func(c *Cache) { c.Created(file(9, 2, "x.txt")) }, []string{"Docs", "Report.docx"}, []string{"x.txt"}},
		{"removed", func(c *Cache) { c.Removed(1, "REPORT.DOCX") }, []string{"Docs"}, []string{"Report.docx"}},
		{"renamed in place", func(c *Cache) { c.Moved(1, "Report.docx", file(3, 1, "Answer.docx")) },
			[]string{"Answer.docx", "Docs"}, []string{"Report.docx"}},
		{"moved out", func(c *Cache) { c.Moved(1, "Report.docx", file(3, 2, "Report.docx")) }, []string{"Docs"}, []string{"Report.docx"}},
		{"moved in", func(c *Cache) { c.Moved(2, "notes.txt", file(4, 1, "notes.txt")) },
			[]string{"Docs", "notes.txt", "Report.docx"}, nil},
		{"moved onto another", func(c *Cache) { c.Moved(2, "notes.txt", file(4, 1, "Report.docx")) },
			[]string{"Docs", "Report.docx"}, nil},
		{"updated", func(c *Cache) { c.Updated(vfs.Entry{ID: 3, Parent: 1, Name: "Report.docx", Size: 7}) },
			[]string{"Docs", "Report.docx"}, nil},
		{"renamed through a Handle", func(c *Cache) { c.Renamed(file(3, 1, "Answer.docx")) },
			[]string{"Answer.docx", "Docs"}, []string{"Report.docx"}},
		{"renamed in", func(c *Cache) { c.Renamed(file(4, 1, "notes.txt")) },
			[]string{"Docs", "notes.txt", "Report.docx"}, nil},
		{"renamed onto another", func(c *Cache) { c.Renamed(file(4, 1, "Report.docx")) },
			[]string{"Docs", "Report.docx"}, nil},
		{"a folder renamed", func(c *Cache) { c.Renamed(vfs.Entry{ID: 2, Parent: 1, Name: "Papers", Folder: true}) },
			[]string{"Papers", "Report.docx"}, []string{"Docs"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			v := newFakeVolume()
			c := New(v)
			ctx := context.Background()
			if _, err := c.ReadDir(ctx, 1); err != nil {
				t.Fatal(err)
			}
			if _, err := c.ReadDir(ctx, 2); err != nil {
				t.Fatal(err)
			}
			tt.change(c)
			calls := v.callCount()
			entries, err := c.ReadDir(ctx, 1)
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, e := range entries {
				got = append(got, e.Name)
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("listing %q, want %q", got, tt.want)
			}
			for _, name := range tt.gone {
				if _, err := c.Lookup(ctx, 1, name); !errors.Is(err, fs.ErrNotExist) {
					t.Errorf("%s: err = %v, want not found", name, err)
				}
			}
			for _, e := range entries {
				if got, err := c.Lookup(ctx, 1, e.Name); err != nil || got.ID != e.ID {
					t.Errorf("Lookup(%s) = %v, %v", e.Name, got, err)
				}
			}
			if _, err := c.ReadDir(ctx, 2); err != nil {
				t.Fatal(err)
			}
			if n := v.callCount(); n != calls {
				t.Errorf("%d more calls, want none: the change should update the cache", n-calls)
			}
		})
	}
}

// TestRenamedFolderKeepsItsListing checks that a folder this Session renames
// or moves, by either kind of rename, is still listed from the cache, with
// what's in it as it is by now (#933).
func TestRenamedFolderKeepsItsListing(t *testing.T) {
	const docs, old, archive = 2, 5, 6
	folder := func(id, parent uint64, name string) *flarefsv1.Entry {
		return &flarefsv1.Entry{Id: id, Parent: parent, Name: name, Kind: flarefsv1.Kind_KIND_FOLDER}
	}
	file := func(id, parent uint64, name string) *flarefsv1.Entry {
		return &flarefsv1.Entry{Id: id, Parent: parent, Name: name, Kind: flarefsv1.Kind_KIND_FILE}
	}
	// Another Session puts new.txt in Docs.
	created := []*flarefsv1.Change{{Id: 11, Parent: docs, Kind: flarefsv1.ChangeKind_CHANGE_KIND_CREATED, Entry: file(11, docs, "new.txt")}}
	nothing := func(*Cache) {}
	inPlace, moved := folder(docs, 1, "Papers"), folder(docs, archive, "Docs")

	tests := []struct {
		name string
		to   *flarefsv1.Entry
		// unlisted leaves Docs out of the listings cached first.
		unlisted bool
		// before and after run on either side of the rename's reply.
		before, after func(c *Cache)
		// want is Docs's listing afterwards, and calls how many it takes.
		want  []string
		calls int
	}{
		{"renamed", inPlace, false, nothing, nothing, []string{"notes.txt", "Old"}, 0},
		{"renamed to another case", folder(docs, 1, "DOCS"), false, nothing, nothing, []string{"notes.txt", "Old"}, 0},
		{"moved", moved, false, nothing, nothing, []string{"notes.txt", "Old"}, 0},
		{"onto an empty folder", folder(docs, 1, "Archive"), false, nothing, nothing, []string{"notes.txt", "Old"}, 0},
		{"onto an empty folder, never listed", folder(docs, 1, "Archive"), true, nothing, nothing, []string{"new.txt", "notes.txt", "Old"}, 1},
		{"a push about a name in it before", inPlace, false, func(c *Cache) { c.Apply(created) }, nothing,
			[]string{"new.txt", "notes.txt", "Old"}, 0},
		{"a push about a name in it after", inPlace, false, nothing, func(c *Cache) { c.Apply(created) },
			[]string{"new.txt", "notes.txt", "Old"}, 0},
		{"never listed", inPlace, true, nothing, nothing, []string{"new.txt", "notes.txt", "Old"}, 1},
		{"its listing stale", inPlace, false, func(c *Cache) { c.StaleListing(docs) }, nothing,
			[]string{"new.txt", "notes.txt", "Old"}, 1},
		{"its listing dropped by a push with no entry", inPlace, false,
			func(c *Cache) { c.Apply(change(flarefsv1.ChangeKind_CHANGE_KIND_CREATED, 11, docs)) }, nothing,
			[]string{"new.txt", "notes.txt", "Old"}, 1},
	}
	renames := []struct {
		name   string
		record func(c *Cache, e vfs.Entry)
	}{
		{"by name", func(c *Cache, e vfs.Entry) { c.Moved(1, "Docs", e) }},
		{"through a Handle", func(c *Cache, e vfs.Entry) { c.Renamed(e) }},
	}
	for _, r := range renames {
		for _, tt := range tests {
			t.Run(r.name+"/"+tt.name, func(t *testing.T) {
				v := newFakeVolume()
				v.set(1, folder(archive, 1, "Archive"), folder(docs, 1, "Docs"))
				v.set(docs, file(4, docs, "notes.txt"), folder(old, docs, "Old"))
				v.set(old, file(7, old, "a.txt"))
				v.set(archive)
				c := New(v)
				ctx := context.Background()
				for _, id := range []uint64{1, docs, old, archive} {
					if id == docs && tt.unlisted {
						continue
					}
					if _, err := c.ReadDir(ctx, id); err != nil {
						t.Fatal(err)
					}
				}
				// What the server says from now on.
				v.set(docs, file(11, docs, "new.txt"), file(4, docs, "notes.txt"), folder(old, docs, "Old"))

				tt.before(c)
				r.record(c, EntryOf(tt.to))
				tt.after(c)

				calls := v.callCount()
				if e, err := c.Lookup(ctx, tt.to.GetParent(), tt.to.GetName()); err != nil || e.ID != docs {
					t.Errorf("Lookup(%s) = %v, %v, want the renamed folder", tt.to.GetName(), e, err)
				}
				entries, err := c.ReadDir(ctx, docs)
				if err != nil {
					t.Fatal(err)
				}
				var got []string
				for _, e := range entries {
					got = append(got, e.Name)
				}
				if !slices.Equal(got, tt.want) {
					t.Errorf("listing %q, want %q", got, tt.want)
				}
				if e, err := c.Lookup(ctx, docs, "notes.txt"); err != nil || e.ID != 4 {
					t.Errorf("Lookup(notes.txt) = %v, %v", e, err)
				}
				if e, err := c.Lookup(ctx, old, "a.txt"); err != nil || e.ID != 7 {
					t.Errorf("Lookup(a.txt), in a folder inside it = %v, %v", e, err)
				}
				if n := v.callCount() - calls; n != tt.calls {
					t.Errorf("%d calls, want %d", n, tt.calls)
				}
			})
		}
	}
}

// TestCreatedFolder checks that a folder just made is known to be empty,
// until something says otherwise.
func TestCreatedFolder(t *testing.T) {
	folder := vfs.Entry{ID: 9, Parent: 1, Name: "New", Folder: true}
	child := &flarefsv1.Entry{Id: 11, Parent: 9, Name: "a.txt", Kind: flarefsv1.Kind_KIND_FILE}
	tests := []struct {
		name string
		// then runs once the reply is recorded.
		then func(c *Cache)
		// found is whether a.txt is, and calls how many finding out takes.
		found bool
		calls int
	}{
		{"nothing since", func(*Cache) {}, false, 0},
		{"another of this Session's creates in it", func(c *Cache) {
			c.Created(vfs.Entry{ID: 11, Parent: 9, Name: "a.txt"})
		}, true, 0},
		{"a push about a name in it", func(c *Cache) {
			c.Apply([]*flarefsv1.Change{{Id: 11, Parent: 9, Kind: flarefsv1.ChangeKind_CHANGE_KIND_CREATED, Entry: child}})
		}, true, 0},
		{"a reset", func(c *Cache) { c.Reset() }, true, 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			v := newFakeVolume()
			// Another Session put a.txt in the new folder.
			v.set(9, child)
			c := New(v)
			ctx := context.Background()
			if _, err := c.ReadDir(ctx, 1); err != nil {
				t.Fatal(err)
			}
			// The Open made New.
			v.set(1, append(slices.Clone(v.folders[1]), &flarefsv1.Entry{Id: 9, Parent: 1, Name: "New", Kind: flarefsv1.Kind_KIND_FOLDER})...)
			c.CreatedFolder(folder)
			tt.then(c)
			calls := v.callCount()
			e, err := c.Lookup(ctx, 9, "a.txt")
			switch {
			case !tt.found && !errors.Is(err, fs.ErrNotExist):
				t.Errorf("a.txt: %v, %v: want not found, from the empty listing", e, err)
			case tt.found && (err != nil || e.ID != 11):
				t.Errorf("a.txt: %v, %v: want the file another Session made", e, err)
			}
			if got := v.callCount() - calls; got != tt.calls {
				t.Errorf("%d calls, want %d", got, tt.calls)
			}
			if e, err := c.Lookup(ctx, 1, "new"); err != nil || e.ID != 9 {
				t.Errorf("New is %v, %v", e, err)
			}
		})
	}
}

func TestUpdatedSize(t *testing.T) {
	v := newFakeVolume()
	c := New(v)
	ctx := context.Background()
	if _, err := c.Lookup(ctx, 1, "Report.docx"); err != nil {
		t.Fatal(err)
	}
	c.Updated(vfs.Entry{ID: 3, Parent: 1, Name: "Report.docx", Size: 7})
	if e, err := c.GetInfo(ctx, 3); err != nil || e.Size != 7 {
		t.Errorf("GetInfo = %v, %v", e, err)
	}
}

// TestStaleKeepsListing checks that dropping an entry whose file may have
// gone keeps the listing of its folder, so lookups of the folder's other
// names are still answered without a call (#509).
func TestStaleKeepsListing(t *testing.T) {
	tests := []struct {
		name    string
		pending bool
		stale   func(c *Cache)
	}{
		{"Stale", false, func(c *Cache) { c.Stale(4) }},
		{"StaleIfDeletePending", true, func(c *Cache) { c.StaleIfDeletePending(4) }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			v := newFakeVolume()
			v.set(2, &flarefsv1.Entry{Id: 4, Parent: 2, Name: "notes.txt", Kind: flarefsv1.Kind_KIND_FILE, DeletePending: tt.pending},
				&flarefsv1.Entry{Id: 6, Parent: 2, Name: "plan.txt", Kind: flarefsv1.Kind_KIND_FILE})
			c := New(v)
			ctx := context.Background()
			if _, err := c.Lookup(ctx, 2, "notes.txt"); err != nil {
				t.Fatal(err)
			}
			// The server has removed it since.
			v.set(2, &flarefsv1.Entry{Id: 6, Parent: 2, Name: "plan.txt", Kind: flarefsv1.Kind_KIND_FILE})
			tt.stale(c)
			calls := v.callCount()
			if e, err := c.Lookup(ctx, 2, "plan.txt"); err != nil || e.ID != 6 {
				t.Errorf("Lookup(plan.txt) = %v, %v", e, err)
			}
			if _, err := c.Lookup(ctx, 2, "missing.txt"); !errors.Is(err, fs.ErrNotExist) {
				t.Errorf("Lookup(missing.txt) = %v, want not found", err)
			}
			if n := v.callCount() - calls; n != 0 {
				t.Errorf("%d calls for the folder's other names, want none", n)
			}
			if _, err := c.Lookup(ctx, 2, "notes.txt"); !errors.Is(err, fs.ErrNotExist) {
				t.Errorf("Lookup(notes.txt) = %v, want not found", err)
			}
			if n := v.callCount() - calls; n != 1 {
				t.Errorf("%d calls for the dropped name, want 1", n)
			}
		})
	}
}

// TestDeleted checks that a file this Session alone had open, and deleted,
// goes from the cache by its ID, with no call to find that out, and that a
// file put at its name since stays (#509).
func TestDeleted(t *testing.T) {
	tests := []struct {
		name   string
		before func(c *Cache)
		// want is Docs' listing afterwards.
		want []string
	}{
		{"listed", func(*Cache) {}, nil},
		{"its name taken since", func(c *Cache) {
			c.Created(vfs.Entry{ID: 9, Parent: 2, Name: "NOTES.txt"})
		}, []string{"NOTES.txt"}},
		{"its entry dropped", func(c *Cache) { c.Stale(4) }, nil},
		{"removed already", func(c *Cache) { c.Removed(2, "notes.txt") }, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			v := newFakeVolume()
			c := New(v)
			ctx := context.Background()
			if _, err := c.ReadDir(ctx, 2); err != nil {
				t.Fatal(err)
			}
			tt.before(c)
			v.set(2) // the server removed it, and says nothing
			calls := v.callCount()
			c.Deleted(4)
			c.Deleted(4) // again, as the Release is answered
			entries, err := c.ReadDir(ctx, 2)
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, e := range entries {
				got = append(got, e.Name)
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("listing %q, want %q", got, tt.want)
			}
			if _, err := c.GetInfo(ctx, 4); !errors.Is(err, fs.ErrNotExist) {
				t.Errorf("GetInfo(4) = %v, want not found", err)
			}
			if n := v.callCount() - calls; n != 0 {
				t.Errorf("%d calls, want none", n)
			}
		})
	}
}

func TestStale(t *testing.T) {
	tests := []struct {
		name  string
		stale func(c *Cache)
		// calls is how many calls looking up notes.txt and Report.docx
		// take after, and seesNew whether a name added to Docs since is
		// found.
		calls   int
		seesNew bool
		// pending has notes.txt Delete pending when it's cached.
		pending bool
	}{
		{"an entry", func(c *Cache) { c.Stale(4) }, 1, true, false},
		{"a folder by its path", func(c *Cache) { c.StaleFolder([]string{"docs"}) }, 1, true, false},
		{"the root", func(c *Cache) { c.StaleFolder(nil) }, 1, false, false},
		{"a folder not known", func(c *Cache) { c.StaleFolder([]string{"Nope", "x"}) }, 0, false, false},
		{"an entry Delete pending", func(c *Cache) { c.StaleIfDeletePending(4) }, 1, true, true},
		{"an entry not Delete pending", func(c *Cache) { c.StaleIfDeletePending(4) }, 0, false, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			v := newFakeVolume()
			c := New(v)
			ctx := context.Background()
			if tt.pending {
				v.set(2, &flarefsv1.Entry{Id: 4, Parent: 2, Name: "notes.txt", Kind: flarefsv1.Kind_KIND_FILE, DeletePending: true})
			}
			if _, err := c.Lookup(ctx, 2, "notes.txt"); err != nil {
				t.Fatal(err)
			}
			if _, err := c.Lookup(ctx, 1, "Report.docx"); err != nil {
				t.Fatal(err)
			}
			// What's there now, which only a call finds.
			v.set(2, &flarefsv1.Entry{Id: 4, Parent: 2, Name: "notes.txt", Kind: flarefsv1.Kind_KIND_FILE, Size: 9},
				&flarefsv1.Entry{Id: 5, Parent: 2, Name: "~$notes.txt", Kind: flarefsv1.Kind_KIND_FILE})
			calls := v.callCount()
			tt.stale(c)
			if _, err := c.Lookup(ctx, 2, "notes.txt"); err != nil {
				t.Fatal(err)
			}
			if _, err := c.Lookup(ctx, 1, "Report.docx"); err != nil {
				t.Fatal(err)
			}
			if n := v.callCount() - calls; n != tt.calls {
				t.Errorf("%d calls, want %d", n, tt.calls)
			}
			if _, err := c.Lookup(ctx, 2, "~$notes.txt"); tt.seesNew != (err == nil) {
				t.Errorf("Lookup of the name added since = %v, want it found: %t", err, tt.seesNew)
			}
		})
	}
}

// TestStaleListing checks that a listing Deleted took a file from is asked
// for again after StaleListing, and finds the file if it's still there.
func TestStaleListing(t *testing.T) {
	v := newFakeVolume()
	c := New(v)
	ctx := context.Background()
	if _, err := c.ReadDir(ctx, 2); err != nil {
		t.Fatal(err)
	}
	folder, ok := c.Deleted(4)
	if !ok || folder != 2 {
		t.Fatalf("Deleted = %d, %t; want 2, true", folder, ok)
	}
	if _, ok := c.Deleted(4); ok {
		t.Error("Deleted again removed something")
	}
	c.StaleListing(folder)
	calls := v.callCount()
	if e, err := c.Lookup(ctx, 2, "notes.txt"); err != nil || e.ID != 4 {
		t.Errorf("Lookup = %+v, %v; want the file the server still has", e, err)
	}
	if n := v.callCount() - calls; n != 1 {
		t.Errorf("%d calls, want 1", n)
	}
}
