//go:build integration

package integration

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// mappedOriginal is the content each case starts the file with: more than
// a page, so the write through the view changes only part of it.
var mappedOriginal = bytes.Repeat([]byte("o"), 64<<10)

// mappedWrite is what each case writes through the view, at the start of
// the file.
var mappedWrite = bytes.Repeat([]byte("m"), 1000)

// TestTwoMountsMappedWriteAfterClose maps a file, closes the open it was
// mapped through, writes through the view, and unmaps it, with and
// without flushing the view first. Then the mount that wrote it, and the
// other one, read the file. Each case runs on a local folder first, NTFS
// on Windows, for the result FlareFS should match. The name puts it in the
// Windows job's mounts tests too.
//
// Cleanup on Windows, and Flush at close() on Linux, commit before the
// write is made. Linux commits it at the Release that follows the unmap
// (ADR 0047). Windows doesn't commit it yet (#585): the other mount never
// sees it, and the writing mount's Working copy keeps it.
func TestTwoMountsMappedWriteAfterClose(t *testing.T) {
	a := startMount(t, "")
	b := startMount(t, "")
	local := t.TempDir()
	changed := append(append([]byte(nil), mappedWrite...), mappedOriginal[len(mappedWrite):]...)
	committed := "write ok; this mount: " + runs(changed) + "; other mount: " + runs(changed)
	// What the Volume gives on Windows until #585 is fixed there: the
	// change stays in the writing mount's Working copy, so only that mount
	// sees it.
	uncommitted := "write ok; this mount: " + runs(changed) + "; other mount: " + runs(mappedOriginal)
	for _, flush := range []bool{true, false} {
		name := "unflushed"
		if flush {
			name = "flushed"
		}
		t.Run(name, func(t *testing.T) {
			file := "mapped-after-close-" + name + ".bin"
			want := writeMappedAfterClose(t, filepath.Join(local, file), filepath.Join(local, file), flush, changed)
			got := writeMappedAfterClose(t, a.path(file), b.path(file), flush, changed)
			t.Logf("local: %s", want)
			t.Logf("Volume: %s", got)
			if want != committed {
				t.Fatalf("the local folder gave %q, want %q: the test's expectation is wrong for this platform", want, committed)
			}
			switch {
			case got == committed:
			case got == uncommitted && !mappedWritesCommit:
				t.Logf("known deviation (#585): the write after close isn't committed")
			case !mappedWritesCommit:
				t.Errorf("Volume: %s\nwant %s,\nor the known deviation (#585) %s", got, committed, uncommitted)
			default:
				t.Errorf("Volume: %s\nwant %s", got, committed)
			}
		})
	}
	if lost := lostConnection(a, b); lost != "" {
		t.Fatalf("%s during the test, so its results are void; rerun it", lost)
	}
}

// writeMappedAfterClose writes mappedOriginal to the file through path,
// and waits for other, the same file through the other mount, to read it.
// Then it writes mappedWrite through a view mapped from an open it closes
// first (mapWriteAfterClose), and describes what path and other read,
// once other reads changed or a few seconds have passed.
func writeMappedAfterClose(t *testing.T, path, other string, flush bool, changed []byte) string {
	t.Helper()
	if err := writeFile(path, mappedOriginal); err != nil {
		t.Fatal(err)
	}
	eventually(t, 3*time.Second, "the other mount reads the file", func() bool {
		return contentIs(other, mappedOriginal)
	})
	result := []string{"write " + mapWriteAfterClose(path, mappedWrite, flush)}
	// Long enough for a commit to reach the other mount, as
	// TestTwoMountsSeeEachOthersChanges allows.
	deadline := time.Now().Add(3 * time.Second)
	for !contentIs(other, changed) && time.Now().Before(deadline) {
		time.Sleep(50 * time.Millisecond)
	}
	for _, side := range []struct{ name, path string }{{"this mount", path}, {"other mount", other}} {
		b, err := os.ReadFile(side.path)
		if err != nil {
			result = append(result, side.name+": "+err.Error())
			continue
		}
		result = append(result, side.name+": "+runs(b))
	}
	return strings.Join(result, "; ")
}
