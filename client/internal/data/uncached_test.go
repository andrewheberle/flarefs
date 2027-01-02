package data

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"github.com/andrewheberle/flarefs/client/internal/logattr"
)

// errDiskFull is the error a full disk gives on this system. Windows' is
// ERROR_DISK_FULL, as Go's ENOSPC there is a value the system never returns.
var errDiskFull = func() syscall.Errno {
	if runtime.GOOS == "windows" {
		return syscall.Errno(112)
	}
	return syscall.ENOSPC
}()

// faultyDisk stands in for the disk the chunk cache writes to.
type faultyDisk struct {
	mu   sync.Mutex
	err  error
	room func(n int) bool
}

// useFaultyDisk has every Store write its chunks through the faultyDisk it
// returns. Call it before opening the Store, so the Store has stopped
// writing before the real disk is put back.
func useFaultyDisk(t *testing.T) *faultyDisk {
	t.Helper()
	d := &faultyDisk{}
	writeFile = d.write
	t.Cleanup(func() { writeFile = os.WriteFile })
	return d
}

func (d *faultyDisk) write(path string, b []byte, perm os.FileMode) error {
	d.mu.Lock()
	err, room := d.err, d.room
	d.mu.Unlock()
	if err != nil && (room == nil || !room(len(b))) {
		return &fs.PathError{Op: "write", Path: path, Err: err}
	}
	return os.WriteFile(path, b, perm)
}

// fail has writes fail with err, or work if it's nil.
func (d *faultyDisk) fail(err error) { d.failUnless(err, nil) }

// failUnless has a write of n bytes fail with err unless room(n).
func (d *faultyDisk) failUnless(err error, room func(n int) bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.err, d.room = err, room
}

// numbered returns a chunk of n bytes unlike any with another number, and its
// extent.
func numbered(i, n int) ([]byte, Extent) {
	b := pattern(n)
	binary.BigEndian.PutUint32(b, uint32(i))
	return b, Extent{Hash: sha256.Sum256(b), Length: uint32(n)}
}

// mustRead reads all of e's chunk and checks it's want.
func mustRead(t *testing.T, s *Store, e Extent, want []byte) {
	t.Helper()
	got := make([]byte, len(want))
	if _, err := s.ReadAt(t.Context(), e, got, 0); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Error("read the wrong bytes")
	}
}

// TestStoreReadsWhatItCannotCache checks that a file reads right when its
// chunks can't be written to the cache, whatever the reason, and that small
// reads, with readahead, download each chunk once (#682).
func TestStoreReadsWhatItCannotCache(t *testing.T) {
	tests := []struct {
		name string
		// block makes the cache's writes fail.
		block func(t *testing.T, d *faultyDisk, s *Store)
	}{
		{"a full disk", func(_ *testing.T, d *faultyDisk, _ *Store) { d.fail(errDiskFull) }},
		{"a failing disk", func(_ *testing.T, d *faultyDisk, _ *Store) { d.fail(syscall.EIO) }},
		// With the real file system's own error.
		{"no folder for temporary files", func(t *testing.T, _ *faultyDisk, s *Store) {
			if err := os.Remove(s.tmpDir()); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(s.tmpDir(), nil, 0o600); err != nil {
				t.Fatal(err)
			}
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			content := pattern(4000)
			c, chunks := contentOf(content, 1000, 900, 1100, 1000)
			f := newFakeFetcher(chunks...)
			d := useFaultyDisk(t)
			s := openStore(t, t.TempDir(), 1<<20, f)
			tt.block(t, d, s)
			for range 2 {
				if got := readAll(t, NewFile(s, c)); !bytes.Equal(got, content) {
					t.Error("read the wrong bytes")
				}
			}
			for i, e := range c.Extents {
				if n := f.count(e.Hash); n != 1 {
					t.Errorf("chunk %d was downloaded %d times, want 1", i, n)
				}
				if s.Has(e.Hash) {
					t.Errorf("Has says chunk %d is cached", i)
				}
				if !s.readAhead(t.Context(), fileKey{}, nil, e) {
					t.Errorf("readahead refused chunk %d", i)
				}
			}
			s.background.Wait()
			if n := f.total(); n != len(chunks) {
				t.Errorf("%d downloads after reading ahead chunks in memory, want %d", n, len(chunks))
			}
			if used := s.Stats().Used; used != 0 {
				t.Errorf("%d bytes counted as cached, want 0", used)
			}
		})
	}
}

