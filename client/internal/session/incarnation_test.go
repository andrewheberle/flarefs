package session

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"
	"time"

	flarefsv1 "github.com/andrewheberle/flarefs/client/internal/gen/flarefs/v1"
)

// TestHelloGivesTheIncarnation checks that each Hello's answer is handed
// over before anything else of its connection, and that a reconnect's
// resume says which Incarnation the Session was in (ADR 0027).
func TestHelloGivesTheIncarnation(t *testing.T) {
	f := newFakeServer()
	f.setIncarnation("one")
	// One after the other, though on different goroutines.
	var events []string
	cfg := testConfig(f)
	cfg.Handles = func() []uint64 { return nil }
	cfg.OnHello = func(i Info) { events = append(events, "hello "+string(i.Incarnation)) }
	cfg.OnReconnect = func(bool) { events = append(events, "reconnected") }
	s := open(t, cfg)
	if got := string(s.Info().Incarnation); got != "one" {
		t.Errorf("Info().Incarnation = %q, want one", got)
	}
	f.setIncarnation("two")
	dropAndWait(t, s, nextConn(t, f), 1)
	if want := []string{"hello one", "hello two", "reconnected"}; !slices.Equal(events, want) {
		t.Errorf("called %q, want %q", events, want)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if got := string(f.hellos[1].GetResume().GetIncarnation()); got != "one" {
		t.Errorf("the reconnect's resume gives Incarnation %q, want one", got)
	}
}

// TestCallEndedByHelloIsNotSent checks that a call waiting for a reconnect,
// whose context OnHello ends, never goes out on the new connection.
func TestCallEndedByHelloIsNotSent(t *testing.T) {
	// Both the connection and the context are ready when the call wakes, so
	// which it sees first varies.
	for range 50 {
		f := newFakeServer()
		f.onCall = answerLookups
		ctx, cancel := context.WithCancel(t.Context())
		cfg := testConfig(f)
		first := true
		cfg.OnHello = func(Info) {
			if !first {
				cancel()
			}
			first = false
		}
		s := open(t, cfg)
		f.setDialErr(errors.New("the network is down"))
		nextConn(t, f).drop()
		for s.Stats().Connected {
			time.Sleep(time.Millisecond)
		}
		called := make(chan error, 1)
		go func() {
			_, err := s.Call(ctx, lookup("stale"))
			called <- err
		}()
		time.Sleep(time.Millisecond)
		f.setDialErr(nil)
		if err := <-called; !errors.Is(err, context.Canceled) {
			t.Fatalf("Call = %v, want context.Canceled", err)
		}
		if _, err := s.Send(ctx, lookup("stale")); err == nil {
			t.Fatal("Send went ahead with a context that had ended")
		}
		if _, err := s.Call(t.Context(), lookup("fresh")); err != nil {
			t.Fatal(err)
		}
		if got := f.writtenLookups(); !slices.Equal(got, []string{"fresh"}) {
			t.Fatalf("the server was sent %q, want only the fresh call", got)
		}
		_ = s.Close()
	}
}

// TestPushesFollowHello checks that a push sent right behind a Hello's
// answer is handled after OnHello, though nothing waits for the answer to be
// used: it's of the Incarnation the Hello gave.
func TestPushesFollowHello(t *testing.T) {
	f := newFakeServer()
	size := uint64(100)
	f.usageAfterHello = &flarefsv1.Usage{Size: &size, Used: 1}
	var mu sync.Mutex
	var events []string
	add := func(e string) {
		mu.Lock()
		defer mu.Unlock()
		events = append(events, e)
	}
	cfg := testConfig(f)
	cfg.OnHello = func(Info) {
		time.Sleep(10 * time.Millisecond) // for the push to overtake, if it can
		add("hello")
	}
	cfg.OnUsage = func(Usage) { add("usage") }
	waitFor := func(want []string) {
		t.Helper()
		for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(time.Millisecond) {
			mu.Lock()
			got := slices.Clone(events)
			mu.Unlock()
			if slices.Equal(got, want) {
				return
			}
			if len(got) >= len(want) || time.Now().After(deadline) {
				t.Fatalf("handled %q, want %q", got, want)
			}
		}
	}
	s := open(t, cfg)
	want := []string{"hello", "usage", "usage", "hello", "usage", "usage"} // Hello's own figures, then the push
	// A push not read before its connection drops is lost with it.
	waitFor(want[:3])
	dropAndWait(t, s, nextConn(t, f), 1)
	waitFor(want)
}
