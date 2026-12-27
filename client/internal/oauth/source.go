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

// Store keeps one stored credential, as [Credential.Encode] gives it.
type Store interface {
	// Get returns the credential, or an error wrapping [ErrNotStored].
	Get() (string, error)
	// Renew calls renew with the stored credential and stores what it
	// returns, holding a lock that every process renewing the sign-in
	// takes, and that a login or logout takes too, so renewals take turns
	// (#528). It returns an error wrapping [ErrNotStored], without calling
	// renew, if nothing is stored, and renew's error, storing nothing, if
	// it fails. Waiting for the lock ends with ctx. renew mustn't use the
	// Store.
	Renew(ctx context.Context, renew func(stored string) (string, error)) error
}

// SourceOptions are a [Source]'s optional settings.
type SourceOptions struct {
	// Client makes the requests to the OAuth server; nil means one of its
	// own.
	Client *http.Client
	// MaxLength is the longest credential Store holds, in bytes; zero means
	// no limit.
	MaxLength int
	// OnRefused, if set, is called with an error wrapping [ErrRefused] when
	// the OAuth server refuses to renew the sign-in: once, unless
	// [Source.CheckStored] takes up another, which can be refused too. It
	// must not use the Source, or wait for a call that does.
	OnRefused func(error)
	// Logger logs renewals; nil means they aren't.
	Logger *slog.Logger
}

// Source hands out a sign-in's access token, renewing it before it expires
// and after the server refuses it, and storing each renewed credential
// before its access token is used, as the refresh token it replaces is
// spent. It renews under the [Store]'s lock, so other processes using the
// sign-in, such as other mounts of the server, take turns: the OAuth server
// accepts a Grant's previous refresh token too, so two renewals with one
// token would both succeed, and the first's new token would be dead (#528).
// Its methods are safe for concurrent use.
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
	// refused is set once the OAuth server has refused to renew, until
	// CheckStored or TakeUpStored takes up another sign-in.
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
		if err := s.save(ctx); err != nil {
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
		if err := s.save(ctx); err != nil {
			return "", err
		}
	}
	if s.cred.AccessToken != refused {
		return s.cred.AccessToken, nil
	}
	return s.renew(ctx, refused)
}

// renew renews the credential under the Store's lock, and returns its
// access token. It first takes up any credential another process stored
// since, such as another mount of the same server that renewed it while
// this one waited for the lock, and uses that if its access token lasts.
// A refused renewal is tried once more, as the provider can refuse one for
// a reason that passes (ADR 0034).
func (s *Source) renew(ctx context.Context, refused string) (string, error) {
	var token string
	renewed := false
	err := s.store.Renew(ctx, func(stored string) (string, error) {
		if err := s.takeUp(stored); err != nil {
			return "", err
		}
		if s.cred.AccessToken != refused && s.now().Add(RefreshMargin).Before(s.cred.Expiry) {
			token = s.cred.AccessToken
			return stored, nil
		}
		next, err := s.refresh(ctx, refused)
		if err != nil {
			return "", err
		}
		if next.RefreshToken == s.cred.RefreshToken {
			// The server is unreachable, and the old token still lasts.
			token = next.AccessToken
			return stored, nil
		}
		s.replaced, s.cred, s.unsaved, renewed = s.cred.RefreshToken, next, true, true
		token = next.AccessToken
		v := next.Encode()
		if s.opts.MaxLength > 0 && len(v) > s.opts.MaxLength {
			return "", fmt.Errorf("the renewed sign-in is %d bytes, more than the %d that can be stored", len(v), s.opts.MaxLength)
		}
		return v, nil
	})
	switch {
	case errors.Is(err, ErrNotStored) && s.refused == nil:
		return "", s.refuse(errors.New("the sign-in was removed, as by flarefs logout"))
	case err != nil && renewed:
		// The renewed credential is kept, and stored at the next call.
		return "", fmt.Errorf("storing the renewed sign-in: %w", err)
	case err != nil:
		return "", err
	}
	if renewed {
		s.stored, s.unsaved = s.cred.Encode(), false
		s.opts.Logger.Debug("renewed the sign-in", slog.Time("expires", s.cred.Expiry))
	}
	return token, nil
}

// refresh renews the credential at the OAuth server. If the server can't
// be reached, or is unavailable, while the access token lasts, it returns
// the credential as it is, to use until it expires.
func (s *Source) refresh(ctx context.Context, refused string) (Credential, error) {
	var err error
	for try := 1; ; try++ {
		var next Credential
		next, err = Refresh(ctx, s.opts.Client, s.cred)
		if err == nil {
			return next, nil
		}
		var oe *Error
		if !errors.As(err, &oe) || oe.Code == "temporarily_unavailable" {
			break
		}
		if oe.Code == "access_denied" && try == 1 {
			continue
		}
		return Credential{}, s.refuse(err)
	}
	if ctx.Err() == nil && s.cred.AccessToken != refused && s.now().Before(s.cred.Expiry) {
		s.opts.Logger.Warn("can't renew the sign-in yet: using the token until it expires",
			slog.Time("expires", s.cred.Expiry), slog.Any("err", err))
		return s.cred, nil
	}
	return Credential{}, err
}

