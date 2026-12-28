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
	"testing/synctest"
	"time"

	"github.com/andrewheberle/flarefs/client/internal/credential"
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
	return run(m.t.Context(), []string{"mount", m.f.URL, "home", "/mnt", "--cache-dir", filepath.Join(m.dir, "cache")}, m.env)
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

// losesAccess waits for the mount to have No access.
func losesAccess(ctx context.Context, t *testing.T, v *volume.Volume) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(time.Millisecond) {
		_, err := v.ReadDir(ctx, vfs.RootID)
		if errors.Is(err, vfs.ErrNoAccess) {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("a call 10 s after the server refused the mount = %v, want vfs.ErrNoAccess", err)
		}
	}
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
