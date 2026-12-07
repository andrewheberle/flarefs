package work

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// secret is content and a name no file on disk may hold.
const (
	secretContent = "the quarterly figures nobody may read"
	secretName    = "Q3 board minutes.docx"
)

// checkNoPlaintext fails if any file in root holds the secret content or
// name.
func checkNoPlaintext(t *testing.T, root string) {
	t.Helper()
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) == 0 {
		t.Fatal("no files to check")
	}
	for _, e := range entries {
		b, err := os.ReadFile(filepath.Join(root, e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		for _, secret := range []string{secretContent[:16], secretName[:10], "board"} {
			if bytes.Contains(b, []byte(secret)) {
				t.Errorf("%s holds %q", e.Name(), secret)
			}
		}
	}
}

// TestCopyHoldsNoPlaintext checks that a Working copy's content, its
// State and its snapshot at Commit hold none of the file's content or
// path.
func TestCopyHoldsNoPlaintext(t *testing.T) {
	root := t.TempDir()
	d, err := openKeyed(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	c := d.Acquire(1)
	if err := c.Fill(State{Path: []string{"Board", secretName}}, func(w io.Writer) error {
		_, err := io.WriteString(w, strings.Repeat(secretContent, 300))
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.WriteAt([]byte(secretContent), 5000); err != nil {
		t.Fatal(err)
	}
	checkNoPlaintext(t, root)
	if err := c.Commit(func(content io.ReaderAt, size int64, st State) (uint64, error) {
		// The snapshot is on disk while the Commit reads it.
		checkNoPlaintext(t, root)
		got, err := io.ReadAll(io.NewSectionReader(content, 0, size))
		if err != nil {
			return 0, err
		}
		want := []byte(strings.Repeat(secretContent, 300))
		copy(want[5000:], secretContent)
		if !bytes.Equal(got, want) {
			t.Error("the Commit read other content")
		}
		return st.Generation + 1, nil
	}); err != nil {
		t.Fatal(err)
	}
	checkNoPlaintext(t, root)
}

// plantLegacy writes a Working copy as a client from before ADR 0024 left
// it: content and State in plaintext.
func plantLegacy(t *testing.T, root string, st State, content string) {
	t.Helper()
	b, err := json.Marshal(st)
	if err != nil {
		t.Fatal(err)
	}
	d := &Dir{root: root}
	if err := os.WriteFile(d.statePath(st.ID), b, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(d.contentPath(st.ID), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

// readLeftover returns a leftover's content.
func readLeftover(t *testing.T, d *Dir, id uint64) string {
	t.Helper()
	l, err := d.OpenLeftover(id)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = l.Close() }()
	b, err := io.ReadAll(io.NewSectionReader(l, 0, l.Size()))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// TestLegacyLeftoverSealed checks that a plaintext leftover from before
// ADR 0024 is sealed in place when it's listed, and reads as it was.
func TestLegacyLeftoverSealed(t *testing.T) {
	content := strings.Repeat(secretContent, 200)
	st := State{ID: 4, Generation: 3, Path: []string{"Board", secretName}, Dirty: true}
	tests := []struct {
		name string
		// sealedContent is a crash between sealing the content and the
		// State, which leaves the content sealed already.
		sealedContent bool
	}{
		{"content and State in plaintext", false},
		{"content sealed, State in plaintext", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			plantLegacy(t, root, st, content)
			d, err := openKeyed(root)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(d.Close)
			if tt.sealedContent {
				if err := d.sealContent(d.keys.Load(), st.ID); err != nil {
					t.Fatal(err)
				}
			}
			left, unreadable, err := d.Leftovers()
			if err != nil || unreadable != 0 || len(left) != 1 {
				t.Fatalf("Leftovers() = %+v, %d, %v", left, unreadable, err)
			}
			if got := left[0]; got.ID != st.ID || got.Generation != st.Generation || !got.Dirty || strings.Join(got.Path, "/") != "Board/"+secretName {
				t.Errorf("leftover %+v, want %+v", got, st)
			}
			checkNoPlaintext(t, root)
			if got := readLeftover(t, d, st.ID); got != content {
				t.Error("the sealed leftover reads differently")
			}
			// Listed again, as at the next start, it's sealed once only.
			again, err := openKeyed(root)
			if err != nil {
				t.Fatal(err)
			}
			if left, _, err := again.Leftovers(); err != nil || len(left) != 1 {
				t.Fatalf("Leftovers() again = %+v, %v", left, err)
			}
			if got := readLeftover(t, again, st.ID); got != content {
				t.Error("the leftover reads differently at the next start")
			}
		})
	}
}

// TestNoKey checks that before SetKey, no leftover is opened or sealed,
// and no Working copy is filled.
func TestNoKey(t *testing.T) {
	root := t.TempDir()
	plantLegacy(t, root, State{ID: 4, Dirty: true}, secretContent)
	d, err := OpenDir(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	if _, _, err := d.Leftovers(); !errors.Is(err, ErrNoKey) {
		t.Errorf("Leftovers() error = %v, want ErrNoKey", err)
	}
	if _, err := d.OpenLeftover(4); !errors.Is(err, ErrNoKey) {
		t.Errorf("OpenLeftover() error = %v, want ErrNoKey", err)
	}
	if err := d.Acquire(5).Fill(State{}, nil); !errors.Is(err, ErrNoKey) {
		t.Errorf("Fill() error = %v, want ErrNoKey", err)
	}
	b, err := os.ReadFile(filepath.Join(root, "4"))
	if err != nil || string(b) != secretContent {
		t.Errorf("the leftover was touched: %q, %v", b, err)
	}
	if err := d.SetKey(make([]byte, KeyLength-1)); err == nil {
		t.Error("SetKey took a short key")
	}
}

// TestLeftoverUnderAnotherKey checks that a leftover whose State doesn't
// open under the key is counted, and kept as it is: the client never
// wipes what it can't read.
func TestLeftoverUnderAnotherKey(t *testing.T) {
	root := t.TempDir()
	d, err := openKeyed(root)
	if err != nil {
		t.Fatal(err)
	}
	c := d.Acquire(2)
	if err := c.Fill(State{}, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := c.WriteAt([]byte(secretContent), 0); err != nil {
		t.Fatal(err)
	}
	d.Close()

	other, err := OpenDir(root)
	if err != nil {
		t.Fatal(err)
	}
	if err := other.SetKey(bytes.Repeat([]byte{8}, KeyLength)); err != nil {
		t.Fatal(err)
	}
	left, unreadable, err := other.Leftovers()
	if err != nil || len(left) != 0 || unreadable != 1 {
		t.Errorf("Leftovers() = %+v, %d, %v; want none, 1 unreadable", left, unreadable, err)
	}
	for _, name := range []string{"2", "2.json"} {
		if _, err := os.Stat(filepath.Join(root, name)); err != nil {
			t.Errorf("%s went: %v", name, err)
		}
	}
	// With the right key back, it's there.
	again, err := openKeyed(root)
	if err != nil {
		t.Fatal(err)
	}
	if left, _, err := again.Leftovers(); err != nil || len(left) != 1 {
		t.Errorf("Leftovers() with the key = %+v, %v", left, err)
	}
	if got := readLeftover(t, again, 2); got != secretContent {
		t.Errorf("leftover content %q", got)
	}
}

// TestCopyAlteredBlock checks that a Working copy whose block is altered
// on disk fails to read it.
func TestCopyAlteredBlock(t *testing.T) {
	root := t.TempDir()
	d, err := openKeyed(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	c := d.Acquire(3)
	if err := c.Fill(State{}, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := c.WriteAt(fill(1, 3*blockSize), 0); err != nil {
		t.Fatal(err)
	}
	path := d.contentPath(3)
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	raw[headerSize+slotSize+50] ^= 1
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := c.ReadAt(make([]byte, 10), blockSize+40); !errors.Is(err, errUnsealed) {
		t.Errorf("ReadAt the altered block: err = %v, want errUnsealed", err)
	}
	if _, err := c.ReadAt(make([]byte, 10), 0); err != nil {
		t.Errorf("ReadAt another block: %v", err)
	}
}

// TestCopyStat checks that Stat gives the content's size, not the file's.
func TestCopyStat(t *testing.T) {
	d, err := openKeyed(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	c := d.Acquire(3)
	if err := c.Fill(State{}, nil); err != nil {
		t.Fatal(err)
	}
	for _, size := range []int64{0, 10, blockSize, 3*blockSize + 5, 7} {
		if err := c.Truncate(size); err != nil {
			t.Fatal(err)
		}
		if got, _, err := c.Stat(); err != nil || got != size {
			t.Errorf("Stat() after Truncate(%d) = %d, %v", size, got, err)
		}
	}
}

// leaveCopy writes content to Working copy id in root, through a Dir that
// then closes, as a crash leaves it.
func leaveCopy(t *testing.T, root string, id uint64, content []byte) {
	t.Helper()
	d, err := openKeyed(root)
	if err != nil {
		t.Fatal(err)
	}
	c := d.Acquire(id)
	if err := c.Fill(State{}, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := c.WriteAt(content, 0); err != nil {
		t.Fatal(err)
	}
	d.Close()
}

// TestTornLeftover checks that a leftover a crash tore reads with zeros in
// place of what was torn, and counts it lost, rather than failing whole.
func TestTornLeftover(t *testing.T) {
	content := append(append(fill(1, blockSize), fill(2, blockSize)...), fill(3, 100)...)
	tests := []struct {
		name     string
		tear     func(raw []byte) []byte
		want     []byte
		wantLost int
	}{
		{"a block that doesn't open", func(raw []byte) []byte {
			raw[headerSize+slotSize+100] ^= 1
			return raw
		}, append(append(fill(1, blockSize), make([]byte, blockSize)...), fill(3, 100)...), 1},
		{"the last block cut short", func(raw []byte) []byte {
			return raw[:headerSize+2*slotSize+10]
		}, append(fill(1, blockSize), fill(2, blockSize)...), 1},
		{"every block", func(raw []byte) []byte {
			for i := range 3 {
				raw[headerSize+i*slotSize+20] ^= 1
			}
			return raw
		}, make([]byte, len(content)), 3},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			leaveCopy(t, root, 6, content)
			path := filepath.Join(root, "6")
			raw, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, tt.tear(raw), 0o600); err != nil {
				t.Fatal(err)
			}
			d, err := openKeyed(root)
			if err != nil {
				t.Fatal(err)
			}
			if left, unreadable, err := d.Leftovers(); err != nil || len(left) != 1 || unreadable != 0 {
				t.Fatalf("Leftovers() = %+v, %d, %v", left, unreadable, err)
			}
			l, err := d.OpenLeftover(6)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = l.Close() }()
			got, err := io.ReadAll(io.NewSectionReader(l, 0, l.Size()))
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(got, tt.want) {
				t.Errorf("read %d bytes that differ from the %d wanted", len(got), len(tt.want))
			}
			if l.Lost() != tt.wantLost {
				t.Errorf("Lost() = %d, want %d", l.Lost(), tt.wantLost)
			}
		})
	}
}

// TestLeftoversKeptUnread checks that leftovers that can't be read are
// counted and kept, and don't stop the others being listed.
func TestLeftoversKeptUnread(t *testing.T) {
	root := t.TempDir()
	leaveCopy(t, root, 1, []byte("fine"))
	// A State a crash left empty.
	if err := os.WriteFile(filepath.Join(root, "2.json"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "2"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	// A plaintext leftover whose content can't be sealed: here, a folder.
	plantLegacy(t, root, State{ID: 3, Dirty: true}, "")
	if err := os.Remove(filepath.Join(root, "3")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(root, "3"), 0o700); err != nil {
		t.Fatal(err)
	}
	d, err := openKeyed(root)
	if err != nil {
		t.Fatal(err)
	}
	left, unreadable, err := d.Leftovers()
	if err != nil || len(left) != 1 || left[0].ID != 1 || unreadable != 2 {
		t.Fatalf("Leftovers() = %+v, %d, %v; want copy 1, and 2 unreadable", left, unreadable, err)
	}
	for _, name := range []string{"2", "2.json", "3", "3.json"} {
		if _, err := os.Stat(filepath.Join(root, name)); err != nil {
			t.Errorf("%s went: %v", name, err)
		}
	}
}

// TestLegacyStateSealedContentKept checks that content sealed already, as
// under another key, isn't sealed again as if it were plaintext when its
// State is plaintext.
func TestLegacyStateSealedContentKept(t *testing.T) {
	root := t.TempDir()
	// Content sealed under another key.
	other, err := OpenDir(root)
	if err != nil {
		t.Fatal(err)
	}
	if err := other.SetKey(bytes.Repeat([]byte{8}, KeyLength)); err != nil {
		t.Fatal(err)
	}
	c := other.Acquire(4)
	if err := c.Fill(State{}, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := c.WriteAt([]byte(secretContent), 0); err != nil {
		t.Fatal(err)
	}
	other.Close()
	before, err := os.ReadFile(filepath.Join(root, "4"))
	if err != nil {
		t.Fatal(err)
	}
	// And a plaintext State, as a crash while sealing leaves.
	b, err := json.Marshal(State{ID: 4, Dirty: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "4.json"), b, 0o600); err != nil {
		t.Fatal(err)
	}
	d, err := openKeyed(root)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := d.Leftovers(); err != nil {
		t.Fatal(err)
	}
	after, err := os.ReadFile(filepath.Join(root, "4"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) {
		t.Error("the sealed content was sealed again")
	}
}
