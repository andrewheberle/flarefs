package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/andrewheberle/flarefs/client/internal/credential"
	"github.com/andrewheberle/flarefs/client/internal/data"
	flarefsv1 "github.com/andrewheberle/flarefs/client/internal/gen/flarefs/v1"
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

func (s *sharedStore) Remove(ctx context.Context, server string, revoke func(string)) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.m.Remove(ctx, server, revoke)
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
	// answer, if set, is what the server answers every connection with
	// instead of a Session, given where the mount's credential comes from.
	answer atomic.Pointer[func(context.Context, session.TokenSource) error]
	dials  atomic.Int32
	// last is the last connection.
	last atomic.Pointer[helloTransport]
}

// refuse has the server answer every connection with err, or a Session again
// if it's nil.
func (m *signedInMount) refuse(err error) {
	if err == nil {
		m.answer.Store(nil)
		return
	}
	answer := func(context.Context, session.TokenSource) error { return err }
	m.answer.Store(&answer)
}

// unauthorized has the server answer every connection with a 401, on which
// the real dialer renews the credential and tries once more.
func (m *signedInMount) unauthorized() {
	answer := func(ctx context.Context, tokens session.TokenSource) error {
		token, err := tokens.Token(ctx)
		if err == nil {
			_, err = tokens.Refresh(ctx, token)
		}
		if err != nil {
			return err
		}
		return fmt.Errorf("%w: the token was refused (401 Unauthorized)", session.ErrRejected)
	}
	m.answer.Store(&answer)
}

// drop drops the mount's connection.
func (m *signedInMount) drop() { _ = m.last.Load().Close() }

// errNotListed is the server's refusal of someone who isn't on the Volume's
// users list.
var errNotListed = fmt.Errorf("%w: the server has no Volume \"home\" (404 Not Found)", session.ErrRejected)

// newSignedInMount returns one whose access token expires in expiry.
func newSignedInMount(t *testing.T, expiry time.Duration) *signedInMount {
	t.Helper()
	interval, ask := signInCheckInterval, askInterval
	signInCheckInterval, askInterval = time.Millisecond, time.Millisecond
	t.Cleanup(func() { signInCheckInterval, askInterval = interval, ask })
	m := &signedInMount{t: t, f: oauthtest.NewServer(t), store: &sharedStore{m: memStore{}}, d: &helloDialer{}, dir: t.TempDir(), stderr: &syncBuffer{}}
	storedSignIn(m.f, m.store.m, m.f.URL, time.Now().Add(expiry))
	m.env = signInEnv(t, m.dir, m.store.m, &bytes.Buffer{}, m.stderr)
	m.env.credentials = func(string) credentialStore { return m.store }
	m.env.getenv = func(string) string { return "" }
	m.env.newDialer = func(cfg mountConfig) session.Dialer {
		return dialerFunc(func(ctx context.Context) (session.Transport, error) {
			m.dials.Add(1)
			tokens := sessionTokenSource(cfg)
			if answer := m.answer.Load(); answer != nil {
				if err := (*answer)(ctx, tokens); err != nil {
					return nil, err
				}
			}
			tr, err := tokenDialer{tokens: tokens, d: m.d}.Dial(ctx)
			if err == nil {
				m.last.Store(tr.(*helloTransport))
			}
			return tr, err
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
	return m.runMount(m.t.Context())
}

// runMount runs flarefs mount with env as it is, and any more args.
func (m *signedInMount) runMount(ctx context.Context, args ...string) error {
	return run(ctx, append([]string{"mount", m.f.URL, "home", "/mnt", "--cache-dir", filepath.Join(m.dir, "cache")}, args...), m.env)
}

// withKey has the mount use a service account's key instead.
func (m *signedInMount) withKey() {
	m.env.getenv = func(name string) string {
		if name == serviceKeyEnv {
			return testKey
		}
		return ""
	}
}

// refused reports whether a file system call is refused as the mount is shut
// out.
func refused(ctx context.Context, v *volume.Volume) bool {
	_, err := v.ReadDir(ctx, vfs.RootID)
	return vfs.IsShutOut(err)
}

// becomes waits for the file system calls to fail with want, or to get
// through if it's nil.
func becomes(ctx context.Context, t *testing.T, v *volume.Volume, want error) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(time.Millisecond) {
		_, err := v.ReadDir(ctx, vfs.RootID)
		if errors.Is(err, want) {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("a call after 10 s = %v, want %v", err, want)
		}
	}
}

// losesAccess waits for the mount to have No access.
func losesAccess(ctx context.Context, t *testing.T, v *volume.Volume) {
	t.Helper()
	becomes(ctx, t, v, vfs.ErrNoAccess)
}

// resumes waits for the file system calls to get through again.
func resumes(ctx context.Context, t *testing.T, v *volume.Volume) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); refused(ctx, v); time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("still shut out after 10 s")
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

// onLoginRequest has fn called with each request for how to sign in, the first
// that logout makes once it has read the sign-in, before it's sent, until the
// test ends.
func onLoginRequest(t *testing.T, fn func(*http.Request)) {
	t.Helper()
	was := http.DefaultTransport
	http.DefaultTransport = roundTripper(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path == "/v1/login" {
			fn(r)
		}
		return was.RoundTrip(r)
	})
	t.Cleanup(func() { http.DefaultTransport = was })
}

