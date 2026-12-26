package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/andrewheberle/flarefs/client/internal/credential"
	"github.com/andrewheberle/flarefs/client/internal/oauth"
	"github.com/andrewheberle/flarefs/client/internal/oauth/oauthtest"
	"github.com/andrewheberle/flarefs/client/internal/session"
	"github.com/andrewheberle/flarefs/client/internal/vfs"
	"github.com/andrewheberle/flarefs/client/internal/volume"
)

// sharedStore is a memStore that a mount and commands use at once.
type sharedStore struct {
	mu   sync.Mutex
	m    memStore
	gets int
}

func (s *sharedStore) Get(server string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.gets++
	return s.m.Get(server)
}

func (s *sharedStore) Set(server, v string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.m.Set(server, v)
}

func (s *sharedStore) Replace(server, old, v string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.m.Replace(server, old, v)
}

func (s *sharedStore) Renew(ctx context.Context, server string, renew func(string) (string, error)) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.m.Renew(ctx, server, renew)
}

func (s *sharedStore) Delete(server string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.m.Delete(server)
}

func (s *sharedStore) reads() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.gets
}

// signedInMount is a mount with a stored sign-in at the stand-in server,
// whose Sessions are helloDialer's.
type signedInMount struct {
	t      *testing.T
	f      *oauthtest.Server
	store  *sharedStore
	d      *helloDialer
	dir    string
	env    environment
	stderr *syncBuffer
	// rejects, while set, makes the server turn away every connection.
	rejects atomic.Bool
	dials   atomic.Int32
}

// newSignedInMount returns one whose access token expires in expiry.
func newSignedInMount(t *testing.T, expiry time.Duration) *signedInMount {
	t.Helper()
	interval := signInCheckInterval
	signInCheckInterval = time.Millisecond
	t.Cleanup(func() { signInCheckInterval = interval })
	m := &signedInMount{t: t, f: oauthtest.NewServer(t), store: &sharedStore{m: memStore{}}, d: &helloDialer{}, dir: t.TempDir(), stderr: &syncBuffer{}}
	storedSignIn(m.f, m.store.m, m.f.URL, time.Now().Add(expiry))
	m.env = signInEnv(t, m.dir, m.store.m, &bytes.Buffer{}, m.stderr)
	m.env.credentials = func(string) credentialStore { return m.store }
	m.env.getenv = func(string) string { return "" }
	m.env.newDialer = func(cfg mountConfig) session.Dialer {
		return dialerFunc(func(ctx context.Context) (session.Transport, error) {
			m.dials.Add(1)
			if m.rejects.Load() {
				return nil, fmt.Errorf("%w: 404 Not Found", session.ErrRejected)
			}
			return tokenDialer{tokens: sessionTokens{cfg.tokens}, d: m.d}.Dial(ctx)
		})
	}
	return m
}

type dialerFunc func(context.Context) (session.Transport, error)

func (f dialerFunc) Dial(ctx context.Context) (session.Transport, error) { return f(ctx) }

// command runs another flarefs command, as in a terminal beside the mount.
func (m *signedInMount) command(args ...string) {
	m.t.Helper()
	env := m.env
	env.stderr = io.Discard
	if err := run(m.t.Context(), args, env); err != nil {
		m.t.Errorf("%s: %v", args[0], err)
	}
}

// mount runs flarefs mount, whose file system serve uses, and returns its
// error.
func (m *signedInMount) mount(serve func(ctx context.Context, cfg mountConfig, v *volume.Volume)) error {
	m.t.Helper()
	m.env.serve = func(ctx context.Context, cfg mountConfig, v *volume.Volume, _ *slog.Logger, _ opObserver) error {
		serve(ctx, cfg, v)
		if ctx.Err() != nil {
			m.t.Errorf("the mount was stopped: %v", context.Cause(ctx))
		}
		return nil
	}
	return run(m.t.Context(), []string{"mount", m.f.URL, "home", "/mnt", "--cache-dir", filepath.Join(m.dir, "cache")}, m.env)
}

// refused reports whether a file system call is refused as Signed out.
func refused(ctx context.Context, v *volume.Volume) bool {
	_, err := v.ReadDir(ctx, vfs.RootID)
	return errors.Is(err, vfs.ErrSignedOut)
}

// resumes waits for the file system calls to get through again.
func resumes(ctx context.Context, t *testing.T, v *volume.Volume) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); refused(ctx, v); time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("still Signed out 10 s after a new sign-in")
		}
	}
}

