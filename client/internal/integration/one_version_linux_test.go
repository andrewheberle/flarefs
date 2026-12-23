//go:build integration && linux

package integration

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// TestTwoMountsANodeForEachVersion has a file open and mapped on one mount
// while the other saves it twice, and opens each version on the first. The
// kernel must keep the versions apart in everything it caches: each open's
// size and mapping are its own version's, while the file's name gives the
// newest (ADR 0049, #619).
func TestTwoMountsANodeForEachVersion(t *testing.T) {
	const page = 4096
	a := startMount(t, "")
	b := startMount(t, "")
	path := "nodes.bin"
	type version struct {
		f       *os.File
		mem     []byte
		letter  byte
		size    int
		inode   uint64
		written time.Time
	}
	var versions []*version
	defer func() {
		for _, v := range versions {
			_ = unix.Munmap(v.mem)
			_ = v.f.Close()
		}
	}()
	inode := func(info fs.FileInfo) uint64 { return info.Sys().(*syscall.Stat_t).Ino }
	check := func(when string) {
		t.Helper()
		for _, v := range versions {
			info, err := v.f.Stat()
			if err != nil {
				t.Errorf("%s: fstat of version %c: %v", when, v.letter, err)
				continue
			}
			if info.Size() != int64(v.size) || !info.ModTime().Equal(v.written) || inode(info) != v.inode {
				t.Errorf("%s: version %c has size %d, written %s, inode number %d; want %d, %s, %d",
					when, v.letter, info.Size(), info.ModTime(), inode(info), v.size, v.written, v.inode)
			}
			if got, want := mapping(t, v.mem), fmt.Sprintf("%d %c", v.size, v.letter); got != want {
				t.Errorf("%s: the mapping of version %c holds %s, want %s", when, v.letter, got, want)
			}
			if got, want := whole(t, v.f), fmt.Sprintf("%d %c", v.size, v.letter); got != want {
				t.Errorf("%s: the open of version %c reads %s, want %s", when, v.letter, got, want)
			}
		}
		last := versions[len(versions)-1]
		info, err := os.Stat(a.path(path))
		if err != nil {
			t.Fatal(err)
		}
		if info.Size() != int64(last.size) || inode(info) != last.inode {
			t.Errorf("%s: the name has size %d, inode number %d; want %d, %d", when, info.Size(), inode(info), last.size, last.inode)
		}
	}

	for _, v := range []*version{{letter: 'o', size: 64 * page}, {letter: 'n', size: 4 * page}, {letter: 'm', size: 100 * page}} {
		content := bytes.Repeat([]byte{v.letter}, v.size)
		if err := writeFile(b.path(path), content); err != nil {
			t.Fatal(err)
		}
		// Seen by its name before it's opened.
		took := eventually(t, 10*time.Second, "the first mount has the new version", func() bool {
			info, err := os.Stat(a.path(path))
			return err == nil && info.Size() == int64(v.size)
		})
		t.Logf("version %c was seen after %s", v.letter, took)
		var err error
		if v.f, err = os.Open(a.path(path)); err != nil {
			t.Fatal(err)
		}
		if v.mem, err = unix.Mmap(int(v.f.Fd()), 0, v.size, unix.PROT_READ, unix.MAP_SHARED); err != nil {
			t.Fatal(err)
		}
		info, err := v.f.Stat()
		if err != nil {
			t.Fatal(err)
		}
		v.inode, v.written = inode(info), info.ModTime()
		versions = append(versions, v)
		check(fmt.Sprintf("once version %c is open", v.letter))
	}
	if versions[0].inode != versions[2].inode {
		t.Errorf("the file's inode number went from %d to %d", versions[0].inode, versions[2].inode)
	}
	// The kernel drops what it cached, so these reads all reach the client.
	for _, v := range versions {
		if err := unix.Fadvise(int(v.f.Fd()), 0, 0, unix.FADV_DONTNEED); err != nil {
			t.Fatal(err)
		}
	}
	check("read again")

	// There's no name to look up for an open file opened again through
	// /proc, so an older version can't be. ADR 0049 has it as a known limit.
	again, err := os.Open(fmt.Sprintf("/proc/self/fd/%d", versions[0].f.Fd()))
	if err == nil {
		_ = again.Close()
	}
	if !errors.Is(err, syscall.ESTALE) {
		t.Errorf("opening an older version again through /proc = %v, want ESTALE", err)
	}

	// By its name, the file is the newest version for changes too.
	if err := os.Truncate(a.path(path), page); err != nil {
		t.Fatal(err)
	}
	last := versions[2]
	if info, err := last.f.Stat(); err != nil || info.Size() != page {
		t.Errorf("after truncating the file by its name, the newest open has %v, %v; want %d bytes", info.Size(), err, page)
	}
	for _, v := range versions[:2] {
		if got, want := whole(t, v.f), fmt.Sprintf("%d %c", v.size, v.letter); got != want {
			t.Errorf("after truncating the file by its name, version %c reads %s, want %s", v.letter, got, want)
		}
	}
	eventually(t, 10*time.Second, "the other mount has the truncated file", func() bool {
		return contentIs(b.path(path), bytes.Repeat([]byte("m"), page))
	})
	if lost := lostConnection(a, b); lost != "" {
		t.Fatalf("%s during the test, so its results are void; rerun it", lost)
	}
}

// mapping describes what a mapping holds, or the fault reading it gets, as
// past the end of a file that got shorter.
//
// The kernel copies it, in a write to a file. Were the test to read it, a
// page not yet in memory would stop it where Go's runtime can't tell. A
// garbage collection then waits for it with everything else stopped, and
// that includes the proxy the client is fetching the page through, so
// neither ends.
func mapping(t *testing.T, mem []byte) string {
	t.Helper()
	f, err := os.CreateTemp(t.TempDir(), "mapping")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	_, fault := f.Write(mem)
	b, err := os.ReadFile(f.Name())
	if err != nil {
		t.Fatal(err)
	}
	if fault != nil {
		return fmt.Sprintf("%s, then a fault: %v", runs(b), fault)
	}
	return runs(b)
}
