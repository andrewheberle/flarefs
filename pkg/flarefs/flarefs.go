package flarefs

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"

	"github.com/klauspost/compress/zstd"
	"github.com/tigerwill90/fastcdc"
	"github.com/winfsp/cgofuse/fuse"
	"github.com/zeebo/blake3"
)

type FlareFS struct {
	client  *http.Client
	chunker *fastcdc.FastCDC

	chunkCache string

	fuse.FileSystemBase
}

func compress(input []byte) (bytes.Buffer, error) {
	var buf bytes.Buffer

	encoder, err := zstd.NewWriter(
		&buf,
		zstd.WithEncoderLevel(zstd.SpeedFastest))
	if err != nil {
		return buf, err
	}

	if _, err := encoder.Write(input); err != nil {
		return buf, err
	}

	if err := encoder.Close(); err != nil {
		return buf, err
	}

	return buf, nil
}

func uncompress(input []byte) (bytes.Buffer, error) {
	var buf bytes.Buffer

	decoder, err := zstd.NewReader(bytes.NewReader(input))
	if err != nil {
		return buf, err
	}

	if _, err := decoder.WriteTo(&buf); err != nil {
		return buf, err
	}

	return buf, nil
}

func NewFlareFS(chunkCache string) (*FlareFS, error) {
	stat, err := os.Stat(chunkCache)
	if err != nil {
		return nil, fmt.Errorf("chunk cache location missing: %w", err)
	}

	if !stat.IsDir() {
		return nil, fmt.Errorf("chunk cache location must be a directory: %s", chunkCache)
	}

	// set up chunker for deduplication
	chunker, err := fastcdc.NewChunker(context.Background(), fastcdc.WithStreamMode(), fastcdc.With32kChunks())
	if err != nil {
		return nil, fmt.Errorf("could not create chunker: %w", err)
	}

	return &FlareFS{chunker: chunker, chunkCache: chunkCache}, nil
}

func (fs *FlareFS) ChunkData(r io.Reader) ([]string, error) {
	chunks := make([]string, 0)

	if err := fs.chunker.Split(r, func(offset, length uint, chunk []byte) error {
		// hash chunk data and add to list
		name := fmt.Sprintf("%x", blake3.Sum256(chunk))
		chunks = append(chunks, name)
		chunkPath := filepath.Join(fs.chunkCache, name)

		// skip re-writing chunks that already exist and have the correct size
		if stat, err := os.Stat(chunkPath); err == nil && !stat.IsDir() && stat.Size() == int64(length) {
			fmt.Printf("Chunk %s already existed in cache. Skipping...\n", name)
			return nil
		}

		// write chunk
		fmt.Printf("Writing new chunk: %s\n", name)
		return os.WriteFile(chunkPath, chunk, 0600)
	}); err != nil {
		return nil, err
	}

	if err := fs.chunker.Finalize(func(offset, length uint, chunk []byte) error {
		// hash chunk data and add to list
		name := fmt.Sprintf("%x", blake3.Sum256(chunk))
		chunks = append(chunks, name)
		chunkPath := filepath.Join(fs.chunkCache, name)

		// skip re-writing chunks that already exist and have the correct size
		if stat, err := os.Stat(chunkPath); err == nil && !stat.IsDir() && stat.Size() == int64(length) {
			fmt.Printf("Chunk %s already existed in cache. Skipping...\n", name)
			return nil
		}

		// write chunk
		fmt.Printf("Writing new chunk: %s\n", name)
		return os.WriteFile(chunkPath, chunk, 0600)
	}); err != nil {
		return nil, err
	}

	return chunks, nil
}

func toWriter(name string, dst io.Writer) (int64, error) {
	src, err := os.Open(name)
	if err != nil {
		return 0, err
	}
	defer src.Close()

	return io.Copy(dst, src)
}

func (fs *FlareFS) UnChunkData(chunks []string, w io.Writer) error {
	for _, name := range chunks {
		chunkPath := filepath.Join(fs.chunkCache, name)
		if _, err := toWriter(chunkPath, w); err != nil {
			return err
		}
	}
	return nil
}

func (fs *FlareFS) Mkdir(path string, mode uint32) (errc int) {
	return 0
}
