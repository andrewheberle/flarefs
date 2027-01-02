package session

import (
	"context"
	"errors"
	"slices"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	flarefsv1 "github.com/andrewheberle/flarefs/client/internal/gen/flarefs/v1"
)

// expiring runs test in a synctest bubble with a Session whose sign-in lasts
// an hour, and lapses a day after it expires.
func expiring(t *testing.T, change func(*Config), test func(t *testing.T, s *Session, tokens *settableTokens, f *fakeServer, r *renewServer)) {
	t.Helper()
	synctest.Test(t, func(t *testing.T) {
		tokens := &settableTokens{token: "t1"}
		f := newFakeServer()
		r := &renewServer{result: &flarefsv1.RenewResult{}, server: f, replied: make(chan struct{})}
		f.tokens, f.onCall, f.ttl = tokens, r.onCall, time.Hour
		cfg := testConfig(f)
		cfg.Tokens, cfg.ExpiredLimit = tokens, 24*time.Hour
		cfg.ReconnectTimeout, cfg.MaxBackoff = DefaultReconnectTimeout, time.Second
		if change != nil {
			change(&cfg)
		}
		test(t, open(t, cfg), tokens, f, r)
	})
}

// keep calls KeepSignedIn, and returns how long it took.
func keep(t *testing.T, s *Session) time.Duration {
	t.Helper()
	start := time.Now()
	if err := s.KeepSignedIn(t.Context()); err != nil {
		t.Errorf("KeepSignedIn = %v", err)
	}
	return time.Since(start)
}

// TestKeepSignedInUntilTheExpiry checks that nothing is sent before the
// sign-in expires, whatever calls there are, nor after, if there are none.
func TestKeepSignedInUntilTheExpiry(t *testing.T) {
	expiring(t, nil, func(t *testing.T, s *Session, tokens *settableTokens, f *fakeServer, _ *renewServer) {
		tokens.set("t2", nil)
		for range 59 {
			time.Sleep(time.Minute)
			keep(t, s)
		}
		time.Sleep(48 * time.Hour)
		if got := f.writtenKinds(); len(got) != 0 {
			t.Errorf("sent %q, want nothing", got)
		}
	})
}

// TestKeepSignedInRenews checks that an expired sign-in is renewed with one
// Renew, however many calls wait for it, that what the server withheld has
// been handled by then, and that even one that had lapsed hasn't any more.
func TestKeepSignedInRenews(t *testing.T) {
	var applied atomic.Int32
	expiring(t, func(cfg *Config) {
		cfg.OnChanges = func(c []*flarefsv1.Change) { applied.Add(int32(len(c))) }
	}, func(t *testing.T, s *Session, tokens *settableTokens, f *fakeServer, r *renewServer) {
		r.withheld = &flarefsv1.Change{Seq: 7}
		time.Sleep(48 * time.Hour)
		if !s.Lapsed() {
			t.Error("the sign-in hasn't lapsed two days after the Hello")
		}
		tokens.set("t2", nil)
		for range 5 {
			go func() {
				_ = s.KeepSignedIn(t.Context())
				if applied.Load() != 1 {
					t.Errorf("%d changes handled once renewed, want the one withheld", applied.Load())
				}
			}()
		}
		synctest.Wait()
		if s.Lapsed() {
			t.Error("the sign-in has lapsed though it was renewed")
		}
		if got := f.writtenKinds(); !slices.Equal(got, []string{"renew"}) {
			t.Errorf("sent %q, want one Renew", got)
		}
		time.Sleep(59 * time.Minute)
		keep(t, s)
		if got := f.writtenKinds(); len(got) != 1 {
			t.Errorf("sent %q, want nothing more until the new expiry", got)
		}
	})
}

// countedTokens counts the calls of Token, which each take delay.
type countedTokens struct {
	*settableTokens
	calls atomic.Int32
	delay atomic.Int64
}

func (c *countedTokens) Token(ctx context.Context) (string, error) {
	c.calls.Add(1)
	time.Sleep(time.Duration(c.delay.Load()))
	return c.settableTokens.Token(ctx)
}

