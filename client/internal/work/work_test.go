package work

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
	"unicode/utf16"
)

func randomBytes(n int, seed uint64) []byte {
	r := rand.New(rand.NewPCG(seed, seed))
	b := make([]byte, n)
	for i := range b {
		b[i] = byte(r.Uint32())
	}
	return b
}

func TestChunk(t *testing.T) {
	tests := []struct {
		name string
		data []byte
	}{
		{"empty", nil},
		{"smaller than the smallest chunk", randomBytes(1000, 1)},
		{"several chunks", randomBytes(9<<20+123, 2)},
		{"zeros, cut at the largest size", make([]byte, 9<<20)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			pieces, err := Chunk(bytes.NewReader(tt.data))
			if err != nil {
				t.Fatal(err)
			}
			var off int64
			for i, p := range pieces {
				if p.Offset != off {
					t.Fatalf("piece %d at %d, want %d", i, p.Offset, off)
				}
				if p.Length == 0 || p.Length > ChunkMax {
					t.Fatalf("piece %d is %d bytes", i, p.Length)
				}
				if i < len(pieces)-1 && p.Length < ChunkMin {
					t.Fatalf("piece %d, not the last, is %d bytes", i, p.Length)
				}
				off += int64(p.Length)
			}
			if off != int64(len(tt.data)) {
				t.Errorf("pieces cover %d bytes of %d", off, len(tt.data))
			}
		})
	}
}

// TestChunkSizes pins the sizes spike S4 chose (ADR 0016): a 256 KiB
// average, from 64 KiB to 1 MiB.
func TestChunkSizes(t *testing.T) {
	tests := []struct {
		name               string
		data               []byte
		minAvg, maxAvg     int
		largest, smallest  uint32
		checkSmallestPiece bool
	}{
		{"random data averages about 256 KiB", randomBytes(32<<20, 4), 192 << 10, 320 << 10, 1 << 20, 64 << 10, true},
		{"zeros are cut at 1 MiB", make([]byte, 4<<20), 1 << 20, 1 << 20, 1 << 20, 0, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			pieces, err := Chunk(bytes.NewReader(tt.data))
			if err != nil {
				t.Fatal(err)
			}
			if avg := len(tt.data) / len(pieces); avg < tt.minAvg || avg > tt.maxAvg {
				t.Errorf("%d pieces average %d bytes, want %d to %d", len(pieces), avg, tt.minAvg, tt.maxAvg)
			}
			for i, p := range pieces {
				if p.Length > tt.largest {
					t.Errorf("piece %d is %d bytes, more than %d", i, p.Length, tt.largest)
				}
				if tt.checkSmallestPiece && i < len(pieces)-1 && p.Length < tt.smallest {
					t.Errorf("piece %d is %d bytes, less than %d", i, p.Length, tt.smallest)
				}
			}
		})
	}
}

func TestChunkFindsAnEditedFilesOtherChunks(t *testing.T) {
	data := randomBytes(16<<20, 3)
	before, err := Chunk(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	// Insert a few bytes in the middle: content-defined chunks after the
	// edit still match.
	edited := append(append(append([]byte{}, data[:8<<20]...), "an edit"...), data[8<<20:]...)
	after, err := Chunk(bytes.NewReader(edited))
	if err != nil {
		t.Fatal(err)
	}
	old := map[[32]byte]bool{}
	for _, p := range before {
		old[p.Hash] = true
	}
	changed := 0
	for _, p := range after {
		if !old[p.Hash] {
			changed++
		}
	}
	if changed > 2 {
		t.Errorf("%d of %d chunks changed, want at most 2", changed, len(after))
	}
}

func TestConflictName(t *testing.T) {
	at := time.Date(2026, 12, 3, 9, 5, 7, 0, time.Local)
	long := strings.Repeat("a", 250)
	tests := []struct {
		name, file, machine, want string
	}{
		{"with an extension", "Budget.xlsx", "laptop", "Budget (laptop's conflicted copy 2026-12-03 090507).xlsx"},
		{"two dots", "archive.tar.gz", "laptop", "archive.tar (laptop's conflicted copy 2026-12-03 090507).gz"},
		{"no extension", "Makefile", "laptop", "Makefile (laptop's conflicted copy 2026-12-03 090507)"},
		{"a dot file", ".bashrc", "laptop", ".bashrc (laptop's conflicted copy 2026-12-03 090507)"},
		{"a machine name Windows refuses", "a.txt", `pc:1/"x"`, "a (pc_1__x_'s conflicted copy 2026-12-03 090507).txt"},
		{"too long", long + ".txt", "laptop", long[:206] + " (laptop's conflicted copy 2026-12-03 090507).txt"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := ConflictName(tt.file, tt.machine, at)
			if got != tt.want {
				t.Errorf("ConflictName = %q, want %q", got, tt.want)
			}
			if n := len(utf16.Encode([]rune(got))); n > maxName {
				t.Errorf("%d UTF-16 code units, more than %d", n, maxName)
			}
		})
	}
}

