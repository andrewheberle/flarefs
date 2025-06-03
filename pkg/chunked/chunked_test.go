package chunked

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/andrewheberle/flarefs/pkg/filecache"
)

type testMetadata struct {
	chunks []Chunk
}

func (t *testMetadata) Name() string {
	return "SekienAkashita.jpg"
}

func (t *testMetadata) Chunks() []Chunk {
	return []Chunk{
		{Offset: 0, Length: 32857, Hash: "4b6ff197488670d84f29a5082875407cefdaca1e144a7dfff2966f10d66fd86e"},
		{Offset: 32857, Length: 16408, Hash: "7cb732359ebf01d77e24996b014830ba2757278b9b271cccc2d573bf6b791455"},
		{Offset: 49265, Length: 60201, Hash: "5d5fe55ddc7dce5105e76ead6d1aab9022fdc1d7e817409a89c9479c5b6a0e12"},
	}
}

func (t *testMetadata) Atime() time.Time {
	return time.Now()
}

func (t *testMetadata) Ctime() time.Time {
	return time.Now()
}

func (t *testMetadata) Mtime() time.Time {
	return time.Now()
}

func (t *testMetadata) Update(chunks []Chunk) {
}

func TestFile_ReadAt(t *testing.T) {
	store, err := filecache.New(filepath.Join("..", "..", ".cache"))
	file := NewFile(&testMetadata{}, store)

	if err != nil {
		t.Errorf("filecache.New() error = %v, want %v", err, nil)
		return
	}
	tests := []struct {
		name    string
		f       *File
		off     int64
		size    int
		wantN   int
		wantErr bool
		wantEOF bool
	}{
		{"first byte", file, 0, 1, 1, false, false},
		{"first 10 bytes", file, 0, 10, 10, false, false},
		{"1024 bytes", file, 2048, 1024, 1024, false, false},
		{"last byte", file, 109465, 1, 1, false, false},
		{"too big", file, 109500, 100, 0, true, false},
		{"all", file, 0, 200000, 109466, true, true},
	}

	f, err := os.Open(filepath.Join("..", "..", "test", "testdata", "SekienAkashita.jpg"))
	if err != nil {
		t.Errorf("os.Open() error = %v, want %v", err, nil)
		return
	}
	defer f.Close()

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gotB := make([]byte, tt.size)
			wantB := make([]byte, tt.size)
			_, err := f.ReadAt(wantB, tt.off)
			gotN, err := tt.f.ReadAt(gotB, tt.off)
			if (err != nil) != tt.wantErr {
				t.Errorf("File.ReadAt() error = %v, wantErr %v", err, tt.wantErr)
				return
			}
			if err != nil && tt.wantEOF && !errors.Is(err, io.EOF) {
				t.Errorf("File.ReadAt() error = %v, wantEOF %v", err, tt.wantEOF)
				return
			}
			if gotN != tt.wantN {
				t.Errorf("File.ReadAt() = %v, want %v", gotN, tt.wantN)
			}
			if !bytes.Equal(gotB, wantB) {
				t.Errorf("File.ReadAt() b []byte = %v, want %v", gotB, wantB)
			}
		})
	}
}
