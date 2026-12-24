package backup

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

// These run in synctest's bubbles, where hours go by in no time.

func mustTake(t *testing.T, b *fakeBucket) (*bucketLock, context.Context) {
	t.Helper()
	l, held, err := takeLock(t.Context(), b, bucketLockTimes, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	return l, held
}

func wantRefused(t *testing.T, b *fakeBucket, why string) {
	t.Helper()
	if l, _, err := takeLock(t.Context(), b, bucketLockTimes, slog.New(slog.DiscardHandler)); !errors.Is(err, errInUse) {
		t.Errorf("%s: a second run started, with the error %v", why, err)
		if err == nil {
			l.release(t.Context())
		}
	}
}

// eachKind runs test on a plain bucket, and on one that locks objects, whose
// clock is a day behind.
func eachKind(t *testing.T, test func(t *testing.T, b *fakeBucket)) {
	t.Helper()
	for name, locks := range map[string]bool{"plain": false, "locked": true} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				b := newFakeBucket(locks)
				b.ahead = -24 * time.Hour
				test(t, b)
			})
		})
	}
}

func TestLockIsHeldAndReleased(t *testing.T) {
	eachKind(t, func(t *testing.T, b *fakeBucket) {
		l, held := mustTake(t, b)
		for range 5 {
			// It's renewed for as long as the run lasts.
			wantRefused(t, b, "during a run")
			time.Sleep(47 * time.Minute)
		}
		if err := l.check(); err != nil || held.Err() != nil {
			t.Errorf("the lock was lost: %v, %v", err, context.Cause(held))
		}
		l.release(t.Context())
		if left := b.names(locksDir); !b.locks && len(left) != 0 {
			t.Errorf("it left %q", left)
		}
		// At once, though a locked bucket still has every object.
		next, _ := mustTake(t, b)
		next.release(t.Context())
	})
}

func TestLockOfAKilledRun(t *testing.T) {
	eachKind(t, func(t *testing.T, b *fakeBucket) {
		ctx, kill := context.WithCancel(t.Context())
		if _, _, err := takeLock(ctx, b, bucketLockTimes, slog.New(slog.DiscardHandler)); err != nil {
			t.Fatal(err)
		}
		time.Sleep(12 * time.Minute) // Renewed twice, last 10 minutes in.
		kill()
		synctest.Wait()
		wantRefused(t, b, "2 minutes after the last renewal")
		time.Sleep(27 * time.Minute)
		wantRefused(t, b, "29 minutes after the last renewal")
		time.Sleep(2 * time.Minute)
		l, _ := mustTake(t, b)
		l.release(t.Context())
	})
}

// TestLockLeavesTheFirstRunAlone checks that a run that's refused doesn't
// stop the one under way.
func TestLockLeavesTheFirstRunAlone(t *testing.T) {
	eachKind(t, func(t *testing.T, b *fakeBucket) {
		l, held := mustTake(t, b)
		for range 100 {
			wantRefused(t, b, "during a run")
			time.Sleep(37 * time.Second)
		}
		if held.Err() != nil {
			t.Errorf("the first run was stopped: %v", context.Cause(held))
		}
		l.release(t.Context())
	})
}

// slowBucket takes a while over each call, a different one each time.
type slowBucket struct {
	*fakeBucket

	n *atomic.Int64
}

func (s slowBucket) list(ctx context.Context, dir string) ([]stored, error) {
	time.Sleep(time.Duration(s.n.Add(7)%13) * 100 * time.Millisecond)
	files, err := s.fakeBucket.list(ctx, dir)
	time.Sleep(time.Duration(s.n.Add(5)%11) * 100 * time.Millisecond)
	return files, err
}

