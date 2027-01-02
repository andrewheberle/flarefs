package session

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync/atomic"

	flarefsv1 "github.com/andrewheberle/flarefs/client/internal/gen/flarefs/v1"
	"github.com/andrewheberle/flarefs/client/internal/tracing"
)

// A Session renews its sign-in in place (ADR 0041): before a call, if its
// TokenSource has a token other than the one its connection last sent, it
// sends a Renew with it just ahead of the call, without waiting for the
// reply. The server answers a WebSocket's messages in order, so the call
// finds the Session renewed. There's no timer, so an idle Session sends
// nothing. KeepSignedIn does the same for what the caches answer with no call.

// Renewals counts a Session's renewals of its sign-in, by outcome.
type Renewals struct {
	// OK counts Renews the server accepted.
	OK uint64
	// Refused counts Renews the server refused, closing the connection
	// with 4401, and renewals the TokenSource refused, which end the
	// Session.
	Refused uint64
	// Expired counts calls the server refused with CODE_SIGN_IN_EXPIRED,
	// which were renewed and sent again.
	Expired uint64
}

// renewals holds a Session's Renewals as atomics.
type renewals struct {
	ok, refused, expired atomic.Uint64
}

func (r *renewals) stats() Renewals {
	return Renewals{OK: r.ok.Load(), Refused: r.refused.Load(), Expired: r.expired.Load()}
}

// credentialed is a Transport that knows the credential it was opened
// with, so the Session renews only once there's another.
type credentialed interface {
	Credential() string
}

// renewAhead sends a Renew on conn, ahead of a call about to go on it, if
// the TokenSource has a token other than the one conn last sent. It
// returns errNotSent if conn had gone, so the call waits for the next.
func (s *Session) renewAhead(ctx context.Context, conn *connection) error {
	if s.cfg.Tokens == nil {
		return nil
	}
	return s.renewWith(ctx, conn, func() (string, error) { return s.cfg.Tokens.Token(ctx) })
}

// renewAfterExpiry renews conn's sign-in after the server refused a call
// on it with CODE_SIGN_IN_EXPIRED: with the TokenSource's token, or a
// refreshed one if that's the one conn already sent. A service key never
// changes, so its source refuses the refresh, which ends the Session.
func (s *Session) renewAfterExpiry(ctx context.Context, conn *connection) error {
	return s.renewWith(ctx, conn, func() (string, error) {
		token, err := s.cfg.Tokens.Token(ctx)
		if err == nil && token == conn.sent {
			token, err = s.cfg.Tokens.Refresh(ctx, token)
		}
		return token, err
	})
}

// renewWith sends a Renew on conn carrying the token next gives, unless
// it's the token conn last sent. Whatever is written on conn after it
// returns reaches the server after the Renew. next runs under conn's
// renewMu, with conn.sent readable, so a token taken earlier can't be sent
// after a later one has renewed the Session.
func (s *Session) renewWith(ctx context.Context, conn *connection, next func() (string, error)) error {
	conn.renewMu.Lock()
	token, err := next()
	if err != nil {
		conn.renewMu.Unlock()
		return s.tokenFailed(conn, err)
	}
	defer conn.renewMu.Unlock()
	if token == conn.sent {
		return nil
	}
	ctx, span := tracing.Start(ctx, spanNames["renew"])
	msg := &flarefsv1.ClientMessage{Id: s.nextID.Add(1), Call: &flarefsv1.ClientMessage_Renew{Renew: &flarefsv1.Renew{Credential: token}}}
	await, err := conn.send(ctx, msg, nil)
	if err != nil {
		tracing.End(span, &err)
		return err
	}
	conn.sent = token
	answered := make(chan struct{})
	conn.renewAnswered = answered
	go func() {
		defer close(answered)
		reply, err := await(context.WithoutCancel(ctx))
		s.renewed(conn, reply, err)
		tracing.End(span, &err)
	}()
	return nil
}

// renewed counts the outcome of a Renew sent on conn. Its reply's Usage
// and caches_stale were applied as the reply arrived, in order with the
// pushes around it. The server answers a refused Renew by closing the
// WebSocket with 4401, and the reconnect that follows finds whether the
// sign-in has ended.
func (s *Session) renewed(conn *connection, reply *flarefsv1.Reply, err error) {
	switch {
	case errors.Is(err, ErrNoReply):
		// The connection is still open, and drops a late reply. Its close
		// reason would come only with a later disconnect. A 4401 after the
		// timeout isn't counted, but the reconnect still ends the sign-in.
	case err != nil:
		if reason := conn.closeReason(); refusedRenew(reason) {
			s.renewals.refused.Add(1)
			s.log.Warn("the server refused to renew the sign-in", slog.Any("err", reason))
		}
	case reply.GetError() != nil:
		s.renewals.refused.Add(1)
		s.log.Warn("the server refused to renew the sign-in", slog.String("code", reply.GetError().GetCode().String()))
	default:
		s.renewals.ok.Add(1)
		if reply.GetRenew().GetCachesStale() {
			s.log.Info("renewed the sign-in: the server couldn't send every change made meanwhile, so the caches were cleared")
		}
	}
}

// tokenFailed handles the TokenSource's failure to give a token. One it
// refused for good (ErrRejected) ends the Session, closing conn cleanly so
// the server releases its Handles at once. Any other may pass, such as
// the network, so only the call fails, as on a lost connection, and the
// next call tries again.
func (s *Session) tokenFailed(conn *connection, err error) error {
	if !errors.Is(err, ErrRejected) {
		return fmt.Errorf("%w: renewing the sign-in: %w", ErrDisconnected, err)
	}
	s.renewals.refused.Add(1)
	err = fmt.Errorf("renewing the sign-in: %w", err)
	s.mu.Lock()
	if s.err == nil {
		s.err = err
	}
	err = s.err
	s.mu.Unlock()
	conn.closeNormally(err, "the sign-in has ended")
	return err
}

// releaseThrough reports whether msg goes on despite err, a renewal that
// failed for a reason that may pass: a Release does, as the server answers
// it on an expired Session, and the caller has let the Handle go, so it
// would stay locked (ADR 0041).
func releaseThrough(msg *flarefsv1.ClientMessage, err error) bool {
	return msg.GetRelease() != nil && errors.Is(err, ErrDisconnected) && !errors.Is(err, errNotSent)
}

// expiredRefusal reports whether err is a call refused because the
// Session's sign-in had expired, so it wasn't applied.
func expiredRefusal(err error) bool {
	var r *RefusalError
	return errors.As(err, &r) && r.Code == flarefsv1.Code_CODE_SIGN_IN_EXPIRED
}
