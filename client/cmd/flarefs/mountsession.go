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

// askInterval is the least time between two tries at the server that calls to
// a mount with No access cause, each a Worker request (ADR 0044).
var askInterval = time.Minute

// signInExpiredLimit is how long after its sign-in expired a mount that can't
// renew it goes on answering from its caches (ADR 0041).
var signInExpiredLimit = 24 * time.Hour

// mountSession keeps a mount's Session across its sign-ins, and the times the
// server turns it away (ADR 0044). When the server refuses to renew the
// sign-in, the Session closes and the mount stays up, Signed out. When the
// server refuses the mount for another reason, such as its user not being on
// the Volume's users list, the mount stays up with No access. A later look
// that finds another sign-in for the server in the credential store, or that
// has the server let a mount with No access in again, opens a new Session,
// and the mount goes on as after a reconnect. A look comes from a file system
// call (check), or from checkSignIn. A refused service key shuts the mount out
// for good, until it's unmounted.
type mountSession struct {
	server *url.URL
	log    *slog.Logger
	fsys   *volume.Volume
	caller *lazyCaller
	// tokens is the sign-in, or nil with a service key, whose mount ends
	// when it's refused.
	tokens *oauth.Source
	// open opens a Session, which tells opened of itself first, and ended of
	// its end.
	open func(context.Context, openOptions) (*session.Session, error)
	// setUp does what waits for the first Session: it unlocks the caches,
	// and applies the Device settings.
	setUp func(*session.Session) error
	// interval is signInCheckInterval, and askInterval the package's.
	interval, askInterval time.Duration

	// ctx ends the work in the background, which wg waits for. close ends it,
	// not the mount being told to stop, as files in use can hold up the
	// unmount for long after, and the mount follows its sign-in until then.
	ctx  context.Context
	stop context.CancelFunc
	wg   sync.WaitGroup

	mu sync.Mutex
	// closing is set once close has begun, which can be long after the mount
	// is told to stop. Nothing starts in the background from then on.
	closing bool
	// checked is when the credential store was last looked at, or the
	// sign-in ended.
	checked time.Time
	// asked is when a mount with No access last asked the server, or the
	// server first refused it.
	asked time.Time
	// signInOver is set once the sign-in is refused, until a look finds
	// another. What the server says of its Session no longer matters.
	signInOver bool
	// checking is closed once the look under way has ended, and is nil when
	// there's none.
	checking chan struct{}
	// past are the Sessions before the current one, whose counts still
	// matter, and can go up a little after they close.
	past []*session.Session

	// ready is set once setUp is done, and resumed once the mount has been
	// signed in. Only start, and then the look under way, uses them.
	ready, resumed bool
}

// openOptions are how a mount's Session is opened.
type openOptions struct {
	// kept, if set, is where the caches are to be caught up from, once
	// restore, if it's set, has loaded them.
	kept    *session.Cursor
	restore func(cacheKey []byte) error
	// resume, if set, is the Session to resume, if the server still has it.
	resume *session.Info
	// singleTry has a failure that may pass not tried again.
	singleTry bool
}

// start opens the mount's first Session. If the server refuses the sign-in,
// the mount comes up Signed out, and start returns nil. ctx is the mount's,
// and its end cuts start short, but not what comes after.
func (m *mountSession) start(ctx context.Context) error {
	m.ctx, m.stop = context.WithCancel(context.WithoutCancel(ctx))
	signOuts := m.fsys.SignOuts()
	s, err := m.open(ctx, openOptions{kept: m.fsys.KeptCursor(), restore: m.fsys.RestoreListings})
	if err != nil {
		if m.tokens != nil && m.fsys.SignedOut() {
			return nil
		}
		return fmt.Errorf("opening a session: %w", err)
	}
	_, err = m.use(ctx, s, signOuts)
	return err
}

// opened is for a Session's OnOpen. If the mount has been signed in before,
// it goes on with s from here, as after a reconnect. That's before s can
// connect again by itself: if it did first, its own Reconnected would come
// before this one, which would then take the Handles s kept for lost ones.
func (m *mountSession) opened(s *session.Session) {
	if m.resumed {
		m.adopt(s)
		// Unless it was resumed, it has none of the last one's Handles.
		m.fsys.Reconnected(s.Info().Resumed)
	}
}