// TestLockOfRunsThatStartTogether checks that never more than one of several
// goes on.
func TestLockOfRunsThatStartTogether(t *testing.T) {
	eachKind(t, func(t *testing.T, b *fakeBucket) {
		var n atomic.Int64
		for round := range 50 {
			var started atomic.Int64
			var runs sync.WaitGroup
			var locks [3]*bucketLock
			for i := range locks {
				runs.Go(func() {
					time.Sleep(time.Duration(round%5*i) * 100 * time.Millisecond)
					l, _, err := takeLock(t.Context(), slowBucket{b, &n}, bucketLockTimes, slog.New(slog.DiscardHandler))
					if err == nil {
						started.Add(1)
						locks[i] = l
					} else if !errors.Is(err, errInUse) {
						t.Error(err)
					}
				})
			}
			runs.Wait()
			if started.Load() > 1 {
				t.Fatalf("%d runs started together", started.Load())
			}
			for _, l := range locks {
				if l != nil {
					l.release(t.Context())
				}
			}
		}
	})
}

func TestLockIsLost(t *testing.T) {
	tests := []struct {
		name string
		do   func(b *fakeBucket)
		// within is how long the run may go on.
		within time.Duration
		want   error
	}{
		{"another run's lock turns up", func(b *fakeBucket) {
			b.mu.Lock()
			defer b.mu.Unlock()
			b.objects["locks/other-000001"] = fakeObject{modified: b.now()}
		}, bucketLockTimes.renew, errInUse},
		{"the bucket can't be reached", func(b *fakeBucket) {
			b.setFail(func(string) error { return errGone })
		}, bucketLockTimes.dead - time.Minute, errLockLost},
		{"the machine slept", func(b *fakeBucket) { b.pass(time.Hour) }, bucketLockTimes.renew, errLockLost},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			eachKind(t, func(t *testing.T, b *fakeBucket) {
				l, held := mustTake(t, b)
				time.Sleep(3 * bucketLockTimes.renew)
				synctest.Wait()
				if err := (lockedStore{b, l}).delete(t.Context(), "x"); err != nil {
					t.Fatalf("it can't write with the lock: %v", err)
				}
				began := time.Now()
				tt.do(b)
				<-held.Done()
				if took := time.Since(began); took > tt.within {
					t.Errorf("the run went on for %s, want at most %s", took, tt.within)
				}
				if err := context.Cause(held); !errors.Is(err, tt.want) {
					t.Errorf("it stopped with %v, want %v", err, tt.want)
				}
				b.setFail(nil)
				b.took("")
				s := lockedStore{b, l}
				for call, err := range map[string]error{
					"put":    s.put(t.Context(), "x", strings.NewReader(""), 0),
					"delete": s.delete(t.Context(), "x"),
				} {
					if !errors.Is(err, tt.want) {
						t.Errorf("a %s without the lock: %v", call, err)
					}
				}
				if calls := b.took(""); len(calls) != 0 {
					t.Errorf("it called %q without the lock", calls)
				}
				l.release(t.Context())
			})
		})
	}
}

// TestLockOutlastsAShortOutage checks that a run goes on if it can renew its
// lock again in time.
func TestLockOutlastsAShortOutage(t *testing.T) {
	eachKind(t, func(t *testing.T, b *fakeBucket) {
		l, held := mustTake(t, b)
		b.setFail(func(string) error { return errGone })
		time.Sleep(20 * time.Minute)
		b.setFail(nil)
		time.Sleep(time.Hour)
		if held.Err() != nil {
			t.Errorf("the run was stopped: %v", context.Cause(held))
		}
		l.release(t.Context())
	})
}

// TestLockTidiesUp checks that a run removes what's left of old ones once the
// bucket allows it.
func TestLockTidiesUp(t *testing.T) {
	eachKind(t, func(t *testing.T, b *fakeBucket) {
		l, _ := mustTake(t, b)
		time.Sleep(time.Hour)
		l.release(t.Context())
		time.Sleep(24 * time.Hour)
		b.locks = false
		l, _ = mustTake(t, b)
		if left := b.names(locksDir); len(left) != 1 {
			t.Errorf("the bucket has %q, want only this run's lock", left)
		}
		l.release(t.Context())
	})
}