// TestStoreSharesWhatItCannotCache checks that readers waiting on a chunk that
// can't be cached share its download, even when more chunks arrive at once
// than are kept in memory, and that memory stays within its limit.
func TestStoreSharesWhatItCannotCache(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const chunks, readers = 2 * MaxTransfers, 3
		f := newFakeFetcher()
		f.gate = make(chan struct{})
		extents := make([]Extent, chunks)
		for i := range extents {
			var b []byte
			b, extents[i] = numbered(i, 1<<20)
			f.chunks[extents[i].Hash] = b
		}
		useFaultyDisk(t).fail(errDiskFull)
		s := openStore(t, t.TempDir(), 1<<30, f)
		var wg sync.WaitGroup
		for i, e := range extents {
			for range readers {
				wg.Go(func() {
					var got [4]byte
					if _, err := s.ReadAt(t.Context(), e, got[:], 0); err != nil {
						t.Error(err)
					} else if n := binary.BigEndian.Uint32(got[:]); n != uint32(i) {
						t.Errorf("chunk %d read as chunk %d", i, n)
					}
				})
			}
		}
		// Every reader is waiting on its chunk before any arrives.
		synctest.Wait()
		close(f.gate)
		wg.Wait()
		for i, e := range extents {
			if n := f.count(e.Hash); n != 1 {
				t.Errorf("chunk %d was downloaded %d times, want 1", i, n)
			}
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.openedUsed > openedLimit {
			t.Errorf("%d bytes of chunks in memory, want at most 24 MiB", s.openedUsed)
		}
	})
}

// TestStoreMakesRoom checks what goes from the cache when a chunk can't be
// written: on a full disk the least recently read chunks, down to 64 MiB,
// and otherwise nothing.
func TestStoreMakesRoom(t *testing.T) {
	const size = 1 << 20
	const sealed = size + sealOverhead
	tests := []struct {
		name string
		// held is how many chunks are cached before the write fails.
		held int
		err  error
		// add caches the new chunk.
		add func(t *testing.T, s *Store, e Extent, b []byte)
		// elsewhere is set if another program takes the room made.
		elsewhere bool
		// gone lists the chunks removed, and cached says whether the new one
		// went in.
		gone   []int
		cached bool
	}{
		// A chunk is a little smaller than the room it's given, so two go.
		{"a full disk", 70, errDiskFull, readNew, false, []int{1, 2}, true},
		{"a full disk, after an upload", 70, errDiskFull, putNew, false, []int{1, 2}, true},
		{"room taken by another program", 70, errDiskFull, readNew, true, []int{1, 2, 3, 4}, false},
		{"down to 64 MiB", 65, errDiskFull, readNew, true, []int{1}, false},
		{"already at 64 MiB", 64, errDiskFull, readNew, true, nil, false},
		{"another failure", 70, syscall.EACCES, readNew, false, nil, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b, e := numbered(1000, size)
			f := newFakeFetcher(b)
			d := useFaultyDisk(t)
			s := openStore(t, t.TempDir(), 1<<30, f)
			held := make([]Extent, tt.held)
			for i := range held {
				var b []byte
				b, held[i] = numbered(i, size)
				if err := s.Put(held[i].Hash, b); err != nil {
					t.Fatal(err)
				}
			}
			// The oldest chunk, but not the least recently read.
			first, _ := numbered(0, size)
			mustRead(t, s, held[0], first)
			var logs bytes.Buffer
			s.log = slog.New(slog.NewTextHandler(&logs, nil))

			full := int64(tt.held) * sealed
			d.failUnless(tt.err, func(n int) bool {
				return !tt.elsewhere && s.Stats().Used+int64(n) <= full
			})
			tt.add(t, s, e, b)

			var gone []int
			for i, h := range held {
				_, err := os.Stat(s.fileOf(h.Hash))
				if onDisk := err == nil; onDisk != s.Has(h.Hash) {
					t.Errorf("chunk %d: on disk %v, but Has says %v", i, onDisk, !onDisk)
				}
				if err != nil {
					gone = append(gone, i)
				}
			}
			if !slices.Equal(gone, tt.gone) {
				t.Errorf("chunks %v were removed, want %v", gone, tt.gone)
			}
			if got := s.Stats().Evictions; got != uint64(len(tt.gone)) {
				t.Errorf("counted %d evictions, want %d", got, len(tt.gone))
			}
			if got := s.Has(e.Hash); got != tt.cached {
				t.Errorf("the new chunk is cached: %v, want %v", got, tt.cached)
			}
			// A warning only if making room didn't help.
			if warned := logs.Len() > 0; warned == tt.cached {
				t.Errorf("logged %q, want a warning: %v", logs.String(), !tt.cached)
			}
		})
	}
}

