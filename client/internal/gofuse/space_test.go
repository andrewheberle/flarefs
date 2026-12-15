//go:build linux

package gofuse

import (
	"testing"

	"github.com/hanwen/go-fuse/v2/fuse"

	"github.com/andrewheberle/flarefs/client/internal/vfs"
)

// spaceFS is a file system that knows the Volume's space.
type spaceFS struct {
	*fakeFS
	space vfs.Space
}

func (s spaceFS) Space() vfs.Space { return s.space }

func TestStatFs(t *testing.T) {
	tests := []struct {
		name         string
		fsys         vfs.FileSystem
		blocks, free uint64
	}{
		{"a Volume with a size", spaceFS{newFakeFS(), vfs.Space{Total: 1 << 30, Free: 1 << 20}}, 1 << 18, 1 << 8},
		{"part of a block free counts as none", spaceFS{newFakeFS(), vfs.Space{Total: 8192, Free: 4095}}, 2, 0},
		{"an unlimited Volume", spaceFS{newFakeFS(), vfs.Space{Total: 1 << 50, Free: 1<<50 - 4096}}, 1 << 38, 1<<38 - 1},
		{"a file system that doesn't know", newFakeFS(), 0, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := &rawFS{fsys: tt.fsys}
			var out fuse.StatfsOut
			if st := r.StatFs(nil, &fuse.InHeader{}, &out); st != fuse.OK {
				t.Fatalf("StatFs: %v", st)
			}
			if out.Bsize != 4096 || out.Frsize != 4096 || out.NameLen != 255 {
				t.Errorf("block size %d, fragment size %d, name length %d", out.Bsize, out.Frsize, out.NameLen)
			}
			if out.Blocks != tt.blocks || out.Bfree != tt.free || out.Bavail != tt.free {
				t.Errorf("blocks %d, free %d, available %d: want %d, %d, %d", out.Blocks, out.Bfree, out.Bavail, tt.blocks, tt.free, tt.free)
			}
		})
	}
}
