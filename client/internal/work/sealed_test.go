package work

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"os"
	"path/filepath"
	"testing"
)

// testKey is the cache key the tests' Dirs are given.
var testKey = bytes.Repeat([]byte{7}, KeyLength)

func testKeys(t *testing.T) *keys {
	t.Helper()
	k, err := newKeys(testKey)
	if err != nil {
		t.Fatal(err)
	}
	return k
}

// newSealedFile makes an empty sealed file in a temporary folder.
func newSealedFile(t *testing.T, k *keys) *sealedFile {
	t.Helper()
	f, err := os.OpenFile(filepath.Join(t.TempDir(), "c"), os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = f.Close() })
	s, err := createSealed(f, k)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// op is a write or a truncation, done to a sealed file and to a model of
// its content.
type op struct {
	write    []byte
	at       int64
	truncate int64 // with write nil
}

func (o op) String() string {
	if o.write == nil {
		return fmt.Sprintf("truncate(%d)", o.truncate)
	}
	return fmt.Sprintf("write(%d bytes at %d)", len(o.write), o.at)
}

func (o op) apply(t *testing.T, s *sealedFile, model []byte) []byte {
	t.Helper()
	if o.write == nil {
		if err := s.Truncate(o.truncate); err != nil {
			t.Fatalf("%v: %v", o, err)
		}
		if o.truncate <= int64(len(model)) {
			return model[:o.truncate]
		}
		return append(model, make([]byte, o.truncate-int64(len(model)))...)
	}
	if n, err := s.WriteAt(o.write, o.at); err != nil || n != len(o.write) {
		t.Fatalf("%v = %d, %v", o, n, err)
	}
	if end := o.at + int64(len(o.write)); end > int64(len(model)) {
		model = append(model, make([]byte, end-int64(len(model)))...)
	}
	copy(model[o.at:], o.write)
	return model
}

// fill is n bytes of b.
func fill(b byte, n int) []byte { return bytes.Repeat([]byte{b}, n) }

// checkContent checks that s holds want, read whole, in pieces across
// blocks, and after opening the file again.
func checkContent(t *testing.T, k *keys, s *sealedFile, want []byte) {
	t.Helper()
	if s.Size() != int64(len(want)) {
		t.Fatalf("Size() = %d, want %d", s.Size(), len(want))
	}
	again, err := openSealed(s.f, k)
	if err != nil {
		t.Fatalf("opening again: %v", err)
	}
	for _, f := range []*sealedFile{s, again} {
		if f.Size() != int64(len(want)) {
			t.Fatalf("Size() after opening again = %d, want %d", f.Size(), len(want))
		}
		got := make([]byte, len(want)+10)
		n, err := f.ReadAt(got, 0)
		if n != len(want) || !errors.Is(err, io.EOF) {
			t.Fatalf("ReadAt(all) = %d, %v; want %d, EOF", n, err, len(want))
		}
		if !bytes.Equal(got[:n], want) {
			t.Fatal("the content differs")
		}
		// Pieces that start and end inside blocks, and cross them.
		for _, piece := range []int{1, 100, blockSize - 1, blockSize, blockSize + 1, 3*blockSize + 7} {
			for off := 0; off < len(want); off += piece/2 + 1 {
				p := make([]byte, piece)
				n, err := f.ReadAt(p, int64(off))
				wantN := min(piece, len(want)-off)
				// A short read must say EOF. A whole one may only if it
				// ends at the end.
				atEnd := off+piece >= len(want)
				if n != wantN || (wantN < piece && !errors.Is(err, io.EOF)) || (err != nil && (!atEnd || !errors.Is(err, io.EOF))) {
					t.Fatalf("ReadAt(%d bytes at %d) = %d, %v; want %d", piece, off, n, err, wantN)
				}
				if !bytes.Equal(p[:n], want[off:off+n]) {
					t.Fatalf("ReadAt(%d bytes at %d) differs", piece, off)
				}
			}
		}
	}
	if n, err := s.ReadAt(make([]byte, 1), int64(len(want))); n != 0 || !errors.Is(err, io.EOF) {
		t.Errorf("ReadAt at the end = %d, %v; want 0, EOF", n, err)
	}
}