// TestStoreMakesRoomPastAStuckFile checks that a chunk whose file can't be
// deleted, as one that's open can't on Windows, stays cached and isn't taken
// for room made, and that the next ones make room in its place (#956).
func TestStoreMakesRoomPastAStuckFile(t *testing.T) {
	const size, sealed = 1 << 20, 1<<20 + sealOverhead
	d := useFaultyDisk(t)
	f := newFakeFetcher()
	s := openStore(t, t.TempDir(), 1<<30, f)
	held := fillNumbered(t, s, 0, 70, size)
	// No system removes a folder that isn't empty.
	stuck := s.fileOf(held[0].Hash)
	if err := os.Remove(stuck); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(stuck, "in the way"), 0o700); err != nil {
		t.Fatal(err)
	}
	var logs bytes.Buffer
	s.log = slog.New(slog.NewTextHandler(&logs, nil))
	d.failUnless(errDiskFull, func(n int) bool { return s.Stats().Used+int64(n) <= 70*sealed })
	for i := range 3 {
		if e := readNumbered(t, s, f, 1000+i, size); !s.Has(e.Hash) {
			t.Errorf("new chunk %d isn't cached", i)
		}
	}
	// Two go for the first, as a chunk needs a little more room than its file.
	// That leaves room for the second, and two more go for the third.
	for i, e := range held {
		if got, want := s.Has(e.Hash), i == 0 || i > 4; got != want {
			t.Errorf("chunk %d: cached %t, want %t", i, got, want)
		}
	}
	if got := s.Stats(); got.Used != 69*sealed || got.Evictions != 4 {
		t.Errorf("%d bytes cached after %d evictions, want %d after 4", got.Used, got.Evictions, 69*sealed)
	}
	if n := strings.Count(logs.String(), "\n"); n != 1 || !strings.Contains(logs.String(), "removing a cached chunk") {
		t.Errorf("logged %d lines, want 1 for the stuck file:\n%s", n, logs.String())
	}
}