func TestRecoveredName(t *testing.T) {
	at := time.Date(2026, 12, 4, 9, 30, 12, 0, time.Local)
	long := strings.Repeat("a", 250)
	tests := []struct {
		name, file, want string
	}{
		{"with an extension", "Budget.xlsx", "Budget (laptop's unsaved changes 2026-12-04 093012).xlsx"},
		{"no extension", "Makefile", "Makefile (laptop's unsaved changes 2026-12-04 093012)"},
		{"too long", long + ".txt", long[:206] + " (laptop's unsaved changes 2026-12-04 093012).txt"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := RecoveredName(tt.file, "laptop", at)
			if got != tt.want {
				t.Errorf("RecoveredName = %q, want %q", got, tt.want)
			}
			if n := len(utf16.Encode([]rune(got))); n > maxName {
				t.Errorf("%d UTF-16 code units, more than %d", n, maxName)
			}
		})
	}
}

func TestCopies(t *testing.T) {
	root := t.TempDir()
	d, err := openKeyed(root)
	if err != nil {
		t.Fatal(err)
	}

	// Two Handles on one file share one Working copy.
	a, b := d.Acquire(7), d.Acquire(7)
	if a != b {
		t.Fatal("two Acquires of one file gave two copies")
	}
	if d.Peek(7) != nil {
		t.Fatal("Peek found a copy with no content")
	}
	if err := a.Fill(State{Generation: 3, Path: []string{"Docs", "a.txt"}}, func(w io.Writer) error {
		_, err := w.Write([]byte("hello"))
		return err
	}); err != nil {
		t.Fatal(err)
	}
	// A second Fill keeps the content.
	if err := b.Fill(State{}, nil); err != nil {
		t.Fatal(err)
	}
	if a.State().Dirty {
		t.Error("dirty before any write")
	}
	if _, err := b.WriteAt(t.Context(), []byte("J"), 0); err != nil {
		t.Fatal(err)
	}
	p := make([]byte, 5)
	if n, err := a.ReadAt(t.Context(), p, 0); n != 5 || string(p) != "Jello" || err != nil {
		t.Errorf("read %q, %v through the other Handle", p[:n], err)
	}
	if !a.State().Dirty || a.State().Generation != 3 {
		t.Errorf("state %+v", a.State())
	}

	// A clean close of one keeps it for the other; a dirty last close keeps
	// it on disk.
	d.Release(a)
	d.Release(b)
	if _, err := os.Stat(d.contentPath("7")); err != nil {
		t.Fatalf("a dirty copy was removed: %v", err)
	}

	// After a crash, a new Dir finds it.
	again, err := openKeyed(root)
	if err != nil {
		t.Fatal(err)
	}
	left, _, err := again.Leftovers(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(left) != 1 || left[0].ID != 7 || !left[0].Dirty || left[0].Path[1] != "a.txt" {
		t.Fatalf("leftovers %+v", left)
	}

	// Committing makes it clean, and the last close then removes it.
	c := d.Acquire(7)
	var committed string
	if err := c.Commit(t.Context(), nil, func(content io.ReaderAt, size int64, _ []Piece, st State) (uint64, error) {
		b := make([]byte, size)
		if _, err := content.ReadAt(b, 0); err != nil {
			return 0, err
		}
		committed = string(b)
		return st.Generation + 1, nil
	}); err != nil {
		t.Fatal(err)
	}
	if committed != "Jello" || c.State().Dirty || c.State().Generation != 4 {
		t.Errorf("committed %q, state %+v", committed, c.State())
	}
	calls := 0
	if err := c.Commit(t.Context(), nil, func(io.ReaderAt, int64, []Piece, State) (uint64, error) { calls++; return 0, nil }); err != nil || calls != 0 {
		t.Errorf("a clean copy committed: %d calls, %v", calls, err)
	}
	d.Release(c)
	if _, err := os.Stat(d.contentPath("7")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a clean copy survived its last close: %v", err)
	}
	if left, _, err := again.Leftovers(t.Context()); err != nil || len(left) != 0 {
		t.Errorf("leftovers %+v, %v", left, err)
	}
}

func TestFailedCommitStaysDirty(t *testing.T) {
	d, err := openKeyed(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	c := d.Acquire(1)
	if err := c.Fill(State{}, nil); err != nil {
		t.Fatal(err)
	}
	if err := c.Truncate(t.Context(), 10); err != nil {
		t.Fatal(err)
	}
	boom := errors.New("boom")
	if err := c.Commit(t.Context(), nil, func(io.ReaderAt, int64, []Piece, State) (uint64, error) { return 0, boom }); !errors.Is(err, boom) {
		t.Fatalf("err = %v", err)
	}
	if !c.State().Dirty {
		t.Error("a failed Commit left the copy clean")
	}
	c.Discard()
	if c.HasContent() || c.State().Dirty {
		t.Error("Discard kept the content")
	}
	if _, err := c.WriteAt(t.Context(), []byte("x"), 0); !errors.Is(err, ErrNoContent) {
		t.Errorf("write after Discard: %v", err)
	}
}

func TestCloseKeepsDirtyCopiesForRecovery(t *testing.T) {
	root := t.TempDir()
	d, err := openKeyed(root)
	if err != nil {
		t.Fatal(err)
	}
	c := d.Acquire(5)
	if err := c.Fill(State{Path: []string{"a.txt"}}, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := c.WriteAt(t.Context(), []byte("unsaved"), 0); err != nil {
		t.Fatal(err)
	}
	d.Close()
	if _, err := c.WriteAt(t.Context(), []byte("x"), 0); !errors.Is(err, ErrNoContent) {
		t.Errorf("write after Close: %v", err)
	}

	again, err := openKeyed(root)
	if err != nil {
		t.Fatal(err)
	}
	left, _, err := again.Leftovers(t.Context())
	if err != nil || len(left) != 1 || !left[0].Dirty {
		t.Fatalf("leftovers %+v, %v", left, err)
	}
	f, err := again.OpenLeftover(t.Context(), State{ID: 5})
	if err != nil {
		t.Fatal(err)
	}
	b, err := io.ReadAll(io.NewSectionReader(f, 0, f.Size()))
	_ = f.Close()
	if err != nil || string(b) != "unsaved" {
		t.Errorf("leftover content %q, %v", b, err)
	}
	// With the files closed, removing them works on every OS.
	if err := again.RemoveLeftover(State{ID: 5}); err != nil {
		t.Fatal(err)
	}
	if files, err := os.ReadDir(root); err != nil || len(files) != 0 {
		t.Errorf("files left: %v, %v", files, err)
	}
}

// within fails the test if f doesn't return within a second, as when it
// waits for a Commit that is waiting for it.
func within(t *testing.T, what string, f func()) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		defer close(done)
		f()
	}()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatalf("%s didn't return within a second", what)
	}
}

