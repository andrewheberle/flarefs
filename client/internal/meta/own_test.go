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
		{"removed elsewhere", func(c *Cache, v *fakeVolume) {
			v.set(2)
			c.Apply(change(flarefsv1.ChangeKind_CHANGE_KIND_UNLINKED, 4, 2))
		}, 4, nil, fs.ErrNotExist, 3},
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
			if n := v.callCount(); n != calls {
				t.Errorf("%d more calls, want none: the change should update the cache", n-calls)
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
