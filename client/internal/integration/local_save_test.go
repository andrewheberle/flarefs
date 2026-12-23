//go:build integration

package integration

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"testing"
)

// TestChangesReachOpenReaders keeps a file open to read while another
// program on the same machine saves it in place, and then opens it again.
// The reader must see the save, and the new open must read nothing of what
// was there before, as on a local file system: each case runs in a local
// folder first, for the result to match. Linux shares one set of cached
// pages between a file's opens, so a reader that's answered with the old
// content also spoils what the new open reads (#619). The name puts it in
// the Windows job's mounts tests too.
func TestChangesReachOpenReaders(t *testing.T) {
	m := startMount(t, "")
	local := t.TempDir()
	for _, size := range []struct {
		name string
		n    int
	}{{"as long", oldSize}, {"shorter", 64 << 10}, {"longer", oldSize + 1<<20}} {
		for _, reopened := range []bool{false, true} {
			name := "saved " + size.name
			if reopened {
				name += ", by a program that opens it to read and write"
			}
			t.Run(name, func(t *testing.T) {
				file := fmt.Sprintf("local-save-%d-%t.bin", size.n, reopened)
				want := readAroundASave(t, filepath.Join(local, file), size.n, reopened)
				got := readAroundASave(t, m.path(file), size.n, reopened)
				t.Logf("local folder: %s", want)
				if got != want {
					t.Errorf("Volume: %s\nwant %s, as in a local folder", got, want)
				}
			})
		}
	}
	if lost := lostConnection(m); lost != "" {
		t.Fatalf("%s during the test, so its results are void; rerun it", lost)
	}
}

// readAroundASave writes a file of 'o's to path, opens it to read, saves it
// in place as size 'n's, and opens it again. It describes what the first
// open then reads half way through, and what the second reads in all, half
// of it after the first has read. With reopened, the save opens the file to
// read and write, and changes its size at the end; otherwise it empties the
// file first, as a shell's redirection does.
func readAroundASave(t *testing.T, path string, size int, reopened bool) string {
	t.Helper()
	if err := writeFile(path, bytes.Repeat([]byte("o"), oldSize)); err != nil {
		t.Fatal(err)
	}
	reader, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = reader.Close() }()
	before := block(t, reader, 0)

	content := bytes.Repeat([]byte("n"), size)
	if reopened {
		w, err := os.OpenFile(path, os.O_RDWR, 0)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.WriteAt(content, 0); err != nil {
			t.Fatal(err)
		}
		if err := w.Truncate(int64(size)); err != nil {
			t.Fatal(err)
		}
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
	} else if err := writeFile(path, content); err != nil {
		t.Fatal(err)
	}

	next, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = next.Close() }()
	start := make([]byte, 32<<10)
	n, err := io.ReadFull(next, start)
	if err != nil {
		t.Fatalf("reading the start of the saved file: %v", err)
	}
	middle := block(t, reader, oldSize/2)
	rest, err := io.ReadAll(next)
	if err != nil {
		t.Fatal(err)
	}
	return fmt.Sprintf("the reader reads %s, then half way %s; the new open reads %s", before, middle, runs(append(start[:n], rest...)))
}
