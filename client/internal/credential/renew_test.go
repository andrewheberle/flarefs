package credential

import (
	"context"
	"errors"
	"strconv"
	"sync"
	"testing"
	"time"
)

// renewer is a store that renews a credential under its lock.
type renewer interface {
	store
	Renew(ctx context.Context, server string, renew func(current string) (string, error)) error
}

// testRenew checks what s's Renew stores: nothing without a credential or
// after a failed renewal, and the renewal otherwise.
func testRenew(t *testing.T, s renewer, server string) {
	t.Helper()
	called := false
	if err := s.Renew(t.Context(), server, func(string) (string, error) { called = true; return "two", nil }); !errors.Is(err, ErrNotFound) || called {
		t.Fatalf("Renew with nothing stored = %v, calling renew: %v; want ErrNotFound without calling it", err, called)
	}
	if err := s.Set(server, "one"); err != nil {
		t.Fatal(err)
	}
	failed := errors.New("the server refused")
	if err := s.Renew(t.Context(), server, func(string) (string, error) { return "two", failed }); !errors.Is(err, failed) {
		t.Fatalf("Renew whose renewal fails = %v, want its error", err)
	}
	if got, err := s.Get(server); err != nil || got != "one" {
		t.Fatalf("Get after a failed renewal = %q, %v, want one", got, err)
	}
	var seen string
	if err := s.Renew(t.Context(), server, func(current string) (string, error) { seen = current; return "two", nil }); err != nil {
		t.Fatal(err)
	}
	if got, err := s.Get(server); err != nil || got != "two" || seen != "one" {
		t.Fatalf("Get after Renew = %q, %v, renewing %q; want two, renewing one", got, err, seen)
	}
}

// testConcurrentRenewals has n goroutines each add one to a count stored
// in s, through Renew. If renewals didn't take turns, some would read the
// same count, and additions would be lost.
func testConcurrentRenewals(t *testing.T, s renewer, server string, n int) {
	t.Helper()
	if err := s.Set(server, "0"); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	errs := make(chan error, n)
	for range n {
		wg.Go(func() {
			errs <- s.Renew(t.Context(), server, func(current string) (string, error) {
				count, err := strconv.Atoi(current)
				if err != nil {
					return "", err
				}
				// As a refresh request takes a while.
				time.Sleep(time.Millisecond)
				return strconv.Itoa(count + 1), nil
			})
		})
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	if got, err := s.Get(server); err != nil || got != strconv.Itoa(n) {
		t.Errorf("count = %q, %v, want %d", got, err, n)
	}
}

// testRenewWaitGivesUp checks that waiting for another Renew's lock ends
// with the waiter's context.
func testRenewWaitGivesUp(t *testing.T, held, waiting renewer, server string) {
	t.Helper()
	if err := held.Set(server, "one"); err != nil {
		t.Fatal(err)
	}
	inside, release := make(chan struct{}), make(chan struct{})
	done := make(chan error, 1)
	go func() {
		done <- held.Renew(context.Background(), server, func(current string) (string, error) {
			close(inside)
			<-release
			return current, nil
		})
	}()
	<-inside
	ctx, cancel := context.WithTimeout(t.Context(), 120*time.Millisecond)
	defer cancel()
	err := waiting.Renew(ctx, server, func(current string) (string, error) { return current, nil })
	close(release)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("Renew while another holds the lock = %v, want it to give up when its context ends", err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}
