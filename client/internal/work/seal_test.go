package work

import (
	"bytes"
	"context"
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
	if _, err := c.WriteAt(t.Context(), []byte(secretContent), 5000); err != nil {
		t.Fatal(err)
	}
	checkNoPlaintext(t, root)
	if err := c.Commit(t.Context(), nil, func(content io.ReaderAt, size int64, _ []Piece, st State) (uint64, error) {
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
	if err := os.WriteFile(d.statePath(st.Name()), b, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(d.contentPath(st.Name()), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

// readLeftover returns a leftover's content.
func readLeftover(t *testing.T, d *Dir, id uint64) string {
	t.Helper()
	l, err := d.OpenLeftover(t.Context(), State{ID: id})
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
				if err := d.sealContent(t.Context(), d.keys.Load(), st.Name(), nil); err != nil {
					t.Fatal(err)
				}
			}
			left, unreadable, err := d.Leftovers(t.Context())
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
			if left, _, err := again.Leftovers(t.Context()); err != nil || len(left) != 1 {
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
	if _, _, err := d.Leftovers(t.Context()); !errors.Is(err, ErrNoKey) {
		t.Errorf("Leftovers() error = %v, want ErrNoKey", err)
	}
	if _, err := d.OpenLeftover(t.Context(), State{ID: 4}); !errors.Is(err, ErrNoKey) {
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
	if _, err := c.WriteAt(t.Context(), []byte(secretContent), 0); err != nil {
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
	left, unreadable, err := other.Leftovers(t.Context())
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
	if left, _, err := again.Leftovers(t.Context()); err != nil || len(left) != 1 {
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
	if _, err := c.WriteAt(t.Context(), fill(1, 3*blockSize), 0); err != nil {
		t.Fatal(err)
	}
	path := d.contentPath("3")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	raw[headerSize+slotSize+50] ^= 1
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := c.ReadAt(t.Context(), make([]byte, 10), blockSize+40); !errors.Is(err, errUnsealed) {
		t.Errorf("ReadAt the altered block: err = %v, want errUnsealed", err)
	}
	if _, err := c.ReadAt(t.Context(), make([]byte, 10), 0); err != nil {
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
		if err := c.Truncate(t.Context(), size); err != nil {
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
	if _, err := c.WriteAt(t.Context(), content, 0); err != nil {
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
			if left, unreadable, err := d.Leftovers(t.Context()); err != nil || len(left) != 1 || unreadable != 0 {
				t.Fatalf("Leftovers() = %+v, %d, %v", left, unreadable, err)
			}
			l, err := d.OpenLeftover(t.Context(), State{ID: 6})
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
	left, unreadable, err := d.Leftovers(t.Context())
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
	if _, err := c.WriteAt(t.Context(), []byte(secretContent), 0); err != nil {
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
	if _, _, err := d.Leftovers(t.Context()); err != nil {
		t.Fatal(err)
	}
	after, err := os.ReadFile(filepath.Join(root, "4"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) {
		t.Error("the sealed content was sealed again")
	}
	// Nor is it taken for this key's, to be read as zeros: it's kept.
	left, unreadable, err := d.Leftovers(t.Context())
	if err != nil || len(left) != 0 || unreadable != 1 {
		t.Errorf("Leftovers() = %+v, %d, %v; want none, 1 unreadable", left, unreadable, err)
	}
	if got, err := os.ReadFile(filepath.Join(root, "4.json")); err != nil || !bytes.Equal(got, b) {
		t.Errorf("the plaintext State was changed: %q, %v", got, err)
	}
}

// TestUnreadableStatesKept checks that a State that can't be read, or is
// damaged, is counted and kept with its content, and doesn't stop the
// others being listed.
func TestUnreadableStatesKept(t *testing.T) {
	tests := []struct {
		name  string
		plant func(t *testing.T, root string)
	}{
		{"can't be read", func(t *testing.T, root string) {
			if err := os.Mkdir(filepath.Join(root, "2.json"), 0o700); err != nil {
				t.Fatal(err)
			}
		}},
		{"sealed, with its magic damaged", func(t *testing.T, root string) {
			leaveCopy(t, root, 2, []byte(secretContent))
			path := filepath.Join(root, "2.json")
			b, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			b[0] ^= 1
			if err := os.WriteFile(path, b, 0o600); err != nil {
				t.Fatal(err)
			}
		}},
		{"plaintext, damaged", func(t *testing.T, root string) {
			plantLegacy(t, root, State{ID: 2, Dirty: true}, secretContent)
			if err := os.WriteFile(filepath.Join(root, "2.json"), []byte("{"), 0o600); err != nil {
				t.Fatal(err)
			}
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			// Listed before and after the one that can't be.
			leaveCopy(t, root, 1, []byte("fine"))
			leaveCopy(t, root, 3, []byte("fine"))
			tt.plant(t, root)
			d, err := openKeyed(root)
			if err != nil {
				t.Fatal(err)
			}
			left, unreadable, err := d.Leftovers(t.Context())
			if err != nil || len(left) != 2 || unreadable != 1 {
				t.Fatalf("Leftovers() = %+v, %d, %v; want copies 1 and 3, and 1 unreadable", left, unreadable, err)
			}
			if _, err := os.Stat(filepath.Join(root, "2.json")); err != nil {
				t.Errorf("2.json went: %v", err)
			}
		})
	}
}

// TestKeptLeftoverOutlivesItsFile checks that a leftover kept unread isn't
// deleted when its file is opened and closed, nor overwritten when it's
// written: it's set aside, as it was.
func TestKeptLeftoverOutlivesItsFile(t *testing.T) {
	root := t.TempDir()
	other, err := OpenDir(root)
	if err != nil {
		t.Fatal(err)
	}
	if err := other.SetKey(bytes.Repeat([]byte{8}, KeyLength)); err != nil {
		t.Fatal(err)
	}
	c := other.Acquire(2)
	if err := c.Fill(State{}, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := c.WriteAt(t.Context(), []byte(secretContent), 0); err != nil {
		t.Fatal(err)
	}
	other.Close()
	var want [2][]byte
	for i, name := range []string{"2", "2.json"} {
		if want[i], err = os.ReadFile(filepath.Join(root, name)); err != nil {
			t.Fatal(err)
		}
	}

	d, err := openKeyed(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	if _, unreadable, err := d.Leftovers(t.Context()); err != nil || unreadable != 1 {
		t.Fatalf("Leftovers() = %d unreadable, %v; want 1", unreadable, err)
	}
	// Opened only to read, then closed.
	d.Release(d.Acquire(2))
	for i, name := range []string{"2", "2.json"} {
		if got, err := os.ReadFile(filepath.Join(root, name)); err != nil || !bytes.Equal(got, want[i]) {
			t.Fatalf("%s after an open and close: changed or gone: %v", name, err)
		}
	}
	// Written, then closed.
	c = d.Acquire(2)
	if err := c.Fill(State{}, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := c.WriteAt(t.Context(), []byte("new"), 0); err != nil {
		t.Fatal(err)
	}
	kept, err := filepath.Glob(filepath.Join(root, keptPrefix+"2-*"))
	if err != nil || len(kept) != 2 {
		t.Fatalf("set aside: %v, %v; want the content and its State", kept, err)
	}
	for _, path := range kept {
		i := 0
		if filepath.Ext(path) == ".json" {
			i = 1
		}
		if got, err := os.ReadFile(path); err != nil || !bytes.Equal(got, want[i]) {
			t.Errorf("%s differs from what was kept: %v", path, err)
		}
	}
}

// TestLeftoversCancelled checks that sealing plaintext leftovers stops
// when the context is done, and leaves the plaintext as it was.
func TestLeftoversCancelled(t *testing.T) {
	root := t.TempDir()
	plantLegacy(t, root, State{ID: 5, Dirty: true}, secretContent)
	d, err := openKeyed(root)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, _, err := d.Leftovers(ctx); !errors.Is(err, context.Canceled) {
		t.Errorf("Leftovers() error = %v, want context.Canceled", err)
	}
	if b, err := os.ReadFile(filepath.Join(root, "5")); err != nil || string(b) != secretContent {
		t.Errorf("the plaintext was changed: %q, %v", b, err)
	}
}

// TestSealedStatePlaintextContent checks that a leftover whose State is
// sealed but whose content isn't, as a crash may leave one being sealed,
// has its content sealed too, and reads as it was.
func TestSealedStatePlaintextContent(t *testing.T) {
	root := t.TempDir()
	leaveCopy(t, root, 6, []byte("old"))
	if err := os.WriteFile(filepath.Join(root, "6"), []byte(secretContent), 0o600); err != nil {
		t.Fatal(err)
	}
	d, err := openKeyed(root)
	if err != nil {
		t.Fatal(err)
	}
	if left, unreadable, err := d.Leftovers(t.Context()); err != nil || len(left) != 1 || unreadable != 0 {
		t.Fatalf("Leftovers() = %+v, %d, %v; want copy 6", left, unreadable, err)
	}
	if got := readLeftover(t, d, 6); got != secretContent {
		t.Errorf("leftover content %q, want %q", got, secretContent)
	}
	checkNoPlaintext(t, root)
}
