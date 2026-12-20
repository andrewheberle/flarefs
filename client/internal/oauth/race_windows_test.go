//go:build windows

package oauth

import (
	"crypto/rand"
	"path/filepath"
	"testing"

	"github.com/andrewheberle/flarefs/client/internal/credential"
)

// raceStores returns two openings of one credential in the real Credential
// Manager, under a target name of its own that it removes again, with one
// lock file, as two processes have, and the key they hold it under.
func raceStores(t *testing.T) (first, second credentials, key string) {
	t.Helper()
	service := "flarefs-test-" + rand.Text()
	lock := filepath.Join(t.TempDir(), "credentials.lock")
	key = "https://flarefs.example.com"
	s := credential.KeyringStore{Service: service, LockPath: lock}
	t.Cleanup(func() { _ = s.Delete(key) })
	return s, credential.KeyringStore{Service: service, LockPath: lock}, key
}
