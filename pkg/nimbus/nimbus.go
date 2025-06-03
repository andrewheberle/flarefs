package nimbus

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	gopath "path"
	"time"

	"github.com/andrewheberle/flarefs/pkg/chunked"
	"github.com/andrewheberle/flarefs/pkg/locker"
	"github.com/tigerwill90/fastcdc"
	"github.com/winfsp/cgofuse/fuse"
	"github.com/zeebo/blake3"
)

const (
	FuseOK               = 0
	FuseErrNotFound      = -fuse.ENOENT
	FuseErrBadFileHandle = -fuse.EBADF
	FuseNoHandle         = ^uint64(0)
)

type Metadata struct {
	name  string
	atime time.Time
	ctime time.Time
	mtime time.Time
	IsDir bool

	chunks []chunked.Chunk
}

func (m *Metadata) Name() string {
	return m.name
}

func (m *Metadata) Atime() time.Time {
	return m.atime
}

func (m *Metadata) Ctime() time.Time {
	return m.ctime
}

func (m *Metadata) Mtime() time.Time {
	return m.mtime
}

func (m *Metadata) Chunks() []chunked.Chunk {
	return m.chunks
}

func (m *Metadata) Update(chunks []chunked.Chunk) {
	m.chunks = chunks
}

func (m *Metadata) File(store chunked.Store) *chunked.File {
	if m.IsDir {
		return nil
	}

	return chunked.NewFile(m, store)
}

func (m *Metadata) WritableFile(store chunked.Store) (*chunked.WritableFile, error) {
	if m.IsDir {
		return nil, fmt.Errorf("not a file")
	}

	return chunked.NewFile(m, store).Writable()
}

func (m *Metadata) Size() int64 {
	if m.IsDir {
		return 0
	}

	chunks := m.Chunks()

	return int64(chunks[len(chunks)-1].Offset + chunks[len(chunks)-1].Length)
}

func (m *Metadata) Mode() uint32 {
	if m.IsDir {
		return fuse.S_IFDIR | 0777
	}

	return fuse.S_IFREG | 0666
}

func (m *Metadata) Flags() uint32 {
	if m.IsDir {
		return dirFlags()
	}

	return fileFlags()
}

func (m *Metadata) Stat_t() *fuse.Stat_t {
	return &fuse.Stat_t{
		Mode:  m.Mode(),
		Size:  m.Size(),
		Flags: m.Flags(),
		Atim:  fuse.NewTimespec(m.Atime()),
		Ctim:  fuse.NewTimespec(m.Ctime()),
		Mtim:  fuse.NewTimespec(m.Mtime()),
	}
}

type FS struct {
	client  *http.Client
	chunker *fastcdc.FastCDC

	file *Metadata

	locker *locker.Locker
	fha    *locker.FileHandleAllocator

	store    chunked.Store
	registry PathRegistry

	logger *slog.Logger

	fuse.FileSystemBase
}

func New(store chunked.Store, registry PathRegistry, logger *slog.Logger) (*FS, error) {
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
	m.Update([]*Metadata{
		{name: "SekienAkashita.jpg", chunks: chunks},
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
	logger := self.logger.With("op", "Getattr", "path", path, "fh", fh, "handles", self.fha.Count())

	if path == "/" {
		stat.Flags = dirFlags()
		stat.Mode = fuse.S_IFDIR | 0777
		logger.Debug("handling root")
		return FuseOK
	}

	// check that file handle is valid and is for this path
	if fh != FuseNoHandle {
		handle := self.fha.Get(fh)
		if handle == nil || handle.Path != path {
			logger.Debug("file handle not found or invalid")
			return FuseErrBadFileHandle
		}
	}

	// always get parent
	parent, err := self.registry.Get(gopath.Dir(path))
	if err != nil {
		// parent not found
		logger.Debug("path not found")
		return FuseErrNotFound
	}

	// find in children
	filename := gopath.Base(path)
	child, found := parent.Has(filename)
	if !found {
		// didn't find file
		logger.Debug("path not found")
		return FuseErrNotFound
	}

	// set stat data
	stat = child.Stat_t()

	logger.Debug("path found", "stat", stat)
	return FuseOK
}