// TestKeepSignedInPace checks that a renewal that fails for a reason that may
// pass is tried again at most every 5 s, that only the call that tries waits
// for it, and that the sign-in lapses a day after it expired.
func TestKeepSignedInPace(t *testing.T) {
	var counted *countedTokens
	expiring(t, func(cfg *Config) {
		counted = &countedTokens{settableTokens: cfg.Tokens.(*settableTokens)}
		cfg.Tokens = counted
	}, func(t *testing.T, s *Session, tokens *settableTokens, _ *fakeServer, _ *renewServer) {
		time.Sleep(time.Hour)
		tokens.set("", errors.New("503 Service Unavailable"))
		counted.delay.Store(int64(2 * time.Second))
		for i := range 3 {
			// Each of the first calls waits, as the caches may be out of date.
			go func() {
				if took := keep(t, s); took != 2*time.Second {
					t.Errorf("first call %d took %v, want it to wait for the try", i, took)
				}
			}()
		}
		time.Sleep(3 * time.Second)
		if n := counted.calls.Load(); n != 1 {
			t.Errorf("%d tries for the first calls, want 1", n)
		}
		if took := keep(t, s); took != 0 {
			t.Errorf("a call just after the failure took %v, want it not to try", took)
		}
		time.Sleep(5 * time.Second)
		go keep(t, s)
		synctest.Wait()
		if took := keep(t, s); took != 0 {
			t.Errorf("another call took %v, want it not to wait for the one that tries", took)
		}
		time.Sleep(3 * time.Second)
		if n := counted.calls.Load(); n != 2 {
			t.Errorf("%d tries, want 2", n)
		}
		if s.Lapsed() {
			t.Error("the sign-in has lapsed already")
		}
		time.Sleep(24*time.Hour - 20*time.Second)
		if s.Lapsed() {
			t.Error("the sign-in lapsed early")
		}
		time.Sleep(20 * time.Second)
		if !s.Lapsed() {
			t.Error("the sign-in hasn't lapsed a day after it expired")
		}
	})
}

// TestKeepSignedInAfterWaking checks that the first call after a long sleep
// has the renewal tried again for a while, as the network may not be back yet.
func TestKeepSignedInAfterWaking(t *testing.T) {
	expiring(t, nil, func(t *testing.T, s *Session, tokens *settableTokens, _ *fakeServer, _ *renewServer) {
		time.Sleep(48 * time.Hour)
		tokens.set("", errors.New("no such host"))
		time.AfterFunc(7*time.Second, func() { tokens.set("t2", nil) })
		if took := keep(t, s); took != 10*time.Second || s.Lapsed() {
			t.Errorf("took %v, lapsed %t; want it renewed at the third try, 10 s later", took, s.Lapsed())
		}
	})
}

// TestRenewedLate checks that a renewal that ends after the call that had it
// made stopped waiting is told of, once what was withheld has been handled,
// with no other call, and that one made before the expiry isn't.
func TestRenewedLate(t *testing.T) {
	var counted *countedTokens
	var applied, renewed atomic.Int32
	expiring(t, func(cfg *Config) {
		counted = &countedTokens{settableTokens: cfg.Tokens.(*settableTokens)}
		cfg.Tokens = counted
		cfg.OnChanges = func(c []*flarefsv1.Change) { applied.Add(int32(len(c))) }
		cfg.OnRenewed = func() {
			if applied.Load() != 2 {
				t.Errorf("told of the renewal after %d changes, want the two withheld first", applied.Load())
			}
			renewed.Add(1)
		}
	}, func(t *testing.T, s *Session, tokens *settableTokens, _ *fakeServer, r *renewServer) {
		r.withheld = &flarefsv1.Change{Seq: 7}
		time.Sleep(30 * time.Minute)
		tokens.set("t2", nil)
		if _, err := s.Call(t.Context(), lookup("/a")); err != nil {
			t.Errorf("Call = %v", err)
		}
		synctest.Wait()
		if n := renewed.Load(); n != 0 {
			t.Errorf("told %d times of a renewal before the expiry, want none", n)
		}
		time.Sleep(48 * time.Hour)
		tokens.set("t3", nil)
		counted.delay.Store(int64(40 * time.Second))
		if took := keep(t, s); took != DefaultReconnectTimeout || !s.Lapsed() {
			t.Errorf("took %v, lapsed %t; want it to stop waiting after %v, still lapsed", took, s.Lapsed(), DefaultReconnectTimeout)
		}
		time.Sleep(11 * time.Second)
		if n := renewed.Load(); n != 1 || s.Lapsed() {
			t.Errorf("told %d times of the late renewal, lapsed %t; want once, and renewed", n, s.Lapsed())
		}
	})
}

