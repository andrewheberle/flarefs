package oauth

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"time"
)

// RefreshMargin is how long before its access token expires a [Source]
// renews it, so a request doesn't carry a token that expires on the way.
const RefreshMargin = 5 * time.Minute

// ErrRefused marks a sign-in the OAuth server won't renew, as after a
// revocation, or once the identity provider refuses the user: only signing
// in again helps.
var ErrRefused = errors.New("the server refused to renew the sign-in")

// ErrNotStored is what a [Store] returns, wrapped, when it holds no
// credential, as after `flarefs logout`.
var ErrNotStored = errors.New("no sign-in is stored")

// ErrChanged is what a [Store]'s Replace returns, wrapped, when it holds
// another credential than the one to replace.
var ErrChanged = errors.New("the stored sign-in has changed")

// Store keeps one stored credential, as [Credential.Encode] gives it.
type Store interface {
	// Get returns the credential, or an error wrapping [ErrNotStored].
	Get() (string, error)
	// Replace stores value if old is what's stored, and otherwise returns
	// an error wrapping [ErrChanged], or [ErrNotStored] if nothing is. It's
	// one step, which a login or logout by another process can't come
	// between.
	Replace(old, value string) error
}

// saveTries is how many times a renewal is stored over a credential that
// has changed only in its encoding, before giving up.
const saveTries = 3

// SourceOptions are a [Source]'s optional settings.
type SourceOptions struct {
	// Client makes the requests to the OAuth server; nil means one of its
	// own.
	Client *http.Client
	// MaxLength is the longest credential Store holds, in bytes; zero means
	// no limit.
	MaxLength int
	// OnRefused, if set, is called once, with an error wrapping
	// [ErrRefused], when the OAuth server refuses to renew the sign-in.
	OnRefused func(error)
	// Logger logs renewals; nil means they aren't.
	Logger *slog.Logger
}

// Source hands out a sign-in's access token, renewing it before it expires
// and after the server refuses it, and storing each renewed credential
// before its access token is used, as the refresh token it replaces is
// spent. Its methods are safe for concurrent use.
type Source struct {
	store Store
	opts  SourceOptions
	now   func() time.Time

	// sem holds the Source's state, one caller at a time, and is waited
	// on as a mutex that a caller can give up on when its context ends.
	sem  chan struct{}
	cred Credential
	// unsaved is set while cred holds tokens Store doesn't have yet, and
	// replaced is the refresh token they replace.
	unsaved  bool
	replaced string
	// stored is the value Store held when last read or written.
	stored string
	// refused is set once the OAuth server has refused to renew.
	refused error
}

// NewSource returns a Source for c, which store holds.
func NewSource(c Credential, store Store, opts SourceOptions) *Source {
	if opts.Logger == nil {
		opts.Logger = slog.New(slog.DiscardHandler)
	}
	return &Source{store: store, opts: opts, now: time.Now, cred: c, stored: c.Encode(), sem: make(chan struct{}, 1)}
}

