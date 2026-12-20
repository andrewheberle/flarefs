//go:build !windows

package oauth

import (
	"path/filepath"
	"testing"

	"github.com/andrewheberle/flarefs/client/internal/credential"
)

// raceStores returns two openings of one credentials file, as two
// processes have, and the key they hold the sign-in under.
func raceStores(t *testing.T) (first, second credentials, key string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "credentials.json")
	return credential.FileStore{Path: path}, credential.FileStore{Path: path}, "https://flarefs.example.com"
}