// TestLogoutWhileMountRenews checks that a mount that renews the sign-in twice
// after logout has read it, and before logout revokes it, doesn't leave it
// live (#1047): the server would no longer know the token logout read, and
// would answer as if it had revoked it. The mount waits for logout instead,
// and is then Signed out. It uses the client's own store, whose lock the two
// take turns with.
func TestLogoutWhileMountRenews(t *testing.T) {
	const access = "access-stored-0123456789abcdef0123456789"
	m := newSignedInMount(t, time.Hour)
	u, err := url.Parse(m.f.URL)
	if err != nil {
		t.Fatal(err)
	}
	key := credential.Key(u)
	store := realStore(t, key)
	if err := store.Set(key, m.store.m[key]); err != nil {
		t.Fatal(err)
	}
	m.env.credentials = func(string) credentialStore { return store }

	// tokens is the mount's sign-in, and stored the refresh token in the
	// store when logout goes on to revoke the one it read.
	var tokens *oauth.Source
	var stored string
	renewed := make(chan error, 1)
	onLoginRequest(t, func(*http.Request) {
		go func() {
			token, err := tokens.Refresh(t.Context(), access)
			if err == nil {
				_, err = tokens.Refresh(t.Context(), token)
			}
			renewed <- err
		}()
		// Long enough for both renewals, if nothing holds them up.
		select {
		case err := <-renewed:
			renewed <- err
		case <-time.After(300 * time.Millisecond):
		}
		raw, err := store.Get(key)
		if err != nil {
			t.Error(err)
			return
		}
		c, err := oauth.Decode(raw)
		if err != nil {
			t.Error(err)
		}
		stored = c.RefreshToken
	})

	err = m.mount(func(ctx context.Context, cfg mountConfig, v *volume.Volume) {
		tokens = cfg.tokens
		m.command("logout", m.f.URL)
		if err := <-renewed; !errors.Is(err, oauth.ErrRefused) {
			t.Errorf("the mount's renewals = %v, want ErrRefused, as logout had removed the sign-in", err)
		}
		if stored == "" || m.f.Device(stored) != "" {
			t.Errorf("the sign-in stored, %q, is live after logout, which revoked %q", stored, m.f.Revoked())
		}
		if _, err := store.Get(key); !errors.Is(err, credential.ErrNotFound) {
			t.Errorf("Get after logout = %v, want ErrNotFound", err)
		}
		if !refused(ctx, v) || !v.SignedOut() {
			t.Error("the mount isn't Signed out after logout")
		}
	})
	if err != nil {
		t.Errorf("mount = %v", err)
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
	if err := m.store.Remove(t.Context(), credential.Key(u), func(string) {}); err != nil {
		t.Fatal(err)
	}
	err = m.mount(func(context.Context, mountConfig, *volume.Volume) { t.Error("mounted") })
	if err == nil || !strings.Contains(err.Error(), "run \"flarefs login "+m.f.URL+"\"") {
		t.Errorf("mount = %v, want it to say to run flarefs login", err)
	}
}

// TestMountSignedInAsSomeoneRefused checks that a Signed out mount whose new
// sign-in the server turns away has No access, and goes on once the server
// lets that person in, or another who's let in signs in instead.
func TestMountSignedInAsSomeoneRefused(t *testing.T) {
	for _, tt := range []struct {
		name string
		// ask is askInterval, long if the mount isn't to need it.
		ask  time.Duration
		then func(m *signedInMount, token string)
	}{
		{"let in later", time.Millisecond, func(m *signedInMount, _ string) { m.refuse(nil) }},
		{"another signs in", time.Hour, func(m *signedInMount, token string) {
			// The first person is still refused.
			answer := func(ctx context.Context, tokens session.TokenSource) error {
				if got, err := tokens.Token(ctx); err != nil || got == token {
					return errNotListed
				}
				return nil
			}
			m.answer.Store(&answer)
			m.command("login", m.f.URL)
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			m := newSignedInMount(t, -time.Minute)
			askInterval = tt.ask
			m.f.FailRefreshes("invalid_grant")
			if err := m.mount(func(ctx context.Context, cfg mountConfig, v *volume.Volume) {
				if !v.SignedOut() {
					t.Error("not Signed out at the start")
				}
				m.refuse(errNotListed)
				m.command("login", m.f.URL)
				losesAccess(ctx, t, v)
				token, err := cfg.tokens.Token(ctx)
				if err != nil {
					t.Fatal(err)
				}
				tt.then(m, token)
				resumes(ctx, t, v)
			}); err != nil {
				t.Errorf("mount = %v", err)
			}
		})
	}
}

// TestMountNoAccess checks that a running mount the server refuses for good
// stays up with No access, whatever the reason and whoever it's for, and goes
// on once it's let in, with no new sign-in.
func TestMountNoAccess(t *testing.T) {
	for _, tt := range []struct {
		name   string
		key    bool
		refuse func(m *signedInMount)
		reason string
	}{
		{"off the users list", false, func(m *signedInMount) { m.refuse(errNotListed) }, "404 Not Found"},
		{"a service account off the users list", true, func(m *signedInMount) { m.refuse(errNotListed) }, "404 Not Found"},
		{"forbidden", false, func(m *signedInMount) {
			m.refuse(fmt.Errorf("%w: access was refused (403 Forbidden)", session.ErrRejected))
		}, "403 Forbidden"},
		{"a renewed token refused", false, (*signedInMount).unauthorized, "401 Unauthorized"},
		{"a server too old for the protocol", false, func(m *signedInMount) {
			m.refuse(&session.RefusalError{Code: flarefsv1.Code_CODE_UNSUPPORTED_PROTOCOL})
		}, "CODE_UNSUPPORTED_PROTOCOL"},
		{"a server that gives no cache key", false, func(m *signedInMount) { m.refuse(session.ErrNoCacheKey) }, "needs upgrading"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			m := newSignedInMount(t, time.Hour)
			if tt.key {
				m.withKey()
			}
			if err := m.mount(func(ctx context.Context, _ mountConfig, v *volume.Volume) {
				if refused(ctx, v) {
					t.Error("shut out before the server refused it")
				}
				tt.refuse(m)
				m.drop()
				losesAccess(ctx, t, v)
				if _, err := v.GetInfo(ctx, vfs.RootID); err != nil {
					t.Errorf("the root's attributes = %v, want them answered", err)
				}
				tries := func(what string) {
					t.Helper()
					before := m.dials.Load()
					for deadline := time.Now().Add(10 * time.Second); m.dials.Load() < before+3; time.Sleep(time.Millisecond) {
						if _, err := v.ReadDir(ctx, vfs.RootID); !errors.Is(err, vfs.ErrNoAccess) {
							t.Fatalf("a call while %s = %v, want vfs.ErrNoAccess", what, err)
						}
						if time.Now().After(deadline) {
							t.Fatalf("the server wasn't asked again while %s", what)
						}
					}
				}
				tries("refused")
				m.refuse(errors.New("dial tcp: connect: network is unreachable"))
				tries("the network is down")
				m.refuse(nil)
				resumes(ctx, t, v)
				if got := m.d.resume.Load(); got != "s1" {
					t.Errorf("offered to resume Session %q, want s1, whose Handles the server may still hold", got)
				}
			}); err != nil {
				t.Errorf("mount = %v", err)
			}
			log := m.stderr.String()
			began, _, _ := strings.Cut(log[max(strings.Index(log, "no access: "), 0):], "\n")
			if n := strings.Count(log, "no access: "); n != 1 || !strings.Contains(began, tt.reason) || !strings.Contains(began, "users list") {
				t.Errorf("the log says %d times that access was lost, first %q; want once, with %q and the users list", n, began, tt.reason)
			}
			if n := strings.Count(log, "let the mount in again"); n != 1 {
				t.Errorf("the log says %d times that the mount was let in again, want once", n)
			}
			if strings.Contains(log, "flarefs login") {
				t.Errorf("the log says to sign in again:\n%s", log)
			}
		})
	}
}

