package device

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestID(t *testing.T) {
	tests := []struct {
		name string
		// existing is the file's content before ID runs, or "" for none.
		existing string
		want     string
		wantErr  bool
	}{
		{name: "made the first time", want: "*"},
		{name: "kept across restarts", existing: "0123456789abcdef0123456789abcdef\n", want: "0123456789abcdef0123456789abcdef"},
		{name: "refused when damaged", existing: "not an id\n", wantErr: true},
		{name: "refused when upper case", existing: "0123456789ABCDEF0123456789ABCDEF\n", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			setSettle(t, 50*time.Millisecond)
			dir := filepath.Join(t.TempDir(), "cache")
			if tt.existing != "" {
				if err := os.MkdirAll(dir, 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(dir, FileName), []byte(tt.existing), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			got, err := ID(t.Context(), dir, "")
			if (err != nil) != tt.wantErr {
				t.Fatalf("ID() = %q, %v; want an error: %v", got, err, tt.wantErr)
			}
			if tt.wantErr {
				return
			}
			if tt.want == "*" {
				if !valid.MatchString(got) {
					t.Errorf("made %q, not 32 lowercase hex characters", got)
				}
			} else if got != tt.want {
				t.Errorf("ID() = %q, want %q", got, tt.want)
			}
			again, err := ID(t.Context(), dir, "")
			if err != nil || again != got {
				t.Errorf("a second ID() = %q, %v; want %q", again, err, got)
			}
			entries, err := os.ReadDir(dir)
			if err != nil || len(entries) != 1 {
				t.Errorf("the directory holds %v, %v; want only %s", entries, err, FileName)
			}
		})
	}
}

func TestIDAtOnce(t *testing.T) {
	dir := t.TempDir()
	const n = 8
	ids := make([]string, n)
	var wg sync.WaitGroup
	for i := range n {
		wg.Go(func() {
			id, err := ID(t.Context(), dir, "")
			if err != nil {
				t.Error(err)
			}
			ids[i] = id
		})
	}
	wg.Wait()
	for _, id := range ids[1:] {
		if id != ids[0] {
			t.Fatalf("mounts starting at once got different IDs: %v", ids)
		}
	}
}

func TestIDWhileAnotherMountWrites(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, FileName)
	const id = "0123456789abcdef0123456789abcdef"
	// The other mount's write can take over a second on a busy Windows
	// runner. read returns once the write lands, so a long settle costs
	// nothing when it's quick.
	setSettle(t, 10*time.Second)
	// Another mount has made the file but not written its newline, so a
	// different ID that looks whole isn't one yet.
	if err := os.WriteFile(path, []byte("fedcba9876543210fedcba9876543210"), 0o600); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		time.Sleep(100 * time.Millisecond)
		done <- os.WriteFile(path, []byte(id+"\n"), 0o600)
	}()
	got, err := ID(t.Context(), dir, "")
	if werr := <-done; werr != nil {
		t.Fatal(werr)
	}
	if err != nil || got != id {
		t.Errorf("ID() = %q, %v; want %q", got, err, id)
	}
}

func TestIDCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	dir := filepath.Join(t.TempDir(), "cache")
	if _, err := ID(ctx, dir, ""); !errors.Is(err, context.Canceled) {
		t.Errorf("ID() error = %v, want context.Canceled", err)
	}
	if _, err := os.Stat(dir); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("a cancelled ID() touched the disk: %v", err)
	}
}

// cancelAfter is a context that is cancelled from its n+1th Err check on,
// so a test can cancel ID between any two of its disk operations.
type cancelAfter struct {
	context.Context
	n     int
	calls atomic.Int32
}

func (c *cancelAfter) Err() error {
	if int(c.calls.Add(1)) > c.n {
		return context.Canceled
	}
	return nil
}

func TestIDCancelledPartway(t *testing.T) {
	// Cancel at each check in turn, until ID gets through them all.
	for n := 0; ; n++ {
		dir := filepath.Join(t.TempDir(), "cache")
		id, err := ID(&cancelAfter{Context: t.Context(), n: n}, dir, "")
		if err == nil {
			if n < 3 {
				t.Fatalf("ID() made %q with only %d checks passed", id, n)
			}
			return
		}
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("cancelled after %d checks: ID() error = %v, want context.Canceled", n, err)
		}
		if _, err := os.Stat(filepath.Join(dir, FileName)); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("cancelled after %d checks: ID() left %s behind: %v", n, FileName, err)
		}
		if n > 10 {
			t.Fatal("ID() never succeeded")
		}
	}
}