// TestKeepSignedInRefused checks that a refused renewal ends the Session.
func TestKeepSignedInRefused(t *testing.T) {
	ended := make(chan error, 1)
	expiring(t, func(cfg *Config) { cfg.OnEnd = func(err error) { ended <- err } }, func(t *testing.T, s *Session, tokens *settableTokens, _ *fakeServer, _ *renewServer) {
		time.Sleep(time.Hour)
		tokens.set("", ErrRejected)
		keep(t, s)
		synctest.Wait()
		select {
		case err := <-ended:
			if !errors.Is(err, ErrRejected) {
				t.Errorf("ended with %v, want ErrRejected", err)
			}
		default:
			t.Error("the Session didn't end")
		}
	})
}

// TestKeepSignedInWithAKey checks that a credential that never changes is
// checked with the server once it has expired: refused, it ends the Session,
// and accepted, as when this machine's clock is ahead, it's checked again only
// every 5 minutes.
func TestKeepSignedInWithAKey(t *testing.T) {
	for _, refused := range []bool{false, true} {
		name := "accepted"
		if refused {
			name = "refused"
		}
		t.Run(name, func(t *testing.T) {
			expiring(t, func(cfg *Config) { cfg.ExpiredLimit = 0 }, func(t *testing.T, s *Session, tokens *settableTokens, f *fakeServer, r *renewServer) {
				tokens.refreshErr = ErrRejected
				if refused {
					r.expired.Store(1)
				}
				f.onCall = func(c *fakeConn, m *flarefsv1.ClientMessage) {
					if l := m.GetLookup(); l != nil && len(l.GetPath()) == 0 && !refused {
						c.reply(&flarefsv1.Reply{Id: m.GetId()})
						return
					}
					r.onCall(c, m)
				}
				time.Sleep(time.Hour)
				for range 10 {
					keep(t, s)
				}
				_, err := s.Call(t.Context(), setInfo())
				if got := errors.Is(err, ErrRejected); got != refused {
					t.Errorf("a call after = %v; want it refused: %t", err, refused)
				}
				if refused {
					return
				}
				for range 59 {
					time.Sleep(5 * time.Second)
					keep(t, s)
				}
				if n := len(f.writtenLookups()); n != 1 || tokens.refreshes != 0 {
					t.Errorf("asked the server %d times within 5 minutes and refreshed %d times, want once and never", n, tokens.refreshes)
				}
				time.Sleep(5 * time.Second)
				keep(t, s)
				if n := len(f.writtenLookups()); n != 2 {
					t.Errorf("asked the server %d times in 5 minutes, want twice", n)
				}
			})
		})
	}
}

// TestKeepSignedInWhileDown checks that with the connection down, calls wait
// for no more than one try to reconnect, before the sign-in lapses and once it
// has. Without a limit it never lapses.
func TestKeepSignedInWhileDown(t *testing.T) {
	for _, limit := range []time.Duration{0, 24 * time.Hour} {
		t.Run(limit.String(), func(t *testing.T) {
			expiring(t, func(cfg *Config) { cfg.ExpiredLimit = limit }, func(t *testing.T, s *Session, _ *settableTokens, f *fakeServer, _ *renewServer) {
				conn := nextConn(t, f)
				time.Sleep(2 * time.Hour)
				f.setDialErr(errors.New("network is unreachable"))
				conn.drop()
				synctest.Wait()
				if took := keep(t, s); took != 0 || s.Lapsed() {
					t.Errorf("a call after the drop took %v, lapsed %t; want neither", took, s.Lapsed())
				}
				time.Sleep(24 * time.Hour)
				if took := keep(t, s); took > time.Second || limit == 0 && took != 0 || s.Lapsed() != (limit != 0) {
					t.Errorf("a call a day later took %v, lapsed %t; want it to wait for no more than the next try, and lapsed %t", took, s.Lapsed(), limit != 0)
				}
				if took := keep(t, s); took != 0 {
					t.Errorf("the call after took %v, want no wait", took)
				}
				f.setDialErr(nil)
				time.Sleep(time.Second)
				if s.Lapsed() || s.expired() {
					t.Error("the sign-in is still expired once reconnected")
				}
			})
		})
	}
}

