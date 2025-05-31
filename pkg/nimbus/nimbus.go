package nimbus

import (
	"context"
	"fmt"
	"io"
	"net/http"

	"github.com/andrewheberle/flarefs/pkg/chunked"
	"github.com/andrewheberle/flarefs/pkg/locker"
	"github.com/tigerwill90/fastcdc"
	"github.com/winfsp/cgofuse/fuse"
	"github.com/zeebo/blake3"
)

type FS struct {
	client  *http.Client
	chunker *fastcdc.FastCDC

	file *chunked.File

	locker *locker.Locker
	fha    *locker.FileHandleAllocator

	store chunked.Store

	fuse.FileSystemBase
}

func New(store chunked.Store) (*FS, error) {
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

	return &FS{
		chunker: chunker,
		store:   store,
		file:    chunked.NewFile("SekienAkashita.jpg", chunks, store),
		fha:     locker.NewFileHandleAllocator(),
		locker:  locker.NewLocker(),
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

func (self *FS) Open(path string, flags int) (errc int, fh uint64) {
	fmt.Printf("Open(\"%s\", %d) ", path, flags)
	switch path {
	case "/" + self.file.Name:
		fh, _ := self.fha.Allocate(path)

		return 0, fh
	default:
		fmt.Printf("(%d %d)\n", -fuse.ENOENT, ^uint64(0))

		return -fuse.ENOENT, ^uint64(0)
	}
}

func (self *FS) Getattr(path string, stat *fuse.Stat_t, fh uint64) (errc int) {

	switch path {
	case "/":
		stat.Mode = fuse.S_IFDIR | 0555

		fmt.Printf("Getattr(\"%s\", %v, %d)\n", path, stat, fh)
		return 0
	case "/" + self.file.Name:
		stat.Mode = fuse.S_IFREG | 0444
		stat.Size = self.file.Size

		fmt.Printf("Getattr(\"%s\", %v, %d)\n", path, stat, fh)

		return 0
	default:
		fmt.Printf("Getattr(\"%s\", %v, %d)\n", path, stat, fh)

		return -fuse.ENOENT
	}
}

func (self *FS) Read(path string, buff []byte, off int64, fh uint64) (n int) {
	fmt.Printf("Read(\"%s\", %d, %d, %d)\n", path, len(buff), off, fh)

	// check that file handle is valid and is for this file
	handle := self.fha.Get(fh)
	if handle == nil || handle.Path != path {
		return 0
	}

	n, err := self.file.ReadAt(buff, off)
	if err != nil {
		fmt.Printf("ReadAt error: %s\n", err)
		return n
	}

	return n
}

func (self *FS) Readdir(path string, fill func(name string, stat *fuse.Stat_t, off int64) bool, off int64, fh uint64) (errc int) {
	fmt.Printf("Readdir(\"%s\", fill, %d, %d)\n", path, off, fh)
	fill(".", nil, 0)
	fill("..", nil, 0)
	fill(self.file.Name, &fuse.Stat_t{Mode: fuse.S_IFREG | 0444, Size: self.file.Size}, 0)

	return 0
}

func (self *FS) Release(path string, fh uint64) (errc int) {
	fmt.Printf("Release(\"%s\", %d)\n", path, fh)
	if self.fha.Release(fh) {
		return 0
	}

	return -fuse.ENOSYS
}
