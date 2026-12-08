//go:build !windows

package userdir

import "os"

// CacheDir returns the user's cache folder, as [os.UserCacheDir] does.
func CacheDir() (string, error) {
	return os.UserCacheDir()
}

// ConfigDir returns the user's config folder, as [os.UserConfigDir] does.
func ConfigDir() (string, error) {
	return os.UserConfigDir()
}
