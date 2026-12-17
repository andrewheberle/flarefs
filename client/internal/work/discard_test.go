package work

import "testing"

// TestDiscardIfCleanBefore checks that a Copy is dropped only when it is
// clean and older than the Generation given, decided under its own lock.
func TestDiscardIfCleanBefore(t *testing.T) {
	tests := []struct {
		name  string
		write bool
		gen   uint64
		want  bool
	}{
		{name: "clean and older", gen: 2, want: true},
		{name: "clean and current", gen: 1},
		{name: "changed and older", write: true, gen: 2},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d, err := openKeyed(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			// A Copy with changes stays open after its Release, until the
			// Dir closes: Windows can't remove its files before then.
			defer d.Close()
			c := d.Acquire(7)
			defer d.Release(c)
			if err := c.Fill(State{Generation: 1}, nil); err != nil {
				t.Fatal(err)
			}
			if tt.write {
				if _, err := c.WriteAt(t.Context(), []byte("mine"), 0); err != nil {
					t.Fatal(err)
				}
			}
			if got := c.DiscardIfCleanBefore(tt.gen); got != tt.want {
				t.Errorf("DiscardIfCleanBefore(%d) = %v, want %v", tt.gen, got, tt.want)
			}
			if _, ok := c.View(); ok == tt.want {
				t.Errorf("content kept = %v, want %v", ok, !tt.want)
			}
		})
	}
	t.Run("nothing to drop", func(t *testing.T) {
		d, err := openKeyed(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		c := d.Acquire(7)
		defer d.Release(c)
		if c.DiscardIfCleanBefore(2) {
			t.Error("dropped a Copy with no content")
		}
	})
}
