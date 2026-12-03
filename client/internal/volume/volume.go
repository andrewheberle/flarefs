// Package volume is the client's vfs.FileSystem: the metadata cache, for
// names and attributes, joined to the content's extents and chunks.
package volume

import (
	"context"
	"fmt"

	"github.com/andrewheberle/flarefs/client/internal/data"
	flarefsv1 "github.com/andrewheberle/flarefs/client/internal/gen/flarefs/v1"
	"github.com/andrewheberle/flarefs/client/internal/meta"
	"github.com/andrewheberle/flarefs/client/internal/vfs"
)

// FS is a mounted Volume's file system.
type FS struct {
	*meta.Cache
	call    meta.Caller
	extents *data.ExtentCache
	chunks  *data.Store
}

var _ vfs.FileSystem = (*FS)(nil)

// New returns the file system, calling c for metadata and extents and
// reading content through chunks.
func New(c meta.Caller, chunks *data.Store) *FS {
	return &FS{Cache: meta.New(c), call: c, extents: data.NewExtentCache(c), chunks: chunks}
}

// OpenRead implements vfs.FileSystem.
func (f *FS) OpenRead(ctx context.Context, id uint64) (vfs.File, error) {
	e, err := f.GetInfo(ctx, id)
	if err != nil {
		return nil, err
	}
	if e.Folder {
		return nil, fmt.Errorf("opening %d: %w", id, vfs.ErrIsFolder)
	}
	c, err := f.extents.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	return file{data.NewFile(f.chunks, c)}, nil
}

// Apply hands a push to both caches. It doesn't block.
func (f *FS) Apply(changes []*flarefsv1.Change) {
	f.extents.Apply(changes)
	f.Cache.Apply(changes)
}

// Reset clears both caches, for a reconnect.
func (f *FS) Reset() {
	f.extents.Reset()
	f.Cache.Reset()
}

// file adapts a data.File, which holds nothing to release, to vfs.File.
type file struct{ *data.File }

func (file) Close() error { return nil }