// TestMountSignedOut checks that a mount whose sign-in ends stays up, Signed
// out, and goes on after another (ADR 0044).
func TestMountSignedOut(t *testing.T) {
	const access = "access-stored-0123456789abcdef0123456789"
	tests := []struct {
		name string
		// expiry is when the stored access token expires: past, so the
		// Session's first dial renews it, or an hour away.
		expiry time.Duration
		// ends ends the sign-in while mounted.
		ends func(ctx context.Context, m *signedInMount, cfg mountConfig)
	}{
		{name: "refused at the start", expiry: -time.Minute},
		{
			name: "refused while mounted", expiry: time.Hour,
			ends: func(ctx context.Context, m *signedInMount, cfg mountConfig) {
				m.f.FailRefreshes("invalid_grant")
				// A chunk request refused with a 401.
				if _, err := cfg.tokens.Refresh(ctx, access); !errors.Is(err, oauth.ErrRefused) {
					m.t.Errorf("Refresh = %v, want ErrRefused", err)
				}
			},
		},
		{
			name: "signed out with flarefs logout", expiry: time.Hour,
			ends: func(ctx context.Context, m *signedInMount, cfg mountConfig) {
				m.command("logout", m.f.URL)
				if _, err := cfg.tokens.Refresh(ctx, access); !errors.Is(err, oauth.ErrRefused) {
					m.t.Errorf("Refresh = %v, want ErrRefused", err)
				}
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := newSignedInMount(t, tt.expiry)
			if tt.ends == nil {
				m.f.FailRefreshes("invalid_grant")
			}
			served := false
			err := m.mount(func(ctx context.Context, cfg mountConfig, v *volume.Volume) {
				served = true
				if tt.ends != nil {
					if refused(ctx, v) {
						t.Error("Signed out before the sign-in ended")
					}
					tt.ends(ctx, m, cfg)
				}
				if !refused(ctx, v) {
					t.Error("a call wasn't refused once the sign-in had ended")
				}
				if _, err := v.GetInfo(ctx, vfs.RootID); err != nil {
					t.Errorf("the root's attributes = %v, want them answered", err)
				}
				if log := m.stderr.String(); strings.Count(log, `run \"flarefs login `+m.f.URL+`\"`) != 1 {
					t.Errorf("the log doesn't say once to run flarefs login:\n%s", log)
				}
				dials := m.dials.Load()
				for range 20 {
					time.Sleep(time.Millisecond)
					_ = refused(ctx, v)
				}
				if n := m.dials.Load() - dials; n != 0 {
					t.Errorf("dialled %d times while Signed out, want none", n)
				}

				m.command("login", m.f.URL)
				resumes(ctx, t, v)
				// The Device settings, and the key to the caches, come with
				// the first Session.
				if got := strings.Contains(m.stderr.String(), "applied the Device settings"); got != (tt.ends == nil) {
					t.Errorf("applied the Device settings after the sign-in: %t", got)
				}
				// It can end again.
				m.f.FailRefreshes("invalid_grant")
				token, err := cfg.tokens.Token(ctx)
				if err != nil {
					t.Fatal(err)
				}
				_, _ = cfg.tokens.Refresh(ctx, token)
				if !refused(ctx, v) {
					t.Error("a call wasn't refused once the second sign-in had ended")
				}
				m.command("login", m.f.URL)
				resumes(ctx, t, v)
			})
			if err != nil || !served {
				t.Errorf("mount = %v, served %t; want it served, and no error", err, served)
			}
		})
	}
}

// TestMountWithNoSignIn checks that a mount with no sign-in stored exits at
// once, rather than coming up Signed out.
func TestMountWithNoSignIn(t *testing.T) {
	m := newSignedInMount(t, time.Hour)
	u, err := url.Parse(m.f.URL)
	if err != nil {
		t.Fatal(err)
	}
	if err := m.store.Delete(credential.Key(u)); err != nil {
		t.Fatal(err)
	}
	err = m.mount(func(context.Context, mountConfig, *volume.Volume) { t.Error("mounted") })
	if err == nil || !strings.Contains(err.Error(), "run \"flarefs login "+m.f.URL+"\"") {
		t.Errorf("mount = %v, want it to say to run flarefs login", err)
	}
}

// TestMountSignedInAsSomeoneRefused checks that a mount stays Signed out if
// the server turns the new sign-in away for good, and tries again only once
// another is stored.
func TestMountSignedInAsSomeoneRefused(t *testing.T) {
	m := newSignedInMount(t, -time.Minute)
	m.f.FailRefreshes("invalid_grant")
	if err := m.mount(func(ctx context.Context, _ mountConfig, v *volume.Volume) {
		m.rejects.Store(true)
		dials := m.dials.Load()
		m.command("login", m.f.URL)
		for range 20 {
			time.Sleep(2 * time.Millisecond)
			if !refused(ctx, v) {
				t.Error("signed in with a sign-in the server refused")
			}
		}
		if n := m.dials.Load() - dials; n != 1 {
			t.Errorf("dialled %d times for the sign-in, want once", n)
		}
		m.rejects.Store(false)
		m.command("login", m.f.URL)
		resumes(ctx, t, v)
	}); err != nil {
		t.Errorf("mount = %v", err)
	}
}

