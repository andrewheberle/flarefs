//go:build !windows

package userdir

import (
	"os"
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
