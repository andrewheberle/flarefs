package logfile

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// read returns the file at path, or "" if there's none.
func read(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return ""
	}
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func write(t *testing.T, l *File, s string) {
	t.Helper()
	n, err := l.Write([]byte(s))
	if err != nil || n != len(s) {
		t.Fatalf("Write(%q) = %d, %v", s, n, err)
	}
}

func TestFile(t *testing.T) {
	tests := []struct {
		name string
		// existing, if set, is in the file before it's opened.
		existing string
		// old, if set, is in <path>.1 before it's opened.
		old     string
		writes  []string
		want    string
		wantOld string
	}{
		{
			name:   "writes",
			writes: []string{"one\n", "two\n"},
			want:   "one\ntwo\n",
		},
		{
			name:     "appends across runs",
			existing: "old\n",
			writes:   []string{"new\n"},
			want:     "old\nnew\n",
		},
		{
			name:    "rotates at the size",
			writes:  []string{"aaaa\n", "bbbb\n", "cccc\n"},
			want:    "cccc\n",
			wantOld: "aaaa\nbbbb\n",
		},
		{
			name:   "fills to exactly the size",
			writes: []string{"aaaa\n", "bbbbb\n"},
			want:   "aaaa\nbbbbb\n",
		},
		{
			name:     "rotates a file left by an earlier run",
			existing: "earlier\n",
			writes:   []string{"later\n"},
			want:     "later\n",
			wantOld:  "earlier\n",
		},
		{
			name:    "replaces the older file",
			old:     "oldest\n",
			writes:  []string{"aaaa\n", "bbbb\n", "cccc\n"},
			want:    "cccc\n",
			wantOld: "aaaa\nbbbb\n",
		},
		{
			name:    "keeps a record larger than the size whole",
			writes:  []string{"a\n", strings.Repeat("x", 20) + "\n", "b\n"},
			want:    "b\n",
			wantOld: strings.Repeat("x", 20) + "\n",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "home.log")
			if tt.existing != "" {
				if err := os.WriteFile(path, []byte(tt.existing), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if tt.old != "" {
				if err := os.WriteFile(path+".1", []byte(tt.old), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			l, err := Open(path, 11)
			if err != nil {
				t.Fatal(err)
			}
			for _, s := range tt.writes {
				write(t, l, s)
			}
			if err := l.Close(); err != nil {
				t.Fatal(err)
			}
			if got := read(t, path); got != tt.want {
				t.Errorf("the log holds %q, want %q", got, tt.want)
			}
			wantOld := tt.wantOld
			if wantOld == "" {
				wantOld = tt.old
			}
			if got := read(t, path+".1"); got != wantOld {
				t.Errorf("the rotated log holds %q, want %q", got, wantOld)
			}
		})
	}
}

func TestOpenFails(t *testing.T) {
	dir := t.TempDir()
	tests := []struct {
		name    string
		path    string
		maxSize int64
	}{
		{"missing folder", filepath.Join(dir, "missing", "home.log"), DefaultMaxSize},
		{"a folder", dir, DefaultMaxSize},
		{"no size", filepath.Join(dir, "home.log"), 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if l, err := Open(tt.path, tt.maxSize); err == nil {
				_ = l.Close()
				t.Fatalf("Open(%q, %d) succeeded", tt.path, tt.maxSize)
			}
		})
	}
}

func TestWriteAfterClose(t *testing.T) {
	l, err := Open(filepath.Join(t.TempDir(), "home.log"), DefaultMaxSize)
	if err != nil {
		t.Fatal(err)
	}
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := l.Write([]byte("late\n")); !errors.Is(err, os.ErrClosed) {
		t.Fatalf("Write after Close = %v, want %v", err, os.ErrClosed)
	}
}