// filledCopy returns a Copy of file 1 holding content, at Generation 3,
// and dirty.
func filledCopy(t *testing.T, content string) (*Dir, *Copy) {
	t.Helper()
	d, err := openKeyed(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	// Windows can't remove the folder while the copy is open.
	t.Cleanup(d.Close)
	c := d.Acquire(1)
	if err := c.Fill(State{Generation: 3}, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := c.WriteAt(t.Context(), []byte(content), 0); err != nil {
		t.Fatal(err)
	}
	return d, c
}

func readCopy(t *testing.T, c *Copy) string {
	t.Helper()
	size, _, err := c.Stat()
	if err != nil {
		t.Fatal(err)
	}
	b := make([]byte, size)
	if _, err := c.ReadAt(t.Context(), b, 0); err != nil && !errors.Is(err, io.EOF) {
		t.Fatal(err)
	}
	return string(b)
}

func TestCommitFromASnapshot(t *testing.T) {
	_, c := filledCopy(t, "hello")
	var committed string
	err := c.Commit(t.Context(), nil, func(content io.ReaderAt, size int64, _ []Piece, st State) (uint64, error) {
		// Another Handle reads and writes while the Commit uploads.
		within(t, "a read", func() {
			b := make([]byte, 5)
			if n, err := c.ReadAt(t.Context(), b, 0); n != 5 || string(b) != "hello" || err != nil {
				t.Errorf("read %q, %v during the Commit", b[:n], err)
			}
		})
		within(t, "a write", func() {
			if _, err := c.WriteAt(t.Context(), []byte("J"), 0); err != nil {
				t.Error(err)
			}
		})
		within(t, "a truncation", func() {
			if err := c.Truncate(t.Context(), 6); err != nil {
				t.Error(err)
			}
		})
		// The Commit still sees the content as it was when it started.
		b := make([]byte, size)
		if _, err := content.ReadAt(b, 0); err != nil {
			return 0, err
		}
		committed = string(b)
		return st.Generation + 1, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if committed != "hello" {
		t.Errorf("committed %q, want the content when the Commit started", committed)
	}
	// The writes meanwhile are still to commit, on the new Generation.
	if st := c.State(); !st.Dirty || st.Generation != 4 {
		t.Errorf("state %+v, want dirty at Generation 4", st)
	}
	if err := c.Commit(t.Context(), nil, func(content io.ReaderAt, size int64, _ []Piece, st State) (uint64, error) {
		b := make([]byte, size)
		if _, err := content.ReadAt(b, 0); err != nil {
			return 0, err
		}
		committed = string(b)
		return st.Generation + 1, nil
	}); err != nil {
		t.Fatal(err)
	}
	if committed != "Jello\x00" || c.State().Dirty || c.State().Generation != 5 {
		t.Errorf("committed %q, state %+v", committed, c.State())
	}
}

func TestCommitsAreOneAtATime(t *testing.T) {
	_, c := filledCopy(t, "one")
	started, release := make(chan struct{}), make(chan struct{})
	first := make(chan error, 1)
	go func() {
		first <- c.Commit(t.Context(), nil, func(_ io.ReaderAt, _ int64, _ []Piece, st State) (uint64, error) {
			close(started)
			<-release
			return st.Generation + 1, nil
		})
	}()
	<-started
	if _, err := c.WriteAt(t.Context(), []byte("two"), 0); err != nil {
		t.Fatal(err)
	}
	second := make(chan error, 1)
	var base uint64
	go func() {
		second <- c.Commit(t.Context(), nil, func(_ io.ReaderAt, _ int64, _ []Piece, st State) (uint64, error) {
			base = st.Generation
			return st.Generation + 1, nil
		})
	}()
	select {
	case err := <-second:
		t.Fatalf("a second Commit ran during the first: %v", err)
	case <-time.After(50 * time.Millisecond):
	}
	close(release)
	if err := <-first; err != nil {
		t.Fatal(err)
	}
	if err := <-second; err != nil {
		t.Fatal(err)
	}
	if base != 4 || c.State().Dirty || c.State().Generation != 5 {
		t.Errorf("second Commit based on %d, state %+v", base, c.State())
	}
}

func TestCommitSavedElsewhere(t *testing.T) {
	tests := []struct {
		name string
		// write writes during the Commit.
		write bool
	}{
		{"leaves the content to the opens that have it", false},
		{"keeps writes made meanwhile", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d, c := filledCopy(t, "mine")
			conflicted := fmt.Errorf("conflicted: %w", ErrSavedElsewhere)
			err := c.Commit(t.Context(), nil, func(io.ReaderAt, int64, []Piece, State) (uint64, error) {
				if tt.write {
					within(t, "a write", func() {
						if _, err := c.WriteAt(t.Context(), []byte("!"), 4); err != nil {
							t.Error(err)
						}
					})
				}
				return 0, conflicted
			})
			if !errors.Is(err, conflicted) {
				t.Fatalf("err = %v", err)
			}
			if !tt.write {
				if got := readCopy(t, c); got != "mine" || c.State().Dirty {
					t.Errorf("content %q, state %+v; want it as it was, with nothing to save", got, c.State())
				}
				if d.Current(1) == c {
					t.Error("the file's next open would share it")
				}
				return
			}
			// Still based on the Generation the Commit was refused at, so
			// its next Commit saves the writes somewhere too.
			if got := readCopy(t, c); got != "mine!" {
				t.Errorf("content %q", got)
			}
			if st := c.State(); !st.Dirty || st.Generation != 3 {
				t.Errorf("state %+v, want dirty at Generation 3", st)
			}
		})
	}
}

func TestCommitAfterTheContentWasReplaced(t *testing.T) {
	for _, fail := range []bool{false, true} {
		t.Run(fmt.Sprintf("failed=%v", fail), func(t *testing.T) {
			_, c := filledCopy(t, "old")
			err := c.Commit(t.Context(), nil, func(_ io.ReaderAt, _ int64, _ []Piece, st State) (uint64, error) {
				// An overwrite meanwhile.
				within(t, "an overwrite", func() {
					c.Discard()
					if err := c.Fill(State{Generation: 9}, nil); err != nil {
						t.Error(err)
					}
				})
				if fail {
					return 0, fmt.Errorf("conflicted: %w", ErrSavedElsewhere)
				}
				return st.Generation + 1, nil
			})
			if fail != (err != nil) {
				t.Fatalf("err = %v", err)
			}
			// The Commit's result belongs to the content it replaced.
			if !c.HasContent() || c.State().Dirty || c.State().Generation != 9 {
				t.Errorf("content %v, state %+v", c.HasContent(), c.State())
			}
		})
	}
}

func TestSnapshotsAreRemoved(t *testing.T) {
	root := t.TempDir()
	d, err := openKeyed(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	c := d.Acquire(1)
	if err := c.Fill(State{}, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := c.WriteAt(t.Context(), []byte("x"), 0); err != nil {
		t.Fatal(err)
	}
	snapshots := func() []string {
		names, err := filepath.Glob(filepath.Join(root, snapshotPrefix+"*"))
		if err != nil {
			t.Fatal(err)
		}
		return names
	}
	if err := c.Commit(t.Context(), nil, func(_ io.ReaderAt, _ int64, _ []Piece, st State) (uint64, error) {
		if n := len(snapshots()); n != 1 {
			t.Errorf("%d snapshots during the Commit", n)
		}
		return st.Generation + 1, nil
	}); err != nil {
		t.Fatal(err)
	}
	if names := snapshots(); len(names) != 0 {
		t.Errorf("snapshots left after the Commit: %v", names)
	}

	// One a crash left is removed at the next start.
	if err := os.WriteFile(filepath.Join(root, snapshotPrefix+"123"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := openKeyed(root); err != nil {
		t.Fatal(err)
	}
	if names := snapshots(); len(names) != 0 {
		t.Errorf("snapshots left after a restart: %v", names)
	}
}

func TestLen(t *testing.T) {
	d, err := openKeyed(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	clean, dirty, empty := d.Acquire(1), d.Acquire(2), d.Acquire(3)
	for _, c := range []*Copy{clean, dirty} {
		if err := c.Fill(State{}, func(io.Writer) error { return nil }); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := dirty.WriteAt(t.Context(), []byte("x"), 0); err != nil {
		t.Fatal(err)
	}
	if got := d.Len(); got != 2 {
		t.Errorf("Len() = %d with two filled, want 2: a file that's only open has no Working copy yet", got)
	}
	d.Release(empty)
	d.Release(clean)
	d.Release(dirty)
	if got := d.Len(); got != 1 {
		t.Errorf("Len() = %d after both closed, want 1: the dirty one waits to be committed", got)
	}
}

// TestUnsaved checks which files have a Working copy with changes not yet
// committed: written ones, open or not, until they're abandoned.
func TestUnsaved(t *testing.T) {
	d, err := openKeyed(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	clean, dirty, gone := d.Acquire(1), d.Acquire(2), d.Acquire(3)
	for _, c := range []*Copy{clean, dirty, gone} {
		if err := c.Fill(State{}, func(io.Writer) error { return nil }); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range []*Copy{dirty, gone} {
		if _, err := c.WriteAt(t.Context(), []byte("x"), 0); err != nil {
			t.Fatal(err)
		}
	}
	check := func(when string, want map[uint64]bool) {
		t.Helper()
		for id, want := range want {
			if got := d.Unsaved(id); got != want {
				t.Errorf("%s, Unsaved(%d) = %v, want %v", when, id, got, want)
			}
		}
	}
	check("while open", map[uint64]bool{1: false, 2: true, 3: true, 4: false})
	d.MarkGone(3)
	check("while open, with one gone", map[uint64]bool{1: false, 2: true, 3: false, 4: false})
	for _, c := range []*Copy{clean, dirty, gone} {
		d.Release(c)
	}
	check("once closed", map[uint64]bool{1: false, 2: true, 3: false, 4: false})
}

func TestHeldTimes(t *testing.T) {
	at := func(s int64) time.Time { return time.Unix(s, 0) }
	conflicted := fmt.Errorf("conflicted: %w", ErrSavedElsewhere)
	failed := errors.New("the connection went")
	tests := []struct {
		name string
		// before are held in order before the Commit, and during while it
		// runs.
		before []Times
		during Times
		result error
		// committed is what the Commit got, after is held after it, and
		// take is what TakeTimes then gives.
		committed, after, take Times
	}{
		{
			name:      "the Commit carries them, newer over older, and forgets them",
			before:    []Times{{Created: at(1), Written: at(2)}, {Written: at(3)}},
			committed: Times{Created: at(1), Written: at(3)},
		},
		{
			name:      "times held during the Commit are kept, to be sent",
			before:    []Times{{Written: at(2)}},
			during:    Times{Written: at(4)},
			committed: Times{Written: at(2)},
			after:     Times{Written: at(4)},
			take:      Times{Written: at(4)},
		},
		{
			name:      "a Conflicted copy carries them",
			before:    []Times{{Written: at(2)}},
			result:    conflicted,
			committed: Times{Written: at(2)},
		},
		{
			name:      "a failed Commit keeps them for the next",
			before:    []Times{{Changed: at(5)}},
			result:    failed,
			committed: Times{Changed: at(5)},
			after:     Times{Changed: at(5)},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, c := filledCopy(t, "content")
			for _, held := range tt.before {
				if !c.HoldTimes(held) {
					t.Fatal("a dirty copy didn't hold times")
				}
			}
			var committed Times
			err := c.Commit(t.Context(), nil, func(_ io.ReaderAt, _ int64, _ []Piece, st State) (uint64, error) {
				committed = st.Times
				if !tt.during.IsZero() && !c.HoldTimes(tt.during) {
					t.Error("a copy being committed didn't hold times")
				}
				return st.Generation + 1, tt.result
			})
			if !errors.Is(err, tt.result) {
				t.Fatalf("err = %v, want %v", err, tt.result)
			}
			if committed != tt.committed {
				t.Errorf("the Commit got %+v, want %+v", committed, tt.committed)
			}
			if got := c.State().Times; got != tt.after {
				t.Errorf("held %+v after the Commit, want %+v", got, tt.after)
			}
			take, ok := c.TakeTimes()
			if take != tt.take || ok != !tt.take.IsZero() {
				t.Errorf("TakeTimes = %+v, %v, want %+v", take, ok, tt.take)
			}
			if !tt.take.IsZero() && !c.State().Times.IsZero() {
				t.Errorf("held %+v after TakeTimes", c.State().Times)
			}
		})
	}
}

func TestCleanCopyHoldsNoTimes(t *testing.T) {
	_, c := filledCopy(t, "content")
	if err := c.Commit(t.Context(), nil, func(_ io.ReaderAt, _ int64, _ []Piece, st State) (uint64, error) { return st.Generation + 1, nil }); err != nil {
		t.Fatal(err)
	}
	if c.HoldTimes(Times{Written: time.Unix(1, 0)}) {
		t.Error("a clean copy held times")
	}
	if !c.State().Times.IsZero() {
		t.Errorf("held %+v", c.State().Times)
	}
}

// TestSetAttributes checks which attributes are left for the next Commit once
// a program's are on the server.
func TestSetAttributes(t *testing.T) {
	refused := errors.New("refused")
	_, c := filledCopy(t, "content")
	overwrite := func(attributes, before uint32) {
		t.Helper()
		if err := c.Overwrite(t.Context(), attributes, before); err != nil {
			t.Error(err)
		}
	}
	doubt := func() {
		err := c.Commit(t.Context(), nil, func(_ io.ReaderAt, _ int64, _ []Piece, st State) (uint64, error) {
			return 0, &InDoubtError{Base: st.Generation, Err: errors.New("no reply")}
		})
		if err == nil || len(c.State().Doubts) != 1 {
			t.Errorf("Commit = %v, with %d in doubt", err, len(c.State().Doubts))
		}
	}
	for _, tt := range []struct {
		name string
		do   func()
		err  error  // from setting attributes 4
		then func() // while they're being set
		held *Attributes
	}{
		{"no overwrite", nil, nil, nil, nil},
		{"refused", func() { overwrite(2, 0) }, refused, nil, &Attributes{Set: 2, Before: []uint32{0}}},
		{"after two overwrites, refused", func() { overwrite(3, 0) }, refused, nil, &Attributes{Set: 3, Before: []uint32{0, 2}}},
		{"after an overwrite", nil, nil, nil, nil},
		{"overwritten meanwhile", func() { overwrite(2, 0) }, nil, func() { overwrite(5, 1) }, &Attributes{Set: 5, Before: []uint32{0, 1, 2, 4}}},
		{"with a Commit in doubt", doubt, nil, nil, &Attributes{Set: 4, Before: []uint32{5}, Sent: true}},
	} {
		if tt.do != nil {
			tt.do()
		}
		called := false
		err := c.SetAttributes(4, func() error {
			called = true
			if tt.then != nil {
				tt.then()
			}
			return tt.err
		})
		if !called || !errors.Is(err, tt.err) {
			t.Errorf("%s: SetAttributes = %v, called %t", tt.name, err, called)
		}
		if got := c.State().Attributes; !reflect.DeepEqual(got, tt.held) {
			t.Errorf("%s: %+v held, want %+v", tt.name, got, tt.held)
		}
	}
}

// TestOverwrite checks that an overwrite empties the content, holds the
// attributes for a Commit, drops the times that were held but the creation
// time, and refuses late writes from before it.
func TestOverwrite(t *testing.T) {
	at := func(s int64) time.Time { return time.Unix(s, 0) }
	conflicted := fmt.Errorf("conflicted: %w", ErrSavedElsewhere)
	failed := errors.New("the connection went")
	const first, second = uint32(1), uint32(2)
	for _, tt := range []struct {
		name   string
		during bool // whether the file is overwritten again as it's committed
		result error
		// held are the attributes held after the Commit, or 0.
		held  uint32
		dirty bool
	}{
		{"committed", false, nil, 0, false},
		{"saved elsewhere", false, conflicted, 0, false},
		{"not committed", false, failed, first, true},
		{"overwritten again, committed", true, nil, second, true},
		{"overwritten again, saved elsewhere", true, conflicted, second, true},
		{"overwritten again, not committed", true, failed, second, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			_, c := filledCopy(t, "content")
			c.HoldTimes(Times{Created: at(1), Written: at(2), Changed: at(3)})
			before := c.Overwrites()
			if err := c.Overwrite(t.Context(), first, 0); err != nil {
				t.Fatal(err)
			}
			if got := readCopy(t, c); got != "" {
				t.Errorf("it has %q after the overwrite", got)
			}
			if _, err := c.WriteLateAt(t.Context(), []byte("late"), 0, before); !errors.Is(err, ErrOverwritten) {
				t.Errorf("a late write from before the overwrite = %v, want ErrOverwritten", err)
			}
			if v, _ := c.View(); !v.Dirty || v.Late || v.Attributes == nil || *v.Attributes != first || v.Written.IsZero() {
				t.Errorf("View = %+v", v)
			}
			err := c.Commit(t.Context(), nil, func(_ io.ReaderAt, size int64, _ []Piece, st State) (uint64, error) {
				if size != 0 || st.Attributes == nil || st.Attributes.Set != first || st.Times != (Times{Created: at(1)}) {
					t.Errorf("the Commit got %d bytes, attributes %v and times %+v", size, st.Attributes, st.Times)
				}
				if tt.during {
					if err := c.Overwrite(t.Context(), second, 0); err != nil {
						t.Error(err)
					}
				}
				return st.Generation + 1, tt.result
			})
			if !errors.Is(err, tt.result) {
				t.Fatalf("err = %v, want %v", err, tt.result)
			}
			st := c.State()
			var held uint32
			if st.Attributes != nil {
				held = st.Attributes.Set
			}
			if held != tt.held || st.Dirty != tt.dirty {
				t.Errorf("attributes %d held, dirty %t: want %d, %t", held, st.Dirty, tt.held, tt.dirty)
			}
		})
	}
}

// openKeyed opens a Dir and gives it the tests' key.
func openKeyed(root string) (*Dir, error) {
	d, err := OpenDir(root)
	if err != nil {
		return nil, err
	}
	if err := d.SetKey(testKey); err != nil {
		return nil, err
	}
	return d, nil
}

// TestBesideIsKeptUntilSaved checks that where a copy beside the file is
// being saved is in the State a crash leaves, and that a Commit that saves
// the changes, to the file or elsewhere, clears it (#629).
func TestBesideIsKeptUntilSaved(t *testing.T) {
	beside := &Beside{Path: []string{"a (conflicted copy).txt"}}
	tests := []struct {
		name string
		// commit is the Commit's result, nil for none, and write whether
		// it's written meanwhile.
		commit error
		write  bool
		// want is what a crash then leaves.
		want *Beside
	}{
		{"before any Commit", nil, false, beside},
		{"after one that failed", errors.New("boom"), false, beside},
		{"after one that saved them elsewhere", fmt.Errorf("conflicted: %w", ErrSavedElsewhere), false, nil},
		{"after one that saved them elsewhere, written meanwhile", fmt.Errorf("conflicted: %w", ErrSavedElsewhere), true, nil},
		{"after one that saved them", errSaved, false, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			d, err := openKeyed(root)
			if err != nil {
				t.Fatal(err)
			}
			c := d.Acquire(5)
			if err := c.Fill(State{Path: []string{"a.txt"}}, nil); err != nil {
				t.Fatal(err)
			}
			if _, err := c.WriteAt(t.Context(), []byte("unsaved"), 0); err != nil {
				t.Fatal(err)
			}
			if err := c.SetBeside(beside); err != nil {
				t.Fatal(err)
			}
			if tt.commit != nil {
				_ = c.Commit(t.Context(), nil, func(io.ReaderAt, int64, []Piece, State) (uint64, error) {
					if tt.write {
						within(t, "a write", func() {
							if _, err := c.WriteAt(t.Context(), []byte("!"), 7); err != nil {
								t.Error(err)
							}
						})
					}
					if errors.Is(tt.commit, errSaved) {
						return 2, nil
					}
					return 0, tt.commit
				})
			}
			// Dirty again, so the crash leaves the State to read.
			if _, err := c.WriteAt(t.Context(), []byte("u"), 0); err != nil {
				t.Fatal(err)
			}
			d.Close()
			again, err := openKeyed(root)
			if err != nil {
				t.Fatal(err)
			}
			left, _, err := again.Leftovers(t.Context())
			if err != nil || len(left) != 1 {
				t.Fatalf("leftovers %+v, %v", left, err)
			}
			if got := left[0].Beside; !reflect.DeepEqual(got, tt.want) {
				t.Errorf("Beside %+v, want %+v", got, tt.want)
			}
		})
	}
}

// errSaved stands for a Commit that saved the changes to the file.
var errSaved = errors.New("saved")

// TestStateWithoutBeside checks that a State saved before Beside, and a
// leftover's State saved with SaveLeftover, read as they were saved.
func TestStateWithoutBeside(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "5.json"), []byte(`{"id":5,"generation":2,"path":["a.txt"],"dirty":true}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "5"), []byte("unsaved"), 0o600); err != nil {
		t.Fatal(err)
	}
	d, err := openKeyed(root)
	if err != nil {
		t.Fatal(err)
	}
	left, _, err := d.Leftovers(t.Context())
	if err != nil || len(left) != 1 || left[0].Beside != nil || !left[0].Dirty || left[0].Generation != 2 {
		t.Fatalf("leftovers %+v, %v", left, err)
	}
	st := left[0]
	st.Beside = &Beside{Path: []string{"a (unsaved changes).txt"}, Recovered: true}
	if err := d.SaveLeftover(st); err != nil {
		t.Fatal(err)
	}
	left, _, err = d.Leftovers(t.Context())
	if err != nil || len(left) != 1 || !reflect.DeepEqual(left[0].Beside, st.Beside) {
		t.Fatalf("leftovers %+v, %v", left, err)
	}
}

// TestCommitsInDoubt checks that a Commit whose outcome isn't known is
// remembered, with what it sent, until another settles it (#605).
func TestCommitsInDoubt(t *testing.T) {
	lost := errors.New("the reply was lost")
	inDoubt := func(base uint64) func(io.ReaderAt, int64, []Piece, State) (uint64, error) {
		return func(io.ReaderAt, int64, []Piece, State) (uint64, error) {
			return 0, &InDoubtError{Base: base, Err: lost}
		}
	}
	tests := []struct {
		name string
		// then is what follows two Commits in doubt, and want the State
		// after it.
		then      func(t *testing.T, c *Copy)
		wantGen   uint64
		wantDirty bool
		wantLeft  int
	}{
		{"until a Commit succeeds", func(t *testing.T, c *Copy) {
			if err := c.Commit(t.Context(), nil, func(io.ReaderAt, int64, []Piece, State) (uint64, error) { return 9, nil }); err != nil {
				t.Fatal(err)
			}
		}, 9, false, 0},
		{"until the changes are saved elsewhere", func(t *testing.T, c *Copy) {
			conflicted := fmt.Errorf("conflicted: %w", ErrSavedElsewhere)
			if err := c.Commit(t.Context(), nil, func(io.ReaderAt, int64, []Piece, State) (uint64, error) { return 0, conflicted }); !errors.Is(err, conflicted) {
				t.Fatal(err)
			}
		}, 3, false, 0},
		{"until settled on the last, with nothing written since", func(t *testing.T, c *Copy) {
			if !c.Settle(t.Context(), 8, c.State().Doubts[1], func(*Attributes) {}) {
				t.Fatal("not settled")
			}
		}, 8, false, 0},
		{"until settled on the first, with writes since", func(t *testing.T, c *Copy) {
			if !c.Settle(t.Context(), 8, c.State().Doubts[0], func(*Attributes) {}) {
				t.Fatal("not settled")
			}
		}, 8, true, 0},
		{"through a Commit that fails for sure", func(t *testing.T, c *Copy) {
			if err := c.Commit(t.Context(), nil, func(io.ReaderAt, int64, []Piece, State) (uint64, error) { return 0, lost }); !errors.Is(err, lost) {
				t.Fatal(err)
			}
		}, 3, true, 2},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, c := filledCopy(t, "mine")
			if err := c.Commit(t.Context(), nil, inDoubt(3)); !errors.Is(err, lost) {
				t.Fatalf("err = %v", err)
			}
			if _, err := c.WriteAt(t.Context(), []byte("!"), 4); err != nil {
				t.Fatal(err)
			}
			if err := c.Commit(t.Context(), nil, inDoubt(3)); !errors.Is(err, lost) {
				t.Fatalf("err = %v", err)
			}
			st := c.State()
			if !st.Dirty || !c.InDoubt() || len(st.Doubts) != 2 {
				t.Fatalf("state %+v, want dirty with two Commits in doubt", st)
			}
			if d := st.Doubts[1]; d.Base != 3 || d.Size != 5 || len(d.Pieces) != 1 {
				t.Errorf("the second doubt is %+v", d)
			}
			tt.then(t, c)
			st = c.State()
			if st.Generation != tt.wantGen || st.Dirty != tt.wantDirty || len(st.Doubts) != tt.wantLeft || c.InDoubt() != (tt.wantLeft > 0) {
				t.Errorf("state %+v, want Generation %d, dirty %v, %d in doubt", st, tt.wantGen, tt.wantDirty, tt.wantLeft)
			}
		})
	}
}

// TestSettleKeepsLateWritesLate checks that a Copy settled on a Commit in
// doubt says what's left unsaved is all late writes, as a Commit that
// succeeds would, unless an ordinary write came after its snapshot.
func TestSettleKeepsLateWritesLate(t *testing.T) {
	for _, ordinary := range []bool{false, true} {
		t.Run(fmt.Sprintf("an ordinary write since: %v", ordinary), func(t *testing.T) {
			_, c := filledCopy(t, "mine")
			lost := errors.New("the reply was lost")
			if err := c.Commit(t.Context(), nil, func(io.ReaderAt, int64, []Piece, State) (uint64, error) {
				return 0, &InDoubtError{Base: 3, Err: lost}
			}); !errors.Is(err, lost) {
				t.Fatal(err)
			}
			if _, err := c.WriteLateAt(t.Context(), []byte("!"), 4, c.Overwrites()); err != nil {
				t.Fatal(err)
			}
			if ordinary {
				if _, err := c.WriteAt(t.Context(), []byte("?"), 5); err != nil {
					t.Fatal(err)
				}
			}
			if !c.Settle(t.Context(), 8, c.State().Doubts[0], func(*Attributes) {}) {
				t.Fatal("not settled")
			}
			if v, _ := c.View(); !v.Dirty || v.Late == ordinary {
				t.Errorf("view %+v, want dirty, and late: %v", v, !ordinary)
			}
		})
	}
}
