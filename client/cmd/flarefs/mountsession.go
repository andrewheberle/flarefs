package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"sync"
	"time"

	"github.com/andrewheberle/flarefs/client/internal/logattr"
	"github.com/andrewheberle/flarefs/client/internal/oauth"
	"github.com/andrewheberle/flarefs/client/internal/session"
	"github.com/andrewheberle/flarefs/client/internal/volume"
)

// signInCheckInterval is the least time between two looks at the credential
// store that calls to a Signed out mount cause (ADR 0044).
var signInCheckInterval = 5 * time.Second

// mountSession keeps a mount's Session across its sign-ins (ADR 0044). When
// the server refuses to renew the sign-in, the Session closes and the mount
// stays up, Signed out. A later look at the credential store that finds
// another sign-in for the server opens a new Session, and the mount goes on
// as after a reconnect. A look comes from a file system call (check), or
// from checkSignIn.
type mountSession struct {
	server *url.URL
	log    *slog.Logger
	fsys   *volume.Volume
	caller *lazyCaller
	// tokens is the sign-in, or nil with a service key, whose mount ends
	// when it's refused.
	tokens *oauth.Source
	// open opens a Session, whose caches are caught up from kept, if it's
	// set, once restore, if it's set, has loaded them.
	open func(ctx context.Context, kept *session.Cursor, restore func(cacheKey []byte) error) (*session.Session, error)
	// setUp does what waits for the first Session: it unlocks the caches,
	// and applies the Device settings.
	setUp func(*session.Session) error
	// interval is signInCheckInterval.
	interval time.Duration

	// ctx ends the work in the background, which wg waits for.
	ctx  context.Context
	stop context.CancelFunc
	wg   sync.WaitGroup

	mu sync.Mutex
	// checked is when the credential store was last looked at, or the
	// sign-in ended.
	checked time.Time
	// checking is closed once the look under way has ended, and is nil when
	// there's none.
	checking chan struct{}
	// past adds up the Sessions before the current one.
	past session.Stats

	// ready is set once setUp is done, and resumed once the mount has been
	// signed in. Only start, and then the look under way, uses them.
	ready, resumed bool
}

// start opens the mount's first Session. If the server refuses the sign-in,
// the mount comes up Signed out, and start returns nil. ctx is the mount's.
func (m *mountSession) start(ctx context.Context) error {
	m.ctx, m.stop = context.WithCancel(ctx)
	signOuts := m.fsys.SignOuts()
	s, err := m.open(m.ctx, m.fsys.KeptCursor(), m.fsys.RestoreListings)
	if err != nil {
		if m.tokens != nil && m.fsys.SignedOut() {
			return nil
		}
		return fmt.Errorf("opening a session: %w", err)
	}
	_, err = m.use(s, signOuts)
	return err
}

// use makes s the mount's Session, and lets the file system's calls through
// if the sign-in hasn't ended since signOuts, which it reports. Otherwise it
// closes s. It closes s if it fails, too.
func (m *mountSession) use(s *session.Session, signOuts uint64) (signedIn bool, err error) {
	if !m.ready {
		if err := m.setUp(s); err != nil {
			_ = s.Close()
			return false, err
		}
		m.ready = true
	}
	m.mu.Lock()
	if old := m.caller.s.Load(); old != nil {
		m.past = addStats(m.past, old.Stats())
	}
	// Before Reconnected, whose calls to register Handles again go at once.
	m.caller.s.Store(s)
	m.mu.Unlock()
	if m.resumed {
		// It's a new Session, which has none of the last one's Handles.
		m.fsys.Reconnected(false)
	} else if err := m.fsys.Recover(m.ctx); err != nil {
		// Before any file is opened. If the sign-in ends meanwhile, it's
		// done again at the next.
		m.log.Error("can't look for changes a crash left", logattr.Local("err", err))
	}
	if !m.fsys.SignIn(signOuts) {
		_ = s.Close()
		return false, nil
	}
	m.resumed = true
	return true, nil
}

// refused is for the sign-in's OnRefused: the mount is Signed out from here
// on. It doesn't wait for the Session to close, as the call that found out
// is still using it.
func (m *mountSession) refused(err error) {
	m.mu.Lock()
	m.checked = time.Now()
	m.mu.Unlock()
	m.fsys.SignOut()
	m.log.Error("signed out: the mount stays, and refuses every call until you sign in again", slog.Any("err", signInAgain(m.server, err)))
	if s := m.caller.s.Load(); s != nil {
		m.mu.Lock()
		defer m.mu.Unlock()
		m.goLocked(func() { _ = s.Close() })
	}
}

