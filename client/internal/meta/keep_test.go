package meta

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"slices"
	"testing"
	"time"

	flarefsv1 "github.com/andrewheberle/flarefs/client/internal/gen/flarefs/v1"
	"github.com/andrewheberle/flarefs/client/internal/vfs"
)

// TestKeptListingsAnswerWithoutCalls checks that what one Cache's listings
// say, loaded into another, is answered without a call: names found and
// not found, listings, and attributes, the root's included.
func TestKeptListingsAnswerWithoutCalls(t *testing.T) {
	ctx := context.Background()
	v := newFakeVolume()
	written := time.Date(2026, 12, 1, 9, 30, 0, 123, time.UTC)
	v.set(2,
		&flarefsv1.Entry{Id: 4, Parent: 2, Name: "notes.txt", Kind: flarefsv1.Kind_KIND_FILE, Size: 5, Generation: 7,
			Attributes: 0x20, CreatedNs: 1, WrittenNs: written.UnixNano(), ChangedNs: 3, DeletePending: true},
		&flarefsv1.Entry{Id: 5, Parent: 2, Name: "Empty", Kind: flarefsv1.Kind_KIND_FOLDER},
	)
	v.set(5)
	from := New(v)
	if _, err := from.Resolve(ctx, []string{"Docs", "Empty", "x"}); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("Resolve = %v, want not found", err)
	}
	before := v.callCount()

	to := New(v)
	if err := to.ImportListings(from.ExportListings()); err != nil {
		t.Fatal(err)
	}
	root, err := to.GetInfo(ctx, vfs.RootID)
	if err != nil || !root.Folder {
		t.Fatalf("the root = %+v, %v", root, err)
	}
	e, err := to.Resolve(ctx, []string{"DOCS", "Notes.txt"})
	if err != nil {
		t.Fatal(err)
	}
	want := vfs.Entry{ID: 4, Parent: 2, Name: "notes.txt", Size: 5, Generation: 7, Attributes: 0x20,
		Created: time.Unix(0, 1), Written: time.Unix(0, written.UnixNano()), Changed: time.Unix(0, 3), DeletePending: true}
	if !e.Created.Equal(want.Created) || !e.Written.Equal(want.Written) || !e.Changed.Equal(want.Changed) {
		t.Errorf("times %v %v %v, want %v %v %v", e.Created, e.Written, e.Changed, want.Created, want.Written, want.Changed)
	}
	e.Created, e.Written, e.Changed = want.Created, want.Written, want.Changed
	if e != want {
		t.Errorf("notes.txt = %+v, want %+v", e, want)
	}
	if _, err := to.Lookup(ctx, 1, "Thumbs.db"); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("a name the root doesn't have: %v", err)
	}
	if _, err := to.Resolve(ctx, []string{"Docs", "Empty", "x"}); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("a name the empty folder doesn't have: %v", err)
	}
	if entries, err := to.ReadDir(ctx, 2); err != nil || len(entries) != 2 || entries[0].Name != "notes.txt" || entries[1].Name != "Empty" {
		t.Errorf("ReadDir = %+v, %v", entries, err)
	}
	if got := v.callCount() - before; got != 0 {
		t.Errorf("%d calls, want none", got)
	}
}

// TestKeptListingsLimit checks that at most 200,000 entries are kept,
// taking the most recently used folders first, and leaving out whole a
// folder that would pass the limit.
func TestKeptListingsLimit(t *testing.T) {
	const big, small, smaller = 10, 11, 12
	sizes := map[uint64]int{big: 200_000 - 10, small: 11, smaller: 10}
	tests := []struct {
		name string
		// used is the order the folders were last used in, the most
		// recent last.
		used []uint64
		kept []uint64
	}{
		{"the largest last used", []uint64{smaller, small, big}, []uint64{big, smaller}},
		{"the largest first used", []uint64{big, smaller, small}, []uint64{small, smaller}},
	}
	ctx := context.Background()
	v := newFakeVolume()
	for folder, size := range sizes {
		entries := make([]*flarefsv1.Entry, size)
		for i := range entries {
			entries[i] = &flarefsv1.Entry{Id: folder*1_000_000 + uint64(i), Parent: folder, Name: fmt.Sprintf("f%06d", i), Kind: flarefsv1.Kind_KIND_FILE}
		}
		v.set(folder, entries...)
	}
	from := New(v)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for _, folder := range tt.used {
				if _, err := from.Lookup(ctx, folder, "missing"); !errors.Is(err, fs.ErrNotExist) {
					t.Fatal(err)
				}
			}
			to := New(v)
			if err := to.ImportListings(from.ExportListings()); err != nil {
				t.Fatal(err)
			}
			var kept []uint64
			for _, folder := range []uint64{big, small, smaller} {
				before := v.callCount()
				if _, err := to.Lookup(ctx, folder, "missing"); !errors.Is(err, fs.ErrNotExist) {
					t.Fatal(err)
				}
				if v.callCount() == before {
					kept = append(kept, folder)
				}
			}
			if !slices.Equal(kept, tt.kept) {
				t.Errorf("kept the listings of %v, want %v", kept, tt.kept)
			}
		})
	}
}

// TestDamagedListingsLoadNothing checks that listings that don't decode
// leave the Cache as it was.
func TestDamagedListingsLoadNothing(t *testing.T) {
	ctx := context.Background()
	v := newFakeVolume()
	from := New(v)
	if _, err := from.Resolve(ctx, []string{"Docs", "notes.txt"}); err != nil {
		t.Fatal(err)
	}
	kept := from.ExportListings()
	tests := []struct {
		name string
		b    []byte
	}{
		{"cut short", kept[:len(kept)-1]},
		{"a listing cut short", append(slices.Clone(kept), 9, 1)},
		{"an entry in another folder", appendEntry(append(slices.Clone(kept), 9, 1), vfs.Entry{ID: 20, Parent: 8, Name: "x"})},
		{"an entry with no name", appendEntry(append(slices.Clone(kept), 9, 1), vfs.Entry{ID: 20, Parent: 9})},
		{"not an entry", append(slices.Clone(kept), 9, 1, 3, 0xff, 0xff, 0xff)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			to := New(v)
			if err := to.ImportListings(tt.b); err == nil {
				t.Error("loaded them")
			}
			before := v.callCount()
			if _, err := to.Lookup(ctx, 2, "notes.txt"); err != nil {
				t.Fatal(err)
			}
			if v.callCount() == before {
				t.Error("a listing was loaded")
			}
		})
	}
}
