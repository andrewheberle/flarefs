package work

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"flag"
	"os"
	"slices"
	"testing"
)

var update = flag.Bool("update", false, "rewrite testdata/chunks.json from what Chunk cuts")

// chunkVectorsPath is what the web app's chunker is tested against too, in
// web/test/chunker.test.ts, so that the two can't drift apart (ADR 0025).
const chunkVectorsPath = "testdata/chunks.json"

type chunkVectors struct {
	About string        `json:"about"`
	Cases []chunkVector `json:"cases"`
}

// chunkVector is content, as the recipe to make it, and the chunks it's cut
// into.
type chunkVector struct {
	Name string `json:"name"`
	// Seed starts the generator, and Mask is what each byte keeps of it. A
	// Seed of 0 makes zeros.
	Seed uint32 `json:"seed"`
	Mask byte   `json:"mask"`
	Size int    `json:"size"`
	// Chunks holds the length and SHA-256 of each chunk, in order.
	Chunks []vectorChunk `json:"chunks"`
}

type vectorChunk struct {
	Length uint32 `json:"length"`
	SHA256 string `json:"sha256"`
}

// content makes v's content: the top byte of each step of xorshift32.
func (v chunkVector) content() []byte {
	b := make([]byte, v.Size)
	x := v.Seed
	for i := range b {
		x ^= x << 13
		x ^= x >> 17
		x ^= x << 5
		b[i] = byte(x>>24) & v.Mask
	}
	return b
}

func TestChunkVectors(t *testing.T) {
	raw, err := os.ReadFile(chunkVectorsPath)
	if err != nil {
		t.Fatal(err)
	}
	var vectors chunkVectors
	if err := json.Unmarshal(raw, &vectors); err != nil {
		t.Fatal(err)
	}
	if len(vectors.Cases) == 0 {
		t.Fatal("no cases")
	}
	for i, v := range vectors.Cases {
		t.Run(v.Name, func(t *testing.T) {
			pieces, err := Chunk(bytes.NewReader(v.content()))
			if err != nil {
				t.Fatal(err)
			}
			got := make([]vectorChunk, len(pieces))
			for i, p := range pieces {
				got[i] = vectorChunk{Length: p.Length, SHA256: hex.EncodeToString(p.Hash[:])}
			}
			if *update {
				vectors.Cases[i].Chunks = got
				return
			}
			if !slices.Equal(got, v.Chunks) {
				t.Errorf("got chunks %v, want %v", got, v.Chunks)
			}
		})
	}
	if *update {
		out, err := json.MarshalIndent(vectors, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(chunkVectorsPath, append(out, '\n'), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}
