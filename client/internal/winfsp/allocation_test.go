package winfsp

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"

	"github.com/andrewheberle/flarefs/client/internal/fserr"
	"github.com/andrewheberle/flarefs/client/internal/vfs"
)

// allocFS is a file system that counts allocations against the Volume's
// free space, and logs them.
type allocFS struct {
	*fakeFS
	space vfs.Space
	// refuse makes Allocate refuse.
	refuse bool

	amu    sync.Mutex
	allocs []string
}

func (a *allocFS) Space() vfs.Space { return a.space }

func (a *allocFS) Allocate(_ context.Context, id, size uint64) error {
	if a.refuse {
		return fmt.Errorf("allocating: %w", vfs.ErrNoSpace)
	}
	a.amu.Lock()
	defer a.amu.Unlock()
	a.allocs = append(a.allocs, fmt.Sprintf("allocate %d %d", id, size))
	return nil
}

func (a *allocFS) Deallocate(id uint64) {
	a.amu.Lock()
	defer a.amu.Unlock()
	a.allocs = append(a.allocs, fmt.Sprintf("deallocate %d", id))
}

func (a *allocFS) calls() []string {
	a.amu.Lock()
	defer a.amu.Unlock()
	return slices.Clone(a.allocs)
}

func newAllocFS(t *testing.T) (*FS, *allocFS) {
	t.Helper()
	a := &allocFS{fakeFS: newFakeFS(), space: vfs.Space{Total: 1 << 20, Free: 1 << 20}}
	return NewFS(t.Context(), a, nil, nil), a
}

// TestAllocationAtCreate is winfsp-tests' create_allocation_test (#411): a
// size asked for at create shows through every open while the file is
// open, and is released once the last closes.
func TestAllocationAtCreate(t *testing.T) {
	f, a := newAllocFS(t)
	fc, info, err := f.Create(`\Docs\new`, fileCreate<<24|fileNonDirectoryFile, fileWriteData, attributeNormal, 7, 65536)
	if err != nil {
		t.Fatal(err)
	}
	if info.AllocationSize != 65536 || info.FileSize != 0 {
		t.Errorf("created with AllocationSize %d, FileSize %d, want 65536, 0", info.AllocationSize, info.FileSize)
	}
	fcs := []uintptr{fc}
	for range 2 {
		fc, info, err := f.Open(`\Docs\new`, fileOpen<<24, fileReadData, 7)
		if err != nil {
			t.Fatal(err)
		}
		if info.AllocationSize != 65536 {
			t.Errorf("another open: AllocationSize %d, want 65536", info.AllocationSize)
		}
		fcs = append(fcs, fc)
	}
	if info, err := f.GetFileInfo(fcs[0]); err != nil || info.AllocationSize != 65536 {
		t.Errorf("GetFileInfo: AllocationSize %d (%v), want 65536", info.AllocationSize, err)
	}
	for i, fc := range fcs {
		f.Cleanup(fc, "new", 0)
		f.Close(fc)
		want := []string{"allocate 50 65536"}
		if i == len(fcs)-1 {
			want = append(want, "deallocate 50")
		}
		if got := a.calls(); !slices.Equal(got, want) {
			t.Errorf("after %d closes: %q, want %q", i+1, got, want)
		}
	}
	_, info, err = f.Open(`\Docs\new`, fileOpen<<24, fileReadData, 7)
	if err != nil {
		t.Fatal(err)
	}
	if info.AllocationSize != 0 {
		t.Errorf("after every open closed: AllocationSize %d, want 0", info.AllocationSize)
	}
}

func TestAllocationRefusedAtCreate(t *testing.T) {
	f, a := newAllocFS(t)
	a.space = vfs.Space{Total: 1 << 20, Free: 8192}
	_, _, err := f.Create(`\Docs\new`, fileCreate<<24, fileWriteData, attributeNormal, 7, 8193)
	if !errors.Is(err, vfs.ErrNoSpace) || Status(err) != fserr.StatusDiskFull {
		t.Fatalf("Create with more than the free space: %v (%#x), want STATUS_DISK_FULL", err, Status(err))
	}
	if len(a.opens) != 0 {
		t.Errorf("asked to open %+v: the file shouldn't be created", a.opens)
	}
	if _, _, err := f.Create(`\Docs\new`, fileCreate<<24, fileWriteData, attributeNormal, 7, 8192); err != nil {
		t.Errorf("Create with the free space: %v", err)
	}
	if _, _, err := f.Create(`\Docs\folder`, fileCreate<<24|fileDirectoryFile, fileReadData, attributeDirectory, 7, 1<<30); err != nil {
		t.Errorf("a folder's allocation size should be ignored: %v", err)
	}
}