func TestSealedFile(t *testing.T) {
	const bs = blockSize
	tests := []struct {
		name string
		ops  []op
	}{
		{"empty", nil},
		{"one byte", []op{{write: fill(1, 1)}}},
		{"one block exactly", []op{{write: fill(1, bs)}}},
		{"a block and a byte", []op{{write: fill(1, bs+1)}}},
		{"blocks written one by one", []op{{write: fill(1, bs)}, {write: fill(2, bs), at: bs}, {write: fill(3, bs), at: 2 * bs}}},
		{"inside a block", []op{{write: fill(1, 3*bs)}, {write: fill(2, 10), at: bs + 100}}},
		{"up to a boundary", []op{{write: fill(1, 3*bs)}, {write: fill(2, 100), at: bs - 100}}},
		{"from a boundary", []op{{write: fill(1, 3*bs)}, {write: fill(2, 100), at: bs}}},
		{"across blocks", []op{{write: fill(1, 4*bs)}, {write: fill(2, 2*bs+2), at: bs - 1}}},
		{"over the end", []op{{write: fill(1, bs+10)}, {write: fill(2, bs), at: bs}}},
		{"appending small writes", []op{{write: fill(1, 1000)}, {write: fill(2, 1000), at: 1000}, {write: fill(3, 3000), at: 2000}, {write: fill(4, 5), at: 5000}}},
		{"past the end, in the same block", []op{{write: fill(1, 10)}, {write: fill(2, 10), at: 100}}},
		{"past the end, blocks later", []op{{write: fill(1, 10)}, {write: fill(2, 10), at: 3*bs + 5}}},
		{"into an empty file, past its start", []op{{write: fill(2, 10), at: 2 * bs}}},
		{"truncated inside a block", []op{{write: fill(1, 3*bs)}, {truncate: bs + 100}}},
		{"truncated to a boundary", []op{{write: fill(1, 3*bs)}, {truncate: bs}}},
		{"truncated to nothing", []op{{write: fill(1, 3*bs)}, {truncate: 0}}},
		{"grown past the end", []op{{write: fill(1, 100)}, {truncate: 2*bs + 50}}},
		{"grown, then written", []op{{write: fill(1, 100)}, {truncate: 2 * bs}, {write: fill(2, 50), at: bs + 10}}},
		{"truncated, then written past the end", []op{{write: fill(1, 3*bs)}, {truncate: bs + 1}, {write: fill(2, 10), at: 2 * bs}}},
		{"truncated inside, then grown", []op{{write: fill(1, 2*bs)}, {truncate: 100}, {truncate: bs + 100}}},
	}
	k := testKeys(t)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := newSealedFile(t, k)
			var model []byte
			for _, o := range tt.ops {
				model = o.apply(t, s, model)
			}
			checkContent(t, k, s, model)
			fi, err := s.f.Stat()
			if err != nil {
				t.Fatal(err)
			}
			if fi.Size() != storedSize(int64(len(model))) {
				t.Errorf("the file is %d bytes, want %d", fi.Size(), storedSize(int64(len(model))))
			}
		})
	}
}

// TestSealedFileRandom checks a sealed file against a model of its content
// through random writes and truncations.
func TestSealedFileRandom(t *testing.T) {
	k := testKeys(t)
	r := rand.New(rand.NewPCG(1, 2))
	s := newSealedFile(t, k)
	var model []byte
	for range 300 {
		var o op
		if r.IntN(5) == 0 {
			o = op{truncate: r.Int64N(6 * blockSize)}
		} else {
			o = op{write: fill(byte(r.IntN(255)+1), r.IntN(3*blockSize)+1), at: r.Int64N(5 * blockSize)}
		}
		model = o.apply(t, s, model)
	}
	checkContent(t, k, s, model)
}

func TestSealedFileHoldsNoPlaintext(t *testing.T) {
	k := testKeys(t)
	s := newSealedFile(t, k)
	plain := make([]byte, 5*blockSize+123)
	for i := range plain {
		plain[i] = byte(i * 7)
	}
	if _, err := s.WriteAt(plain, 0); err != nil {
		t.Fatal(err)
	}
	if err := s.Truncate(3*blockSize + 10); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(s.f.Name())
	if err != nil {
		t.Fatal(err)
	}
	for off := 0; off+16 <= len(plain); off += 16 {
		if bytes.Contains(raw, plain[off:off+16]) {
			t.Fatalf("the file holds the plaintext from %d", off)
		}
	}
}

