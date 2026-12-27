package data

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
)

// TestStoreSealsChunks checks that no cached file holds a chunk in the
// clear or is named by its hash, and that reads through the cache still
// return the chunk.
func TestStoreSealsChunks(t *testing.T) {
	data := pattern(300)
	c, chunks := contentOf(data, 100, 100, 100)
	dir := t.TempDir()
	s := openStore(t, dir, 1<<20, newFakeFetcher(chunks[:2]...))
	// Two read, one put after an upload.
	if got := readAll(t, NewFile(s, Content{Size: 200, Extents: c.Extents[:2]})); !bytes.Equal(got, data[:200]) {
		t.Fatal("a read through the cache differs")
	}
	if err := s.Put(c.Extents[2].Hash, chunks[2]); err != nil {
		t.Fatal(err)
	}
	s.background.Wait()
	files := 0
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		files++
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		for i, ch := range chunks {
			if bytes.Contains(b, ch[:32]) {
				t.Errorf("%s holds chunk %d in the clear", path, i)
			}
			if h := sha256.Sum256(ch); d.Name() == hex.EncodeToString(h[:]) {
				t.Errorf("%s is named by chunk %d's hash", path, i)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if files != 3 {
		t.Errorf("%d files cached, want 3", files)
	}
	// From disk, not memory.
	again := openStore(t, dir, 1<<20, nil)
	if got := readAll(t, NewFile(again, Content{Size: 300, Extents: c.Extents})); !bytes.Equal(got, data) {
		t.Error("a read after a restart differs")
	}
}

// TestStoreRefetchesAlteredChunks checks that a cached file that doesn't
// open is treated as missing and fetched again.
func TestStoreRefetchesAlteredChunks(t *testing.T) {
	tests := []struct {
		name  string
		alter func(t *testing.T, b, other []byte) []byte
	}{
		{"one bit flipped", func(_ *testing.T, b, _ []byte) []byte { b[len(b)/2] ^= 1; return b }},
		{"truncated", func(_ *testing.T, b, _ []byte) []byte { return b[:len(b)-1] }},
		{"too short to hold a seal", func(_ *testing.T, b, _ []byte) []byte { return b[:sealOverhead-1] }},
		{"another chunk's file", func(_ *testing.T, _, other []byte) []byte { return other }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			data := pattern(80)
			c, chunks := contentOf(data, 40, 40)
			dir := t.TempDir()
			f := newFakeFetcher(chunks...)
			readAll(t, NewFile(openStore(t, dir, 1<<20, f), c))

			s := openStore(t, dir, 1<<20, f)
			target, other := s.fileOf(c.Extents[0].Hash), s.fileOf(c.Extents[1].Hash)
			b, err := os.ReadFile(target)
			if err != nil {
				t.Fatal(err)
			}
			o, err := os.ReadFile(other)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(target, tt.alter(t, b, o), 0o600); err != nil {
				t.Fatal(err)
			}
			if got := readAll(t, NewFile(s, c)); !bytes.Equal(got, data) {
				t.Error("read the altered copy")
			}
			if n := f.count(c.Extents[0].Hash); n != 2 {
				t.Errorf("fetched %d times, want 2", n)
			}
		})
	}
}

// TestStoreRefetchesWrongContent checks that a cached file that opens, but
// holds other content than its name says, is dropped and the chunk fetched
// again.
func TestStoreRefetchesWrongContent(t *testing.T) {
	data := pattern(80)
	c, chunks := contentOf(data, 40, 40)
	e, wrong := c.Extents[0], chunks[1]
	dir := t.TempDir()
	f := newFakeFetcher(chunks...)
	// Put takes the caller's word for the hash, so it seals the wrong content
	// under the chunk's name.
	if err := openStore(t, dir, 1<<20, f).Put(e.Hash, wrong); err != nil {
		t.Fatal(err)
	}

	// Opened again, as only a chunk cached before this run is checked.
	s := openStore(t, dir, 1<<20, f)
	if !s.Has(e.Hash) {
		t.Fatal("the wrong copy isn't cached")
	}
	got := make([]byte, 40)
	if _, err := s.ReadAt(t.Context(), e, got, 0); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, chunks[0]) {
		t.Error("read the wrong copy")
	}
	if n := f.count(e.Hash); n != 1 {
		t.Errorf("fetched %d times, want 1", n)
	}
	if n := s.Stats().Damaged; n != 1 {
		t.Errorf("%d chunks counted as damaged, want 1", n)
	}
}

