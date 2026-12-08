//go:build windows

package userdir

import (
	"fmt"

	"golang.org/x/sys/windows"
)

// CacheDir returns the user's local application data folder,
// FOLDERID_LocalAppData, which is %LocalAppData% for a user's own process.
func CacheDir() (string, error) {
	return knownFolder(windows.FOLDERID_LocalAppData, "LocalAppData")
}

// ConfigDir returns the user's roaming application data folder,
// FOLDERID_RoamingAppData, which is %AppData% for a user's own process.
func ConfigDir() (string, error) {
	return knownFolder(windows.FOLDERID_RoamingAppData, "RoamingAppData")
}

// knownFolder resolves id for the user the process runs as. It passes the
// process token rather than none, so the shell resolves the folder from that
// user's profile and not from the process environment.
func knownFolder(id *windows.KNOWNFOLDERID, name string) (string, error) {
	var token windows.Token
	if err := windows.OpenProcessToken(windows.CurrentProcess(), windows.TOKEN_QUERY|windows.TOKEN_IMPERSONATE, &token); err != nil {
		return "", fmt.Errorf("opening the process token: %w", err)
	}
	defer func() { _ = token.Close() }()
	dir, err := token.KnownFolderPath(id, windows.KF_FLAG_DEFAULT)
	if err != nil {
		return "", fmt.Errorf("finding the %s folder: %w", name, err)
	}
	return dir, nil
}
