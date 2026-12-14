package work

import (
	"syscall"
	"testing"
)

// TestFillSparseUsesNoDisk checks a sparse fill's content file is holes,
// using no disk for the content, nor does growing it.
func TestFillSparseUsesNoDisk(t *testing.T) {
	m := sparseModel(t, randomBytes(64<<20, 1))
	m.truncate(128 << 20)
	var st syscall.Stat_t
	if err := syscall.Stat(m.c.dir.contentPath(1), &st); err != nil {
		t.Fatal(err)
	}
	if used := st.Blocks * 512; used > 64<<10 {
		t.Errorf("the Working copy of 128 MiB uses %d bytes of disk", used)
	}
}