// TestStoreOtherKey checks that a cache opened with another key reads
// nothing it holds: a Device given a new key fetches its chunks again.
func TestStoreOtherKey(t *testing.T) {
	data := pattern(40)
	c, chunks := contentOf(data, 40)
	dir := t.TempDir()
	f := newFakeFetcher(chunks...)
	readAll(t, NewFile(openStore(t, dir, 1<<20, f), c))

	other := openStoreWithKey(t, dir, 1<<20, f, bytes.Repeat([]byte{8}, KeyLength))
	if other.Has(c.Extents[0].Hash) {
		t.Error("Has the chunk under another key")
	}
	if got := readAll(t, NewFile(other, c)); !bytes.Equal(got, data) {
		t.Error("a read under another key differs")
	}
	if n := f.count(c.Extents[0].Hash); n != 2 {
		t.Errorf("fetched %d times, want 2", n)
	}
}

// TestStoreRemovesPlaintextChunks checks that the chunks cached in the
// clear before ADR 0024 are removed when the Store opens.
func TestStoreRemovesPlaintextChunks(t *testing.T) {
	dir := t.TempDir()
	chunk := pattern(40)
	h := sha256.Sum256(chunk)
	name := hex.EncodeToString(h[:])
	old := filepath.Join(dir, "chunks", name[:2], name)
	if err := os.MkdirAll(filepath.Dir(old), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(old, chunk, 0o600); err != nil {
		t.Fatal(err)
	}
	f := newFakeFetcher(chunk)
	s := openStore(t, dir, 1<<20, f)
	if _, err := os.Stat(filepath.Join(dir, "chunks")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the plaintext cache is still there: %v", err)
	}
	if s.Has(h) || s.Stats().Used != 0 {
		t.Error("the plaintext chunk is counted in the cache")
	}
	if _, err := s.ReadAt(t.Context(), Extent{Hash: h, Length: 40}, make([]byte, 40), 0); err != nil {
		t.Fatal(err)
	}
	if n := f.count(h); n != 1 {
		t.Errorf("fetched %d times, want 1", n)
	}
}

// TestStoreWithoutKey checks that a Store reads and writes nothing before
// SetKey.
func TestStoreWithoutKey(t *testing.T) {
	chunk := pattern(40)
	h := sha256.Sum256(chunk)
	f := newFakeFetcher(chunk)
	s, err := OpenStore(t.Context(), t.TempDir(), 1<<20, f, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.background.Wait)
	if _, err := s.ReadAt(t.Context(), Extent{Hash: h, Length: 40}, make([]byte, 40), 0); !errors.Is(err, ErrNoKey) {
		t.Errorf("ReadAt error = %v, want ErrNoKey", err)
	}
	if err := s.Put(h, chunk); !errors.Is(err, ErrNoKey) {
		t.Errorf("Put error = %v, want ErrNoKey", err)
	}
	if s.Has(h) {
		t.Error("Has a chunk without a key")
	}
	if f.total() != 0 {
		t.Errorf("%d fetches without a key", f.total())
	}
	if err := s.SetKey(make([]byte, KeyLength-1)); err == nil {
		t.Error("SetKey took a short key")
	}
}

// TestStoreRefetchesChunkAlteredWhileRunning checks that a chunk already
// checked in this run, whose file is altered, is fetched again when it's
// next opened. Another chunk's file, sealed under the same key, doesn't
// open in its place.
func TestStoreRefetchesChunkAlteredWhileRunning(t *testing.T) {
	data := pattern(80)
	c, chunks := contentOf(data, 40, 40)
	f := newFakeFetcher(chunks...)
	s := openStore(t, t.TempDir(), 1<<20, f)
	for _, e := range c.Extents {
		if _, err := s.ReadAt(t.Context(), e, make([]byte, 1), 0); err != nil {
			t.Fatal(err)
		}
	}
	other, err := os.ReadFile(s.fileOf(c.Extents[1].Hash))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(s.fileOf(c.Extents[0].Hash), other, 0o600); err != nil {
		t.Fatal(err)
	}
	// Not read lately, so opened from its file.
	s.mu.Lock()
	s.forgetOpened(s.keys.Load().name(c.Extents[0].Hash))
	s.mu.Unlock()
	p := make([]byte, 40)
	if _, err := s.ReadAt(t.Context(), c.Extents[0], p, 0); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(p, chunks[0]) {
		t.Error("read the other chunk's file")
	}
	if n := f.count(c.Extents[0].Hash); n != 2 {
		t.Errorf("fetched %d times, want 2", n)
	}
}

// TestSealer checks that a sealed chunk opens only with its own key and
// under its own name.
func TestSealer(t *testing.T) {
	k, err := newSealer(testKey)
	if err != nil {
		t.Fatal(err)
	}
	other, err := newSealer(bytes.Repeat([]byte{8}, KeyLength))
	if err != nil {
		t.Fatal(err)
	}
	chunk := pattern(100)
	name := k.name(sha256.Sum256(chunk))
	sealed := k.seal(name, chunk)
	if got, err := k.open(name, sealed); err != nil || !bytes.Equal(got, chunk) {
		t.Fatalf("open = %v, %v; want the chunk", got, err)
	}
	if len(sealed) != len(chunk)+sealOverhead {
		t.Errorf("sealed is %d bytes, want %d", len(sealed), len(chunk)+sealOverhead)
	}
	if again := k.seal(name, chunk); bytes.Equal(again, sealed) {
		t.Error("two seals of one chunk are the same: the nonce isn't fresh")
	}
	tests := []struct {
		name string
		k    *sealer
		file [32]byte
	}{
		{"another key", other, name},
		{"another name", k, k.name([32]byte{1})},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := tt.k.open(tt.file, sealed); !errors.Is(err, errUnsealed) {
				t.Errorf("open error = %v, want errUnsealed", err)
			}
		})
	}
	if k.name([32]byte{1}) == other.name([32]byte{1}) {
		t.Error("two keys name a chunk's file the same")
	}
}

