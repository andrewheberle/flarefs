package work

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

// files returns the names of the files in d's folder.
func files(t *testing.T, d *Dir) []string {
	t.Helper()
	entries, err := os.ReadDir(d.root)
	if err != nil {
		t.Fatal(err)
	}
	names := []string{}
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

func fillWith(t *testing.T, c *Copy, gen uint64, content string) {
	t.Helper()
	if err := c.Fill(State{Generation: gen}, func(w io.Writer) error {
		_, err := io.WriteString(w, content)
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

func contentOf(t *testing.T, c *Copy) string {
	t.Helper()
	v, ok := c.View()
	if !ok {
		return "no content"
	}
	b := make([]byte, v.Size)
	if _, err := c.ReadAt(t.Context(), b, 0); err != nil && !errors.Is(err, io.EOF) {
		t.Fatal(err)
	}
	return string(b)
}

// commitAt commits c's changes as Generation gen.
func commitAt(t *testing.T, c *Copy, gen uint64) {
	t.Helper()
	if err := c.Commit(t.Context(), nil, func(io.ReaderAt, int64, []Piece, State) (uint64, error) { return gen, nil }); err != nil {
		t.Fatal(err)
	}
}

// TestAcquireAt checks which opens share a Copy: those of one Generation,
// and later ones this machine's own changes took it to.
func TestAcquireAt(t *testing.T) {
	tests := []struct {
		name string
		// first is what an open at Generation 1 does with its Copy.
		first          func(t *testing.T, c *Copy)
		gen            uint64 // of the next open
		shares, behind bool
	}{
		{name: "the same Generation", gen: 1, shares: true},
		{name: "a newer Generation, with nothing filled", gen: 2},
		{name: "a newer Generation, with nothing unsaved", first: func(t *testing.T, c *Copy) { fillWith(t, c, 1, "mine") }, gen: 2},
		{name: "a newer Generation, with changes unsaved", first: func(t *testing.T, c *Copy) {
			fillWith(t, c, 1, "mine")
			mustWriteAt(t, c, "M", 0)
		}, gen: 2, shares: true, behind: true},
		{name: "this machine's own Commit", first: func(t *testing.T, c *Copy) {
			fillWith(t, c, 1, "mine")
			mustWriteAt(t, c, "M", 0)
			commitAt(t, c, 2)
		}, gen: 2, shares: true},
		{name: "past this machine's own Commit", first: func(t *testing.T, c *Copy) {
			fillWith(t, c, 1, "mine")
			mustWriteAt(t, c, "M", 0)
			commitAt(t, c, 2)
		}, gen: 3},
		{name: "this machine's own overwrite", first: func(_ *testing.T, c *Copy) { c.Advance(2) }, gen: 2, shares: true},
		{name: "one the cache had from before", first: func(_ *testing.T, c *Copy) { c.Advance(3) }, gen: 2, shares: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d, err := openKeyed(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			defer d.Close()
			a, _ := d.AcquireAt(7, 1)
			if tt.first != nil {
				tt.first(t, a)
			}
			before := contentOf(t, a)
			b, behind := d.AcquireAt(7, tt.gen)
			if (a == b) != tt.shares || behind != tt.behind {
				t.Errorf("shares = %t, behind = %t, want %t and %t", a == b, behind, tt.shares, tt.behind)
			}
			if d.Current(7) != b {
				t.Error("the newest open's Copy isn't the current one")
			}
			if got := contentOf(t, a); got != before {
				t.Errorf("the first open's content is %q, want %q still", got, before)
			}
			// The next open at that Generation goes with the newest.
			if c, _ := d.AcquireAt(7, tt.gen); c != b {
				t.Error("another open at the same Generation doesn't share its Copy")
			} else {
				d.Release(c)
			}
			d.Release(b)
			d.Release(a)
			if n, want := len(d.allLocked()), map[bool]int{false: 0, true: 1}[tt.behind]; n != want {
				t.Errorf("%d Copies left, want %d", n, want)
			}
			if tt.behind {
				return
			}
			if left := files(t, d); len(left) != 0 {
				t.Errorf("files left: %q", left)
			}
		})
	}
}

func mustWriteAt(t *testing.T, c *Copy, s string, off int64) {
	t.Helper()
	if _, err := c.WriteAt(t.Context(), []byte(s), off); err != nil {
		t.Fatal(err)
	}
}

// TestCopiesOfOneFileHaveFilesOfTheirOwn fills three Copies of a file, each
// for a newer Generation, and lets go of them in turn. None may touch
// another's files, which can't be moved or deleted while they're open on
// Windows.
func TestCopiesOfOneFileHaveFilesOfTheirOwn(t *testing.T) {
	d, err := openKeyed(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	var copies []*Copy
	for gen := uint64(1); gen <= 3; gen++ {
		c, _ := d.AcquireAt(7, gen)
		fillWith(t, c, gen, fmt.Sprintf("version %d", gen))
		copies = append(copies, c)
	}
	if got, want := files(t, d), []string{"7", "7-1", "7-1.json", "7-2", "7-2.json", "7.json"}; !slices.Equal(got, want) {
		t.Errorf("files %q, want %q", got, want)
	}
	if n := d.Len(); n != 3 {
		t.Errorf("Len() = %d, want 3", n)
	}
	d.Release(copies[1])
	if got, want := files(t, d), []string{"7", "7-2", "7-2.json", "7.json"}; !slices.Equal(got, want) {
		t.Errorf("once the second is let go of, files %q, want %q", got, want)
	}
	for i, want := range map[int]string{0: "version 1", 2: "version 3"} {
		if got := contentOf(t, copies[i]); got != want {
			t.Errorf("Copy %d has %q, want %q", i, got, want)
		}
	}
	// A name that's free again is used again.
	c, _ := d.AcquireAt(7, 4)
	fillWith(t, c, 4, "version 4")
	if got := contentOf(t, c); got != "version 4" {
		t.Errorf("the fourth has %q", got)
	}
	for _, c := range []*Copy{c, copies[2], copies[0]} {
		d.Release(c)
	}
	if left := files(t, d); len(left) != 0 || len(d.allLocked()) != 0 {
		t.Errorf("left %d Copies and files %q", len(d.allLocked()), left)
	}
}

// TestLeftoversOfEveryCopy crashes with an older Copy and a newer one, each
// with and without changes, and checks that the next start finds both.
func TestLeftoversOfEveryCopy(t *testing.T) {
	root := t.TempDir()
	d, err := openKeyed(root)
	if err != nil {
		t.Fatal(err)
	}
	older, _ := d.AcquireAt(7, 1)
	fillWith(t, older, 1, "older")
	newer, _ := d.AcquireAt(7, 2)
	fillWith(t, newer, 2, "newer")
	// A view of the older version can still write to it.
	mustWriteAt(t, older, "OLD", 0)
	mustWriteAt(t, newer, "NEW", 0)
	// While they're in use, neither is a leftover.
	if left, unreadable, err := d.Leftovers(t.Context()); err != nil || len(left) != 0 || unreadable != 0 {
		t.Errorf("Leftovers while open = %v, %d, %v", left, unreadable, err)
	}
	// Let go of unsaved, the older one stays for the next start.
	d.Release(older)
	if n := d.Len(); n != 2 {
		t.Errorf("Len() = %d once the older one was let go of with changes, want 2", n)
	}
	d.Close()

	again, err := openKeyed(root)
	if err != nil {
		t.Fatal(err)
	}
	defer again.Close()
	left, unreadable, err := again.Leftovers(t.Context())
	if err != nil || unreadable != 0 {
		t.Fatalf("Leftovers = %d unreadable, %v", unreadable, err)
	}
	got := map[string]string{}
	for _, st := range left {
		if st.ID != 7 || !st.Dirty {
			t.Errorf("leftover %+v, want file 7's, with changes", st)
		}
		l, err := again.OpenLeftover(t.Context(), st)
		if err != nil {
			t.Fatal(err)
		}
		b := make([]byte, l.Size())
		if _, err := l.ReadAt(b, 0); err != nil && !errors.Is(err, io.EOF) {
			t.Fatal(err)
		}
		_ = l.Close()
		got[st.Name()] = string(b)
	}
	if len(got) != 2 || got["7"] != "OLDer" || got["7-1"] != "NEWer" {
		t.Errorf("leftovers %q, want both Copies' changes", got)
	}

	// A Copy filled before they're recovered leaves the numbered one alone:
	// setting it aside would keep it from being recovered.
	a, _ := again.AcquireAt(7, 3)
	fillWith(t, a, 3, "three")
	b, _ := again.AcquireAt(7, 4)
	fillWith(t, b, 4, "four")
	if got := contentOf(t, a) + contentOf(t, b); got != "threefour" {
		t.Errorf("the new Copies have %q", got)
	}
	for _, st := range left {
		if st.Name() != "7-1" {
			continue
		}
		if err := again.RemoveLeftover(st); err != nil {
			t.Error(err)
		}
	}
	again.Release(a)
	again.Release(b)
	if slices.ContainsFunc(files(t, again), func(n string) bool { _, ok := splitName(n); return ok }) {
		t.Errorf("files %q left, want only what was set aside", files(t, again))
	}
}

// TestSavedElsewhereKeepsReaders commits a Copy's changes to somewhere other
// than the file. Those that have the Copy, if only the open that saved it,
// keep the content, with nothing left to save, and the file's next open gets
// another.
func TestSavedElsewhereKeepsReaders(t *testing.T) {
	for _, shared := range []bool{false, true} {
		t.Run(fmt.Sprintf("shared=%t", shared), func(t *testing.T) {
			root := t.TempDir()
			d, err := openKeyed(root)
			if err != nil {
				t.Fatal(err)
			}
			defer d.Close()
			c, _ := d.AcquireAt(7, 1)
			fillWith(t, c, 1, "mine")
			mustWriteAt(t, c, "M", 0)
			if shared {
				d.Acquire(7)
			}
			err = c.Commit(t.Context(), nil, func(io.ReaderAt, int64, []Piece, State) (uint64, error) { return 0, ErrSavedElsewhere })
			if !errors.Is(err, ErrSavedElsewhere) {
				t.Fatalf("Commit = %v", err)
			}
			if got := contentOf(t, c); got != "Mine" {
				t.Errorf("content %q, want %q", got, "Mine")
			}
			if c.State().Dirty {
				t.Error("still has changes to save")
			}
			next := d.Acquire(7)
			if next == c {
				t.Error("the next open shares it")
			}
			d.Release(next)
			// A crash now leaves nothing to recover.
			check, err := openKeyed(root)
			if err != nil {
				t.Fatal(err)
			}
			left, _, err := check.Leftovers(context.Background())
			if err != nil || len(left) != 1 || left[0].Dirty {
				t.Errorf("a crash would leave %+v, %v, want one with nothing to save", left, err)
			}
			if shared {
				d.Release(c)
			}
			d.Release(c)
			if left := files(t, d); len(left) != 0 {
				t.Errorf("files left: %q", left)
			}
		})
	}
}

// TestSplitName checks which names are Working copies'.
func TestSplitName(t *testing.T) {
	for name, want := range map[string]uint64{"7": 7, "7-1": 7, "7-12": 7, "kept-7-123": 0, "7-": 0, "7-x": 0, "-1": 0, "7-1-2": 0, "": 0} {
		if id, ok := splitName(name); ok != (want != 0) || ok && id != want {
			t.Errorf("splitName(%q) = %d, %t, want %d", name, id, ok, want)
		}
	}
}

// TestFailedSetAsideKeepsTheLeftover checks that a Copy that can't move a
// crash's leftover out of its way fails to fill, and leaves the leftover
// where it is: it may hold changes nothing else has.
func TestFailedSetAsideKeepsTheLeftover(t *testing.T) {
	root := t.TempDir()
	d, err := openKeyed(root)
	if err != nil {
		t.Fatal(err)
	}
	c := d.Acquire(7)
	fillWith(t, c, 1, "mine")
	mustWriteAt(t, c, "M", 0)
	d.Close()

	again, err := openKeyed(root)
	if err != nil {
		t.Fatal(err)
	}
	defer again.Close()
	// A folder in the way of where it would go: the leftover itself can
	// still be deleted.
	restore := now
	now = func() time.Time { return time.Unix(0, 42) }
	defer func() { now = restore }()
	blocked := filepath.Join(root, keptPrefix+"7-42")
	if err := os.MkdirAll(filepath.Join(blocked, "x"), 0o700); err != nil {
		t.Fatal(err)
	}
	next := again.Acquire(7)
	err = next.Fill(State{Generation: 2}, nil)
	if removeErr := os.RemoveAll(blocked); removeErr != nil {
		t.Fatal(removeErr)
	}
	if err == nil {
		t.Fatal("filled over a leftover that couldn't be set aside")
	}
	again.Release(next)
	left, _, err := again.Leftovers(t.Context())
	if err != nil || len(left) != 1 || !left[0].Dirty {
		t.Errorf("Leftovers = %+v, %v, want the crash's still", left, err)
	}
	// It fills once the leftover can be set aside.
	next = again.Acquire(7)
	fillWith(t, next, 2, "next")
	again.Release(next)
}

// TestSetAsideWholeOrNotAtAll checks that a leftover one of whose files can't
// be set aside keeps the others with it: one found without its base would read
// as zeros what wasn't written.
func TestSetAsideWholeOrNotAtAll(t *testing.T) {
	for _, suffix := range []string{"", baseSuffix, ".json"} {
		t.Run("the file "+suffix, func(t *testing.T) {
			root := t.TempDir()
			m := sparseModelIn(t, root, randomBytes(1<<20, 1))
			m.write([]byte("edit"), 0)
			m.c.dir.Close()

			again, err := openKeyed(root)
			if err != nil {
				t.Fatal(err)
			}
			defer again.Close()
			restore := now
			now = func() time.Time { return time.Unix(0, 42) }
			defer func() { now = restore }()
			if err := os.MkdirAll(filepath.Join(root, keptPrefix+"1-42"+suffix, "x"), 0o700); err != nil {
				t.Fatal(err)
			}
			next := again.Acquire(1)
			if err := next.Fill(State{Generation: 2}, nil); err == nil {
				t.Fatal("filled over a leftover that couldn't be set aside")
			}
			again.Release(next)
			if err := os.RemoveAll(filepath.Join(root, keptPrefix+"1-42"+suffix)); err != nil {
				t.Fatal(err)
			}
			checkLeftover(t, root, m.store, m.b, 0)
		})
	}
}

// TestAbandonIsForEveryCopy removes a file that has an older Copy and a
// newer one, each with changes. Neither is to be saved, whether the client
// stops at once or lets go of them first.
func TestAbandonIsForEveryCopy(t *testing.T) {
	for _, crash := range []bool{false, true} {
		t.Run(fmt.Sprintf("crash=%t", crash), func(t *testing.T) {
			root := t.TempDir()
			d, err := openKeyed(root)
			if err != nil {
				t.Fatal(err)
			}
			older, _ := d.AcquireAt(7, 1)
			fillWith(t, older, 1, "older")
			newer, _ := d.AcquireAt(7, 2)
			fillWith(t, newer, 2, "newer")
			mustWriteAt(t, newer, "NEW", 0)
			if err := d.Abandon(t.Context(), 7); err != nil {
				t.Fatal(err)
			}
			// A view of the older one can still be written.
			mustWriteAt(t, older, "OLD", 0)
			if got := contentOf(t, older) + contentOf(t, newer); got != "OLDerNEWer" {
				t.Errorf("the abandoned Copies read %q, want what was written", got)
			}
			if !older.Abandoned() || !newer.Abandoned() {
				t.Errorf("abandoned: the older %t, the newer %t, want both", older.Abandoned(), newer.Abandoned())
			}
			if !crash {
				d.Release(older)
				d.Release(newer)
				if got := files(t, d); len(got) != 0 {
					t.Errorf("files %q left once they were let go of", got)
				}
			}
			d.Close()
			again, err := openKeyed(root)
			if err != nil {
				t.Fatal(err)
			}
			defer again.Close()
			left, _, err := again.Leftovers(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			for _, st := range left {
				if st.Dirty {
					t.Errorf("%s is left to be recovered", st.Name())
				}
			}
		})
	}
}

// TestCloseDuringAFillKeepsOlderChanges closes the Dir while a Copy is about
// to name the files it's filled into. An older Copy of the same file has
// changes in files that would be in its way: they're left where the next
// start looks for them.
func TestCloseDuringAFillKeepsOlderChanges(t *testing.T) {
	root := t.TempDir()
	d, err := openKeyed(root)
	if err != nil {
		t.Fatal(err)
	}
	older, _ := d.AcquireAt(7, 1)
	fillWith(t, older, 1, "older")
	newer, _ := d.AcquireAt(7, 2)
	mustWriteAt(t, older, "OLD", 0)
	d.Close()
	if name, err := d.claim(newer); !errors.Is(err, ErrClosed) {
		t.Errorf("a fill under way as the Dir closed got the name %q, %v; want ErrClosed", name, err)
	}
	again, err := openKeyed(root)
	if err != nil {
		t.Fatal(err)
	}
	defer again.Close()
	left, _, err := again.Leftovers(t.Context())
	if err != nil || len(left) != 1 || !left[0].Dirty {
		t.Errorf("Leftovers = %+v, %v, want the older Copy's changes; the folder has %q", left, err, files(t, again))
	}
}

// TestLateWritesArentForTheNextWriter checks which changes the file's next
// open, at a newer Generation, is given to save: those of an open that can
// still be written, but not those made only through a view after its close,
// which the view's open saves.
func TestLateWritesArentForTheNextWriter(t *testing.T) {
	late := func(t *testing.T, c *Copy) {
		if _, err := c.WriteLateAt(t.Context(), []byte("L"), 1, 0); err != nil {
			t.Fatal(err)
		}
	}
	early := func(t *testing.T, c *Copy) { mustWriteAt(t, c, "E", 0) }
	cut := func(t *testing.T, c *Copy) {
		if err := c.Truncate(t.Context(), 3); err != nil {
			t.Fatal(err)
		}
	}
	commit := func(t *testing.T, c *Copy) { commitAt(t, c, 1) }
	for _, tt := range []struct {
		name   string
		do     []func(t *testing.T, c *Copy)
		shares bool
	}{
		{"late", []func(*testing.T, *Copy){late, late}, false},
		{"early", []func(*testing.T, *Copy){early}, true},
		{"early, then late", []func(*testing.T, *Copy){early, late}, true},
		{"late, then early", []func(*testing.T, *Copy){late, early}, true},
		{"late, then cut", []func(*testing.T, *Copy){late, cut}, true},
		{"early and saved, then late", []func(*testing.T, *Copy){early, commit, late}, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			d, err := openKeyed(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			defer d.Close()
			c, _ := d.AcquireAt(7, 1)
			fillWith(t, c, 1, "mine")
			for _, do := range tt.do {
				do(t, c)
			}
			if d.Behind(c, 2) == tt.shares {
				t.Errorf("Behind = %t, want %t", !tt.shares, !tt.shares)
			}
			next, behind := d.AcquireAt(7, 2)
			if (next == c) != tt.shares || behind != tt.shares {
				t.Errorf("the next open shares it: %t, behind %t; want %t", next == c, behind, tt.shares)
			}
			if v, ok := c.View(); !ok || !v.Dirty {
				t.Error("the changes are no longer to be saved")
			}
			d.Release(next)
			d.Release(c)
		})
	}
}

// TestLateWriteDuringACommit makes a late write while earlier changes are
// being committed. Once they are, it's all that's unsaved, so the file's next
// open at a newer Generation isn't given it to save. An ordinary write is.
func TestLateWriteDuringACommit(t *testing.T) {
	for _, late := range []bool{true, false} {
		for _, saved := range []error{nil, ErrSavedElsewhere} {
			t.Run(fmt.Sprintf("late=%t, %v", late, saved), func(t *testing.T) {
				d, err := openKeyed(t.TempDir())
				if err != nil {
					t.Fatal(err)
				}
				defer d.Close()
				c, _ := d.AcquireAt(7, 1)
				defer d.Release(c)
				fillWith(t, c, 1, "mine")
				mustWriteAt(t, c, "E", 0)
				err = c.Commit(t.Context(), nil, func(io.ReaderAt, int64, []Piece, State) (uint64, error) {
					var err error
					if late {
						_, err = c.WriteLateAt(t.Context(), []byte("L"), 1, 0)
					} else {
						_, err = c.WriteAt(t.Context(), []byte("L"), 1)
					}
					return 2, errors.Join(err, saved)
				})
				if !errors.Is(err, saved) {
					t.Fatalf("Commit = %v, want %v", err, saved)
				}
				if v, ok := c.View(); !ok || !v.Dirty || v.Late != late {
					t.Errorf("the View is %+v, %t; want dirty, and late: %t", v, ok, late)
				}
				if got := d.Behind(c, 3); got != late {
					t.Errorf("Behind = %t, want %t", got, late)
				}
			})
		}
	}
}
