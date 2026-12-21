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

func TestCreatedFolder(t *testing.T) {
	folder := vfs.Entry{ID: 9, Parent: 1, Name: "New", Folder: true}
	child := &flarefsv1.Entry{Id: 11, Parent: 9, Name: "a.txt", Kind: flarefsv1.Kind_KIND_FILE}
	tests := []struct {
		name string
		// between runs after the Open is sent and before its reply is
		// recorded.
		between func(c *Cache)
		// listed is set if the cache answers for the folder by itself.
		listed bool
	}{
		{"nothing in between", func(*Cache) {}, true},
		{"the reply's folders", func(c *Cache) {
			// The reply names the folder it put New in, with its new
			// times, before it reaches the caller (#406).
			c.Folders([]*flarefsv1.Entry{{Id: 1, Kind: flarefsv1.Kind_KIND_FOLDER}})
		}, true},
		{"another of this Session's creates in it", func(c *Cache) {
			c.Created(vfs.Entry{ID: 11, Parent: 9, Name: "a.txt"})
		}, false},
		{"a push about a name in it", func(c *Cache) {
			c.Apply([]*flarefsv1.Change{{Id: 11, Parent: 9, Kind: flarefsv1.ChangeKind_CHANGE_KIND_CREATED, Entry: child}})
		}, false},
		{"a reconnect", func(c *Cache) { c.Reset() }, false},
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
			since := c.Moves()
			tt.between(c)
			c.CreatedFolder(folder, since)
			calls := v.callCount()
			e, err := c.Lookup(ctx, 9, "a.txt")
			switch {
			case tt.listed && !errors.Is(err, fs.ErrNotExist):
				t.Errorf("a.txt: %v, %v: want not found, from the empty listing", e, err)
			case !tt.listed && (err != nil || e.ID != 11):
				t.Errorf("a.txt: %v, %v: want the file another Session made", e, err)
			}
			if got, want := v.callCount()-calls, 1; tt.listed && got != 0 {
				t.Errorf("%d calls, want none", got)
			} else if !tt.listed && got > want {
				t.Errorf("%d calls, want at most %d", got, want)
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
