package winfsp

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/andrewheberle/flarefs/client/internal/vfs"
)

const docPath = `\Docs\a.txt`

// cleanups logs each Cleanup by file ID, as fakeFS's own log doesn't say
// which file a call was for.
type cleanups struct {
	*fakeFS
	did []cleanup
	// infoErr, if set, is what GetInfo fails with.
	infoErr error
}

func (c *cleanups) GetInfo(ctx context.Context, id uint64) (vfs.Entry, error) {
	if c.infoErr != nil {
		return vfs.Entry{}, c.infoErr
	}
	return c.fakeFS.GetInfo(ctx, id)
}

type cleanup struct {
	id  uint64
	del bool
}

type cleanupHandle struct {
	vfs.Handle
	log *cleanups
	id  uint64
}

func (c *cleanups) Open(ctx context.Context, req vfs.OpenRequest) (vfs.Entry, vfs.Handle, error) {
	e, h, err := c.fakeFS.Open(ctx, req)
	if err != nil {
		return e, h, err
	}
	return e, &cleanupHandle{Handle: h, log: c, id: e.ID}, nil
}

func (h *cleanupHandle) Cleanup(ctx context.Context, del bool) error {
	h.log.did = append(h.log.did, cleanup{h.id, del})
	return h.Handle.Cleanup(ctx, del)
}

func newCleanupsFS(t *testing.T) (*FS, *cleanups) {
	t.Helper()
	fake := &cleanups{fakeFS: newFakeFS()}
	return NewFS(t.Context(), fake, nil, nil), fake
}

// openDoc opens what's at docPath for reading, writing and deleting.
func openDoc(t *testing.T, f *FS, options uint32) uintptr {
	t.Helper()
	fc, _, err := f.Open(docPath, fileOpen<<24|options, fileReadData|fileWriteData|accessDelete, shareEverything)
	if err != nil {
		t.Fatal(err)
	}
	return fc
}

// refuseDeletes has the server refuse every SetDelete.
func refuseDeletes(f *FS) {
	for _, h := range f.fsys.(*cleanups).handles {
		h.setDeleteErr = errors.New("refused")
	}
}

func setDelete(t *testing.T, f *FS, fc uintptr, del bool) {
	t.Helper()
	if err := f.SetDelete(fc, del); err != nil {
		t.Fatal(err)
	}
}

// TestDeleteOfAReplacement makes the callbacks WinFsp does when what another
// Session put at an open file's name is deleted here. The driver keeps one
// delete mark for the name, and gives FspCleanupDelete to the last close at
// it, whichever file that's of (#577). Only what was deleted may go. One of
// the two is a folder, as the open of a file in place of another is refused
// (#580).
func TestDeleteOfAReplacement(t *testing.T) {
	const oldID, newID = 3, 4
	tests := []struct {
		name string
		// folder is set if the old one is the folder, and not the new.
		folder  bool
		options uint32 // of the new one's open
		mark    bool   // with SetDelete
		// oldLast is set if the old one closes last, and gets the flag.
		oldLast bool
		want    []cleanup
	}{
		{"a folder, by SetDelete, the old file closed last", false, 0, true, true, []cleanup{{newID, true}, {oldID, false}}},
		{"a folder, by SetDelete, the old file closed first", false, 0, true, false, []cleanup{{oldID, false}, {newID, true}}},
		{"a folder, by delete-on-close, the old file closed last", false, fileDeleteOnClose, false, true, []cleanup{{newID, true}, {oldID, false}}},
		{"a folder, by delete-on-close, the old file closed first", false, fileDeleteOnClose, false, false, []cleanup{{oldID, false}, {newID, true}}},
		{"a file, by SetDelete, the old folder closed last", true, 0, true, true, []cleanup{{newID, true}, {oldID, false}}},
		{"a file, by delete-on-close, the old folder closed last", true, fileDeleteOnClose, false, true, []cleanup{{newID, true}, {oldID, false}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f, fake := newCleanupsFS(t)
			fake.set(vfs.Entry{ID: oldID, Parent: 2, Name: "a.txt", Folder: tt.folder})
			oldFC := openDoc(t, f, 0)
			if !tt.folder {
				if _, _, err := f.Write(oldFC, []byte("ab"), 0, false, false); err != nil {
					t.Fatal(err)
				}
			}
			fake.set(vfs.Entry{ID: oldID, Parent: 2, Name: "a.old", Folder: tt.folder})
			fake.set(vfs.Entry{ID: newID, Parent: 2, Name: "a.txt", Folder: !tt.folder})
			newFC := openDoc(t, f, tt.options)
			if tt.mark {
				setDelete(t, f, newFC, true)
			}
			order := []uintptr{oldFC, newFC}
			if tt.oldLast {
				order = []uintptr{newFC, oldFC}
			}
			f.Cleanup(order[0], docPath, 0)
			f.Cleanup(order[1], docPath, cleanupDelete)
			if !slices.Equal(fake.did, tt.want) {
				t.Errorf("cleaned up %+v, want %+v", fake.did, tt.want)
			}
			f.Close(order[0])
			f.Close(order[1])
			if len(f.marked) != 0 {
				t.Errorf("still marked: %v, want none once all is closed", f.marked)
			}
		})
	}
}

