package locker

import (
	"reflect"
	"testing"
)

func TestFileHandleAllocator(t *testing.T) {
	fha := NewFileHandleAllocator(nil)

	allocateTests := []struct {
		name   string
		path   string
		want   uint64
		wantfh *FileHandle
	}{
		{"first", "/test1.txt", 1, &FileHandle{Path: "/test1.txt"}},
		{"second", "/test1.txt", 2, &FileHandle{Path: "/test1.txt"}},
		{"third", "/test1.txt", 3, &FileHandle{Path: "/test1.txt"}},
		{"fourth", "/test2.txt", 4, &FileHandle{Path: "/test2.txt"}},
	}

	for _, tt := range allocateTests {
		t.Run(tt.name, func(t *testing.T) {
			got, gotfh := fha.Allocate(tt.path, LockModeRead, nil)
			if got != tt.want {
				t.Errorf("FileHandleAllocator.Allocate() got = %v, want %v", got, tt.want)
			}
			if !reflect.DeepEqual(gotfh, tt.wantfh) {
				t.Errorf("FileHandleAllocator.Allocate() got FH = %v, want %v", gotfh, tt.wantfh)
			}
		})
	}

	// test Get
	if fh := fha.Get(3); fh.Path != "/test1.txt" {
		t.Errorf("FileHandleAllocator.Get() got = %s, want %s", fh.Path, "/test1.txt")
	}

	// test Release (invalid)
	if fha.Release(5) {
		t.Errorf("FileHandleAllocator.Release() got = %v, want %v", true, false)
	}

	// test Count
	if n := fha.Count(); n != 4 {
		t.Errorf("FileHandleAllocator.Count() got = %v, want %v", n, 4)
	}

	// test Release (valid)
	if !fha.Release(3) {
		t.Errorf("FileHandleAllocator.Release() got = %v, want %v", false, true)
	}

	// test Count after Release
	if n := fha.Count(); n != 3 {
		t.Errorf("FileHandleAllocator.Count() got = %v, want %v", n, 3)
	}

	// Allocate (should reuse 3)
	if n, _ := fha.Allocate("/another.txt", LockModeRead, nil); n != 3 {
		t.Errorf("FileHandleAllocator.Count() got = %v, want %v", n, 3)
	}
}
