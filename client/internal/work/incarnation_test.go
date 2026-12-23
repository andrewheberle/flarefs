package work

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// TestClosedDirFillsNoCopy checks that nothing held from before a Dir was
// closed can touch what's left in it to recover.
func TestClosedDirFillsNoCopy(t *testing.T) {
	d, c := filledCopy(t, "original")
	if _, err := c.WriteAt(t.Context(), []byte("unsaved"), 0); err != nil {
		t.Fatal(err)
	}
	d.Close()
	if _, err := c.WriteAt(t.Context(), []byte("late"), 0); !errors.Is(err, ErrNoContent) {
		t.Errorf("writing a closed Copy = %v, want ErrNoContent", err)
	}
	piece := []Piece{{Length: 8}}
	d.SetSources(func([]Piece, int64, SourceUse) Source { return nil }, nil)
	for name, c := range map[string]*Copy{"the Copy": c, "a new one": d.Acquire(c.id)} {
		if err := c.Fill(State{}, nil); !errors.Is(err, ErrClosed) {
			t.Errorf("filling %s = %v, want ErrClosed", name, err)
		}
		if err := c.FillSparse(t.Context(), State{}, piece, 8); !errors.Is(err, ErrClosed) {
			t.Errorf("filling %s sparse = %v, want ErrClosed", name, err)
		}
	}
	d.Release(c)
	if got := readLeftover(t, d, c.id); got != "unsavedl" {
		t.Errorf("the leftover holds %q, want unsavedl", got)
	}
}

// TestLateOpenHidesNoLeftover checks that an open that reaches a Dir only
// after it's closed, and a discard that does, leave its leftover listed.
func TestLateOpenHidesNoLeftover(t *testing.T) {
	d, c := filledCopy(t, "unsaved")
	d.Close()
	late := d.Acquire(c.id)
	if err := late.Fill(State{}, nil); !errors.Is(err, ErrClosed) {
		t.Errorf("filling it = %v, want ErrClosed", err)
	}
	c.Discard()
	if left, _, err := d.Leftovers(t.Context()); err != nil || len(left) != 1 {
		t.Errorf("leftovers %+v, %v; want the one", left, err)
	}
	d.Release(late)
	if got := readLeftover(t, d, c.id); got != "unsaved" {
		t.Errorf("the leftover holds %q, want unsaved", got)
	}
}

// TestSubs checks the folders of a Volume's later Incarnations: they share
// the Dir's key, the same ID is another file in each, and the next run
// finds them, but not the one that made them.
func TestSubs(t *testing.T) {
	root := t.TempDir()
	d, err := openKeyed(root)
	if err != nil {
		t.Fatal(err)
	}
	sub, err := d.NewSub()
	if err != nil {
		t.Fatal(err)
	}
	for dir, content := range map[*Dir]string{d: "before", sub: "after"} {
		c := dir.Acquire(7)
		if err := c.Fill(State{Generation: 1, Path: []string{"a.txt"}}, nil); err != nil {
			t.Fatal(err)
		}
		if _, err := c.WriteAt(t.Context(), []byte(content), 0); err != nil {
			t.Fatal(err)
		}
		dir.Close()
	}
	if subs, err := d.Subs(); err != nil || len(subs) != 0 {
		t.Errorf("this run's own folders are listed: %d, %v", len(subs), err)
	}

	next, err := openKeyed(root)
	if err != nil {
		t.Fatal(err)
	}
	subs, err := next.Subs()
	if err != nil || len(subs) != 1 {
		t.Fatalf("Subs() = %d, %v; want 1", len(subs), err)
	}
	if got := readLeftover(t, next, 7); got != "before" {
		t.Errorf("the first Incarnation's leftover holds %q", got)
	}
	if got := readLeftover(t, subs[0], 7); got != "after" {
		t.Errorf("the second's holds %q", got)
	}
	subs[0].RemoveIfEmpty()
	if _, err := os.Stat(subs[0].root); err != nil {
		t.Errorf("a folder with a leftover was removed: %v", err)
	}
	if err := subs[0].RemoveLeftover(State{ID: 7}); err != nil {
		t.Fatal(err)
	}
	subs[0].RemoveIfEmpty()
	if left, err := filepath.Glob(filepath.Join(root, subPrefix+"*")); err != nil || len(left) != 0 {
		t.Errorf("the empty folder is left: %v, %v", left, err)
	}
}
