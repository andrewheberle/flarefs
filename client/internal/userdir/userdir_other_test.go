//go:build !windows

package userdir

import (
	"os"
	"path/filepath"
	"testing"
)

func TestFolders(t *testing.T) {
	tests := []struct {
		name string
		get  func() (string, error)
		want func() (string, error)
	}{
		{"cache", CacheDir, os.UserCacheDir},
		{"config", ConfigDir, os.UserConfigDir},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// A fixed home, so the test doesn't depend on the runner's.
			t.Setenv("HOME", t.TempDir())
			t.Setenv("XDG_CACHE_HOME", "")
			t.Setenv("XDG_CONFIG_HOME", "")
			got, err := tt.get()
			if err != nil {
				t.Fatal(err)
			}
			want, err := tt.want()
			if err != nil {
				t.Fatal(err)
			}
			if got != want {
				t.Fatalf("got %q, want %q, as the os package gives", got, want)
			}
		})
	}
}

func TestStateDir(t *testing.T) {
	home, state := t.TempDir(), t.TempDir()
	tests := []struct {
		name, env, want string
	}{
		{"by default", "", filepath.Join(home, ".local", "state", "flarefs")},
		{"from XDG_STATE_HOME", state, filepath.Join(state, "flarefs")},
		{"with a relative XDG_STATE_HOME", "state", filepath.Join(home, ".local", "state", "flarefs")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("HOME", home)
			t.Setenv("XDG_STATE_HOME", tt.env)
			if got, err := StateDir(); err != nil || got != tt.want {
				t.Errorf("StateDir() = %q, %v; want %q", got, err, tt.want)
			}
		})
	}
}

func TestStateDirNoHome(t *testing.T) {
	t.Setenv("HOME", "")
	t.Setenv("XDG_STATE_HOME", "")
	if got, err := StateDir(); err == nil {
		t.Errorf("StateDir() = %q with no home, want an error", got)
	}
}
