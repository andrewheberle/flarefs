package main

import (
	"fmt"
	"os"

	"github.com/andrewheberle/flarefs/pkg/flarefs"
)

func main() {
	if len(os.Args) != 4 {
		fmt.Printf("No cache location, input or output provided\n")
		os.Exit(1)
	}

	if os.Args[2] == os.Args[3] {
		fmt.Printf("Input and outout cannot be the same\n")
		os.Exit(1)
	}

	fs, err := flarefs.NewFlareFS(os.Args[1])
	if err != nil {
		fmt.Printf("Error setting up: %s\n", err)
		os.Exit(1)
	}

	in, err := os.Open(os.Args[2])
	if err != nil {
		fmt.Printf("Error opening input: %s\n", err)
		os.Exit(1)
	}
	defer in.Close()

	chunks, err := fs.ChunkData(in)
	if err != nil {
		fmt.Printf("Error during chunking process: %s\n", err)
		os.Exit(1)
	}

	out, err := os.Create(os.Args[3])
	if err != nil {
		fmt.Printf("Error opening output: %s\n", err)
		os.Exit(1)
	}
	defer out.Close()
	if err := fs.UnChunkData(chunks, out); err != nil {
		fmt.Printf("Error during unchunking process: %s\n", err)
		os.Exit(1)
	}
}
