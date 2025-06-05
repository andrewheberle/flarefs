package nimbus

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	gopath "path"

	"github.com/andrewheberle/flarefs/pkg/chunked"
	"github.com/andrewheberle/flarefs/pkg/locker"
	"github.com/andrewheberle/flarefs/pkg/nimbus/metadata"
	"github.com/andrewheberle/flarefs/pkg/nimbus/registry"
	"github.com/tigerwill90/fastcdc"
	"github.com/winfsp/cgofuse/fuse"
	"github.com/zeebo/blake3"
)

const (
	FuseOK = 0

	// errors
	FuseErrNotFound            = -fuse.ENOENT
	FuseErrBadFileHandle       = -fuse.EBADF
	FuseErrExists              = -fuse.EEXIST
	FuseErrIO                  = -fuse.EIO
	FuseErrNotDir              = -fuse.ENOTDIR
	FuseErrNotImplemented      = -fuse.ENOSYS
	FuseErrIsDir               = -fuse.EISDIR
	FuseErrResourceUnavailable = -fuse.EAGAIN

	// access modes for open
	FuseOpenAccessMode = fuse.O_ACCMODE

	// invalid file handle
	FuseNoHandle = ^uint64(0)
)

type FS struct {
	client  *http.Client
	chunker *fastcdc.FastCDC

	file *metadata.Metadata

	locker *locker.Locker
	fha    *locker.FileHandleAllocator

	store    chunked.Store
	registry registry.Registry

	logger *slog.Logger

	fuse.FileSystemBase
}

func New(store chunked.Store, registry registry.Registry, logger *slog.Logger) (*FS, error) {
	if err := store.Init(); err != nil {
		return nil, fmt.Errorf("error setting up chunk store: %w", err)
	}

	// set up chunker for deduplication
	chunker, err := fastcdc.NewChunker(context.Background(), fastcdc.WithStreamMode(), fastcdc.With32kChunks())
	if err != nil {
		return nil, fmt.Errorf("could not create chunker: %w", err)
	}
	chunks := []chunked.Chunk{
		{Offset: 0, Length: 32857, Hash: "4b6ff197488670d84f29a5082875407cefdaca1e144a7dfff2966f10d66fd86e"},
		{Offset: 32857, Length: 16408, Hash: "7cb732359ebf01d77e24996b014830ba2757278b9b271cccc2d573bf6b791455"},
		{Offset: 49265, Length: 60201, Hash: "5d5fe55ddc7dce5105e76ead6d1aab9022fdc1d7e817409a89c9479c5b6a0e12"},
	}

	m, err := registry.Get("/")
	if err != nil {
		return nil, err
	}
	m.Update([]*metadata.Metadata{
		metadata.NewMetadata("SekienAkashita.jpg", chunks),
	})

	// dont do any logging
	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}

	return &FS{
		chunker:  chunker,
		store:    store,
		registry: registry,
		fha:      locker.NewFileHandleAllocator(locker.NewLocalLocker()),
		logger:   logger,
	}, nil
}

func (f *FS) chunkData(r io.Reader) ([]chunked.Chunk, error) {
	chunks := make([]chunked.Chunk, 0)

	if err := f.chunker.Split(r, func(offset, length uint, chunk []byte) error {
		// hash chunk data and add to list
		hash := fmt.Sprintf("%x", blake3.Sum256(chunk))
		chunks = append(chunks, chunked.Chunk{Offset: offset, Length: length, Hash: hash})
		return f.store.Put(hash, int64(length), chunk)
	}); err != nil {
		return nil, err
	}

	if err := f.chunker.Finalize(func(offset, length uint, chunk []byte) error {
		// hash chunk data and add to list
		hash := fmt.Sprintf("%x", blake3.Sum256(chunk))
		chunks = append(chunks, chunked.Chunk{Offset: offset, Length: length, Hash: hash})
		return f.store.Put(hash, int64(length), chunk)
	}); err != nil {
		return nil, err
	}

	return chunks, nil
}

func (f *FS) unChunkData(chunks []chunked.Chunk, w io.Writer) error {
	for _, chunk := range chunks {
		data, err := f.store.Get(chunk.Hash)
		if err != nil {
			return err
		}

		n, err := w.Write(data)
		if err != nil {
			return err
		}

		if n != int(chunk.Length) {
			return fmt.Errorf("short write for %s", chunk.Hash)
		}
	}
	return nil
}

func (self *FS) Getattr(path string, stat *fuse.Stat_t, fh uint64) int {
	// handle root
	if path == "/" {
		stat.Flags = metadata.DirFlags()
		stat.Mode = fuse.S_IFDIR | 0777
		stat.Nlink = 2

		return FuseOK
	}

	// check that file handle is valid and is for this path
	if fh != FuseNoHandle {
		handle := self.fha.Get(fh)
		if handle == nil || handle.Path != path {
			return FuseErrBadFileHandle
		}
	}

	// always get parent
	parentpath := gopath.Dir(path)
	parent, err := self.registry.Get(parentpath)
	if err != nil {
		// parent not found
		return FuseErrNotFound
	}

	// find in children
	filename := gopath.Base(path)
	child, found := parent.Has(filename)
	if !found {
		// didn't find file
		return FuseErrNotFound
	}

	// set stat data
	stat.Atim = fuse.NewTimespec(child.Atime())
	stat.Ctim = fuse.NewTimespec(child.Ctime())
	stat.Mtim = fuse.NewTimespec(child.Mtime())
	stat.Birthtim = fuse.NewTimespec(child.Ctime())
	stat.Mode = child.Mode()
	stat.Size = child.Size()
	stat.Flags = child.Flags()
	stat.Nlink = child.Nlink()

	return FuseOK
}

func (self *FS) Statfs(path string, stat *fuse.Statfs_t) int {
	logger := self.logger.With("op", "Statfs", "path", path)
	logger.Debug("not implemented")

	return FuseErrNotImplemented
}