// TestMountCredentialsEndWithNoAccess checks that a mount with No access whose
// sign-in ends is Signed out, and that one whose service key is refused ends.
func TestMountCredentialsEndWithNoAccess(t *testing.T) {
	t.Run("sign-in", func(t *testing.T) {
		m := newSignedInMount(t, time.Hour)
		if err := m.mount(func(ctx context.Context, _ mountConfig, v *volume.Volume) {
			m.refuse(errNotListed)
			m.drop()
			losesAccess(ctx, t, v)
			m.f.FailRefreshes("invalid_grant")
			m.unauthorized()
			for deadline := time.Now().Add(10 * time.Second); !v.SignedOut(); time.Sleep(time.Millisecond) {
				if !refused(ctx, v) {
					t.Fatal("let in with a sign-in that has ended")
				}
				if time.Now().After(deadline) {
					t.Fatal("not Signed out 10 s after the sign-in ended")
				}
			}
			// The server isn't asked for a sign-in that has ended.
			m.refuse(nil)
			dials := m.dials.Load()
			for range 20 {
				time.Sleep(time.Millisecond)
				if !refused(ctx, v) {
					t.Fatal("let in with no new sign-in")
				}
			}
			if n := m.dials.Load() - dials; n != 0 {
				t.Errorf("dialled %d times while Signed out, want none", n)
			}
			m.command("login", m.f.URL)
			resumes(ctx, t, v)
		}); err != nil {
			t.Errorf("mount = %v", err)
		}
		if log := m.stderr.String(); !strings.Contains(log, `run \"flarefs login `) {
			t.Errorf("the log doesn't say to sign in again:\n%s", log)
		}
	})
	t.Run("service key", func(t *testing.T) {
		m := newSignedInMount(t, time.Hour)
		m.withKey()
		m.env.serve = func(ctx context.Context, _ mountConfig, v *volume.Volume, _ *slog.Logger, _ opObserver) error {
			m.refuse(errNotListed)
			m.drop()
			losesAccess(ctx, t, v)
			m.unauthorized()
			for deadline := time.Now().Add(10 * time.Second); ctx.Err() == nil; time.Sleep(time.Millisecond) {
				_ = refused(ctx, v)
				if time.Now().After(deadline) {
					t.Fatal("still mounted 10 s after the service key was refused")
				}
			}
			return nil
		}
		err := run(t.Context(), []string{"mount", m.f.URL, "home", "/mnt", "--cache-dir", filepath.Join(m.dir, "cache")}, m.env)
		if exitStatus(err) != exitKeyRefused {
			t.Errorf("mount = %v, with status %d; want %d", err, exitStatus(err), exitKeyRefused)
		}
	})
}

