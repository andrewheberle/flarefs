package main

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"slices"

	chunkers "github.com/PlakarKorp/go-cdc-chunkers/v2"
	_ "github.com/PlakarKorp/go-cdc-chunkers/v2/chunkers/fastcdc"
)

// maxChunk is the largest chunk the server accepts.
const maxChunk = 4 << 20

// A saving is what one saved version uploads at one average chunk size.
type saving struct {
	Label     string `json:"label"`
	Average   int    `json:"average"`
	Version   int    `json:"version"`
	Size      int64  `json:"size"`
	Chunks    int    `json:"chunks"`
	NewChunks int    `json:"new_chunks"`
	NewBytes  int64  `json:"new_bytes"`
}

// dedup chunks each version in order, and counts what each would upload: its
// chunks that no earlier version has, since the Volume keeps them all until
// garbage collection, and MissingChunks asks about the Volume's.
func dedup(args []string) error {
	fs := flag.NewFlagSet("dedup", flag.ExitOnError)
	averages := fs.String("averages", "256K,512K,1M,2M", "FastCDC averages, powers of two below 4M")
	label := fs.String("label", "", "a name for this series, such as word-a; file names are never printed")
	out := fs.String("out", "", "append results as JSON lines to this file")
	_ = fs.Parse(args)
	files := fs.Args()
	if len(files) < 2 {
		return errors.New("give at least two versions, oldest first")
	}
	avgs, err := parseSizes(*averages)
	if err != nil {
		return err
	}
	var w io.Writer = io.Discard
	if *out != "" {
		f, err := os.OpenFile(*out, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
		if err != nil {
			return err
		}
		defer f.Close()
		w = f
	}
	enc := json.NewEncoder(w)
	fmt.Printf("%-12s %7s %4s %10s %7s %6s %10s %6s\n", "label", "average", "ver", "size KiB", "chunks", "new", "new KiB", "new %")
	for _, avg := range avgs {
		opts, err := chunkOptions(avg)
		if err != nil {
			return err
		}
		known := map[[32]byte]bool{}
		var uploads []int64
		for v, name := range files {
			s, err := chunkFile(name, opts, known)
			if err != nil {
				return fmt.Errorf("version %d: %w", v, err)
			}
			s.Label, s.Average, s.Version = *label, avg, v
			fmt.Printf("%-12s %7s %4d %10d %7d %6d %10d %5.1f%%\n", s.Label, sizeName(avg), v, s.Size>>10, s.Chunks,
				s.NewChunks, s.NewBytes>>10, 100*float64(s.NewBytes)/float64(max(s.Size, 1)))
			if err := enc.Encode(s); err != nil {
				return err
			}
			if v > 0 {
				uploads = append(uploads, s.NewBytes)
			}
		}
		slices.Sort(uploads)
		fmt.Printf("%-12s %7s  per save: median %d KiB, worst %d KiB\n\n", *label, sizeName(avg),
			uploads[len(uploads)/2]>>10, uploads[len(uploads)-1]>>10)
	}
	return nil
}

// chunkOptions follows the client's ratios, a quarter of the average to four
// times it, with the largest capped at what the server accepts.
func chunkOptions(avg int) (*chunkers.ChunkerOpts, error) {
	if avg&(avg-1) != 0 || avg >= maxChunk {
		return nil, fmt.Errorf("average %s: want a power of two below 4M", sizeName(avg))
	}
	return &chunkers.ChunkerOpts{MinSize: uint64(avg / 4), NormalSize: uint64(avg), MaxSize: uint64(min(avg*4, maxChunk))}, nil
}

// chunkFile chunks one version, counting the chunks not in known, and adds
// them to it.
func chunkFile(name string, opts *chunkers.ChunkerOpts, known map[[32]byte]bool) (saving, error) {
	f, err := os.Open(name)
	if err != nil {
		return saving{}, err
	}
	defer f.Close()
	c, err := chunkers.NewChunker("fastcdc-v1.0.0", f, opts)
	if err != nil {
		return saving{}, err
	}
	var s saving
	for {
		b, err := c.Next()
		if err != nil && !errors.Is(err, io.EOF) {
			return saving{}, err
		}
		if len(b) > 0 {
			h := sha256.Sum256(b)
			s.Size += int64(len(b))
			s.Chunks++
			if !known[h] {
				known[h] = true
				s.NewChunks++
				s.NewBytes += int64(len(b))
			}
		}
		if errors.Is(err, io.EOF) {
			return s, nil
		}
	}
}
