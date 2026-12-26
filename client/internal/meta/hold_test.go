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
				if cached, ok := c.CachedInfo(3); !ok || cached != got {
					t.Fatalf("CachedInfo = %+v, %t, want what GetInfo answers", cached, ok)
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
			if got, ok := c.CachedInfo(3); ok {
				t.Errorf("CachedInfo once let go = %+v, want nothing", got)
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

// TestCachedInfo checks that CachedInfo answers from what's still valid, and
// never asks the server. An open file whose entry was invalidated has
// attributes as they were last known, which aren't an answer.
func TestCachedInfo(t *testing.T) {
	tests := []struct {
		name   string
		then   func(c *Cache, e vfs.Entry)
		wantOK bool
		want   uint64 // the size
	}{
		{"cached", func(*Cache, vfs.Entry) {}, true, 100},
		{"saved since", func(c *Cache, e vfs.Entry) { e.Size = 7; c.Saved(e) }, true, 7},
		{"invalidated", func(c *Cache, _ vfs.Entry) { c.Stale(3) }, false, 0},
		{"invalidated while open", func(c *Cache, e vfs.Entry) { c.Hold(e); c.Stale(3) }, false, 0},
		{"removed", func(c *Cache, _ vfs.Entry) { c.Removed(1, "Report.docx") }, false, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			v := newFakeVolume()
			c := New(v)
			if _, ok := c.CachedInfo(3); ok {
				t.Error("answered for a file it doesn't know")
			}
			e, err := c.Lookup(t.Context(), 1, "Report.docx")
			if err != nil {
				t.Fatal(err)
			}
			tt.then(c, e)
			calls, stats := v.callCount(), c.Stats()
			got, ok := c.CachedInfo(3)
			if ok != tt.wantOK || got.Size != tt.want {
				t.Errorf("CachedInfo = %+v, %t, want size %d, %t", got, ok, tt.want, tt.wantOK)
			}
			if v.callCount() != calls || c.Stats() != stats {
				t.Error("made a call, or was counted in Stats: want neither")
			}
		})
	}
}

// TestAmend checks that Amend changes only what it's told to of the entry as
// it is by then, and leaves one that's to be asked for again.
func TestAmend(t *testing.T) {
	seven := func(e *vfs.Entry) { e.Size = 7 }
	tests := []struct {
		name string
		then func(c *Cache, e vfs.Entry)
		want vfs.Entry // its name, size and attributes
	}{
		{"cached", func(*Cache, vfs.Entry) {}, vfs.Entry{Name: "Report.docx", Size: 7}},
		{"changed since", func(c *Cache, e vfs.Entry) { e.Attributes = 1; c.Updated(e) }, vfs.Entry{Name: "Report.docx", Size: 7, Attributes: 1}},
		{"invalidated", func(c *Cache, _ vfs.Entry) { c.Stale(3) }, vfs.Entry{Name: "Report.docx", Size: 100}},
		{"open, with no name", func(c *Cache, e vfs.Entry) { c.Hold(e); c.Removed(1, "Report.docx") }, vfs.Entry{Size: 7}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := New(newFakeVolume())
			e, err := c.Lookup(t.Context(), 1, "Report.docx")
			if err != nil {
				t.Fatal(err)
			}
			tt.then(c, e)
			c.Amend(3, seven)
			got, err := c.GetInfo(t.Context(), 3)
			if err != nil || got.Name != tt.want.Name || got.Size != tt.want.Size || got.Attributes != tt.want.Attributes {
				t.Errorf("GetInfo = %+v, %v, want %+v", got, err, tt.want)
			}
		})
	}
}