// lock waits for the Source's state, or for ctx to end, as while another
// caller renews the sign-in.
func (s *Source) lock(ctx context.Context) error {
	select {
	case s.sem <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (s *Source) unlock() { <-s.sem }

// Token returns an access token, renewing it first if it expires within
// [RefreshMargin]. If renewing fails for a reason that may pass, such as
// the network, the old token is returned while it lasts.
func (s *Source) Token(ctx context.Context) (string, error) {
	if err := s.lock(ctx); err != nil {
		return "", err
	}
	defer s.unlock()
	if s.refused != nil {
		return "", s.refused
	}
	if s.unsaved {
		if err := s.save(); err != nil {
			return "", err
		}
	}
	if s.now().Add(RefreshMargin).Before(s.cred.Expiry) {
		return s.cred.AccessToken, nil
	}
	return s.renew(ctx, "")
}

// Refresh returns an access token other than refused, which the server
// turned away: one already renewed since, or else a new one.
func (s *Source) Refresh(ctx context.Context, refused string) (string, error) {
	if err := s.lock(ctx); err != nil {
		return "", err
	}
	defer s.unlock()
	if s.refused != nil {
		return "", s.refused
	}
	if s.unsaved {
		if err := s.save(); err != nil {
			return "", err
		}
	}
	if s.cred.AccessToken != refused {
		return s.cred.AccessToken, nil
	}
	return s.renew(ctx, refused)
}

// renew renews the credential, and returns its access token. It first takes
// up any credential another process stored since, such as another mount
// of the same server, which renewed it already. A refused renewal is tried
// once more, as two renewals of one Grant can race (ADR 0034).
func (s *Source) renew(ctx context.Context, refused string) (string, error) {
	if s.adopt() && s.cred.AccessToken != refused && s.now().Add(RefreshMargin).Before(s.cred.Expiry) {
		return s.cred.AccessToken, nil
	}
	var err error
	for try := 1; ; try++ {
		var next Credential
		next, err = Refresh(ctx, s.opts.Client, s.cred)
		if err == nil {
			s.replaced, s.cred, s.unsaved = s.cred.RefreshToken, next, true
			if err := s.save(); err != nil {
				return "", err
			}
			s.opts.Logger.Debug("renewed the sign-in", slog.Time("expires", s.cred.Expiry))
			return s.cred.AccessToken, nil
		}
		var oe *Error
		if !errors.As(err, &oe) || oe.Code == "temporarily_unavailable" {
			break
		}
		// Another process may have spent this refresh token, and stored the
		// one that replaced it.
		if s.adopt() || (oe.Code == "access_denied" && try == 1) {
			continue
		}
		return "", s.refuse(err)
	}
	if ctx.Err() == nil && s.cred.AccessToken != refused && s.now().Before(s.cred.Expiry) {
		s.opts.Logger.Warn("can't renew the sign-in yet: using the token until it expires",
			slog.Time("expires", s.cred.Expiry), slog.Any("err", err))
		return s.cred.AccessToken, nil
	}
	return "", err
}

// adopt takes up the stored credential if another process has renewed it
// or signed in again, through any client, and reports whether it did.
func (s *Source) adopt() bool {
	raw, err := s.store.Get()
	if err != nil {
		return false
	}
	c, err := Decode(raw)
	if err != nil || c.RefreshToken == s.cred.RefreshToken {
		return false
	}
	s.cred, s.unsaved, s.stored = c, false, raw
	return true
}

// refuse marks the sign-in as ended, for err.
func (s *Source) refuse(err error) error {
	s.refused = fmt.Errorf("%w: %w", ErrRefused, err)
	if s.opts.OnRefused != nil {
		s.opts.OnRefused(s.refused)
	}
	return s.refused
}

// save stores the renewed credential in place of the one it renewed,
// unless the store has moved on since: `flarefs logout` removed the
// sign-in, which ends it, or `flarefs login` stored another, which is
// taken up instead.
func (s *Source) save() error {
	v := s.cred.Encode()
	if s.opts.MaxLength > 0 && len(v) > s.opts.MaxLength {
		return fmt.Errorf("the renewed sign-in is %d bytes, more than the %d that can be stored", len(v), s.opts.MaxLength)
	}
	for range saveTries {
		err := s.store.Replace(s.stored, v)
		switch {
		case err == nil:
			s.stored, s.unsaved = v, false
			return nil
		case errors.Is(err, ErrNotStored):
			return s.refuse(errors.New("the sign-in was removed, as by flarefs logout"))
		case !errors.Is(err, ErrChanged):
			return fmt.Errorf("storing the renewed sign-in: %w", err)
		}
		raw, err := s.store.Get()
		switch {
		case errors.Is(err, ErrNotStored):
			return s.refuse(errors.New("the sign-in was removed, as by flarefs logout"))
		case err != nil:
			return fmt.Errorf("storing the renewed sign-in: %w", err)
		}
		c, err := Decode(raw)
		switch {
		case errors.Is(err, ErrNotOAuth):
			return s.refuse(errors.New("the sign-in was replaced by a shared token, as an earlier version's flarefs login --token stored"))
		case err == nil && c.RefreshToken != s.replaced && c.RefreshToken != s.cred.RefreshToken:
			s.opts.Logger.Debug("taking up the sign-in stored since this one was renewed")
			s.cred, s.unsaved, s.stored = c, false, raw
			return nil
		}
		// The credential this one renewed, or this one, written another
		// way, or a damaged one: replace it.
		s.stored = raw
	}
	return errors.New("storing the renewed sign-in: the stored sign-in keeps changing")
}
