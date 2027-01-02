//go:build windows

package main

import (
	"crypto/rand"
	"path/filepath"
	"testing"

	"github.com/andrewheberle/flarefs/client/internal/credential"
)

// realStore returns a store of the kind the client uses, with nothing in it
// and of the test's own, under target names of its own in Credential Manager.
// What the test stores for key is removed again.
func realStore(t *testing.T, key string) credentialStore {
	t.Helper()
	s := credential.KeyringStore{Service: "flarefs-test-" + rand.Text(), LockPath: filepath.Join(t.TempDir(), "credentials.lock")}
	t.Cleanup(func() { _ = s.Delete(key) })
	return s
}
