//go:build windows

package credential

import (
	"crypto/rand"
	"errors"
	"testing"
)

// TestKeyringStore runs against the real Credential Manager, under a target
// name of its own that it removes again.
func TestKeyringStore(t *testing.T) {
	s := KeyringStore{Service: "flarefs-test-" + rand.Text()}
	const server = "https://flarefs.example.com"
	t.Cleanup(func() { _ = s.Delete(server) })

	if _, err := s.Get(server); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Get before Set = %v, want ErrNotFound", err)
	}
	for _, token := range []string{"first-token-0123456789abcdef0123456789", "second-token-0123456789abcdef012345678"} {
		if err := s.Set(server, token); err != nil {
			t.Fatal(err)
		}
		if got, err := s.Get(server); err != nil || got != token {
			t.Fatalf("Get = %q, %v, want %q", got, err, token)
		}
	}
	if err := s.Delete(server); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Get(server); !errors.Is(err, ErrNotFound) {
		t.Errorf("Get after Delete = %v, want ErrNotFound", err)
	}
	if err := s.Delete(server); !errors.Is(err, ErrNotFound) {
		t.Errorf("Delete twice = %v, want ErrNotFound", err)
	}
}
