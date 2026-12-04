//go:build windows

package winfsp

import (
	"testing"
	"unsafe"

	"github.com/winfsp/go-winfsp"
)

// TestCreateRequestLayout checks createRequest against the offsets of
// FSP_FSCTL_TRANSACT_REQ in WinFsp's fsctl.h.
func TestCreateRequestLayout(t *testing.T) {
	var r createRequest
	tests := []struct {
		field     string
		got, want uintptr
	}{
		{"Kind", unsafe.Offsetof(r.Kind), 4},
		{"CreateOptions", unsafe.Offsetof(r.CreateOptions), 16},
		{"AllocationSize", unsafe.Offsetof(r.AllocationSize), 32},
		{"DesiredAccess", unsafe.Offsetof(r.DesiredAccess), 48},
		{"GrantedAccess", unsafe.Offsetof(r.GrantedAccess), 52},
		{"ShareAccess", unsafe.Offsetof(r.ShareAccess), 56},
	}
	for _, tt := range tests {
		t.Run(tt.field, func(t *testing.T) {
			if tt.got != tt.want {
				t.Errorf("%s at %d, want %d", tt.field, tt.got, tt.want)
			}
		})
	}
}

// TestFileSystemOf checks that go-winfsp still keeps its FSP_FILE_SYSTEM
// where installSetDelete looks for it.
func TestFileSystemOf(t *testing.T) {
	fsp, err := fileSystemOf(&winfsp.FileSystem{})
	if err != nil {
		t.Fatal(err)
	}
	if fsp != nil {
		t.Errorf("an unmounted FileSystem has FSP_FILE_SYSTEM %p, want nil", fsp)
	}
}