// TestSealedFileAltered checks that a block altered on disk, or moved to
// another's place, fails to read, and the blocks around it still read.
func TestSealedFileAltered(t *testing.T) {
	tests := []struct {
		name  string
		alter func(raw []byte)
	}{
		{"a bit flipped", func(raw []byte) { raw[headerSize+slotSize+100] ^= 1 }},
		{"its tag changed", func(raw []byte) { raw[headerSize+2*slotSize-1] ^= 1 }},
		{"swapped with the next block", func(raw []byte) {
			a := raw[headerSize+slotSize : headerSize+2*slotSize]
			b := raw[headerSize+2*slotSize : headerSize+3*slotSize]
			tmp := append([]byte(nil), a...)
			copy(a, b)
			copy(b, tmp)
		}},
	}
	k := testKeys(t)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := newSealedFile(t, k)
			if _, err := s.WriteAt(fill(1, 4*blockSize), 0); err != nil {
				t.Fatal(err)
			}
			raw, err := os.ReadFile(s.f.Name())
			if err != nil {
				t.Fatal(err)
			}
			tt.alter(raw)
			if _, err := s.f.WriteAt(raw, 0); err != nil {
				t.Fatal(err)
			}
			if _, err := s.ReadAt(make([]byte, 10), blockSize+5); !errors.Is(err, errUnsealed) {
				t.Errorf("reading the altered block: err = %v, want errUnsealed", err)
			}
			if _, err := s.WriteAt([]byte("x"), blockSize+5); !errors.Is(err, errUnsealed) {
				t.Errorf("writing part of the altered block: err = %v, want errUnsealed", err)
			}
			if _, err := s.ReadAt(make([]byte, 10), 0); err != nil {
				t.Errorf("reading the block before: %v", err)
			}
			if _, err := s.ReadAt(make([]byte, 10), 3*blockSize); err != nil {
				t.Errorf("reading a block after: %v", err)
			}
		})
	}
}

// TestSealedFileOtherKey checks that a sealed file opens, but doesn't
// read, under another cache key.
func TestSealedFileOtherKey(t *testing.T) {
	s := newSealedFile(t, testKeys(t))
	if _, err := s.WriteAt(fill(1, 100), 0); err != nil {
		t.Fatal(err)
	}
	other, err := newKeys(bytes.Repeat([]byte{8}, KeyLength))
	if err != nil {
		t.Fatal(err)
	}
	o, err := openSealed(s.f, other)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := o.ReadAt(make([]byte, 10), 0); !errors.Is(err, errUnsealed) {
		t.Errorf("ReadAt under another key: err = %v, want errUnsealed", err)
	}
}

// TestOpenSealedRefuses checks that files that can't be sealed files don't
// open as one.
func TestOpenSealedRefuses(t *testing.T) {
	tests := []struct {
		name    string
		content []byte
	}{
		{"empty", nil},
		{"plaintext", []byte("a plaintext Working copy from before ADR 0024")},
		{"a header too short", contentMagic},
		{"a last block too short to hold a seal", append(append(append([]byte(nil), contentMagic...), make([]byte, saltSize)...), make([]byte, sealOverhead)...)},
	}
	k := testKeys(t)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "c")
			if err := os.WriteFile(path, tt.content, 0o600); err != nil {
				t.Fatal(err)
			}
			f, err := os.Open(path)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = f.Close() }()
			if _, err := openSealed(f, k); !errors.Is(err, errUnsealed) {
				t.Errorf("openSealed error = %v, want errUnsealed", err)
			}
		})
	}
}

func TestSizes(t *testing.T) {
	for _, size := range []int64{0, 1, blockSize - 1, blockSize, blockSize + 1, 10*blockSize + 17} {
		got, ok := contentSize(storedSize(size))
		if !ok || got != size {
			t.Errorf("contentSize(storedSize(%d)) = %d, %v", size, got, ok)
		}
	}
}

func TestState(t *testing.T) {
	k := testKeys(t)
	sealed := k.sealState(7, []byte(`{"id":7}`))
	if bytes.Contains(sealed, []byte(`"id"`)) {
		t.Error("the sealed State holds its plaintext")
	}
	if b, err := k.openState(7, sealed); err != nil || string(b) != `{"id":7}` {
		t.Errorf("openState = %q, %v", b, err)
	}
	if _, err := k.openState(8, sealed); !errors.Is(err, errUnsealed) {
		t.Errorf("another Working copy's State opened: %v", err)
	}
	if _, err := k.openState(7, []byte(`{"id":7}`)); !errors.Is(err, errUnsealed) {
		t.Errorf("a plaintext State opened: %v", err)
	}
}
