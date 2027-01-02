package work

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"os"
	"slices"
	"testing"

	"github.com/andrewheberle/flarefs/client/internal/vfs"
)

// noise returns n random bytes, the same for the same seed. Unlike
// randomBytes, it's fast under the race detector too.
func noise(seed byte, n int) []byte {
	b := make([]byte, n)
	_, _ = rand.NewChaCha8([32]byte{seed}).Read(b)
	return b
}

// limited returns an empty Copy of file 1 in root, whose Dir's limit is max
// chunks.
func limited(t *testing.T, root string, max int) *Copy {
	t.Helper()
	d, err := openKeyed(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	d.SetMaxChunks(max)
	c := d.Acquire(1)
	if err := c.Fill(State{Generation: 3}, nil); err != nil {
		t.Fatal(err)
	}
	return c
}

// wantTooLarge checks that err says the file is too large.
func wantTooLarge(t *testing.T, what string, err error) {
	t.Helper()
	if !errors.Is(err, vfs.ErrTooLarge) {
		t.Errorf("%s = %v, want ErrTooLarge", what, err)
	}
}

// step is a write of the bytes of a file from start up to end.
type step struct{ start, end int }

// inOrder writes size bytes, n at a time, from start to end.
func inOrder(size, n int) (steps []step) {
	for at := 0; at < size; at += n {
		steps = append(steps, step{at, min(at+n, size)})
	}
	return steps
}

// swapped has each pair of steps the other way round, as a copy that has
// several writes under way at once can send them.
func swapped(steps []step) []step {
	steps = slices.Clone(steps)
	for i := 0; i+1 < len(steps); i += 2 {
		steps[i], steps[i+1] = steps[i+1], steps[i]
	}
	return steps
}

// TestWritePastTheLimitIsRefused writes files from start to end, as copies
// do. Exactly the writes that leave the content written so far with more
// chunks than the limit are refused, whatever its chunks' sizes: none while it
// still fits. What was written before stays.
func TestWritePastTheLimitIsRefused(t *testing.T) {
	t.Parallel()
	const max = 20
	mixed := slices.Concat(make([]byte, 4<<20), noise(2, 3<<20), make([]byte, 3<<20), noise(3, 5<<20))
	tests := []struct {
		name  string
		b     []byte
		steps []step
		// sized has the size set before the first write, as Windows' copies do.
		sized bool
	}{
		{"random", noise(1, 8<<20), inOrder(8<<20, 128<<10), false},
		{"random, its size set first", noise(1, 8<<20), inOrder(8<<20, 1<<20), true},
		{"small writes", noise(4, 7<<20), inOrder(7<<20, 33333), false},
		{"two at a time", noise(5, 8<<20), swapped(inOrder(8<<20, 256<<10)), true},
		{"two at a time, no size set", noise(5, 8<<20), swapped(inOrder(8<<20, 256<<10)), false},
		{"mixed", mixed, inOrder(len(mixed), 128<<10), false},
		{"in one write", noise(6, 10<<20), inOrder(10<<20, 10<<20), false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			c := limited(t, t.TempDir(), max)
			if tt.sized {
				if err := c.Truncate(t.Context(), int64(len(tt.b))); err != nil {
					t.Fatal(err)
				}
			}
			// A cut doesn't depend on what follows it, so content that ends
			// early has the chunks that start before its end.
			all := chunkOf(t, tt.b)
			var wrote spans
			refused := false
			for _, s := range tt.steps {
				// What's written without a gap, were this written too.
				after := slices.Clone(wrote).add(int64(s.start), int64(s.end))
				front := int64(0)
				if after[0].start == 0 {
					front = after[0].end
				}
				chunks := 0
				for chunks < len(all) && all[chunks].Offset < front {
					chunks++
				}
				_, err := c.WriteAt(t.Context(), tt.b[s.start:s.end], int64(s.start))
				if chunks <= max {
					if err != nil {
						t.Fatalf("the write at %d, which leaves %d chunks: %v", s.start, chunks, err)
					}
					wrote = after
					continue
				}
				refused = true
				if n := len(chunkOf(t, tt.b[:front])); n != chunks {
					t.Fatalf("the first %d bytes have %d chunks, not %d", front, n, chunks)
				}
				wantTooLarge(t, fmt.Sprintf("the write at %d, which leaves %d chunks,", s.start, chunks), err)
				_, err = c.WriteAt(t.Context(), tt.b[s.start:s.end], int64(s.start))
				wantTooLarge(t, "the write, tried again,", err)
				break
			}
			if !refused {
				t.Fatal("nothing was refused: the content doesn't pass the limit")
			}
			got := readCopy(t, c)
			for _, r := range wrote {
				if got[r.start:r.end] != string(tt.b[r.start:r.end]) {
					t.Errorf("what was written from %d to %d isn't there any more", r.start, r.end)
				}
			}
		})
	}
}

