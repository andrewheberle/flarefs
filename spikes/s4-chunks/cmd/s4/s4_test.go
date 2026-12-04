package main

import (
	"crypto/rand"
	"os"
	"path/filepath"
	"testing"
)

func TestChunkOptions(t *testing.T) {
	tests := []struct {
		avg      int
		min, max uint64
		bad      bool
	}{
		{256 << 10, 64 << 10, 1 << 20, false},
		{1 << 20, 256 << 10, 4 << 20, false},
		{2 << 20, 512 << 10, 4 << 20, false},
		{4 << 20, 0, 0, true},
		{3 << 20, 0, 0, true},
	}
	for _, tt := range tests {
		o, err := chunkOptions(tt.avg)
		if tt.bad {
			if err == nil {
				t.Errorf("%s: no error", sizeName(tt.avg))
			}
			continue
		}
		if err != nil || o.MinSize != tt.min || o.MaxSize != tt.max {
			t.Errorf("%s: %+v, %v", sizeName(tt.avg), o, err)
		}
	}
}

func TestChunkFileCountsOnlyNewChunks(t *testing.T) {
	dir := t.TempDir()
	data := make([]byte, 8<<20)
	_, _ = rand.Read(data)
	a, b := filepath.Join(dir, "a"), filepath.Join(dir, "b")
	if err := os.WriteFile(a, data, 0o600); err != nil {
		t.Fatal(err)
	}
	edited := append(append(append([]byte{}, data[:4<<20]...), "an edit"...), data[4<<20:]...)
	if err := os.WriteFile(b, edited, 0o600); err != nil {
		t.Fatal(err)
	}
	opts, _ := chunkOptions(1 << 20)
	known := map[[32]byte]bool{}
	first, err := chunkFile(a, opts, known)
	if err != nil {
		t.Fatal(err)
	}
	if first.NewChunks != first.Chunks || first.Size != int64(len(data)) {
		t.Errorf("first version %+v", first)
	}
	second, err := chunkFile(b, opts, known)
	if err != nil {
		t.Fatal(err)
	}
	if second.NewChunks < 1 || second.NewChunks > 2 || second.NewBytes > 8<<20/2 {
		t.Errorf("an edit uploads %+v", second)
	}
}

func TestParseSizes(t *testing.T) {
	got, err := parseSizes("256K,1M,4M")
	if err != nil || len(got) != 3 || got[0] != 256<<10 || got[2] != 4<<20 {
		t.Errorf("%v, %v", got, err)
	}
	if _, err := parseSizes("1G"); err == nil {
		t.Error("1G parsed")
	}
}
