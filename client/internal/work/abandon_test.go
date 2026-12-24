package work

import (
	"context"
	"errors"
	"testing"
	"time"
)

// TestAbandon checks that an abandoned Copy still reads and writes, and that
// a crash leaves nothing of it to recover.
func TestAbandon(t *testing.T) {
	for _, filled := range []bool{true, false} {
		name := "before it has content"
		if filled {
			name = "with changes"
		}
		t.Run(name, func(t *testing.T) {
			ctx := t.Context()
			root := t.TempDir()
			d, err := openKeyed(root)
			if err != nil {
				t.Fatal(err)
			}
			c := d.Acquire(7)
			write := func(s string) {
				t.Helper()
				if err := c.Fill(State{Generation: 1}, nil); err != nil {
					t.Fatal(err)
				}
				if _, err := c.WriteAt(ctx, []byte(s), 0); err != nil {
					t.Fatal(err)
				}
			}
			if filled {
				write("first")
			}
			if err := d.Abandon(ctx, 7); err != nil {
				t.Fatal(err)
			}
			write("again")
			if !c.Abandoned() || !c.Gone() {
				t.Errorf("abandoned %t, gone %t, want both", c.Abandoned(), c.Gone())
			}
			if v, ok := c.View(); !ok || !v.Dirty || v.Size != 5 {
				t.Errorf("View = %+v, %v, want 5 bytes, changed", v, ok)
			}

			// What the next start would find after a crash now.
			next, err := openKeyed(root)
			if err != nil {
				t.Fatal(err)
			}
			states, unreadable, err := next.Leftovers(ctx)
			if err != nil || unreadable != 0 || len(states) != 1 || states[0].Dirty {
				t.Errorf("leftovers = %+v, %d unreadable, %v, want one with nothing to save", states, unreadable, err)
			}

			d.Release(c)
			if n := d.Len(); n != 0 {
				t.Errorf("%d Copies after the last Release, want none", n)
			}
			if states, _, err := d.Leftovers(ctx); err != nil || len(states) != 0 {
				t.Errorf("files left after the last Release: %+v, %v", states, err)
			}
		})
	}
}

// TestAbandonCancelled checks that Abandon doesn't outwait its context for
// what's using the Copy, and finishes once that's done.
func TestAbandonCancelled(t *testing.T) {
	d, c := filledCopy(t, "changes")
	if _, err := c.WriteAt(t.Context(), []byte("C"), 0); err != nil {
		t.Fatal(err)
	}
	d.Release(c) // kept, as it has changes
	c.mu.Lock()  // as a read fetching a chunk does
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	err := d.Abandon(ctx, c.id)
	abandoned := c.Abandoned()
	c.mu.Unlock()
	if !errors.Is(err, context.Canceled) {
		t.Errorf("Abandon = %v, want it cancelled", err)
	}
	if !abandoned {
		t.Error("not abandoned")
	}
	for deadline := time.Now().Add(5 * time.Second); d.Len() != 0; time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the Copy stays once nothing uses it")
		}
	}
}
