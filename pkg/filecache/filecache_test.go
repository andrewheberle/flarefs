package filecache

import (
	"path/filepath"
	"testing"
)

func Test_chunkName(t *testing.T) {
	type args struct {
		name string
	}
	tests := []struct {
		name string
		want string
	}{
		{"0a2d31d4ac82c79e4402f15094d221646c0193de95a5f911a225040bd710735f", filepath.Join("0a", "2d", "0a2d31d4ac82c79e4402f15094d221646c0193de95a5f911a225040bd710735f")},
		{"0a2d", filepath.Join("0a", "2d", "0a2d")},
		{"0a2", "0a2"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := chunkName(tt.name); got != tt.want {
				t.Errorf("chunkName() = %v, want %v", got, tt.want)
			}
		})
	}
}
