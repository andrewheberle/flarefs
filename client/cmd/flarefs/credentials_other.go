//go:build !windows

package main

import (
	"path/filepath"

	"github.com/andrewheberle/flarefs/client/internal/credential"
)

// openCredentials returns the store `flarefs login` keeps credentials in: a
// file of mode 600 in the config folder dir (ADR 0031).
func openCredentials(dir string) credentialStore {
	return credential.FileStore{Path: filepath.Join(dir, "credentials.json")}
}