// takeUp takes up stored, the credential the Store holds, if it isn't the
// one this Source last read or wrote: another process renewed the sign-in,
// or `flarefs login` stored another, through any client. A damaged one is
// left to be replaced.
func (s *Source) takeUp(stored string) error {
	if stored == s.stored {
		return nil
	}
	c, err := Decode(stored)
	switch {
	case errors.Is(err, ErrNotOAuth):
		return s.refuse(errors.New("the sign-in was replaced by a shared token, as an earlier version's flarefs login --token stored"))
	case err != nil:
		return nil
	}
	if c.RefreshToken != s.cred.RefreshToken {
		s.cred, s.unsaved = c, false
	}
	s.stored = stored
	return nil
}

// CheckStored reports whether the Source has a sign-in to use. If the one
// it had was refused, it reads the Store, and goes on with the sign-in
// stored there if that's another: `flarefs login` stored it. Nothing but it
// and TakeUpStored takes a Source out of being refused. It makes no request.
func (s *Source) CheckStored(ctx context.Context) (bool, error) {
	if err := s.lock(ctx); err != nil {
		return false, err
	}
	defer s.unlock()
	if s.refused == nil {
		return true, nil
	}
	return s.takeUpAnother()
}

// TakeUpStored reads the Store, and goes on with the sign-in stored there if
// it's another than the Source's, which it reports, even if the Source's
// hasn't been refused: the server may let in the other. One that another
// process renewed since counts as another, as they can't be told apart. It
// makes no request.
func (s *Source) TakeUpStored(ctx context.Context) (bool, error) {
	if err := s.lock(ctx); err != nil {
		return false, err
	}
	defer s.unlock()
	return s.takeUpAnother()
}

// takeUpAnother is TakeUpStored with the Source's state held.
func (s *Source) takeUpAnother() (bool, error) {
	stored, err := s.store.Get()
	if errors.Is(err, ErrNotStored) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("reading the stored sign-in: %w", err)
	}
	c, err := Decode(stored)
	if err != nil || c.RefreshToken == s.cred.RefreshToken || c.RefreshToken == s.replaced {
		// A shared token, a damaged sign-in, or the one it has.
		return false, nil
	}
	s.cred, s.stored = c, stored
	s.unsaved, s.replaced, s.refused = false, "", nil
	return true, nil
}

// refuse marks the sign-in as ended, for err.
func (s *Source) refuse(err error) error {
	s.refused = fmt.Errorf("%w: %w", ErrRefused, err)
	if s.opts.OnRefused != nil {
		s.opts.OnRefused(s.refused)
	}
	return s.refused
}

// save stores a renewed credential that the Store couldn't, under the
// Store's lock, unless the Store has moved on since: `flarefs logout`
// removed the sign-in, which ends it, or another process stored another
// credential, which is taken up instead, as this one's refresh token may
// have been spent since.
func (s *Source) save(ctx context.Context) error {
	v := s.cred.Encode()
	if s.opts.MaxLength > 0 && len(v) > s.opts.MaxLength {
		return fmt.Errorf("the renewed sign-in is %d bytes, more than the %d that can be stored", len(v), s.opts.MaxLength)
	}
	tookUp := false
	err := s.store.Renew(ctx, func(stored string) (string, error) {
		if stored == s.stored {
			return v, nil
		}
		c, err := Decode(stored)
		switch {
		case errors.Is(err, ErrNotOAuth):
			return "", s.refuse(errors.New("the sign-in was replaced by a shared token, as an earlier version's flarefs login --token stored"))
		case err == nil && c.RefreshToken != s.replaced && c.RefreshToken != s.cred.RefreshToken:
			s.opts.Logger.Debug("taking up the sign-in stored since this one was renewed")
			s.cred, s.stored, tookUp = c, stored, true
			return stored, nil
		}
		// The credential this one renewed, or this one, written another
		// way, or a damaged one: replace it.
		return v, nil
	})
	switch {
	case errors.Is(err, ErrNotStored) && s.refused == nil:
		return s.refuse(errors.New("the sign-in was removed, as by flarefs logout"))
	case err != nil:
		return fmt.Errorf("storing the renewed sign-in: %w", err)
	}
	if !tookUp {
		s.stored = v
	}
	s.unsaved = false
	return nil
}
