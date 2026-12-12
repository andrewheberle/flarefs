package credential

import (
	"errors"
	"strconv"
	"sync"
	"testing"
)

// store is what a store's tests use of it.
type store interface {
	Get(server string) (string, error)
	Set(server, token string) error
	Replace(server, old, token string) error
	Delete(server string) error
}

// testReplace checks that s replaces a credential only if it's the one
// expected.
func testReplace(t *testing.T, s store, server string) {
	t.Helper()
	if err := s.Replace(server, "one", "two"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Replace with nothing stored = %v, want ErrNotFound", err)
	}
	if err := s.Set(server, "one"); err != nil {
		t.Fatal(err)
	}
	if err := s.Replace(server, "another", "two"); !errors.Is(err, ErrChanged) {
		t.Fatalf("Replace of another credential = %v, want ErrChanged", err)
	}
	if got, err := s.Get(server); err != nil || got != "one" {
		t.Fatalf("Get after a refused Replace = %q, %v, want one", got, err)
	}
	if err := s.Replace(server, "one", "two"); err != nil {
		t.Fatal(err)
	}
	if got, err := s.Get(server); err != nil || got != "two" {
		t.Fatalf("Get after Replace = %q, %v, want two", got, err)
	}
}

// testConcurrentReplaces has n goroutines each add one to a count stored
// in s, by reading it and replacing it, again until the replace holds. If
// a Replace could miss a change between its check and its write, some
// additions would be lost.
func testConcurrentReplaces(t *testing.T, s store, server string, n int) {
	t.Helper()
	if err := s.Set(server, "0"); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	errs := make(chan error, n)
	for range n {
		wg.Go(func() {
			for {
				v, err := s.Get(server)
				if err != nil {
					errs <- err
					return
				}
				count, err := strconv.Atoi(v)
				if err != nil {
					errs <- err
					return
				}
				err = s.Replace(server, v, strconv.Itoa(count+1))
				if errors.Is(err, ErrChanged) {
					continue
				}
				errs <- err
				return
			}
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