// TestKeepSignedInAsTheConnectionDrops checks that a call whose renewal finds
// the connection dead, as after a sleep, waits for the next one, which renews
// the sign-in.
func TestKeepSignedInAsTheConnectionDrops(t *testing.T) {
	expiring(t, nil, func(t *testing.T, s *Session, tokens *settableTokens, f *fakeServer, _ *renewServer) {
		conn := nextConn(t, f)
		f.onCall = func(*fakeConn, *flarefsv1.ClientMessage) {
			f.setDialErr(errors.New("network is unreachable"))
			time.AfterFunc(10*time.Second, func() { f.setDialErr(nil) })
			conn.drop()
		}
		time.Sleep(48 * time.Hour)
		tokens.set("t2", nil)
		if took := keep(t, s); took < 10*time.Second || took > 11*time.Second || s.Lapsed() {
			t.Errorf("took %v, lapsed %t; want it renewed by the reconnect 10 s later", took, s.Lapsed())
		}
	})
}

// TestKeepSignedInEndsWithItsContext checks that an interrupted call doesn't
// go on waiting, and is told.
func TestKeepSignedInEndsWithItsContext(t *testing.T) {
	expiring(t, nil, func(t *testing.T, s *Session, tokens *settableTokens, f *fakeServer, _ *renewServer) {
		f.onCall = func(*fakeConn, *flarefsv1.ClientMessage) {} // never answers
		time.Sleep(time.Hour)
		tokens.set("t2", nil)
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		if err := s.KeepSignedIn(ctx); !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("KeepSignedIn = %v, want its context's error", err)
		}
		if took := keep(t, s); took != DefaultReconnectTimeout {
			t.Errorf("a call the server never answers took %v, want the reconnect timeout", took)
		}
	})
}

// TestKeepSignedInLongAfterTheDrop checks that the first call after the sign-in
// lapsed, on a connection that was down for longer than a call waits, waits for
// the next try to reconnect, which finds the server back.
func TestKeepSignedInLongAfterTheDrop(t *testing.T) {
	expiring(t, func(cfg *Config) { cfg.MinBackoff, cfg.MaxBackoff = 10*time.Second, 10*time.Second }, func(t *testing.T, s *Session, _ *settableTokens, f *fakeServer, _ *renewServer) {
		conn := nextConn(t, f)
		f.setDialErr(errors.New("network is unreachable"))
		conn.drop()
		time.Sleep(48 * time.Hour)
		f.setDialErr(nil)
		if took := keep(t, s); took > 10*time.Second || s.Lapsed() {
			t.Errorf("took %v, lapsed %t; want it renewed by the next try", took, s.Lapsed())
		}
	})
}

// TestConnectionDropsBeforeItsLive checks that a connection that drops before
// the Session's calls go to it, with the server then away, is one that's down:
// calls wait for the next, and get through on it.
func TestConnectionDropsBeforeItsLive(t *testing.T) {
	for _, first := range []bool{true, false} {
		name := "a reconnect's"
		if first {
			name = "the first"
		}
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newFakeServer()
				f.onCall = answerLookups
				cfg := testConfig(f)
				cfg.ReconnectTimeout = DefaultReconnectTimeout
				away := func() {
					f.setDialErr(errors.New("network is unreachable"))
					(<-f.conns).drop()
					time.AfterFunc(5*time.Second, func() { f.setDialErr(nil) })
				}
				times := 0
				if first {
					cfg.OnHello = func(Info) {
						if times++; times == 1 {
							away()
						}
					}
				} else {
					cfg.OnReconnect = func(bool) {
						if times++; times == 1 {
							away()
							synctest.Wait() // for the connection to have failed
						}
					}
				}
				s := open(t, cfg)
				if !first {
					(<-f.conns).drop()
					time.Sleep(time.Second)
				}
				if _, err := s.Call(t.Context(), lookup("a")); err != nil {
					t.Errorf("a call = %v, want it to wait for the next connection", err)
				}
			})
		})
	}
}