// TestFileThatAlwaysFitsIsntReadBack checks that writing a file no larger than
// always fits reads none of it back, and that one that's larger is read about
// once.
func TestFileThatAlwaysFitsIsntReadBack(t *testing.T) {
	t.Parallel()
	const max = 200
	c := limited(t, t.TempDir(), max)
	b := noise(1, 40<<20)
	const fits = max * ChunkMin
	for _, s := range inOrder(fits, 128<<10) {
		if _, err := c.WriteAt(t.Context(), b[s.start:s.end], int64(s.start)); err != nil {
			t.Fatal(err)
		}
	}
	if c.tally.read != 0 {
		t.Errorf("writing %d bytes read %d back, want none", fits, c.tally.read)
	}
	for _, s := range inOrder(len(b), 128<<10) {
		if s.start < fits {
			continue
		}
		if _, err := c.WriteAt(t.Context(), b[s.start:s.end], int64(s.start)); err != nil {
			t.Fatal(err)
		}
	}
	if c.tally.read == 0 || c.tally.read > int64(len(b))*5/4 {
		t.Errorf("writing %d bytes read %d back, want it read about once", len(b), c.tally.read)
	}
}

// TestJoinedPartsAreCountedABatchAtATime writes the second half of a file
// before the first, as a download in parts does. The write that joins them
// doesn't read back all of the second, as others wait for it. A file that fits
// isn't refused, and one that doesn't is, as it's written on.
func TestJoinedPartsAreCountedABatchAtATime(t *testing.T) {
	t.Parallel()
	b := noise(1, 50<<20)
	all := chunkOf(t, b)
	for _, max := range []int{len(all), len(all) * 2 / 3} {
		c := limited(t, t.TempDir(), max)
		steps := append(inOrder(24<<20, 1<<20), inOrder(50<<20, 1<<20)[24:]...)
		steps = slices.Concat(steps[24:48], steps[:24], steps[48:])
		var refused error
		for _, s := range steps {
			was := c.tally.read
			_, err := c.WriteAt(t.Context(), b[s.start:s.end], int64(s.start))
			if read := c.tally.read - was; read > tallyBatch {
				t.Errorf("with a limit of %d, the write at %d read %d bytes back, want at most %d", max, s.start, read, tallyBatch)
			}
			refused = cmp.Or(refused, err)
		}
		if max == len(all) {
			if refused != nil {
				t.Errorf("a file that fits: %v", refused)
			}
			continue
		}
		wantTooLarge(t, "writing on past the limit", refused)
	}
}

// TestGoneFileHasNoLimit writes on to a file deleted while it's open, as
// programs do with scratch files. It's never saved, so nothing is refused.
func TestGoneFileHasNoLimit(t *testing.T) {
	t.Parallel()
	c := limited(t, t.TempDir(), 16)
	if err := c.dir.Abandon(t.Context(), 1); err != nil {
		t.Fatal(err)
	}
	b := noise(1, 1<<20)
	for at := range int64(20) {
		if _, err := c.WriteAt(t.Context(), b, at<<20); err != nil {
			t.Fatalf("the write at %d MiB: %v", at, err)
		}
	}
	if err := c.Truncate(t.Context(), 30<<20); err != nil {
		t.Errorf("growing it: %v", err)
	}
}