// TestStoreKeepsWhatItOpened checks that a chunk just fetched, or just
// checked after a restart, is kept in memory, so the read that asked for
// it doesn't read its file again.
func TestStoreKeepsWhatItOpened(t *testing.T) {
	data := pattern(40)
	c, chunks := contentOf(data, 40)
	e := c.Extents[0]
	dir := t.TempDir()
	f := newFakeFetcher(chunks...)
	var reads atomic.Int32
	readFile = func(name string) ([]byte, error) {
		reads.Add(1)
		return readSealed(name)
	}
	t.Cleanup(func() { readFile = readSealed })
	tests := []struct {
		name string
		// want is how many times the chunk's file is read.
		want int32
	}{
		{"fetched", 0},
		{"checked after a restart", 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := openStore(t, dir, 1<<20, f)
			reads.Store(0)
			if _, err := s.ReadAt(t.Context(), e, make([]byte, 40), 0); err != nil {
				t.Fatal(err)
			}
			if got := reads.Load(); got != tt.want {
				t.Errorf("the chunk's file was read %d times, want %d", got, tt.want)
			}
		})
	}
	if n := f.count(e.Hash); n != 1 {
		t.Errorf("fetched %d times, want 1", n)
	}
}

// TestReadSealedBounded checks that a cached file too big to hold a sealed
// chunk is refused as one that doesn't open, without reading all of it.
func TestReadSealedBounded(t *testing.T) {
	tests := []struct {
		name    string
		size    int
		wantErr error
	}{
		{"the largest sealed chunk", MaxChunkLength + sealOverhead, nil},
		{"one byte more", MaxChunkLength + sealOverhead + 1, errUnsealed},
		{"far bigger", 4 * MaxChunkLength, errUnsealed},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "f")
			if err := os.WriteFile(path, make([]byte, tt.size), 0o600); err != nil {
				t.Fatal(err)
			}
			b, err := readSealed(path)
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("readSealed error = %v, want %v", err, tt.wantErr)
			}
			if tt.wantErr == nil && len(b) != tt.size {
				t.Errorf("read %d bytes, want %d", len(b), tt.size)
			}
			if tt.wantErr != nil && cap(b) > MaxChunkLength+sealOverhead+1 {
				t.Errorf("held %d bytes of an oversized file", cap(b))
			}
		})
	}
}

// TestStoreRefetchesOversizedChunk checks that a cached file too big to be
// a sealed chunk is dropped and the chunk fetched again.
func TestStoreRefetchesOversizedChunk(t *testing.T) {
	data := pattern(40)
	c, chunks := contentOf(data, 40)
	dir := t.TempDir()
	f := newFakeFetcher(chunks...)
	readAll(t, NewFile(openStore(t, dir, 64<<20, f), c))

	s := openStore(t, dir, 64<<20, f)
	if err := os.WriteFile(s.fileOf(c.Extents[0].Hash), make([]byte, MaxChunkLength+sealOverhead+1), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := readAll(t, NewFile(s, c)); !bytes.Equal(got, data) {
		t.Error("read the oversized file")
	}
	if n := f.count(c.Extents[0].Hash); n != 2 {
		t.Errorf("fetched %d times, want 2", n)
	}
}

// TestOpenStoreCancelled checks that a cancelled OpenStore stops before it
// touches the cache.
func TestOpenStoreCancelled(t *testing.T) {
	dir := t.TempDir()
	plain := filepath.Join(dir, "chunks", "ab", "ab01")
	if err := os.MkdirAll(filepath.Dir(plain), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(plain, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := OpenStore(ctx, dir, 1<<20, nil, nil); !errors.Is(err, context.Canceled) {
		t.Errorf("OpenStore error = %v, want context.Canceled", err)
	}
	if _, err := os.Stat(plain); err != nil {
		t.Errorf("a cancelled OpenStore removed the plaintext cache: %v", err)
	}
}