// goLocked runs f in the background, and reports whether it does: not once
// close has begun. m.mu is held.
func (m *mountSession) goLocked(f func()) bool {
	if m.ctx.Err() != nil {
		return false
	}
	m.wg.Go(f)
	return true
}

// check is for a file system call while Signed out: it looks for a new
// sign-in, unless the last look was less than the interval ago. With wait
// set, it returns once that look, or one under way, has ended, or ctx has;
// otherwise at once.
func (m *mountSession) check(ctx context.Context, wait bool) {
	m.mu.Lock()
	if m.checking == nil && time.Since(m.checked) < m.interval {
		m.mu.Unlock()
		return
	}
	done := m.lookLocked()
	m.mu.Unlock()
	if !wait {
		return
	}
	select {
	case <-done:
	case <-ctx.Done():
	}
}

// checkSignIn looks for a new sign-in now, if the mount is Signed out, and
// reports whether it's signed in. It's what the local channel's CheckSignIn
// is to call (ADR 0044).
func (m *mountSession) checkSignIn(ctx context.Context) bool {
	// A look under way may have read the store before the sign-in that this
	// is about was stored, so another follows it.
	for range 2 {
		if !m.fsys.SignedOut() {
			return true
		}
		m.mu.Lock()
		underWay := m.checking != nil
		done := m.lookLocked()
		m.mu.Unlock()
		select {
		case <-done:
		case <-ctx.Done():
			return false
		}
		if !underWay {
			break
		}
	}
	return !m.fsys.SignedOut()
}

// lookLocked starts a look for a new sign-in, unless one is under way, and
// returns what's closed at its end. m.mu is held.
func (m *mountSession) lookLocked() <-chan struct{} {
	if m.checking != nil {
		return m.checking
	}
	done := make(chan struct{})
	if !m.goLocked(func() {
		m.look()
		m.mu.Lock()
		m.checking, m.checked = nil, time.Now()
		m.mu.Unlock()
		close(done)
	}) {
		close(done) // unmounting
		return done
	}
	m.checking = done
	return done
}

// look reads the credential store, and opens a new Session if it finds
// another sign-in. If that fails, the mount stays Signed out.
func (m *mountSession) look() {
	if !m.fsys.SignedOut() {
		return // since the caller looked
	}
	signOuts := m.fsys.SignOuts()
	ok, err := m.tokens.CheckStored(m.ctx)
	if err != nil {
		m.log.Warn("still signed out: can't look for a new sign-in", logattr.Local("err", err))
	}
	if !ok {
		return
	}
	m.log.Info("found a new sign-in")
	kept, restore := m.fsys.KeptCursor(), m.fsys.RestoreListings
	if old := m.caller.s.Load(); old != nil {
		// The caches are where the last Session left them, once it's closed.
		_ = old.Close()
		kept, restore = old.Cursor(), nil
	}
	s, err := m.open(m.ctx, kept, restore)
	signedIn := false
	if err == nil {
		signedIn, err = m.use(s, signOuts)
	}
	switch {
	case signedIn:
		m.log.Info("signed in again")
	case err == nil || m.ctx.Err() != nil || m.fsys.SignOuts() != signOuts:
		// Unmounting, or refused too, which refused has logged.
	case errors.Is(err, session.ErrRejected):
		// The sign-in itself is fine, but no use here, such as one of a
		// person the Volume isn't shared with.
		m.tokens.End(err)
		m.log.Error("still signed out: the server refused the new sign-in", slog.Any("err", signInAgain(m.server, err)))
	default:
		m.log.Warn("still signed out: can't open a Session with the new sign-in yet; will try again", slog.Any("err", err))
	}
}

// close ends the work in the background, and closes the Session. It returns
// it, or nil if there never was one.
func (m *mountSession) close() *session.Session {
	// Under mu, so nothing starts in the background once it's waited for.
	m.mu.Lock()
	m.stop()
	m.mu.Unlock()
	m.wg.Wait()
	s := m.caller.s.Load()
	if s != nil {
		_ = s.Close()
	}
	return s
}

// stats returns the state of the mount's Session, counting in those before
// it, so that a count never goes back.
func (m *mountSession) stats() session.Stats {
	m.mu.Lock()
	defer m.mu.Unlock()
	s := m.caller.s.Load()
	if s == nil {
		return m.past
	}
	return addStats(m.past, s.Stats())
}

// addStats returns now with the counts of past added.
func addStats(past, now session.Stats) session.Stats {
	now.Reconnects += past.Reconnects
	now.Changes += past.Changes
	now.Renewals.OK += past.Renewals.OK
	now.Renewals.Refused += past.Renewals.Refused
	now.Renewals.Expired += past.Renewals.Expired
	return now
}