// TestChangesTheCountStopsAt makes changes other than writing on from the
// end, to a file past the size that always fits. None is refused, whatever
// was counted before, as the content may fit: only its save can tell. After
// each, the file is written on past the limit.
func TestChangesTheCountStopsAt(t *testing.T) {
	t.Parallel()
	const max = 40
	b := noise(1, 8<<20)
	more := noise(2, 8<<20)
	tests := []struct {
		name   string
		change func(c *Copy) error
		// size is the file's after it, and counts whether it's still counted.
		size   int64
		counts bool
	}{
		{"a write at the start", func(c *Copy) error { _, err := c.WriteAt(t.Context(), make([]byte, 6<<20), 0); return err }, 8 << 20, false},
		{"cut down", func(c *Copy) error { return c.Truncate(t.Context(), 1<<20) }, 1 << 20, false},
		{"emptied", func(c *Copy) error { return c.Truncate(t.Context(), 0) }, 0, true},
		{"a late write", func(c *Copy) error { _, err := c.WriteLateAt(t.Context(), []byte("late"), 8<<20-4, 0); return err }, 8 << 20, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := limited(t, t.TempDir(), max)
			for _, s := range inOrder(len(b), 1<<20) {
				if _, err := c.WriteAt(t.Context(), b[s.start:s.end], int64(s.start)); err != nil {
					t.Fatal(err)
				}
			}
			if c.tally.chunks == 0 {
				t.Fatal("nothing was counted")
			}
			if err := tt.change(c); err != nil {
				t.Fatal(err)
			}
			var err error
			for i := 0; i < 2 && err == nil; i++ {
				_, err = c.WriteAt(t.Context(), more, tt.size+int64(i*len(more))-int64(i))
			}
			if tt.counts {
				wantTooLarge(t, "writing on past the limit", err)
			} else if err != nil {
				t.Errorf("writing on = %v, want it left to the save", err)
			}
		})
	}
}

// TestSizeThatNeverFitsIsRefused checks that a size no file can have is
// refused as it's set, or written past, and nothing changes.
func TestSizeThatNeverFitsIsRefused(t *testing.T) {
	t.Parallel()
	const max = 16
	c := limited(t, t.TempDir(), max)
	if _, err := c.WriteAt(t.Context(), []byte("content"), 0); err != nil {
		t.Fatal(err)
	}
	wantTooLarge(t, "setting a size that never fits", c.Truncate(t.Context(), 16<<20+1))
	_, err := c.WriteAt(t.Context(), []byte("!"), 16<<20)
	wantTooLarge(t, "writing there", err)
	if got := readCopy(t, c); got != "content" {
		t.Errorf("the copy has %d bytes, want it as it was", len(got))
	}
	if err := c.Truncate(t.Context(), 16<<20); err != nil {
		t.Errorf("setting the largest size that can fit: %v", err)
	}
}

// leftAsTooLarge has a Commit of 8 MiB fail as having more chunks than the
// limit, and returns the Copy, and the one leftover that a crash at any time
// after would leave.
func leftAsTooLarge(t *testing.T) (c *Copy, crash func() (*Dir, State, *Leftover)) {
	t.Helper()
	root := t.TempDir()
	c = limited(t, root, 16)
	if _, err := c.WriteAt(t.Context(), noise(1, 8<<20), 0); err == nil {
		t.Fatal("the write was let through, so this test isn't of a file changed in the middle")
	}
	// Written in the middle first, so that it isn't counted.
	for _, s := range []step{{4 << 20, 8 << 20}, {0, 4 << 20}} {
		c.tally.stop()
		if _, err := c.WriteAt(t.Context(), noise(1, 8<<20)[s.start:s.end], int64(s.start)); err != nil {
			t.Fatal(err)
		}
	}
	err := c.Commit(t.Context(), nil, func(_ io.ReaderAt, _ int64, pieces []Piece, _ State) (uint64, error) {
		return 0, fmt.Errorf("saving: %w", &TooLargeError{Chunks: len(pieces), Max: 16})
	})
	wantTooLarge(t, "the Commit", err)
	return c, func() (*Dir, State, *Leftover) {
		t.Helper()
		// A copy of the folder, as a crash now would leave it.
		now := t.TempDir()
		if err := os.CopyFS(now, os.DirFS(root)); err != nil {
			t.Fatal(err)
		}
		d, err := openKeyed(now)
		if err != nil {
			t.Fatal(err)
		}
		d.SetMaxChunks(16)
		states, unreadable, err := d.Leftovers(t.Context())
		if err != nil || unreadable != 0 || len(states) != 1 {
			t.Fatalf("leftovers %v, %d unreadable, %v: want one", states, unreadable, err)
		}
		l, err := d.OpenLeftover(t.Context(), states[0])
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = l.Close() })
		return d, states[0], l
	}
}

