package nimbus

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/andrewheberle/flarefs/pkg/chunked"
	"github.com/andrewheberle/flarefs/pkg/filecache"
	"github.com/zeebo/blake3"
)

func TestFS_chunkData(t *testing.T) {
	tests := []struct {
		name     string
		chunkNum int
		want     chunked.Chunk
	}{
		{"first chunk", 0, chunked.Chunk{Offset: 0, Length: 32857, Hash: "4b6ff197488670d84f29a5082875407cefdaca1e144a7dfff2966f10d66fd86e"}},
		{"second chunk", 1, chunked.Chunk{Offset: 32857, Length: 16408, Hash: "7cb732359ebf01d77e24996b014830ba2757278b9b271cccc2d573bf6b791455"}},
		{"third chunk", 2, chunked.Chunk{Offset: 49265, Length: 60201, Hash: "5d5fe55ddc7dce5105e76ead6d1aab9022fdc1d7e817409a89c9479c5b6a0e12"}},
	}

	cache, err := filecache.New(filepath.Join("..", "..", ".cache"))
	if err != nil {
		t.Errorf("filecache.New() error = %v", err)
		return
	}

	fs, err := New(cache, nil, nil)
	if err != nil {
		t.Errorf("New() error = %v", err)
		return
	}

	r, err := os.Open(filepath.Join("..", "..", "test", "testdata", "SekienAkashita.jpg"))
	if err != nil {
		t.Errorf("os.Open() error = %v", err)
		return
	}
	defer r.Close()

	chunks, err := fs.chunkData(r)
	if err != nil {
		t.Errorf("FS.chunkData() error = %v", err)
		return
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := chunks[tt.chunkNum]
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("FS.chunkData() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestFS_unChunkData(t *testing.T) {
	chunks := []chunked.Chunk{
		{Offset: 0, Length: 32857, Hash: "4b6ff197488670d84f29a5082875407cefdaca1e144a7dfff2966f10d66fd86e"},
		{Offset: 32857, Length: 16408, Hash: "7cb732359ebf01d77e24996b014830ba2757278b9b271cccc2d573bf6b791455"},
		{Offset: 49265, Length: 60201, Hash: "5d5fe55ddc7dce5105e76ead6d1aab9022fdc1d7e817409a89c9479c5b6a0e12"},
	}

	cache, err := filecache.New(filepath.Join("..", "..", ".cache"))
	if err != nil {
		t.Errorf("filecache.New() error = %v", err)
		return
	}

	fs, err := New(cache, nil, nil)
	if err != nil {
		t.Errorf("New() error = %v", err)
		return
	}

	testFile := filepath.Join("..", "..", "test", "testdata", "SekienAkashita.jpg")
	input, err := os.ReadFile(testFile)
	if err != nil {
		t.Errorf("os.ReadFile() error = %v", err)
		return
	}

	out, err := os.CreateTemp("", "test")
	if err != nil {
		t.Errorf("os.CreateTemp() error = %v", err)
		return
	}
	defer out.Close()
	defer os.Remove(out.Name())

	wantHash := blake3.Sum256(input)
	fs.unChunkData(chunks, out)
	out.Close()

	output, err := os.ReadFile(out.Name())
	if err != nil {
		t.Errorf("os.ReadFile() error = %v", err)
		return
	}

	gotHash := blake3.Sum256(output)

	if !reflect.DeepEqual(gotHash, wantHash) {
		t.Errorf("FS.chunkData() = %v, want %v", gotHash, wantHash)
	}
}
