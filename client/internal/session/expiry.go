package session

import (
	"context"
	"errors"
	"fmt"
	"math"
	"sync"
	"time"

	flarefsv1 "github.com/andrewheberle/flarefs/client/internal/gen/flarefs/v1"
	"github.com/andrewheberle/flarefs/client/internal/logattr"
	"github.com/andrewheberle/flarefs/client/internal/tracing"
)

const (
	// expiredRetry is the least time between two tries at renewing a sign-in
	// that has expired, once one failed.
	expiredRetry = 5 * time.Second
	// expiredRecent is how long a failed try counts for: until then, only
	// the call that tries again waits for it. One after that, as on a
	// machine that was asleep, is waited for as the first is.
	expiredRecent = time.Minute
	// clockAhead is how long a sign-in the server has just accepted is taken
	// to last, if it has expired by this machine's clock, which is then
	// ahead of the server's.
	clockAhead = 5 * time.Minute
)

// expiry is when a Session's sign-in expires, and the tries at renewing one
// that has.
type expiry struct {
	mu sync.Mutex
	// at is the expiry, which the last Hello or Renew gave, or zero for none.
	at time.Time
	// trying is closed once the try under way has ended, and is nil when
	// there's none.
	trying chan struct{}
	// failed is when a try last failed, or zero if one has succeeded since.
	failed time.Time
}

// wallNow is the time by the machine's clock alone, as the monotonic one can
// stand still while the machine sleeps.
func (s *Session) wallNow() time.Time { return s.cursor.now().Round(0) }

// signedInUntil records the expiry a Hello or a Renew was answered with, in
// milliseconds since the epoch, or nil for none.
func (s *Session) signedInUntil(ms *uint64) {
	var at time.Time
	if ms != nil {
		at = time.UnixMilli(int64(min(*ms, math.MaxInt64)))
		if now := s.wallNow(); !at.After(now) {
			at = now.Add(clockAhead)
		}
	}
	s.expiry.mu.Lock()
	defer s.expiry.mu.Unlock()
	s.expiry.at, s.expiry.failed = at, time.Time{}
}

// renewedUntil is signedInUntil for a sign-in the server accepted again on the
// connection there is. If it had expired, it tells Config.OnRenewed.
func (s *Session) renewedUntil(ms *uint64) {
	expired := s.expired()
	s.signedInUntil(ms)
	if expired && s.cfg.OnRenewed != nil {
		s.cfg.OnRenewed()
	}
}

// expiredFor returns how long ago the sign-in expired, and whether it has.
func (s *Session) expiredFor() (time.Duration, bool) {
	s.expiry.mu.Lock()
	at := s.expiry.at
	s.expiry.mu.Unlock()
	if at.IsZero() {
		return 0, false
	}
	d := s.wallNow().Sub(at)
	return d, d >= 0
}

func (s *Session) expired() bool {
	_, expired := s.expiredFor()
	return expired
}

// Lapsed reports whether the sign-in expired Config.ExpiredLimit ago or more,
// and hasn't been renewed.
func (s *Session) Lapsed() bool {
	d, expired := s.expiredFor()
	return expired && s.cfg.ExpiredLimit > 0 && d >= s.cfg.ExpiredLimit
}

// KeepSignedIn is for a file system call that the caches may answer, with no
// call to the server to renew the sign-in ahead of (ADR 0041). If the sign-in
// has expired, it has it renewed, and returns once it is, and the caches have
// what changed meanwhile, or once that has failed. After a failure, it's tried
// again at most once every few seconds, and only the call that tries waits.
// Until the expiry it does nothing.
//
// The only error is ctx's. Lapsed says whether the caches may still be used,
// and OnEnd and the TokenSource whether the sign-in has ended.
func (s *Session) KeepSignedIn(ctx context.Context) (err error) {
	if s.cfg.Tokens == nil || !s.expired() {
		return nil
	}
	x := &s.expiry
	x.mu.Lock()
	since := s.wallNow().Sub(x.failed)
	recent := !x.failed.IsZero() && since >= 0 && since < expiredRecent
	if recent && (x.trying != nil || since < expiredRetry) {
		x.mu.Unlock()
		return nil
	}
	done := x.trying
	if done == nil {
		done = make(chan struct{})
		x.trying = done
		tryCtx := context.WithoutCancel(ctx) // other calls may wait for it too
		go func() {
			defer close(done)
			err := s.renewExpired(tryCtx, !recent && s.Lapsed())
			if err != nil && !recent && !errors.Is(err, errStillDown) && !errors.Is(err, ErrClosed) && !Permanent(err) {
				s.log.Warn("can't renew the expired sign-in yet: will try again while the mount is used", logattr.Local("err", err))
			}
			x.mu.Lock()
			defer x.mu.Unlock()
			x.trying = nil
			if err != nil {
				x.failed = s.wallNow()
			}
		}()
	}
	x.mu.Unlock()
	ctx, span := tracing.Start(ctx, "renew expired sign-in")
	defer func() { tracing.End(span, &err) }()
	timeout := time.NewTimer(s.cfg.ReconnectTimeout)
	defer timeout.Stop()
	select {
	case <-done:
	case <-ctx.Done():
		return ctx.Err()
	case <-timeout.C:
		// The calls after this one don't wait as long.
		x.mu.Lock()
		if x.trying == done {
			x.failed = s.wallNow()
		}
		x.mu.Unlock()
	}
	return nil
}

