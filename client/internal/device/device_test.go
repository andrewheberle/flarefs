package device

import (
	"os"
	"path/filepath"
	"sync"
	"testing"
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
			dir := filepath.Join(t.TempDir(), "cache")
			if tt.existing != "" {
				if err := os.MkdirAll(dir, 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(dir, FileName), []byte(tt.existing), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			got, err := ID(dir)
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
			again, err := ID(dir)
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
			id, err := ID(dir)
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
