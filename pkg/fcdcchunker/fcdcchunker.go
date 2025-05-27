package fcdcchunker

import (
	"context"
	"io"

	"github.com/tigerwill90/fastcdc"
)

type Chunker struct {
	chunker *fastcdc.FastCDC
}

func New() (*Chunker, error) {
	chunker, err := fastcdc.NewChunker(context.Background(), fastcdc.With64kChunks(), fastcdc.WithStreamMode())
	if err != nil {
		return nil, err
	}

	return &Chunker{chunker: chunker}, nil
}

func (c *Chunker) Split(data io.Reader, fn func(offset, length uint, chunk []byte) error) error {
	return c.chunker.Split(data, fn)
}

func (c *Chunker) Finalize(fn func(offset, length uint, chunk []byte) error) error {
	return c.chunker.Finalize(fn)
}
