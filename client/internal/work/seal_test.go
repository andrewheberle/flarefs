package work

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"maps"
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

// plantUnsealed writes a Working copy's files unsealed, as v0.1.0 left them:
// st as its State, and content as it is.
func plantUnsealed(t *testing.T, root string, st State, content string) {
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

// readFiles returns the content of each file in root, by name.
func readFiles(t *testing.T, root string) map[string]string {
	t.Helper()
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	files := map[string]string{}
	for _, e := range entries {
		b, err := os.ReadFile(filepath.Join(root, e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		files[e.Name()] = string(b)
	}
	return files
}

// TestUnsealedLeftoverKept checks that a leftover whose State or content
// isn't sealed is counted as one that can't be read, and kept as it is, and
// doesn't stop the others being listed.
func TestUnsealedLeftoverKept(t *testing.T) {
	st := State{ID: 4, Generation: 3, Path: []string{"Board", secretName}, Dirty: true}
	tests := []struct {
		name  string
		plant func(t *testing.T, root string)
	}{
		{"neither is sealed", func(t *testing.T, root string) { plantUnsealed(t, root, st, secretContent) }},
		{"neither is sealed, with nothing to commit", func(t *testing.T, root string) {
			plantUnsealed(t, root, State{ID: 4, Generation: 3}, secretContent)
		}},
		{"the State isn't", func(t *testing.T, root string) {
			leaveCopy(t, root, 4, []byte(secretContent))
			sealed := readFiles(t, root)["4"]
			plantUnsealed(t, root, st, sealed)
		}},
		{"the State isn't, and there's no content", func(t *testing.T, root string) {
			plantUnsealed(t, root, st, "")
			if err := os.Remove(filepath.Join(root, "4")); err != nil {
				t.Fatal(err)
			}
		}},
		{"the content isn't", func(t *testing.T, root string) {
			leaveCopy(t, root, 4, []byte("old"))
			if err := os.WriteFile(filepath.Join(root, "4"), []byte(secretContent), 0o600); err != nil {
				t.Fatal(err)
			}
		}},
		{"the content isn't, and is shorter than a header", func(t *testing.T, root string) {
			leaveCopy(t, root, 4, []byte("old"))
			if err := os.WriteFile(filepath.Join(root, "4"), []byte("x"), 0o600); err != nil {
				t.Fatal(err)
			}
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			// Listed before and after it.
			leaveCopy(t, root, 1, []byte("fine"))
			leaveCopy(t, root, 6, []byte("fine"))
			tt.plant(t, root)
			before := readFiles(t, root)
			// Again, as at the next start.
			for range 2 {
				d, err := openKeyed(root)
				if err != nil {
					t.Fatal(err)
				}
				left, unreadable, err := d.Leftovers(t.Context())
				if err != nil || len(left) != 2 || left[0].ID != 1 || left[1].ID != 6 || unreadable != 1 {
					t.Errorf("Leftovers() = %+v, %d, %v; want copies 1 and 6, and 1 unreadable", left, unreadable, err)
				}
				if after := readFiles(t, root); !maps.Equal(before, after) {
					t.Errorf("the files changed: %q, want %q", after, before)
				}
			}
		})
	}
}

// TestLeftoverWithoutContent checks that a leftover whose State is sealed is
// listed even if a crash left its content empty, which then reads as empty,
// or missing, which then fails to open.
func TestLeftoverWithoutContent(t *testing.T) {
	for _, missing := range []bool{false, true} {
		t.Run(map[bool]string{false: "empty", true: "missing"}[missing], func(t *testing.T) {
			root := t.TempDir()
			leaveCopy(t, root, 6, []byte("old"))
			path := filepath.Join(root, "6")
			if err := os.Truncate(path, 0); err != nil {
				t.Fatal(err)
			}
			if missing {
				if err := os.Remove(path); err != nil {
					t.Fatal(err)
				}
			}
			d, err := openKeyed(root)
			if err != nil {
				t.Fatal(err)
			}
			left, unreadable, err := d.Leftovers(t.Context())
			if err != nil || len(left) != 1 || left[0].ID != 6 || !left[0].Dirty || unreadable != 0 {
				t.Fatalf("Leftovers() = %+v, %d, %v; want copy 6", left, unreadable, err)
			}
			if missing {
				if _, err := d.OpenLeftover(t.Context(), left[0]); !errors.Is(err, os.ErrNotExist) {
					t.Errorf("OpenLeftover() error = %v, want ErrNotExist", err)
				}
				return
			}
			l, err := d.OpenLeftover(t.Context(), left[0])
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = l.Close() }()
			if n, err := l.ReadAt(make([]byte, 10), 0); n != 0 || !errors.Is(err, io.EOF) || l.Size() != 0 || l.Lost() != 0 {
				t.Errorf("read %d bytes, %v, of a size of %d with %d lost; want none", n, err, l.Size(), l.Lost())
			}
		})
	}
}

// TestNoKey checks that before SetKey, no leftover is listed or opened,
// and no Working copy is filled.
func TestNoKey(t *testing.T) {
	root := t.TempDir()
	plantUnsealed(t, root, State{ID: 4, Dirty: true}, secretContent)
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
	// Content that can't be read: here, a folder.
	leaveCopy(t, root, 3, nil)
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
	// Each start counts it, until its key is back.
	d.Close()
	again, err := openKeyed(root)
	if err != nil {
		t.Fatal(err)
	}
	if left, unreadable, err := again.Leftovers(t.Context()); err != nil || unreadable != 1 || len(left) != 1 || left[0].Name() != "2" {
		t.Errorf("Leftovers() at the next start = %+v, %d, %v; want copy 2, and 1 unreadable", left, unreadable, err)
	}
	if other, err = OpenDir(root); err != nil {
		t.Fatal(err)
	}
	if err := other.SetKey(bytes.Repeat([]byte{8}, KeyLength)); err != nil {
		t.Fatal(err)
	}
	left, _, err := other.Leftovers(t.Context())
	if err != nil || len(left) != 1 || left[0].ID != 2 || !left[0].Dirty {
		t.Fatalf("Leftovers() once the key is back = %+v, %v; want the one set aside", left, err)
	}
	l, err := other.OpenLeftover(t.Context(), left[0])
	if err != nil {
		t.Fatal(err)
	}
	got, err := io.ReadAll(io.NewSectionReader(l, 0, l.Size()))
	_ = l.Close()
	if err != nil || string(got) != secretContent {
		t.Errorf("it holds %q, %v", got, err)
	}
	if err := other.RemoveLeftover(left[0]); err != nil {
		t.Fatal(err)
	}
	if kept, err := filepath.Glob(filepath.Join(root, keptPrefix+"*")); err != nil || len(kept) != 0 {
		t.Errorf("left once it's removed: %v, %v", kept, err)
	}
}

// TestLeftoversCancelled checks that listing leftovers stops when the
// context is done, rather than count them as unreadable.
func TestLeftoversCancelled(t *testing.T) {
	root := t.TempDir()
	leaveCopy(t, root, 5, []byte(secretContent))
	unsealed := t.TempDir()
	plantUnsealed(t, unsealed, State{ID: 5, Dirty: true}, secretContent)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	for name, root := range map[string]string{"sealed": root, "unsealed": unsealed} {
		d, err := openKeyed(root)
		if err != nil {
			t.Fatal(err)
		}
		if _, _, err := d.Leftovers(ctx); !errors.Is(err, context.Canceled) {
			t.Errorf("Leftovers() with one %s: error = %v, want context.Canceled", name, err)
		}
	}
}