// errStillDown is a try at renewing that ended because the connection is down,
// which has been logged.
var errStillDown = fmt.Errorf("renewing the sign-in: %w", ErrDisconnected)

// renewExpired tries to renew a sign-in that has expired, on the connection
// there is or the next one, whose Hello renews it too. With patient set, a
// failure that may pass is tried again for up to the reconnect timeout, as a
// machine that has just woken may not have its network yet.
func (s *Session) renewExpired(ctx context.Context, patient bool) error {
	ctx, stop := s.untilClosed(ctx)
	defer stop()
	deadline := time.Now().Add(s.cfg.ReconnectTimeout)
	for s.expired() {
		s.mu.Lock()
		err, conn := s.err, s.conn
		s.mu.Unlock()
		if err != nil {
			return err
		}
		if conn == nil {
			if !s.awaitReconnect(ctx, patient) {
				return errStillDown
			}
			continue
		}
		err = s.renewExpiredOn(ctx, conn)
		switch {
		case err == nil, errors.Is(err, errNotSent), errors.Is(err, ErrConnectionLost):
			continue // renewed, or the connection has gone: wait for the next
		case !patient || !errors.Is(err, ErrDisconnected) || time.Until(deadline) < expiredRetry:
			return err
		}
		select {
		case <-time.After(expiredRetry):
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return nil
}

// awaitReconnect waits for a connection that's down to come back, or for the
// Session to end, which it reports. While the caches may still be used, it
// gives up once one try to reconnect has failed, and otherwise when a call
// would. By then patient has it wait for one more try, as the connection may
// have been down since before the machine slept.
func (s *Session) awaitReconnect(ctx context.Context, patient bool) bool {
	lapsed := s.Lapsed()
	s.mu.Lock()
	up, failed, tried := s.up, s.reconnectFailed, s.reconnectTried
	wait := time.Until(s.downSince.Add(s.cfg.ReconnectTimeout))
	s.mu.Unlock()
	var timeout <-chan time.Time
	switch {
	case lapsed && wait > 0:
		failed = nil
		timer := time.NewTimer(wait)
		defer timer.Stop()
		timeout = timer.C
	case lapsed && !patient, !lapsed && tried:
		failed = nil
		now := make(chan time.Time)
		close(now)
		timeout = now
	}
	select {
	case <-up:
		return true
	case <-failed:
	case <-timeout:
	case <-ctx.Done():
	}
	return false
}

// renewExpiredOn renews the expired sign-in on conn, and returns once the
// server has answered. What it pushes of the changes it withheld has then been
// handled, as it comes before the answer.
//
// If the TokenSource has no other credential, as for a service key, which
// never changes, the server is asked with a call that only reads. If it
// answers, the sign-in hasn't expired by its clock, and if it refuses the call
// as expired, the credential is renewed, or for a key, refused for good.
func (s *Session) renewExpiredOn(ctx context.Context, conn *connection) error {
	if err := s.renewAhead(ctx, conn); err != nil {
		return err
	}
	if settled, err := s.awaitRenewal(ctx, conn); settled || err != nil {
		return err
	}
	_, err := s.callOn(ctx, conn, &flarefsv1.ClientMessage{Call: &flarefsv1.ClientMessage_Lookup{Lookup: &flarefsv1.Lookup{}}}, nil)
	if expiredRefusal(err) {
		// Not counted in Renewals.Expired, as no call was sent again.
		if err := s.renewAfterExpiry(ctx, conn); err != nil {
			return err
		}
		if settled, err := s.awaitRenewal(ctx, conn); settled || err != nil {
			return err
		}
		return fmt.Errorf("%w: the sign-in wasn't renewed", ErrDisconnected)
	}
	if err != nil {
		return err
	}
	if s.expired() {
		now := uint64(s.wallNow().UnixMilli())
		s.renewedUntil(&now)
	}
	return nil
}

// awaitRenewal waits for the answer to the last Renew sent on conn, if it
// hasn't come. settled says the sign-in is renewed, or won't be by that Renew,
// with err. It's false if there was none to wait for.
func (s *Session) awaitRenewal(ctx context.Context, conn *connection) (settled bool, err error) {
	conn.renewMu.Lock()
	answered := conn.renewAnswered
	conn.renewMu.Unlock()
	waited := false
	if answered != nil {
		select {
		case <-answered:
		default:
			waited = true
			select {
			case <-answered:
			case <-ctx.Done():
				return true, ctx.Err()
			}
		}
	}
	switch {
	case !s.expired():
		return true, nil
	case !waited:
		return false, nil
	case conn.err() != nil:
		return true, ErrConnectionLost
	}
	return true, fmt.Errorf("%w: the server didn't renew the sign-in", ErrDisconnected)
}