func TestAllocationWithSetFileSize(t *testing.T) {
	tests := []struct {
		name   string
		sizes  []uint64
		want   uint64
		allocs []string
	}{
		{"rounded up to 4 KiB", []uint64{10000}, 12288, []string{"allocate 3 12288"}},
		{"the largest kept", []uint64{20000, 5000}, 20480, []string{"allocate 3 20480"}},
		{"within the file's cluster", []uint64{4096}, 4096, []string{"allocate 3 4096"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f, a := newAllocFS(t)
			fc, _ := openA(t, f, a.fakeFS)
			var info Info
			for _, size := range tt.sizes {
				var err error
				if info, err = f.SetFileSize(fc, size, true); err != nil {
					t.Fatal(err)
				}
			}
			if info.AllocationSize != tt.want || info.FileSize != 10 {
				t.Errorf("AllocationSize %d, FileSize %d, want %d, 10", info.AllocationSize, info.FileSize, tt.want)
			}
			if got := a.calls(); !slices.Equal(got, tt.allocs) {
				t.Errorf("%q, want %q", got, tt.allocs)
			}
			if got := a.fakeFS.calls(); len(got) != 0 {
				t.Errorf("%q: the file shouldn't change", got)
			}
		})
	}
}

func TestAllocationRefusedWithSetFileSize(t *testing.T) {
	f, a := newAllocFS(t)
	fc, _ := openA(t, f, a.fakeFS)
	a.refuse = true
	_, err := f.SetFileSize(fc, 1<<30, true)
	if Status(err) != fserr.StatusDiskFull {
		t.Errorf("an allocation past the free space: %v (%#x), want STATUS_DISK_FULL", err, Status(err))
	}
	if info, err := f.GetFileInfo(fc); err != nil || info.AllocationSize != 4096 {
		t.Errorf("after the refusal, AllocationSize %d (%v), want the size's 4096", info.AllocationSize, err)
	}
}

func TestAllocationAtOverwrite(t *testing.T) {
	f, a := newAllocFS(t)
	fc, _ := openA(t, f, a.fakeFS)
	info, err := f.Overwrite(fc, 0, false, 5000)
	if err != nil {
		t.Fatal(err)
	}
	if info.AllocationSize != 8192 || info.FileSize != 0 {
		t.Errorf("AllocationSize %d, FileSize %d, want 8192, 0", info.AllocationSize, info.FileSize)
	}
	a.space.Free = 4096
	if _, err := f.Overwrite(fc, 0, false, 16384); !errors.Is(err, vfs.ErrNoSpace) {
		t.Errorf("an overwrite allocating more than the free space and what the file holds: %v, want ErrNoSpace", err)
	}
	if got := a.fakeFS.calls(); len(got) != 1 {
		t.Errorf("%q: the refused overwrite shouldn't empty the file", got)
	}
	a.space.Free = 0
	if _, err := f.Overwrite(fc, 0, false, 8192); err != nil {
		t.Errorf("an overwrite keeping what the file holds, on a full Volume: %v", err)
	}
	info, err = f.Overwrite(fc, 0, false, 0)
	if err != nil {
		t.Fatal(err)
	}
	if info.AllocationSize != 8192 {
		t.Errorf("an overwrite asking for nothing: AllocationSize %d, want the 8192 held", info.AllocationSize)
	}
}

// TestAllocationWithoutAllocator checks that a file system that doesn't
// count allocations still has them reported while the file is open.
func TestAllocationWithoutAllocator(t *testing.T) {
	f, fake := newTestFS(t)
	fc, _ := openA(t, f, fake)
	if _, err := f.SetFileSize(fc, 65536, true); err != nil {
		t.Fatal(err)
	}
	if info, err := f.GetFileInfo(fc); err != nil || info.AllocationSize != 65536 {
		t.Errorf("AllocationSize %d (%v), want 65536", info.AllocationSize, err)
	}
	entries, err := f.ReadDir(mustOpenDocs(t, f))
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if e.Name == "a.txt" && e.Info.AllocationSize != 65536 {
			t.Errorf("listed with AllocationSize %d, want 65536", e.Info.AllocationSize)
		}
	}
}

func mustOpenDocs(t *testing.T, f *FS) uintptr {
	t.Helper()
	fc, _, err := f.Open(`\Docs`, fileOpen<<24|fileDirectoryFile, fileReadData, 7)
	if err != nil {
		t.Fatal(err)
	}
	return fc
}