// TestChangedContentIsntTakenForTooLarge checks that a crash after a save
// failed for too many chunks leaves content the next start knows is too
// large, without reading it. Once it's changed, by however little, a start
// doesn't take it for that, as it may fit now.
func TestChangedContentIsntTakenForTooLarge(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		change func(c *Copy) error
		want   bool
	}{
		{"unchanged", func(*Copy) error { return nil }, true},
		{"moved", func(c *Copy) error { return c.SetPath([]string{"elsewhere.bin"}) }, true},
		{"written in the middle", func(c *Copy) error { _, err := c.WriteAt(t.Context(), make([]byte, 7<<20), 0); return err }, false},
		{"written late", func(c *Copy) error { _, err := c.WriteLateAt(t.Context(), make([]byte, 7<<20), 0, 0); return err }, false},
		{"cut down", func(c *Copy) error { return c.Truncate(t.Context(), 1<<20) }, false},
		{"cut down and grown again", func(c *Copy) error {
			return errors.Join(c.Truncate(t.Context(), 1<<20), c.Truncate(t.Context(), 8<<20))
		}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			c, crash := leftAsTooLarge(t)
			if err := tt.change(c); err != nil {
				t.Fatal(err)
			}
			d, st, l := crash()
			if got := d.TooLarge(st, l.Size()) != nil; got != tt.want {
				t.Errorf("taken for too large: %t, want %t", got, tt.want)
			}
			if !st.Dirty {
				t.Error("the leftover has nothing to recover")
			}
			// A release that allows more tries it again.
			d.SetMaxChunks(MaxChunks)
			if err := d.TooLarge(st, l.Size()); err != nil {
				t.Errorf("with a higher limit: %v", err)
			}
		})
	}
}

// TestChangeThatCantUnmark fails what's forced to disk, as a full disk does,
// while a copy is noted as too large. A write is refused, and changes nothing.
// Cutting it down goes on, and a crash then doesn't leave it taken for too
// large.
func TestChangeThatCantUnmark(t *testing.T) {
	t.Parallel()
	c, crash := leftAsTooLarge(t)
	full := errors.New("the disk is full")
	fail := func(*os.File) error { return full }
	c.dir.syncHook.Store(&fail)
	before := readCopy(t, c)
	if _, err := c.WriteAt(t.Context(), make([]byte, 7<<20), 0); !errors.Is(err, full) {
		t.Errorf("a write = %v, want the disk's error", err)
	}
	if readCopy(t, c) != before {
		t.Error("the write that failed changed the content")
	}
	if err := c.Truncate(t.Context(), 1<<20); err != nil {
		t.Fatalf("cutting it down: %v", err)
	}
	if err := c.Truncate(t.Context(), 8<<20); !errors.Is(err, full) {
		t.Errorf("growing it again = %v, want the disk's error", err)
	}
	d, st, l := crash()
	if err := d.TooLarge(st, l.Size()); err != nil {
		t.Errorf("cut down, it's still taken for too large: %v", err)
	}
}

