package credential

import (
	"context"
	"errors"
	"testing"
	"time"
)

// remover is a store that removes a credential once it's been revoked, under
// the lock a renewer's Renew takes.
type remover interface {
	renewer
	Remove(ctx context.Context, server string, revoke func(current string)) error
}

// testRemove checks that s's Remove hands over the credential stored, and
// removes it even if its context ends meanwhile, and does nothing without one.
func testRemove(t *testing.T, s remover, server string) {
	t.Helper()
	called := false
	if err := s.Remove(t.Context(), server, func(string) { called = true }); !errors.Is(err, ErrNotFound) || called {
		t.Fatalf("Remove with nothing stored = %v, calling revoke: %v; want ErrNotFound without calling it", err, called)
	}
	if err := s.Set(server, "one"); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var seen string
	if err := s.Remove(ctx, server, func(current string) { seen = current; cancel() }); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Get(server); !errors.Is(err, ErrNotFound) || seen != "one" {
		t.Errorf("Get after Remove = %v, revoking %q; want ErrNotFound, revoking one", err, seen)
	}
}

// testRemoveTakesTurns checks that a Remove waits for a Renew of the same
// server, and revokes what it stored, and that a Renew waits for a Remove, and
// finds nothing stored, while another server's goes ahead (#1047).
func testRemoveTakesTurns(t *testing.T, one, other remover, a, b string) {
	t.Helper()
	for _, server := range []string{a, b} {
		if err := one.Set(server, "one"); err != nil {
			t.Fatal(err)
		}
	}
	waits := func(what string, done <-chan error) {
		t.Helper()
		select {
		case err := <-done:
			t.Fatalf("%s = %v before the other ended, want it to wait", what, err)
		case <-time.After(150 * time.Millisecond):
		}
	}

	renewing, renew, renewed := make(chan struct{}), make(chan struct{}), make(chan error, 1)
	go func() {
		renewed <- one.Renew(context.Background(), a, func(string) (string, error) {
			close(renewing)
			<-renew
			return "two", nil
		})
	}()
	<-renewing
	// One that gives up waiting leaves the credential.
	ctx, cancel := context.WithTimeout(t.Context(), 120*time.Millisecond)
	defer cancel()
	if err := other.Remove(ctx, a, func(string) { t.Error("revoked without the lock") }); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("Remove while another renews = %v, want it to give up when its context ends", err)
	}
	revoking, revoke, removed := make(chan string, 1), make(chan struct{}), make(chan error, 1)
	go func() {
		removed <- other.Remove(context.Background(), a, func(current string) {
			revoking <- current
			<-revoke
		})
	}()
	waits("Remove while another renews", removed)
	close(renew)
	if err := <-renewed; err != nil {
		t.Fatal(err)
	}
	if got := <-revoking; got != "two" {
		t.Errorf("revoked %q, want two, which the Renew stored", got)
	}

	waiting := make(chan error, 1)
	go func() {
		waiting <- one.Renew(context.Background(), a, func(current string) (string, error) {
			t.Errorf("renewed %q while it was being removed", current)
			return current, nil
		})
	}()
	waits("Renew while another removes", waiting)
	ctx, cancel = context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	if err := one.Renew(ctx, b, func(string) (string, error) { return "two", nil }); err != nil {
		t.Errorf("Renew of another server while one is removed = %v, want it to go ahead", err)
	}
	close(revoke)
	if err := <-removed; err != nil {
		t.Fatal(err)
	}
	if err := <-waiting; !errors.Is(err, ErrNotFound) {
		t.Errorf("Renew that waited for a Remove = %v, want ErrNotFound", err)
	}
	if got, err := one.Get(b); err != nil || got != "two" {
		t.Errorf("Get of the other server = %q, %v, want two", got, err)
	}
}
