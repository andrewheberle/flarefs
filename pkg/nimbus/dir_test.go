package nimbus

import (
	"testing"

	"github.com/andrewheberle/flarefs/pkg/filecache"
	"github.com/andrewheberle/flarefs/pkg/memory"
)

func TestFS_Mkdir(t *testing.T) {

	cache, err := filecache.New(".")
	if err != nil {
		t.Errorf("filecache.New(): error = %s", err)
		return
	}
	defer cache.Close()

	registry, err := memory.NewMemoryPathRegistry()
	if err != nil {
		t.Errorf("memory.NewMemoryPathRegistry(): error = %s", err)
		return
	}

	fs, err := New(cache, registry, nil)
	if err != nil {
		t.Errorf("New(): error = %s", err)
		return
	}
	tests := []struct {
		name     string
		path     string
		mode     uint32
		wantErrc int
	}{
		{"create root", "/", 0, FuseErrExists},
		{"create /sub1", "/sub1", 0, FuseOK},
		{"create /sub1", "/sub1", 0, FuseErrExists},
		{"create /sub2", "/sub2", 0, FuseOK},
		{"create /sub2/sub1", "/sub2/sub1", 0, FuseOK},
		{"create /sub3/sub1", "/sub3/sub1", 0, FuseErrNotFound},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if gotErrc := fs.Mkdir(tt.path, tt.mode); gotErrc != tt.wantErrc {
				t.Errorf("FS.Mkdir() = %v, want %v", gotErrc, tt.wantErrc)
			}
		})
	}
}
