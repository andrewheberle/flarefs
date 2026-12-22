//go:build !windows

package userdir

import (
	"fmt"
	"os"
	"path/filepath"
)

// CacheDir returns the user's cache folder, as [os.UserCacheDir] does.
func CacheDir() (string, error) {
	return os.UserCacheDir()
}

// ConfigDir returns the user's config folder, as [os.UserConfigDir] does.
func ConfigDir() (string, error) {
	return os.UserConfigDir()
}

// StateDir returns the folder the client keeps this machine's own state in,
// apart from its caches: flarefs under $XDG_STATE_HOME, or under
// ~/.local/state if that's unset or, as the XDG specification says to ignore
// it then, relative.
func StateDir() (string, error) {
	base := os.Getenv("XDG_STATE_HOME")
	if !filepath.IsAbs(base) {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", fmt.Errorf("finding the user's state folder: %w", err)
		}
		base = filepath.Join(home, ".local", "state")
	}
	return filepath.Join(base, "flarefs"), nil
}
