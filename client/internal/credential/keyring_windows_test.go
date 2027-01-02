//go:build windows

package credential

import (
	"crypto/rand"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/andrewheberle/flarefs/client/internal/oauth"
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

// TestKeyringStoreTokenPair stores a sign-in's token pair, as long as
// `flarefs login` lets one be, and replaces it with the pair a refresh
// rotates it to.
func TestKeyringStoreTokenPair(t *testing.T) {
	s := KeyringStore{Service: "flarefs-test-" + rand.Text()}
	const server = "https://flarefs.example.com"
	t.Cleanup(func() { _ = s.Delete(server) })

	pair := oauth.Credential{
		ClientID:      "cli",
		TokenEndpoint: server + "/oauth/token",
		Resource:      server + "/v1",
		RefreshToken:  "alice%40example.com:grant:refresh-0",
		Expiry:        time.Now().Add(time.Hour),
	}
	// The longest credential login stores: Credential Manager's limit.
	const maxLength = 2560
	pair.AccessToken = "x"
	pair.AccessToken = strings.Repeat("a", maxLength-len(pair.Encode())+1)
	if n := len(pair.Encode()); n != maxLength {
		t.Fatalf("the pair is %d bytes, want %d", n, maxLength)
	}
	rotated := pair
	rotated.AccessToken = strings.Repeat("b", len(pair.AccessToken))
	rotated.RefreshToken = "alice%40example.com:grant:refresh-1"
	for _, c := range []oauth.Credential{pair, rotated} {
		if err := s.Set(server, c.Encode()); err != nil {
			t.Fatal(err)
		}
		got, err := s.Get(server)
		if err != nil {
			t.Fatal(err)
		}
		if back, err := oauth.Decode(got); err != nil || back.RefreshToken != c.RefreshToken || back.AccessToken != c.AccessToken {
			t.Fatalf("Get = %v, %v, want the pair with %q", back.RefreshToken, err, c.RefreshToken)
		}
	}
}

func TestKeyringStoreReplace(t *testing.T) {
	s := KeyringStore{Service: "flarefs-test-" + rand.Text(), LockPath: filepath.Join(t.TempDir(), "credentials.lock")}
	const server = "https://flarefs.example.com"
	t.Cleanup(func() { _ = s.Delete(server) })
	testReplace(t, s, server)
}

// TestKeyringStoreConcurrentReplaces checks the lock file makes a Replace
// one step, as Credential Manager alone can't.
func TestKeyringStoreConcurrentReplaces(t *testing.T) {
	s := KeyringStore{Service: "flarefs-test-" + rand.Text(), LockPath: filepath.Join(t.TempDir(), "credentials.lock")}
	const server = "https://flarefs.example.com"
	t.Cleanup(func() { _ = s.Delete(server) })
	testConcurrentReplaces(t, s, server, 10)
}

func TestKeyringStoreRenew(t *testing.T) {
	s := KeyringStore{Service: "flarefs-test-" + rand.Text(), LockPath: filepath.Join(t.TempDir(), "credentials.lock")}
	const server = "https://flarefs.example.com"
	t.Cleanup(func() { _ = s.Delete(server) })
	testRenew(t, s, server)
}

// TestKeyringStoreConcurrentRenewals checks the lock file makes renewals
// take turns.
func TestKeyringStoreConcurrentRenewals(t *testing.T) {
	s := KeyringStore{Service: "flarefs-test-" + rand.Text(), LockPath: filepath.Join(t.TempDir(), "credentials.lock")}
	const server = "https://flarefs.example.com"
	t.Cleanup(func() { _ = s.Delete(server) })
	testConcurrentRenewals(t, s, server, 10)
}

func TestKeyringStoreRenewWaitGivesUp(t *testing.T) {
	s := KeyringStore{Service: "flarefs-test-" + rand.Text(), LockPath: filepath.Join(t.TempDir(), "credentials.lock")}
	const server = "https://flarefs.example.com"
	t.Cleanup(func() { _ = s.Delete(server) })
	testRenewWaitGivesUp(t, s, s, server)
}

func TestKeyringStoreRenewHoldsOnlyItsServer(t *testing.T) {
	s := KeyringStore{Service: "flarefs-test-" + rand.Text(), LockPath: filepath.Join(t.TempDir(), "credentials.lock")}
	const a, b = "https://a.example.com", "https://b.example.com"
	t.Cleanup(func() { _ = s.Delete(a); _ = s.Delete(b) })
	testRenewHoldsOnlyItsServer(t, s, s, a, b)
}

func TestKeyringStoreRemove(t *testing.T) {
	s := KeyringStore{Service: "flarefs-test-" + rand.Text(), LockPath: filepath.Join(t.TempDir(), "credentials.lock")}
	const server = "https://flarefs.example.com"
	t.Cleanup(func() { _ = s.Delete(server) })
	testRemove(t, s, server)
}

func TestKeyringStoreRemoveTakesTurns(t *testing.T) {
	s := KeyringStore{Service: "flarefs-test-" + rand.Text(), LockPath: filepath.Join(t.TempDir(), "credentials.lock")}
	const a, b = "https://a.example.com", "https://b.example.com"
	t.Cleanup(func() { _ = s.Delete(a); _ = s.Delete(b) })
	testRemoveTakesTurns(t, s, s, a, b)
}