func TestIDCancelledOnceWritten(t *testing.T) {
	dir := t.TempDir()
	ctx, cancel := context.WithCancel(t.Context())
	// Once the ID is written, the mount is cancelled and another mount
	// reads the ID and takes it.
	var taken string
	written = func() {
		cancel()
		id, err := ID(t.Context(), dir, "")
		if err != nil {
			t.Errorf("the other mount's ID() error = %v", err)
		}
		taken = id
	}
	t.Cleanup(func() { written = func() {} })
	id, err := ID(ctx, dir, "")
	if err != nil {
		t.Fatalf("ID() error = %v; the ID was written, so it's made", err)
	}
	if id != taken {
		t.Errorf("ID() = %q, but the other mount took %q", id, taken)
	}
	later, err := ID(t.Context(), dir, "")
	if err != nil || later != taken {
		t.Errorf("a later mount's ID() = %q, %v; want the %q the other mount took", later, err, taken)
	}
}

// setSettle sets how long read waits for the length of t.
func setSettle(t *testing.T, d time.Duration) {
	t.Helper()
	old := settle
	settle = d
	t.Cleanup(func() { settle = old })
}

// TestIDCarriedOver checks that an ID kept in the old folder is copied, not
// moved, unless there's one already, and that a damaged one isn't replaced
// by a new one.
func TestIDCarriedOver(t *testing.T) {
	const kept, other = "0123456789abcdef0123456789abcdef", "fedcba9876543210fedcba9876543210"
	tests := []struct {
		name string
		// old and existing are the files' content before ID runs, or "" for
		// none.
		old, existing string
		want          string
		wantErr       bool
	}{
		{name: "copied", old: kept + "\n", want: kept},
		{name: "not over one already there", old: kept + "\n", existing: other + "\n", want: other},
		{name: "made new if there's none", want: "*"},
		{name: "refused when damaged", old: "not an id\n", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			setSettle(t, 50*time.Millisecond)
			dir, old := t.TempDir(), t.TempDir()
			for folder, content := range map[string]string{dir: tt.existing, old: tt.old} {
				if content == "" {
					continue
				}
				if err := os.WriteFile(filepath.Join(folder, FileName), []byte(content), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			got, err := ID(t.Context(), dir, old)
			if (err != nil) != tt.wantErr {
				t.Fatalf("ID() = %q, %v; want an error: %v", got, err, tt.wantErr)
			}
			if tt.wantErr {
				if _, err := os.Stat(filepath.Join(dir, FileName)); !errors.Is(err, fs.ErrNotExist) {
					t.Errorf("an ID was made: %v", err)
				}
				return
			}
			if got != tt.want && tt.want != "*" {
				t.Errorf("ID() = %q, want %q", got, tt.want)
			}
			if b, _ := os.ReadFile(filepath.Join(old, FileName)); string(b) != tt.old {
				t.Errorf("the old folder holds %q, want %q", b, tt.old)
			}
			// Without the old folder, as once its cache is deleted.
			if again, err := ID(t.Context(), dir, filepath.Join(old, "gone")); err != nil || again != got {
				t.Errorf("ID() with the old folder gone = %q, %v; want %q", again, err, got)
			}
		})
	}
}

func TestIDCarriedOverAtOnce(t *testing.T) {
	const kept = "0123456789abcdef0123456789abcdef"
	dir, old := filepath.Join(t.TempDir(), "state"), t.TempDir()
	if err := os.WriteFile(filepath.Join(old, FileName), []byte(kept+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			if id, err := ID(t.Context(), dir, old); err != nil || id != kept {
				t.Errorf("ID() = %q, %v; want %q", id, err, kept)
			}
		})
	}
	wg.Wait()
}

func TestIDFolderCantBeMade(t *testing.T) {
	file := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if id, err := ID(t.Context(), filepath.Join(file, "state"), ""); err == nil {
		t.Errorf("ID() = %q in a folder that can't be made, want an error", id)
	}
}