// TestKeptLeftoverStaysWhereItIs checks that a new Working copy of a file
// leaves a leftover that's kept for being too large where the next start finds
// it, and that the start finds both.
func TestKeptLeftoverStaysWhereItIs(t *testing.T) {
	t.Parallel()
	_, crash := leftAsTooLarge(t)
	d, st, l := crash()
	if already, err := d.KeepLeftover(t.Context(), st); already || err != nil {
		t.Fatalf("KeepLeftover = %t, %v", already, err)
	}
	size := l.Size()
	_ = l.Close()
	c := d.Acquire(1)
	if err := c.Fill(State{Generation: 4}, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := c.WriteAt(t.Context(), []byte("new"), 0); err != nil {
		t.Fatal(err)
	}
	d.Close()
	again, err := openKeyed(d.root)
	if err != nil {
		t.Fatal(err)
	}
	again.SetMaxChunks(16)
	states, _, err := again.Leftovers(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, st := range states {
		l, err := again.OpenLeftover(t.Context(), st)
		if err != nil {
			t.Fatal(err)
		}
		got = append(got, fmt.Sprintf("%d bytes, too large %t", l.Size(), again.TooLarge(st, l.Size()) != nil))
		_ = l.Close()
	}
	slices.Sort(got)
	if want := []string{"3 bytes, too large false", fmt.Sprintf("%d bytes, too large true", size)}; !slices.Equal(got, want) {
		t.Errorf("the next start finds %q, want %q", got, want)
	}
}

// TestTooLargeIsNotedOnlyOfContentOnDisk fails to force the content to disk:
// a power cut could then leave earlier content, which may fit, so it's not
// noted as too large. Once it can be, it's forced there before the note is.
func TestTooLargeIsNotedOnlyOfContentOnDisk(t *testing.T) {
	t.Parallel()
	c, crash := leftAsTooLarge(t)
	// A change clears the note.
	if _, err := c.WriteAt(t.Context(), noise(2, 4<<20), 0); err != nil {
		t.Fatal(err)
	}
	content := c.dir.contentPath("1")
	var synced []string
	var fail error
	hook := func(f *os.File) error {
		synced = append(synced, f.Name())
		if f.Name() == content {
			return fail
		}
		return nil
	}
	c.dir.syncHook.Store(&hook)
	for _, fail = range []error{errors.New("the disk failed"), nil} {
		synced = nil
		err := c.Commit(t.Context(), nil, func(_ io.ReaderAt, _ int64, pieces []Piece, _ State) (uint64, error) {
			return 0, &TooLargeError{Chunks: len(pieces), Max: 16}
		})
		wantTooLarge(t, "the Commit", err)
		if len(synced) == 0 || synced[0] != content {
			t.Errorf("forced %q to disk, want the content first", synced)
		}
		d, st, l := crash()
		if got := d.TooLarge(st, l.Size()) != nil; got != (fail == nil) {
			t.Errorf("with the disk's error %v, noted as too large: %t", fail, got)
		}
	}
}

// TestKeptLeftoverThatCantBeNoted has the disk fail as a leftover is to be
// noted as too large. It's kept all the same, where a new Working copy leaves
// it, and it's noted at the next try.
func TestKeptLeftoverThatCantBeNoted(t *testing.T) {
	t.Parallel()
	_, crash := leftAsTooLarge(t)
	d, st, l := crash()
	size := l.Size()
	_ = l.Close()
	// As an earlier release left it.
	note := st.TooMany
	st.TooMany = nil
	k, err := d.key()
	if err != nil {
		t.Fatal(err)
	}
	if err := d.saveState(k, st); err != nil {
		t.Fatal(err)
	}
	st.TooMany = note
	full := errors.New("the disk is full")
	fail := func(*os.File) error { return full }
	d.syncHook.Store(&fail)
	if already, err := d.KeepLeftover(t.Context(), st); already || !errors.Is(err, full) {
		t.Errorf("KeepLeftover = %t, %v, want the disk's error", already, err)
	}
	c := d.Acquire(1)
	if err := c.Fill(State{Generation: 4}, nil); err != nil {
		t.Fatal(err)
	}
	d.syncHook.Store(nil)
	for range 2 {
		if already, err := d.KeepLeftover(t.Context(), st); !already || err != nil {
			t.Errorf("KeepLeftover, again = %t, %v", already, err)
		}
	}
	d.Close()
	again, err := openKeyed(d.root)
	if err != nil {
		t.Fatal(err)
	}
	again.SetMaxChunks(16)
	states, _, err := again.Leftovers(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(states, func(st State) bool { return again.TooLarge(st, size) != nil }) {
		t.Errorf("the next start finds %+v, want the leftover, noted as too large", states)
	}
}

// reads counts the bytes read.
type reads struct {
	r io.Reader
	n int64
}

func (r *reads) Read(p []byte) (int, error) {
	n, err := r.r.Read(p)
	r.n += int64(n)
	return n, err
}

// TestChunkWithin checks that content with too many chunks is read no further
// than it takes to find out, and not at all if its size says so.
func TestChunkWithin(t *testing.T) {
	t.Parallel()
	b := noise(1, 16<<20)
	all := len(chunkOf(t, b))
	tests := []struct {
		name     string
		max      int
		tooLarge bool
		atMost   int64
	}{
		{"as many as it has", all, false, 16 << 20},
		{"one fewer", all - 1, true, 16 << 20},
		{"half", all / 2, true, 12 << 20},
		{"too few for its size", 15, true, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := &reads{r: bytes.NewReader(b)}
			pieces, err := ChunkWithin(r, int64(len(b)), tt.max)
			if tt.tooLarge {
				wantTooLarge(t, "ChunkWithin", err)
			} else if err != nil || len(pieces) != all {
				t.Errorf("%d pieces, %v: want %d", len(pieces), err, all)
			}
			if r.n > tt.atMost {
				t.Errorf("read %d bytes, want at most %d", r.n, tt.atMost)
			}
		})
	}
}
