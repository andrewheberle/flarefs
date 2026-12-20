package oauth

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/andrewheberle/flarefs/client/internal/credential"
	"github.com/andrewheberle/flarefs/client/internal/oauth/oauthtest"
)

// credentials is a credential store of the credential package's: a file,
// or Windows Credential Manager.
type credentials interface {
	Get(server string) (string, error)
	Set(server, token string) error
	Renew(ctx context.Context, server string, renew func(string) (string, error)) error
}

// keyed is one server's credential in a credential store, as a Store.
type keyed struct {
	store credentials
	key   string
}

func (k keyed) Get() (string, error) {
	v, err := k.store.Get(k.key)
	if errors.Is(err, credential.ErrNotFound) {
		return "", fmt.Errorf("%w: %w", ErrNotStored, err)
	}
	return v, err
}

func (k keyed) Renew(ctx context.Context, renew func(string) (string, error)) error {
	err := k.store.Renew(ctx, k.key, renew)
	if errors.Is(err, credential.ErrNotFound) {
		return fmt.Errorf("%w: %w", ErrNotStored, err)
	}
	return err
}

// TestSourcesOfTwoProcessesRenewInTurn checks that two processes renewing
// one sign-in at once leave it with a live refresh token. The OAuth server
// takes a Grant's previous refresh token too, so if both spent the stored
// one, both would succeed, and the first's new token would be dead, though
// it might be the one stored (#528).
func TestSourcesOfTwoProcessesRenewInTurn(t *testing.T) {
	f := oauthtest.NewServer(t)
	// Slow enough that the second renewal starts before the first ends.
	f.DelayRefreshes(100 * time.Millisecond)
	f.Grant("refresh-0", "device")
	c := Credential{ClientID: oauthtest.ClientID, TokenEndpoint: f.URL + "/token", Resource: f.URL + "/v1",
		AccessToken: "access-0", RefreshToken: "refresh-0", Expiry: time.Now().Add(-time.Minute)}
	// Each process opens the store for itself.
	first, second, key := raceStores(t)
	if err := first.Set(key, c.Encode()); err != nil {
		t.Fatal(err)
	}
	sources := []*Source{NewSource(c, keyed{first, key}, SourceOptions{}), NewSource(c, keyed{second, key}, SourceOptions{})}
	var wg sync.WaitGroup
	tokens := make([]string, len(sources))
	errs := make([]error, len(sources))
	for i, s := range sources {
		wg.Go(func() { tokens[i], errs[i] = s.Token(t.Context()) })
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("process %d: Token = %v", i+1, err)
		}
	}
	raw, err := first.Get(key)
	if err != nil {
		t.Fatal(err)
	}
	stored, err := Decode(raw)
	if err != nil {
		t.Fatal(err)
	}
	if f.Device(stored.RefreshToken) == "" {
		t.Fatalf("the stored refresh token %s is dead, after %d refreshes", stored.RefreshToken, f.Refreshes())
	}
	if f.Refreshes() != 1 || tokens[0] != tokens[1] {
		t.Errorf("%d refreshes, handing out %q, want one, and its token to both", f.Refreshes(), tokens)
	}
}