// TestStoreCannotMakeRoom checks that when no file can be deleted to make room,
// the chunks stay cached, 16 files are tried for each new one, and the warning
// that it can't be cached says why.
func TestStoreCannotMakeRoom(t *testing.T) {
	const size = 1 << 20
	d, l := useFaultyDisk(t), useLockedFiles(t)
	f := newFakeFetcher()
	s := openStore(t, t.TempDir(), 1<<30, f)
	fillNumbered(t, s, 0, 70, size)
	var logs bytes.Buffer
	s.log = slog.New(slog.NewTextHandler(&logs, nil))
	l.all = true
	d.fail(errDiskFull)
	for i := range 2 {
		readNumbered(t, s, f, 1000+i, size)
		if got, want := l.tries(), 16*(i+1); got != want {
			t.Errorf("%d tries to delete a file after %d new chunks, want %d", got, i+1, want)
		}
	}
	checkCounted(t, s, 70, size)
	if n := strings.Count(logs.String(), uncachedMessage); n != 1 || !strings.Contains(logs.String(), "making room") {
		t.Errorf("logged %d warnings that chunks can't be cached, want 1 that says room couldn't be made:\n%s", n, logs.String())
	}
}

// TestCachedGivesUncachedChunks checks that a chunk only in memory can be
// given to a Volume that lost it (ADR 0030), though it isn't taken to be in
// the Volume.
func TestCachedGivesUncachedChunks(t *testing.T) {
	b, e := numbered(1, 100)
	useFaultyDisk(t).fail(errDiskFull)
	s := openStore(t, t.TempDir(), 1<<20, newFakeFetcher(b))
	mustRead(t, s, e, b)
	if got, err := s.Cached(t.Context(), e.Hash); err != nil || !bytes.Equal(got, b) {
		t.Errorf("Cached gave %d bytes, %v; want the chunk", len(got), err)
	}
	if s.Has(e.Hash) {
		t.Error("Has says the Volume has the chunk")
	}
}

func readNew(t *testing.T, s *Store, e Extent, b []byte) {
	t.Helper()
	mustRead(t, s, e, b)
}

func putNew(t *testing.T, s *Store, e Extent, b []byte) {
	t.Helper()
	if err := s.Put(e.Hash, b); err != nil {
		t.Error(err)
	}
}

// TestStoreCachesAgain checks that the next chunk downloaded is cached as soon
// as the disk can be written again.
func TestStoreCachesAgain(t *testing.T) {
	during, first := numbered(1, 100)
	after, second := numbered(2, 100)
	f := newFakeFetcher(during, after)
	d := useFaultyDisk(t)
	s := openStore(t, t.TempDir(), 1<<20, f)
	d.fail(errDiskFull)
	mustRead(t, s, first, during)
	if s.Has(first.Hash) {
		t.Fatal("a chunk is cached on a full disk")
	}
	d.fail(nil)
	mustRead(t, s, second, after)
	if !s.Has(second.Hash) {
		t.Error("a chunk isn't cached once the disk has room")
	}
	// The first can still be cached too, as after an upload.
	if err := s.Put(first.Hash, during); err != nil || !s.Has(first.Hash) {
		t.Errorf("Put = %v, and Has = %v, for a chunk in memory", err, s.Has(first.Hash))
	}
	mustRead(t, s, first, during)
}

// TestStoreForgetsUncachedChunksOfAnOldKey checks that a chunk only in memory
// goes when the Store is given another key, and stays when it's given the
// same one, as at each Hello.
func TestStoreForgetsUncachedChunksOfAnOldKey(t *testing.T) {
	b, e := numbered(1, 100)
	f := newFakeFetcher(b)
	useFaultyDisk(t).fail(errDiskFull)
	s := openStore(t, t.TempDir(), 1<<20, f)
	mustRead(t, s, e, b)
	if err := s.SetKey(testKey); err != nil {
		t.Fatal(err)
	}
	mustRead(t, s, e, b)
	if n := f.count(e.Hash); n != 1 {
		t.Errorf("%d downloads with the same key, want 1", n)
	}
	if err := s.SetKey(bytes.Repeat([]byte{8}, KeyLength)); err != nil {
		t.Fatal(err)
	}
	s.mu.Lock()
	kept := s.openedUsed
	s.mu.Unlock()
	if kept != 0 {
		t.Errorf("%d bytes still in memory under the old key", kept)
	}
	mustRead(t, s, e, b)
	if n := f.count(e.Hash); n != 2 {
		t.Errorf("%d downloads after a new key, want 2", n)
	}
}

