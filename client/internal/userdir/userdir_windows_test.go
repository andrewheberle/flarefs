//go:build windows

package userdir

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestKnownFolders(t *testing.T) {
	tests := []struct {
		name string
		env  string
		get  func() (string, error)
	}{
		{"cache", "LOCALAPPDATA", CacheDir},
		{"config", "APPDATA", ConfigDir},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			want := os.Getenv(tt.env)
			if want == "" {
				t.Skipf("%%%s%% is not set", tt.env)
			}
			got, err := tt.get()
			if err != nil {
				t.Fatal(err)
			}
			// The shell and the environment may spell the folder in
			// different cases; Windows paths are case-insensitive.
			if !strings.EqualFold(got, want) {
				t.Fatalf("with the user's environment got %q, want %%%s%% %q", got, tt.env, want)
			}

			// A Launcher child has SYSTEM's environment, so the folder
			// must not follow the variables.
			other := t.TempDir()
			t.Setenv(tt.env, other)
			t.Setenv("USERPROFILE", other)
			again, err := tt.get()
			if err != nil {
				t.Fatal(err)
			}
			if again != got {
				t.Fatalf("after changing %%%s%% and %%USERPROFILE%% got %q, want %q", tt.env, again, got)
			}
		})
	}
}

// TestStateDir checks that the state folder is on this machine, under local
// application data rather than the roaming folder, and is one the default
// cache folder keeps nothing in.
func TestStateDir(t *testing.T) {
	cache, err := CacheDir()
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(cache, "flarefs", "state")
	if got, err := StateDir(); err != nil || got != want {
		t.Errorf("StateDir() = %q, %v; want %q", got, err, want)
	}
}