// TestMountKeyRefused checks that a mount whose service key is refused while
// it's in use refuses every call from before it's told to unmount, for as long
// as that takes, with its Session closed and nothing asked of the server.
func TestMountKeyRefused(t *testing.T) {
	m := newSignedInMount(t, time.Hour)
	m.withKey()
	m.env.serve = func(ctx context.Context, _ mountConfig, v *volume.Volume, _ *slog.Logger, _ opObserver) error {
		if refused(ctx, v) {
			t.Error("shut out before the key was refused")
		}
		m.unauthorized()
		m.drop()
		select {
		case <-ctx.Done():
		case <-time.After(10 * time.Second):
			t.Fatal("not told to unmount 10 s after the key was refused")
		}
		// Files in use can hold up the unmount from here on, and the key
		// working again changes nothing.
		m.refuse(nil)
		dials := m.dials.Load()
		for range 20 {
			if _, err := v.ReadDir(t.Context(), vfs.RootID); !errors.Is(err, vfs.ErrKeyRefused) {
				t.Fatalf("a call once the key was refused = %v, want vfs.ErrKeyRefused", err)
			}
			time.Sleep(time.Millisecond)
		}
		if _, err := v.GetInfo(t.Context(), vfs.RootID); err != nil {
			t.Errorf("the root's attributes = %v, want them answered", err)
		}
		if n := m.dials.Load() - dials; n != 0 {
			t.Errorf("dialled %d times once the key was refused, want none", n)
		}
		return nil
	}
	err := run(t.Context(), []string{"mount", m.f.URL, "home", "/mnt", "--cache-dir", filepath.Join(m.dir, "cache")}, m.env)
	if exitStatus(err) != exitKeyRefused {
		t.Errorf("mount = %v, with status %d; want %d", err, exitStatus(err), exitKeyRefused)
	}
	log := m.stderr.String()
	if n := strings.Count(log, "the service key was refused"); n != 1 {
		t.Errorf("the log says %d times that the key was refused, want once:\n%s", n, log)
	}
	if strings.Contains(log, "flarefs login") || strings.Contains(log, "no access: ") {
		t.Errorf("the log says to sign in again, or that access was lost:\n%s", log)
	}
}

