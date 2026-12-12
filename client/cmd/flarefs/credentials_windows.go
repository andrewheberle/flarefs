//go:build windows

package main

import (
	"path/filepath"

	"github.com/andrewheberle/flarefs/client/internal/credential"
)

// credentialService prefixes the target names of the client's generic
// credentials in Credential Manager.
const credentialService = "flarefs"

// openCredentials returns the store `flarefs login` keeps credentials in:
// Credential Manager, for this user on this machine (ADR 0031), with a lock
// file in the config folder dir that a renewal and a login or logout take
// in turn.
func openCredentials(dir string) credentialStore {
	return credential.KeyringStore{Service: credentialService, LockPath: filepath.Join(dir, "credentials.lock")}
}
