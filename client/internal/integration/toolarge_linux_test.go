//go:build integration && linux

package integration

import (
	"bytes"
	"os"
	"testing"

	"golang.org/x/sys/unix"
)

// TestMappedFileTooLarge sets a file's size and fills it through a mapping, with
// too many chunks. Nothing that the system writes back is refused, as it would
// be lost, and could leave a hole in a file that then fits: the sync fails, and
// the content is whole.
func TestMappedFileTooLarge(t *testing.T) {
	var m *mount
	lowLimitClient(t).run(func() { m = startMount(t, "") })
	name := m.path("toolarge-mapped.bin")
	content := randomBytes(5 << 20)
	f, err := os.Create(name)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Truncate(int64(len(content))); err != nil {
		t.Fatal(err)
	}
	mem, err := unix.Mmap(int(f.Fd()), 0, len(content), unix.PROT_READ|unix.PROT_WRITE, unix.MAP_SHARED)
	if err != nil {
		t.Fatal(err)
	}
	copy(mem, content)
	if err := unix.Msync(mem, unix.MS_SYNC); err == nil {
		t.Error("msync succeeded, but the file can't be saved")
	}
	if err := unix.Munmap(mem); err != nil {
		t.Error(err)
	}
	// Drop the kernel's pages, so that it's read from the client.
	if err := unix.Fadvise(int(f.Fd()), 0, 0, unix.FADV_DONTNEED); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(name); err != nil || !bytes.Equal(got, content) {
		t.Errorf("it reads %d bytes, %v: want the content, whole", len(got), err)
	}
	_ = f.Close() // fails, as the save does
}