// TestMountKeyRefusedClosesSession checks that a Session still up as the
// service key is refused, as by a chunk request, is closed while files hold up
// the unmount, that no request is then sent with the key, and that the mount
// exits as it should, all even if it was stopped before.
func TestMountKeyRefusedClosesSession(t *testing.T) {
	for _, stopped := range []bool{false, true} {
		t.Run(fmt.Sprintf("stopped before %t", stopped), func(t *testing.T) {
			m := newSignedInMount(t, time.Hour)
			m.withKey()
			ctx, stop := context.WithCancel(t.Context())
			defer stop()
			m.env.serve = func(ctx context.Context, cfg mountConfig, _ *volume.Volume, _ *slog.Logger, _ opObserver) error {
				if stopped {
					stop()
					<-ctx.Done()
				}
				if _, err := cfg.keys.Refresh(t.Context(), testKey); !errors.Is(err, session.ErrRejected) {
					t.Errorf("Refresh = %v, want ErrRejected", err)
				}
				if _, err := cfg.keys.Token(t.Context()); !errors.Is(err, session.ErrRejected) || !errors.Is(err, errServiceKeyRefused) {
					t.Errorf("Token once the key was refused = %v, want ErrRejected and errServiceKeyRefused", err)
				}
				select {
				case <-m.last.Load().closed:
				case <-time.After(5 * time.Second):
					t.Error("the Session is still open 5 s after the key was refused")
				}
				return nil
			}
			err := run(ctx, []string{"mount", m.f.URL, "home", "/mnt", "--cache-dir", filepath.Join(m.dir, "cache")}, m.env)
			if exitStatus(err) != exitKeyRefused {
				t.Errorf("mount = %v, with status %d; want %d", err, exitStatus(err), exitKeyRefused)
			}
		})
	}
}

// TestStoppedMountFollowsSignIn checks that a mount that was told to stop,
// but which files in use still hold up, moves between its states as it does
// before a stop, whether it got into the one it's in before the stop or since.
func TestStoppedMountFollowsSignIn(t *testing.T) {
	type mounted struct {
		*signedInMount
		cfg mountConfig
		v   *volume.Volume
	}
	signOut := func(ctx context.Context, m mounted) {
		m.f.FailRefreshes("invalid_grant")
		token, err := m.cfg.tokens.Token(ctx)
		if err != nil {
			m.t.Fatal(err)
		}
		if _, err := m.cfg.tokens.Refresh(ctx, token); !errors.Is(err, oauth.ErrRefused) {
			m.t.Fatalf("Refresh = %v, want ErrRefused", err)
		}
		becomes(ctx, m.t, m.v, vfs.ErrSignedOut)
	}
	loseAccess := func(ctx context.Context, m mounted) {
		m.refuse(errNotListed)
		m.drop()
		losesAccess(ctx, m.t, m.v)
	}
	for _, tt := range []struct {
		name string
		key  bool
		// refused has the sign-in refused as the mount starts.
		refused bool
		// from takes the mount from being let in to the state it changes
		// from, if that's another, and to is what then changes it.
		from func(context.Context, mounted)
		to   func(context.Context, mounted)
		want error
	}{
		{name: "let in to Signed out", to: signOut, want: vfs.ErrSignedOut},
		{name: "let in to No access", to: loseAccess, want: vfs.ErrNoAccess},
		{
			name: "Signed out to let in", from: signOut,
			to: func(_ context.Context, m mounted) { m.command("login", m.f.URL) },
		},
		{
			name: "Signed out from the start to let in", refused: true,
			to: func(_ context.Context, m mounted) { m.command("login", m.f.URL) },
		},
		{
			name: "Signed out to No access", from: signOut,
			to: func(_ context.Context, m mounted) {
				m.refuse(errNotListed)
				m.command("login", m.f.URL)
			},
			want: vfs.ErrNoAccess,
		},
		{
			name: "No access to let in", from: loseAccess,
			to: func(_ context.Context, m mounted) { m.refuse(nil) },
		},
		{
			name: "No access to Signed out", from: loseAccess,
			to: func(_ context.Context, m mounted) {
				m.f.FailRefreshes("invalid_grant")
				m.unauthorized()
			},
			want: vfs.ErrSignedOut,
		},
		{
			name: "No access to a refused key", key: true, from: loseAccess,
			to:   func(_ context.Context, m mounted) { m.unauthorized() },
			want: vfs.ErrKeyRefused,
		},
	} {
		for _, stoppedFirst := range []bool{false, true} {
			if tt.from == nil && !stoppedFirst {
				continue
			}
			t.Run(fmt.Sprintf("%s, stopped first %t", tt.name, stoppedFirst), func(t *testing.T) {
				expiry := time.Hour
				if tt.refused {
					expiry = -time.Minute
				}
				m := newSignedInMount(t, expiry)
				m.d.file = "content"
				if tt.refused {
					m.f.FailRefreshes("invalid_grant")
				}
				if tt.key {
					m.withKey()
				}
				ctx, stop := context.WithCancel(t.Context())
				defer stop()
				m.env.serve = func(stopped context.Context, cfg mountConfig, v *volume.Volume, _ *slog.Logger, _ opObserver) error {
					// The calls of programs outlive the stop.
					ctx, now := t.Context(), mounted{m, cfg, v}
					if stoppedFirst {
						stop()
						<-stopped.Done()
					}
					if tt.from != nil {
						tt.from(ctx, now)
					}
					if !stoppedFirst {
						stop()
						<-stopped.Done()
					}
					tt.to(ctx, now)
					becomes(ctx, t, v, tt.want)
					return nil
				}
				err := m.runMount(ctx)
				if errors.Is(tt.want, vfs.ErrKeyRefused) {
					if exitStatus(err) != exitKeyRefused {
						t.Errorf("mount = %v, with status %d; want %d", err, exitStatus(err), exitKeyRefused)
					}
				} else if err != nil {
					t.Errorf("mount = %v", err)
				}
			})
		}
	}
}

