package nimbus

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os"

	"github.com/andrewheberle/flarefs/pkg/locker"
	"github.com/tigerwill90/fastcdc"
	"github.com/winfsp/cgofuse/fuse"
	"github.com/zeebo/blake3"
)

type FS struct {
	client  *http.Client
	chunker *fastcdc.FastCDC

	filename string
	size     int64
	chunks   []Chunk

	locker *locker.Locker
	fha    *locker.FileHandleAllocator

	cache Cache

	fuse.FileSystemBase
}

type Cache interface {
	Init() error
	Get(hash string) ([]byte, error)
	Put(hash string, length uint, data []byte) error
	Close() error
}

type Chunk struct {
	Offset uint
	Length uint
	Hash   string
}

func New(cache Cache) (*FS, error) {
	if err := cache.Init(); err != nil {
		return nil, fmt.Errorf("error setting up chunk cache: %w", err)
	}

	// set up chunker for deduplication
	chunker, err := fastcdc.NewChunker(context.Background(), fastcdc.WithStreamMode(), fastcdc.With32kChunks())
	if err != nil {
		return nil, fmt.Errorf("could not create chunker: %w", err)
	}

	return &FS{
		chunker:  chunker,
		cache:    cache,
		filename: "SekienAkashita.jpg",
		chunks: []Chunk{
			{0, 32857, "4b6ff197488670d84f29a5082875407cefdaca1e144a7dfff2966f10d66fd86e"},
			{32857, 16408, "7cb732359ebf01d77e24996b014830ba2757278b9b271cccc2d573bf6b791455"},
			{49265, 60201, "5d5fe55ddc7dce5105e76ead6d1aab9022fdc1d7e817409a89c9479c5b6a0e12"},
		},
		fha:    locker.NewFileHandleAllocator(),
		locker: locker.NewLocker(),
	}, nil
}

func (f *FS) chunkData(r io.Reader) ([]Chunk, error) {
	chunks := make([]Chunk, 0)

	if err := f.chunker.Split(r, func(offset, length uint, chunk []byte) error {
		// hash chunk data and add to list
		hash := fmt.Sprintf("%x", blake3.Sum256(chunk))
		chunks = append(chunks, Chunk{Offset: offset, Length: length, Hash: hash})
		return f.cache.Put(hash, length, chunk)
	}); err != nil {
		return nil, err
	}

	if err := f.chunker.Finalize(func(offset, length uint, chunk []byte) error {
		// hash chunk data and add to list
		hash := fmt.Sprintf("%x", blake3.Sum256(chunk))
		chunks = append(chunks, Chunk{Offset: offset, Length: length, Hash: hash})
		return f.cache.Put(hash, length, chunk)
	}); err != nil {
		return nil, err
	}

	return chunks, nil
}

func (f *FS) unChunkData(chunks []Chunk, w io.Writer) error {
	for _, chunk := range chunks {
		data, err := f.cache.Get(chunk.Hash)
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
	case "/" + self.filename:
		t, err := os.CreateTemp("", "*")
		if err != nil {
			fmt.Printf("(%d %d): %s\n", -fuse.EIO, ^uint64(0), err)

			return -fuse.EIO, ^uint64(0)
		}

		if err := self.unChunkData(self.chunks, t); err != nil {
			t.Close()
			fmt.Printf("(%d %d): %s\n", -fuse.EIO, ^uint64(0), err)

			return -fuse.EIO, ^uint64(0)
		}

		fh, _ := self.fha.AllocateFile(path, t)

		fmt.Printf("(%d %d): %s\n", 0, fh, t.Name())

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
	case "/" + self.filename:
		stat.Mode = fuse.S_IFREG | 0444
		stat.Size = int64(self.chunks[len(self.chunks)-1].Offset + self.chunks[len(self.chunks)-1].Length)

		handle := self.fha.Get(fh)
		if handle != nil {
			s, err := handle.File.Stat()
			if err != nil {
				stat.Size = s.Size()
			}
		}

		fmt.Printf("Getattr(\"%s\", %v, %d)\n", path, stat, fh)

		return 0
	default:
		fmt.Printf("Getattr(\"%s\", %v, %d)\n", path, stat, fh)

		return -fuse.ENOENT
	}
}

func (self *FS) Read(path string, buff []byte, ofst int64, fh uint64) (n int) {
	fmt.Printf("Read(\"%s\", buff, %d, %d)\n", path, ofst, fh)

	// check that file handle is valid and is for this file
	handle := self.fha.Get(fh)
	if handle == nil || handle.Path != path {
		return 0
	}

	if handle.File == nil {
		return 0
	}

	n, err := handle.File.ReadAt(buff, ofst)
	if err != nil {
		fmt.Printf("ReadAt error: %s\n", err)
	}

	return n
}

func (self *FS) Readdir(path string, fill func(name string, stat *fuse.Stat_t, ofst int64) bool, ofst int64, fh uint64) (errc int) {
	fmt.Printf("Readdir(\"%s\", fill, %d, %d)\n", path, ofst, fh)
	fill(".", nil, 0)
	fill("..", nil, 0)
	fill(self.filename, &fuse.Stat_t{Mode: fuse.S_IFREG | 0444, Size: int64(self.chunks[len(self.chunks)-1].Offset + self.chunks[len(self.chunks)-1].Length)}, 0)

	return 0
}

func (self *FS) Release(path string, fh uint64) (errc int) {
	fmt.Printf("Release(\"%s\", %d)\n", path, fh)
	if self.fha.Release(fh) {
		return 0
	}

	return -fuse.ENOSYS
}