// TestMountRefusedForAnotherReason checks that a mount whose sign-in is good
// but which the server turns away, as from a Volume it isn't shared with,
// still exits.
func TestMountRefusedForAnotherReason(t *testing.T) {
	m := newSignedInMount(t, time.Hour)
	m.rejects.Store(true)
	err := m.mount(func(context.Context, mountConfig, *volume.Volume) { t.Error("mounted") })
	if !errors.Is(err, session.ErrRejected) {
		t.Errorf("mount = %v, want session.ErrRejected", err)
	}
}

// TestMountNeverSignedInKeepsListings checks that a mount that was Signed out
// throughout leaves the listings the one before it kept.
func TestMountNeverSignedInKeepsListings(t *testing.T) {
	m := newSignedInMount(t, time.Hour)
	seq := uint64(5)
	m.d.seq = &seq
	m.d.incarnation.Store("one")
	nothing := func(context.Context, mountConfig, *volume.Volume) {}
	if err := m.mount(nothing); err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse(m.f.URL)
	good, err := m.store.Get(credential.Key(u))
	if err != nil {
		t.Fatal(err)
	}
	storedSignIn(m.f, m.store.m, m.f.URL, time.Now().Add(-time.Minute))
	m.f.FailRefreshes("invalid_grant")
	if err := m.mount(nothing); err != nil {
		t.Fatal(err)
	}
	if err := m.store.Set(credential.Key(u), good); err != nil {
		t.Fatal(err)
	}
	if err := m.mount(nothing); err != nil {
		t.Fatal(err)
	}
	if got, want := m.d.since.Load(), "5 one"; got != want {
		t.Errorf("the mount after asked to catch up from %v, want %s", got, want)
	}
}

// TestSignInChecks checks how often the credential store is read: for calls
// at most once in the interval, and for checkSignIn every time.
func TestSignInChecks(t *testing.T) {
	m := newSignedInMount(t, -time.Minute)
	signInCheckInterval = time.Hour
	m.f.FailRefreshes("invalid_grant")
	if err := m.mount(func(ctx context.Context, cfg mountConfig, v *volume.Volume) {
		// The mount's own would need the time to pass.
		sessions := &mountSession{server: cfg.server, log: slog.New(slog.DiscardHandler), fsys: v, caller: &lazyCaller{}, tokens: cfg.tokens, interval: time.Hour}
		sessions.ctx, sessions.stop = context.WithCancel(ctx)
		defer sessions.close()

		before := m.store.reads()
		for range 10 {
			if !refused(ctx, v) {
				t.Error("a call wasn't refused")
			}
		}
		if n := m.store.reads() - before; n != 0 {
			t.Errorf("read the store %d times within the interval from the sign-in's end, want none", n)
		}
		for range 10 {
			sessions.check(ctx, true)
		}
		if n := m.store.reads() - before; n != 1 {
			t.Errorf("read the store %d times for 10 calls, want once", n)
		}
		for range 3 {
			if sessions.checkSignIn(ctx) {
				t.Error("checkSignIn = true while Signed out")
			}
		}
		if n := m.store.reads() - before; n != 4 {
			t.Errorf("read the store %d times after 3 checkSignIns more, want 4", n)
		}
	}); err != nil {
		t.Errorf("mount = %v", err)
	}
}

// TestSessionStatsAddUp checks that the counts of the Sessions before the
// current one are added to its own, one counted after it was replaced
// included, so that a metric never goes back.
func TestSessionStatsAddUp(t *testing.T) {
	open := func() (s *session.Session, reconnects func(want uint64)) {
		var mu sync.Mutex
		var last session.Transport
		s, err := session.Open(t.Context(), session.Config{MinBackoff: time.Millisecond, Dialer: dialerFunc(func(ctx context.Context) (session.Transport, error) {
			tr, err := (&helloDialer{}).Dial(ctx)
			mu.Lock()
			defer mu.Unlock()
			last = tr
			return tr, err
		})})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = s.Close() })
		return s, func(want uint64) {
			t.Helper()
			mu.Lock()
			drop := last.(*helloTransport)
			mu.Unlock()
			drop.once.Do(func() { close(drop.closed) })
			for deadline := time.Now().Add(10 * time.Second); s.Stats().Reconnects != want; time.Sleep(time.Millisecond) {
				if time.Now().After(deadline) {
					t.Fatalf("%d reconnects, want %d", s.Stats().Reconnects, want)
				}
			}
		}
	}
	first, firstReconnects := open()
	firstReconnects(1)
	second, secondReconnects := open()
	secondReconnects(1)
	m := &mountSession{caller: &lazyCaller{}, past: []*session.Session{first}}
	m.caller.s.Store(second)
	if n := m.stats().Reconnects; n != 2 {
		t.Errorf("%d reconnects over both Sessions, want 2", n)
	}
	firstReconnects(2)
	if n := m.stats().Reconnects; n != 3 {
		t.Errorf("%d reconnects after a late one of the first Session, want 3", n)
	}
}