// TestDelete checks deletes of a file that shares its name with no other.
// The driver marks the FileNode as SetDelete succeeds, or at the Cleanup of
// an open with FILE_DELETE_ON_CLOSE.
func TestDelete(t *testing.T) {
	kept, deleted := cleanup{3, false}, cleanup{3, true}
	tests := []struct {
		name string
		do   func(t *testing.T, f *FS)
		want []cleanup
	}{
		{"one open, by SetDelete", func(t *testing.T, f *FS) {
			fc := openDoc(t, f, 0)
			setDelete(t, f, fc, true)
			f.Cleanup(fc, docPath, cleanupDelete)
		}, []cleanup{deleted}},
		{"one open, by delete-on-close", func(t *testing.T, f *FS) {
			f.Cleanup(openDoc(t, f, fileDeleteOnClose), docPath, cleanupDelete)
		}, []cleanup{deleted}},
		{"two opens, the one that marked it closed first", func(t *testing.T, f *FS) {
			first, second := openDoc(t, f, 0), openDoc(t, f, 0)
			setDelete(t, f, first, true)
			f.Cleanup(first, docPath, 0)
			f.Cleanup(second, docPath, cleanupDelete)
		}, []cleanup{deleted, deleted}},
		{"two opens, the one that marked it closed last", func(t *testing.T, f *FS) {
			first, second := openDoc(t, f, 0), openDoc(t, f, 0)
			setDelete(t, f, first, true)
			f.Cleanup(second, docPath, 0)
			f.Cleanup(first, docPath, cleanupDelete)
		}, []cleanup{kept, deleted}},
		{"two opens, the delete-on-close one closed first", func(t *testing.T, f *FS) {
			first, second := openDoc(t, f, fileDeleteOnClose), openDoc(t, f, 0)
			f.Cleanup(first, docPath, 0)
			f.Cleanup(second, docPath, cleanupDelete)
		}, []cleanup{deleted, deleted}},
		{"two opens, the delete-on-close one closed last", func(t *testing.T, f *FS) {
			first, second := openDoc(t, f, fileDeleteOnClose), openDoc(t, f, 0)
			f.Cleanup(second, docPath, 0)
			f.Cleanup(first, docPath, cleanupDelete)
		}, []cleanup{kept, deleted}},
		{"unmarked again", func(t *testing.T, f *FS) {
			fc := openDoc(t, f, 0)
			setDelete(t, f, fc, true)
			setDelete(t, f, fc, false)
			f.Cleanup(fc, docPath, 0)
		}, []cleanup{kept}},
		{"unmarked and marked again", func(t *testing.T, f *FS) {
			fc := openDoc(t, f, 0)
			setDelete(t, f, fc, true)
			setDelete(t, f, fc, false)
			setDelete(t, f, fc, true)
			f.Cleanup(fc, docPath, cleanupDelete)
		}, []cleanup{deleted}},
		// Another Session may have called the delete off since, which can't
		// be told, so the changes are to be saved.
		{"signed out between the delete and the close", func(t *testing.T, f *FS) {
			fc := openDoc(t, f, 0)
			setDelete(t, f, fc, true)
			f.fsys.(*cleanups).infoErr = vfs.ErrSignedOut
			f.Cleanup(fc, docPath, cleanupDelete)
		}, []cleanup{kept}},
		// A view keeps the first open's Close from coming.
		{"opened again after a delete the server refused", func(t *testing.T, f *FS) {
			fc := openDoc(t, f, fileDeleteOnClose)
			refuseDeletes(f)
			f.Cleanup(fc, docPath, cleanupDelete)
			f.Cleanup(openDoc(t, f, 0), docPath, 0)
		}, []cleanup{kept, kept}},
		// The driver refuses the open after the one kept has closed.
		{"kept, with only an open the driver refused left", func(t *testing.T, f *FS) {
			first, refused := openDoc(t, f, fileDeleteOnClose), openDoc(t, f, 0)
			f.Cleanup(first, docPath, 0)
			f.Close(refused)
		}, []cleanup{deleted}},
		// The driver closes an open it refuses with no Cleanup.
		{"a delete-on-close open the driver refused", func(t *testing.T, f *FS) {
			fc := openDoc(t, f, 0)
			f.Close(openDoc(t, f, fileDeleteOnClose))
			f.Cleanup(fc, docPath, 0)
		}, []cleanup{kept}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f, fake := newCleanupsFS(t)
			tt.do(t, f)
			if !slices.Equal(fake.did, tt.want) {
				t.Errorf("cleaned up %+v, want %+v", fake.did, tt.want)
			}
			if len(f.marked) != 0 {
				t.Errorf("still marked: %v, want none once every handle is closed", f.marked)
			}
		})
	}
}

// TestCreateDeleteOnClose checks a file created with FILE_DELETE_ON_CLOSE,
// as temporary files are.
func TestCreateDeleteOnClose(t *testing.T) {
	f, fake := newCleanupsFS(t)
	fc, _, err := f.Create(`\Docs\tmp`, fileCreate<<24|fileDeleteOnClose, fileWriteData|accessDelete, 0, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	f.Cleanup(fc, `\Docs\tmp`, cleanupDelete)
	if want := []cleanup{{50, true}}; !slices.Equal(fake.did, want) {
		t.Errorf("cleaned up %+v, want %+v", fake.did, want)
	}
}

// TestRefusedSetDelete checks that a change to the mark the server refuses
// leaves it as it was, as the driver does.
func TestRefusedSetDelete(t *testing.T) {
	for _, marked := range []bool{false, true} {
		f, fake := newTestFS(t)
		fc, h := openA(t, f, fake)
		if marked {
			setDelete(t, f, fc, true)
		}
		h.setDeleteErr = errors.New("refused")
		if err := f.SetDelete(fc, !marked); err == nil {
			t.Fatal("SetDelete succeeded, want it refused")
		}
		if got := f.marked[3] != nil; got != marked {
			t.Errorf("marked %t after a refusal, want %t", got, marked)
		}
	}
}
