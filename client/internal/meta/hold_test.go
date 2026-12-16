package meta

import (
	"errors"
	"io/fs"
	"testing"

	flarefsv1 "github.com/andrewheberle/flarefs/client/internal/gen/flarefs/v1"
	"github.com/andrewheberle/flarefs/client/internal/vfs"
)

// TestHold checks that a held file that loses its name is still answered,
// with no call, until it's let go.
func TestHold(t *testing.T) {
	tests := []struct {
		name string
		lose func(v *fakeVolume, c *Cache)
		// calls is how many the first answer may make.
		calls int
	}{
		{"removed", func(_ *fakeVolume, c *Cache) { c.Removed(1, "Report.docx") }, 0},
		{"replaced", func(_ *fakeVolume, c *Cache) {
			c.Moved(2, "notes.txt", vfs.Entry{ID: 4, Parent: 1, Name: "Report.docx"})
		}, 0},
		{"removed, its folder not listed", func(_ *fakeVolume, c *Cache) {
			c.StaleFolder(nil)
			c.Removed(1, "Report.docx")
		}, 0},
		{"removed by another Session", func(_ *fakeVolume, c *Cache) {
			c.Apply(change(flarefsv1.ChangeKind_CHANGE_KIND_UNLINKED, 3, 1))
		}, 0},
		{"removed while the Session was down", func(v *fakeVolume, c *Cache) {
			v.set(1, &flarefsv1.Entry{Id: 2, Parent: 1, Name: "Docs", Kind: flarefsv1.Kind_KIND_FOLDER})
			c.Reset()
		}, 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			v := newFakeVolume()
			c := New(v)
			ctx := t.Context()
			e, err := c.Lookup(ctx, 1, "Report.docx")
			if err != nil {
				t.Fatal(err)
			}
			// Opened twice.
			c.Hold(e)
			c.Hold(e)
			tt.lose(v, c)

			before := v.callCount()
			for range 3 {
				got, err := c.GetInfo(ctx, 3)
				if err != nil || got.ID != 3 || got.Size != 100 || got.Name != "" || got.Parent != 0 {
					t.Fatalf("GetInfo = %+v, %v, want it with no name", got, err)
				}
			}
			if n := v.callCount() - before; n != tt.calls {
				t.Errorf("%d calls, want %d", n, tt.calls)
			}

			// A Commit's reply describes it without a name.
			c.Updated(vfs.Entry{ID: 3, Size: 7})
			c.Unhold(3)
			if got, err := c.GetInfo(ctx, 3); err != nil || got.Size != 7 {
				t.Errorf("GetInfo after a Commit = %+v, %v, want size 7", got, err)
			}
			c.Unhold(3)
			before = v.callCount()
			if got, err := c.GetInfo(ctx, 3); !errors.Is(err, fs.ErrNotExist) {
				t.Errorf("GetInfo once let go = %+v, %v, want not found", got, err)
			}
			if n := v.callCount() - before; n != 0 {
				t.Errorf("%d calls once let go, want none", n)
			}
		})
	}
}

// TestHoldFollowsARename checks that a held file that still has a name is
// answered from where it is.
func TestHoldFollowsARename(t *testing.T) {
	v := newFakeVolume()
	c := New(v)
	ctx := t.Context()
	e, err := c.Lookup(ctx, 1, "Report.docx")
	if err != nil {
		t.Fatal(err)
	}
	c.Hold(e)
	v.set(1)
	v.set(2, &flarefsv1.Entry{Id: 3, Parent: 2, Name: "Answer.docx", Size: 200})
	c.Apply([]*flarefsv1.Change{
		{Id: 3, Parent: 1, Kind: flarefsv1.ChangeKind_CHANGE_KIND_RENAMED_FROM},
		{Id: 3, Parent: 2, Kind: flarefsv1.ChangeKind_CHANGE_KIND_RENAMED_TO},
	})
	if got, err := c.GetInfo(ctx, 3); err != nil || got.Name != "Answer.docx" || got.Size != 200 {
		t.Errorf("GetInfo = %+v, %v, want Answer.docx of 200 bytes", got, err)
	}
	c.Unhold(3)
	if got, err := c.GetInfo(ctx, 3); err != nil || got.Name != "Answer.docx" {
		t.Errorf("GetInfo once let go = %+v, %v, want Answer.docx", got, err)
	}
}