// oneChunk is a chunkClient with the one chunk of a helloDialer's file.
type oneChunk struct {
	noFetcher
	chunk string
}

func (c oneChunk) Fetch(context.Context, [32]byte) ([]byte, error) { return []byte(c.chunk), nil }

// TestStoppedMountGoesToNoAccessAndBack checks that a mount told to stop, but
// held up by files in use, moves to No access and back as it does before a
// stop, for reads of files already open, new opens and listings alike.
func TestStoppedMountGoesToNoAccessAndBack(t *testing.T) {
	const content = "content"
	m := newSignedInMount(t, time.Hour)
	m.d.file = content
	m.env.newFetcher = func(mountConfig, func(bool), data.PassSource, *slog.Logger) chunkClient {
		return oneChunk{chunk: content}
	}
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	m.env.serve = func(stopped context.Context, _ mountConfig, v *volume.Volume, _ *slog.Logger, _ opObserver) error {
		ctx := t.Context()
		entries, err := v.ReadDir(ctx, vfs.RootID)
		if err != nil || len(entries) != 1 {
			t.Fatalf("ReadDir = %v, %v; want one file", entries, err)
		}
		id := entries[0].ID
		f, err := v.OpenRead(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = f.Close() }()
		read := func(f vfs.File) error {
			b := make([]byte, len(content))
			n, err := f.ReadAt(ctx, b, 0)
			if err != nil && !errors.Is(err, io.EOF) {
				return err
			}
			if got := string(b[:n]); got != content {
				t.Errorf("read %q, want %q", got, content)
			}
			return nil
		}
		reads := map[string]func() error{
			"a file already open": func() error { return read(f) },
			"a file opened since": func() error {
				f, err := v.OpenRead(ctx, id)
				if err != nil {
					return err
				}
				defer func() { _ = f.Close() }()
				return read(f)
			},
			"a listing": func() error { _, err := v.ReadDir(ctx, vfs.RootID); return err },
		}
		all := func(when string, want error) {
			t.Helper()
			for name, read := range reads {
				if err := read(); !errors.Is(err, want) {
					t.Errorf("%s %s = %v, want %v", name, when, err, want)
				}
			}
		}
		all("before the stop", nil)

		stop()
		<-stopped.Done()
		all("after the stop", nil)
		m.refuse(errNotListed)
		m.drop()
		for deadline := time.Now().Add(10 * time.Second); !strings.Contains(m.stderr.String(), "session ended"); time.Sleep(time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatal("the Session is still up 10 s after the server refused the mount")
			}
		}
		all("once access was lost", vfs.ErrNoAccess)
		m.refuse(nil)
		becomes(ctx, t, v, nil)
		all("once let in again", nil)
		return nil
	}
	if err := m.runMount(ctx); err != nil {
		t.Errorf("mount = %v", err)
	}
}