// adopt has the mount's calls go to s.
func (m *mountSession) adopt(s *session.Session) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if old := m.caller.s.Load(); old != nil {
		m.past = append(m.past, old)
	}
	m.caller.s.Store(s)
}

// use makes s the mount's Session, unless opened has, and lets the file system's calls through
// if the mount hasn't been shut out since signOuts, which it reports.
// Otherwise it closes s. It closes s if it fails, too. The end of ctx cuts
// short its look for what a crash left.
func (m *mountSession) use(ctx context.Context, s *session.Session, signOuts uint64) (letIn bool, err error) {
	if !m.ready {
		if err := m.setUp(s); err != nil {
			_ = s.Close()
			return false, err
		}
		m.ready = true
	}
	if !m.resumed {
		m.adopt(s)
		// Before any file is opened. If the mount is shut out meanwhile,
		// it's done again at the next Session.
		if err := m.fsys.Recover(ctx); err != nil {
			m.log.Error("can't look for changes a crash left", logattr.Local("err", err))
		}
	}
	if !m.fsys.SignIn(signOuts) {
		_ = s.Close()
		return false, nil
	}
	m.resumed = true
	return true, nil
}

// refused is for the sign-in's OnRefused: the mount is Signed out from here
// on.
func (m *mountSession) refused(err error) {
	m.mu.Lock()
	m.checked, m.signInOver = time.Now(), true
	m.fsys.SignOut()
	m.mu.Unlock()
	m.log.Error("signed out: the mount stays, and refuses every call until you sign in again", slog.Any("err", signInAgain(m.server, err)))
	m.closeSession()
}

// keyRefused is for the service key's OnRefused: the mount refuses every call
// from here on, and never asks the server again. It's to be unmounted next,
// which files in use can hold up.
func (m *mountSession) keyRefused() {
	m.fsys.RefuseKey()
	m.closeSession()
}

// closeSession closes the Session, if there is one, once its credential is
// refused. It doesn't wait for that, as the call that found out is still using
// it.
func (m *mountSession) closeSession() {
	if s := m.caller.s.Load(); s != nil {
		m.mu.Lock()
		defer m.mu.Unlock()
		m.goLocked(func() { _ = s.Close() }) // or close does it
	}
}

// ended is for the Session's OnEnd: unless its sign-in or service key was
// refused, which their own callbacks handle, the mount has No access from
// here on.
func (m *mountSession) ended(err error) {
	if !errors.Is(err, oauth.ErrRefused) && !errors.Is(err, errServiceKeyRefused) {
		m.loseAccess(err)
	}
}

// loseAccess leaves the mount with No access, as the server refused it with
// err. It logs that only as the state begins.
func (m *mountSession) loseAccess(err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.signInOver || m.closing {
		return
	}
	m.asked = time.Now()
	if m.fsys.LoseAccess(err) {
		m.log.Error("no access: the server refused this mount, which stays, refuses every call, and asks the server again while it's used. The operator may need to put its user on the Volume's users list",
			slog.Any("err", err))
	}
}

// goLocked runs f in the background, and reports whether it does: not once
// close has begun. m.mu is held.
func (m *mountSession) goLocked(f func()) bool {
	if m.closing {
		return false
	}
	m.wg.Go(f)
	return true
}

// check is for a file system call while the mount is shut out: it looks
// whether it can go on, unless the last look was less than the interval ago.
// With wait set, it returns once that look, or one under way, has ended, or
// ctx has; otherwise at once.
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

// checkSignIn looks for a new sign-in now, if the mount is shut out, and
// reports whether it isn't any more. It's what the local channel's CheckSignIn
// is to call (ADR 0044).
func (m *mountSession) checkSignIn(ctx context.Context) bool {
	// A look under way may have read the store before the sign-in that this
	// is about was stored, so another follows it.
	for range 2 {
		if !m.fsys.ShutOut() {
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
	return !m.fsys.ShutOut()
}

// lookLocked starts a look at whether the mount can go on, unless one is under
// way, and returns what's closed at its end. m.mu is held.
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
		close(done) // unmounted
		return done
	}
	m.checking = done
	return done
}

