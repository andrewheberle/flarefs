//go:build integration && linux

package integration

import (
	"os"

	"golang.org/x/sys/unix"
)

// viewFlushCommits is whether flushing a view commits the file once the
// open it was mapped through is closed. msync reaches the client as an
// fsync, which commits.
const viewFlushCommits = true

// mapWriteAfterClose opens path to read and write, maps it shared, and
// closes the file, leaving the mapping. Then it writes data at the start
// of the mapping, syncs it with msync if flush is set, and unmaps it. It
// returns "ok", or the step that failed and why.
func mapWriteAfterClose(path string, data []byte, flush bool) string {
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		return "open: " + err.Error()
	}
	info, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return "stat: " + err.Error()
	}
	mem, err := unix.Mmap(int(f.Fd()), 0, int(info.Size()), unix.PROT_READ|unix.PROT_WRITE, unix.MAP_SHARED)
	if err != nil {
		_ = f.Close()
		return "mmap: " + err.Error()
	}
	if err := f.Close(); err != nil {
		_ = unix.Munmap(mem)
		return "close: " + err.Error()
	}
	copy(mem, data)
	if flush {
		if err := unix.Msync(mem, unix.MS_SYNC); err != nil {
			_ = unix.Munmap(mem)
			return "msync: " + err.Error()
		}
	}
	if err := unix.Munmap(mem); err != nil {
		return "munmap: " + err.Error()
	}
	return "ok"
}