// TestMountSignInExpires checks what a mount's cached reads, opens and listings
// do once its sign-in or service key has expired (#943): with the connection
// up, they're refused if the server refuses the credential, and with the server
// away they go on until the limit, which a key doesn't have, and again once
// it's back.
func TestMountSignInExpires(t *testing.T) {
	const content = "content"
	for _, tt := range []struct {
		name      string
		key, away bool
		// want is what the calls fail with in the end.
		want error
	}{
		{name: "sign-in refused", want: vfs.ErrSignedOut},
		{name: "sign-in, with the server away", away: true, want: vfs.ErrSignInLapsed},
		{name: "key refused", key: true, want: vfs.ErrKeyRefused},
		{name: "key, with the server away", key: true, away: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			limit := signInExpiredLimit
			signInExpiredLimit = 5 * time.Second
			t.Cleanup(func() { signInExpiredLimit = limit })
			m := newSignedInMount(t, time.Hour)
			m.d.file, m.d.ttl = content, 500*time.Millisecond
			m.env.newFetcher = func(mountConfig, func(bool), data.PassSource, *slog.Logger) chunkClient {
				return oneChunk{chunk: content}
			}
			if tt.key {
				m.withKey()
			}
			m.env.serve = func(_ context.Context, _ mountConfig, v *volume.Volume, _ *slog.Logger, _ opObserver) error {
				ctx := t.Context()
				entries, err := v.ReadDir(ctx, vfs.RootID)
				if err != nil || len(entries) != 1 {
					t.Fatalf("listing = %v, %v; want the one file", entries, err)
				}
				id := entries[0].ID
				f, err := v.OpenRead(ctx, id)
				if err != nil {
					t.Fatal(err)
				}
				defer func() { _ = f.Close() }()
				read := func(f vfs.File) error {
					b := make([]byte, len(content))
					_, err := f.ReadAt(ctx, b, 0)
					if errors.Is(err, io.EOF) {
						err = nil
					}
					return err
				}
				all := func(when string, want error) {
					t.Helper()
					_, listing := v.ReadDir(ctx, vfs.RootID)
					g, open := v.OpenRead(ctx, id)
					if open == nil {
						_ = g.Close()
					}
					for name, err := range map[string]error{"a read": read(f), "a listing": listing, "an open": open} {
						if !errors.Is(err, want) {
							t.Errorf("%s %s = %v, want %v", name, when, err, want)
						}
					}
				}
				all("before the expiry", nil)
				if tt.away {
					m.refuse(errors.New("dial tcp: connect: network is unreachable"))
					m.drop()
				} else {
					m.f.FailRefreshes("invalid_grant")
				}
				time.Sleep(600 * time.Millisecond)
				if !tt.away {
					all("after the expiry", tt.want)
					return nil
				}
				all("after the expiry, with the server away", nil)
				if tt.want != nil {
					becomes(ctx, t, v, tt.want)
				} else {
					time.Sleep(5 * time.Second)
				}
				all("after the limit", tt.want)
				m.d.ttl = time.Hour
				m.refuse(nil)
				becomes(ctx, t, v, nil)
				all("once the server is back", nil)
				return nil
			}
			err := m.runMount(t.Context(), "--reconnect-timeout", "100ms")
			if refused := tt.key && !tt.away; refused != (exitStatus(err) == exitKeyRefused) || !refused && err != nil {
				t.Errorf("mount = %v, with status %d", err, exitStatus(err))
			}
		})
	}
}

// TestMountRenewedLate checks that a mount whose sign-in lapsed as the renewal
// was slow goes on once that's done, with no other call.
func TestMountRenewedLate(t *testing.T) {
	limit := signInExpiredLimit
	signInExpiredLimit = 100 * time.Millisecond
	t.Cleanup(func() { signInExpiredLimit = limit })
	m := newSignedInMount(t, time.Hour)
	m.d.file, m.d.ttl = "content", 200*time.Millisecond
	m.env.serve = func(_ context.Context, _ mountConfig, v *volume.Volume, _ *slog.Logger, _ opObserver) error {
		// The connection doesn't say what it was opened with, so the first call
		// sends that token in a Renew.
		if _, err := v.ReadDir(t.Context(), vfs.RootID); err != nil {
			t.Errorf("a listing at first = %v", err)
		}
		time.Sleep(400 * time.Millisecond)
		m.f.DelayRefreshes(time.Second)
		m.d.ttl = time.Hour
		if _, err := v.ReadDir(t.Context(), vfs.RootID); !errors.Is(err, vfs.ErrSignInLapsed) {
			t.Errorf("a listing during the renewal = %v, want vfs.ErrSignInLapsed", err)
		}
		for deadline := time.Now().Add(10 * time.Second); !strings.Contains(m.stderr.String(), "the mount goes on"); time.Sleep(time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatalf("the mount didn't go on within 10 s of the renewal (%d refreshes):\n%s", m.f.Refreshes(), m.stderr.String())
			}
		}
		if _, err := v.ReadDir(t.Context(), vfs.RootID); err != nil {
			t.Errorf("a listing once renewed = %v", err)
		}
		return nil
	}
	if err := m.runMount(t.Context(), "--reconnect-timeout", "100ms"); err != nil {
		t.Errorf("mount = %v", err)
	}
}