// TestStoreAnswersReadsWithoutKeepingTheChunk checks that a read waiting on a
// chunk that can't be cached gets it from the download, even if the chunk
// isn't in memory by then: here as the key was replaced meanwhile.
func TestStoreAnswersReadsWithoutKeepingTheChunk(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b, e := numbered(1, 100)
		f := newFakeFetcher(b)
		f.gate = make(chan struct{})
		useFaultyDisk(t).fail(errDiskFull)
		s := openStore(t, t.TempDir(), 1<<20, f)
		var wg sync.WaitGroup
		wg.Go(func() {
			got := make([]byte, len(b))
			if _, err := s.ReadAt(t.Context(), e, got, 0); err != nil {
				t.Error(err)
			} else if !bytes.Equal(got, b) {
				t.Error("read the wrong bytes")
			}
		})
		synctest.Wait()
		if err := s.SetKey(bytes.Repeat([]byte{8}, KeyLength)); err != nil {
			t.Fatal(err)
		}
		close(f.gate)
		wg.Wait()
		if n := f.count(e.Hash); n != 1 {
			t.Errorf("%d downloads, want 1", n)
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.openedUsed != 0 {
			t.Errorf("%d bytes kept in memory under the old key", s.openedUsed)
		}
	})
}

// TestStoreWarnsItCannotCache checks when the log warns that chunks can't be
// cached, and that the cache's path and the chunk's hash stay out of a push
// the Device settings started.
func TestStoreWarnsItCannotCache(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		d := useFaultyDisk(t)
		f := newFakeFetcher()
		dir := t.TempDir()
		s := openStore(t, dir, 1<<20, f)
		var local, pushed bytes.Buffer
		s.log = slog.New(slog.NewMultiHandler(
			slog.NewJSONHandler(&local, nil), logattr.Redacting(slog.NewJSONHandler(&pushed, nil))))

		steps := []struct {
			name string
			wait time.Duration
			err  error
			// want is how many warnings there have been by then.
			want int
		}{
			{"a write that works", 0, nil, 0},
			{"the first failure", time.Minute, errDiskFull, 1},
			{"another at once", 0, errDiskFull, 1},
			{"another cause", time.Minute, syscall.EACCES, 1},
			{"just before 10 minutes", 9*time.Minute - time.Second, errDiskFull, 1},
			{"at 10 minutes", time.Second, syscall.EACCES, 2},
			{"soon after that", time.Minute, errDiskFull, 2},
			{"a write that works again", 20 * time.Minute, nil, 2},
			{"a later failure", 0, errDiskFull, 3},
		}
		for i, step := range steps {
			time.Sleep(step.wait)
			d.fail(step.err)
			b, e := numbered(i, 100)
			f.chunks[e.Hash] = b
			mustRead(t, s, e, b)
			if got := strings.Count(local.String(), uncachedMessage); got != step.want {
				t.Errorf("%s: %d warnings so far, want %d", step.name, got, step.want)
			}
			if out := pushed.String(); strings.Contains(out, hex.EncodeToString(e.Hash[:])) {
				t.Errorf("%s: the push names the chunk: %s", step.name, out)
			}
		}
		if got := strings.Count(pushed.String(), uncachedMessage); got != 3 {
			t.Errorf("%d warnings pushed, want 3", got)
		}
		// Windows' paths are escaped in JSON, so look for the folder's name.
		name := filepath.Base(filepath.Dir(dir))
		if !strings.Contains(local.String(), name) {
			t.Errorf("the local log doesn't give the cache's path: %s", local.String())
		}
		if strings.Contains(pushed.String(), name) || !strings.Contains(pushed.String(), logattr.Redacted) {
			t.Errorf("the push gives the cache's path: %s", pushed.String())
		}
	})
}
