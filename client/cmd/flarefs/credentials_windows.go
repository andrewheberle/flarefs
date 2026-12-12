//go:build windows

package main

import "github.com/andrewheberle/flarefs/client/internal/credential"

// credentialService prefixes the target names of the client's generic
// credentials in Credential Manager.
const credentialService = "flarefs"

// openCredentials returns the store `flarefs login` keeps credentials in:
// Credential Manager, for this user on this machine (ADR 0031). It doesn't
// use the config folder.
func openCredentials(string) credentialStore {
	return credential.KeyringStore{Service: credentialService}
}
