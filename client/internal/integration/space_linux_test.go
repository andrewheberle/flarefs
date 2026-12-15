//go:build integration && linux

package integration

import (
	"syscall"
	"testing"
)

// errDiskFull is the error a write past a Volume's size fails with.
var errDiskFull error = syscall.ENOSPC

// statSpace returns the total and free bytes statfs reports for dir.
func statSpace(t *testing.T, dir string) (total, free uint64) {
	t.Helper()
	var st syscall.Statfs_t
	if err := syscall.Statfs(dir, &st); err != nil {
		t.Fatal(err)
	}
	return st.Blocks * uint64(st.Bsize), st.Bavail * uint64(st.Bsize)
}