// look opens a new Session if the credential store has another sign-in, or a
// mount with No access is due to ask the server again. If that fails, the
// mount stays shut out.
func (m *mountSession) look() {
	if !m.fsys.ShutOut() {
		return // since the caller looked
	}
	signOuts, noAccess := m.fsys.SignOuts(), m.fsys.NoAccess()
	found := m.findSignIn(noAccess)
	if !found && (!noAccess || !m.askDue()) {
		return
	}
	opts := openOptions{kept: m.fsys.KeptCursor(), restore: m.fsys.RestoreListings, singleTry: noAccess}
	if old := m.caller.s.Load(); old != nil {
		// The caches are where the last Session left them, once it's closed.
		_ = old.Close()
		opts.kept, opts.restore = old.Cursor(), nil
		if noAccess {
			// The server holds its Handles for its grace after the drop (ADR
			// 0040), which a new Session would find in its way.
			info := old.Info()
			opts.resume = &info
		}
	}
	s, err := m.open(m.ctx, opts)
	m.mu.Lock()
	m.asked = time.Now()
	m.mu.Unlock()
	opened, letIn := err == nil, false
	if opened {
		letIn, err = m.use(m.ctx, s, signOuts)
	}
	switch {
	case letIn && noAccess:
		m.log.Info("the server let the mount in again")
	case letIn:
		m.log.Info("signed in again")
	case err == nil || m.ctx.Err() != nil || m.fsys.SignOuts() != signOuts:
		// Unmounted, or shut out again meanwhile, which has been logged.
	case session.Permanent(err):
		// The sign-in or key itself is fine, but no use here, such as one of
		// a person the Volume isn't shared with.
		m.loseAccess(err)
	case noAccess && !opened:
		// Not a warning, as it would be one for each try.
		m.log.Debug("still no access: can't ask the server yet; will try again", slog.Any("err", err))
	case noAccess:
		m.log.Warn("still no access: can't use the new Session; will try again", slog.Any("err", err))
	default:
		m.log.Warn("still signed out: can't open a Session with the new sign-in yet; will try again", slog.Any("err", err))
	}
}

// findSignIn reports whether the credential store has another sign-in, which
// the mount then goes on with. A mount with No access still has one of its
// own that may do later, or a service key, for which there's no other.
func (m *mountSession) findSignIn(noAccess bool) bool {
	if m.tokens == nil {
		return false
	}
	if noAccess {
		found, err := m.tokens.TakeUpStored(m.ctx)
		if err != nil {
			m.log.Debug("still no access: can't look for a new sign-in", logattr.Local("err", err))
		}
		if found {
			// Not always a new one: another mount may have renewed it.
			m.log.Debug("trying the sign-in stored since")
		}
		return found
	}
	found, err := m.tokens.CheckStored(m.ctx)
	if err != nil {
		m.log.Warn("still signed out: can't look for a new sign-in", logattr.Local("err", err))
	}
	if found {
		m.mu.Lock()
		m.signInOver = false
		m.mu.Unlock()
		m.log.Info("found a new sign-in")
	}
	return found
}

// askDue reports whether it's long enough since the server was last asked.
func (m *mountSession) askDue() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return time.Since(m.asked) >= m.askInterval
}

// close ends the work in the background, and closes the Session. It returns
// it, or nil if there never was one.
func (m *mountSession) close() *session.Session {
	// Under mu, so nothing starts in the background once it's waited for.
	m.mu.Lock()
	m.closing = true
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
	var now session.Stats
	if s := m.caller.s.Load(); s != nil {
		now = s.Stats()
	}
	for _, s := range m.past {
		past := s.Stats()
		now.Reconnects += past.Reconnects
		now.Changes += past.Changes
		now.Renewals.OK += past.Renewals.OK
		now.Renewals.Refused += past.Renewals.Refused
		now.Renewals.Expired += past.Renewals.Expired
	}
	return now
}