// TestStopWhileOpeningFirstSession checks that a stop ends a client that can't
// reach the server yet at once, rather than after the reconnect timeout.
func TestStopWhileOpeningFirstSession(t *testing.T) {
	m := newSignedInMount(t, time.Hour)
	m.refuse(errors.New("dial tcp: connect: network is unreachable"))
	m.env.serve = func(context.Context, mountConfig, *volume.Volume, *slog.Logger, opObserver) error {
		t.Error("mounted")
		return nil
	}
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	ended := make(chan error, 1)
	go func() {
		// Longer than the test waits.
		ended <- m.runMount(ctx, "--reconnect-timeout", "1m")
	}()
	for deadline := time.Now().Add(10 * time.Second); m.dials.Load() == 0; time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the server wasn't tried within 10 s")
		}
	}
	stop()
	select {
	case err := <-ended:
		if !errors.Is(err, context.Canceled) {
			t.Errorf("mount = %v, want context.Canceled", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("still trying the server 10 s after the stop")
	}
}

// TestCloseEndsLook checks that close ends a look at whether the mount can go
// on, which a stop doesn't, and waits for it, and that nothing starts after.
func TestCloseEndsLook(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		v := volume.NewVolume(&lazyCaller{}, volume.Options{})
		defer v.Close()
		sessions := &mountSession{log: slog.New(slog.DiscardHandler), fsys: v, caller: &lazyCaller{}}
		opens, over := 0, false
		var look context.Context
		sessions.open = func(ctx context.Context, _ openOptions) (*session.Session, error) {
			if opens++; opens == 1 {
				return nil, errNotListed
			}
			look = ctx
			<-ctx.Done()
			time.Sleep(time.Second)
			over = true
			return nil, ctx.Err()
		}
		ctx, stop := context.WithCancel(t.Context())
		if err := sessions.start(ctx); !errors.Is(err, session.ErrRejected) {
			t.Fatalf("start = %v, want session.ErrRejected", err)
		}
		stop()
		sessions.ended(errNotListed)
		if !v.NoAccess() {
			t.Error("the mount doesn't have No access once refused after the stop")
		}
		sessions.check(t.Context(), false)
		synctest.Wait()
		if look == nil || look.Err() != nil {
			t.Fatal("no look under way after the stop")
		}
		sessions.close()
		if !over {
			t.Error("close didn't wait for the look")
		}
		if sessions.checkSignIn(t.Context()) {
			t.Error("checkSignIn = true after close")
		}
		if opens != 2 {
			t.Errorf("opened %d Sessions, want none after close", opens)
		}
	})
}

// TestNoAccessPace checks that calls to a mount with No access have it ask the
// server at most once a minute, with one try each time, and that it doesn't
// ask while nothing calls.
func TestNoAccessPace(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var sessions *mountSession
		v := volume.NewVolume(&lazyCaller{}, volume.Options{CheckSignIn: func(ctx context.Context, wait bool) { sessions.check(ctx, wait) }})
		defer v.Close()
		asks := 0
		sessions = &mountSession{log: slog.New(slog.DiscardHandler), fsys: v, caller: &lazyCaller{}, interval: signInCheckInterval, askInterval: askInterval}
		sessions.open = func(_ context.Context, opts openOptions) (*session.Session, error) {
			if asks++; !opts.singleTry {
				t.Error("asked with more than a single try")
			}
			if asks%2 == 0 {
				return nil, errors.New("503 Service Unavailable")
			}
			return nil, errNotListed
		}
		sessions.ctx, sessions.stop = context.WithCancel(t.Context())
		defer sessions.close()
		sessions.ended(errNotListed)

		calls := func(d time.Duration) {
			for end := time.Now().Add(d); time.Now().Before(end); time.Sleep(100 * time.Millisecond) {
				if !refused(t.Context(), v) {
					t.Fatal("a call wasn't refused")
				}
				_, _ = v.GetInfo(t.Context(), vfs.RootID)
			}
		}
		calls(59 * time.Second)
		if asks != 0 {
			t.Errorf("asked %d times in the first 59 s, want none", asks)
		}
		calls(10 * time.Minute)
		// The store is looked at every 5 s, which each ask waits for.
		if asks < 9 || asks > 10 {
			t.Errorf("asked %d times in 10 minutes of calls, want once a minute", asks)
		}
		before := asks
		time.Sleep(24 * time.Hour)
		if asks != before {
			t.Errorf("asked %d times with no calls, want none", asks-before)
		}
	})
}

// TestMountRefusedForAnotherReason checks that a mount whose sign-in is good
// but which the server turns away, as from a Volume it isn't shared with,
// still exits.
func TestMountRefusedForAnotherReason(t *testing.T) {
	m := newSignedInMount(t, time.Hour)
	m.refuse(errNotListed)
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
