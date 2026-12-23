//go:build integration

package integration

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"runtime"
	"testing"
	"time"
)

// oldSize is the size of the version the first reader opens: far more than
// the kernel reads ahead, so the first reader's second half isn't cached
// before it's asked for.
const oldSize = 8 << 20

// TestTwoMountsAnOpenKeepsItsVersion keeps a file open to read on one mount
// while the other saves it in place, and opens it again on the first. The
// reader must go on reading the version it opened, and the new open must
// read the other mount's throughout (ADR 0043, #617). The name puts it in
// the Windows job's mounts tests too.
//
// On Linux, the kernel keeps one set of cached pages and one size for the
// file, whichever version an open is on, so opens of two versions can read
// each other's (#619). The test logs that, and fails only if the client itself
// answers with the wrong version, which it can tell where nothing's cached:
// when the first reader goes on before the new open has read as far.
func TestTwoMountsAnOpenKeepsItsVersion(t *testing.T) {
	a := startMount(t, "")
	b := startMount(t, "")
	for _, saved := range []bool{false, true} {
		for _, size := range []struct {
			name string
			n    int
		}{{"as long", oldSize}, {"shorter", 64 << 10}, {"longer", oldSize + 1<<20}} {
			for _, all := range []bool{false, true} {
				name := "opened by a reader"
				if saved {
					name = "saved here while it's read"
				}
				name += ", then made " + size.name + " there"
				if all {
					name += ", and read in full by the new open"
				}
				t.Run(name, func(t *testing.T) {
					old, updated := readTwoVersions(t, a, b, saved, size.n, all)
					// What the kernel's shared pages and size can change.
					oldShared := runtime.GOOS == "linux" && (all || size.n < oldSize)
					updatedShared := runtime.GOOS == "linux" && !all && size.n >= oldSize
					check := func(what, got, want string, shared bool) {
						switch {
						case got == want:
						case shared:
							t.Logf("known deviation (#619): %s reads %s, want %s", what, got, want)
						default:
							t.Errorf("%s reads %s, want %s", what, got, want)
						}
					}
					check("the first reader's second half", old, fmt.Sprintf("%d o", blockSize), oldShared)
					check("the new open", updated, fmt.Sprintf("%d n", size.n), updatedShared)
				})
			}
		}
	}
	if lost := lostConnection(a, b); lost != "" {
		t.Fatalf("%s during the test, so its results are void; rerun it", lost)
	}
}

// blockSize is how much a read asks for.
const blockSize = 4096

// readTwoVersions opens a file of 'o's through a, reads its start, saves it
// as size 'n's through b, and opens it again through a. It describes what
// the first open then reads half way through, and what the second reads in
// all. With saved, a program on a has the file open when the reader opens
// it, and saves it. With all, the second open reads everything before the
// first goes on, rather than only its start.
func readTwoVersions(t *testing.T, a, b *mount, saved bool, size int, all bool) (old, updated string) {
	t.Helper()
	path := fmt.Sprintf("one-version-%t-%d-%t.bin", saved, size, all)
	content := bytes.Repeat([]byte("o"), oldSize)
	first := content
	if saved {
		first = bytes.Repeat([]byte("p"), oldSize)
	}
	if err := writeFile(a.path(path), first); err != nil {
		t.Fatal(err)
	}
	var writer *os.File
	if saved {
		var err error
		if writer, err = os.OpenFile(a.path(path), os.O_RDWR, 0); err != nil {
			t.Fatal(err)
		}
		defer func() { _ = writer.Close() }()
		if _, err := writer.WriteAt(content, 0); err != nil {
			t.Fatal(err)
		}
	}
	reader, err := os.Open(a.path(path))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = reader.Close() }()
	if got, want := block(t, reader, 0), fmt.Sprintf("%d o", blockSize); got != want {
		t.Fatalf("the first reader starts with %s, want %s", got, want)
	}
	if saved {
		if err := writer.Close(); err != nil {
			t.Fatal(err)
		}
	}
	eventually(t, 10*time.Second, "the other mount reads the file", func() bool { return contentIs(b.path(path), content) })
	if err := writeFile(b.path(path), bytes.Repeat([]byte("n"), size)); err != nil {
		t.Fatal(err)
	}

	// Each try is an open of its own, and reads only the start.
	var next *os.File
	eventually(t, 10*time.Second, "a new open on the first mount reads the new version", func() bool {
		if next, err = os.Open(a.path(path)); err != nil {
			t.Fatal(err)
		}
		if block(t, next, 0) == fmt.Sprintf("%d n", blockSize) {
			return true
		}
		_ = next.Close()
		return false
	})
	defer func() { _ = next.Close() }()
	if all {
		updated = whole(t, next)
	}
	old = block(t, reader, oldSize/2)
	if !all {
		updated = whole(t, next)
	}
	return old, updated
}

// block describes what f reads at off. A read that fails, other than by
// reaching the end, fails the test: it's no version's content.
func block(t *testing.T, f *os.File, off int64) string {
	t.Helper()
	b := make([]byte, blockSize)
	n, err := f.ReadAt(b, off)
	if err != nil && !errors.Is(err, io.EOF) {
		t.Fatal(err)
	}
	return runs(b[:n])
}

// whole describes everything f reads, from its start, as block does.
func whole(t *testing.T, f *os.File) string {
	t.Helper()
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		t.Fatal(err)
	}
	b, err := io.ReadAll(f)
	if err != nil {
		t.Fatal(err)
	}
	return runs(b)
}
