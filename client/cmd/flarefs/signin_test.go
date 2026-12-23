package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/andrewheberle/flarefs/client/internal/config"
	"github.com/andrewheberle/flarefs/client/internal/credential"
	"github.com/andrewheberle/flarefs/client/internal/device"
	"github.com/andrewheberle/flarefs/client/internal/oauth"
	"github.com/andrewheberle/flarefs/client/internal/oauth/oauthtest"
	"github.com/andrewheberle/flarefs/client/internal/session"
	"github.com/andrewheberle/flarefs/client/internal/volume"
)

// addressWriter collects what a sign-in prints, and sends the first address
// in it to address.
type addressWriter struct {
	mu      sync.Mutex
	buf     bytes.Buffer
	address chan string
	sent    bool
}

func newAddressWriter() *addressWriter { return &addressWriter{address: make(chan string, 1)} }

func (w *addressWriter) Write(b []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.buf.Write(b)
	if !w.sent {
		for _, line := range strings.Split(w.buf.String(), "\n") {
			if s := strings.TrimSpace(line); strings.HasPrefix(s, "http") {
				w.address <- s
				w.sent = true
				break
			}
		}
	}
	return len(b), nil
}

func (w *addressWriter) String() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.buf.String()
}

// signInEnv returns an environment for signing in to the stand-in, with its
// config, cache and state folders under dir.
func signInEnv(t *testing.T, dir string, store memStore, stdout *bytes.Buffer, stderr io.Writer) environment {
	t.Helper()
	var discard bytes.Buffer
	env := loginEnv(dir, store, "", stdout, &discard)
	env.stderr = stderr
	env.userCacheDir = func() (string, error) { return filepath.Join(dir, "cache"), nil }
	env.stateDir = func() (string, error) { return filepath.Join(dir, "state"), nil }
	env.openBrowser = oauthtest.Browser
	return env
}

func TestLoginSignsIn(t *testing.T) {
	tests := []struct {
		name    string
		args    []string
		browser func(context.Context, string) error
		// pastes is whether the address the browser ends on is pasted.
		pastes bool
	}{
		{name: "in the browser"},
		{name: "with --no-browser", args: []string{"--no-browser"}, pastes: true},
		{name: "with no browser to open", browser: func(context.Context, string) error { return errors.New("no display") }, pastes: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := oauthtest.NewServer(t)
			dir := t.TempDir()
			store := memStore{}
			var stdout bytes.Buffer
			stderr := newAddressWriter()
			env := signInEnv(t, dir, store, &stdout, stderr)
			if tt.browser != nil {
				env.openBrowser = tt.browser
			}
			args := append([]string{"login", f.URL}, tt.args...)
			if tt.pastes {
				r, w := io.Pipe()
				env.stdin = r
				go func() {
					defer func() { _ = w.Close() }()
					select {
					case address := <-stderr.address:
						landed, err := oauthtest.Landing(context.Background(), address)
						if err != nil {
							t.Error(err)
							return
						}
						_, _ = io.WriteString(w, landed+"\n")
					case <-time.After(10 * time.Second):
						t.Error("no address was printed")
					}
				}()
			}
			if err := run(t.Context(), args, env); err != nil {
				t.Fatalf("login: %v\n%s", err, stderr.String())
			}
			u, _ := url.Parse(f.URL)
			cred, err := oauth.Decode(store[credential.Key(u)])
			if err != nil {
				t.Fatalf("stored %v: %v", store, err)
			}
			if cred.AccessToken != f.Access()[0] || cred.TokenEndpoint != f.URL+"/token" {
				t.Errorf("stored %+v", cred)
			}
			id, err := device.ID(t.Context(), filepath.Join(dir, "state"), "")
			if err != nil {
				t.Fatal(err)
			}
			if f.Device(cred.RefreshToken) != id {
				t.Errorf("the sign-in is for Device %q, want %q", f.Device(cred.RefreshToken), id)
			}
			file, err := config.Load(filepath.Join(dir, "flarefs", configFileName))
			if err != nil || file.Server != f.URL {
				t.Errorf("the default server = %q, %v; want %q", file.Server, err, f.URL)
			}
			if !strings.Contains(stdout.String(), "Logged in to") {
				t.Errorf("stdout = %q", stdout.String())
			}
			// The address can be pasted either way; without a browser, the
			// instructions say what the browser ends on.
			if !strings.Contains(stderr.String(), "paste") || tt.pastes != strings.Contains(stderr.String(), "can't connect") {
				t.Errorf("gave the instructions for no browser: %v, want %v:\n%s", !tt.pastes, tt.pastes, stderr.String())
			}
		})
	}
}

func TestLoginRefused(t *testing.T) {
	f := oauthtest.NewServer(t)
	f.FailAuthorize("access_denied")
	store := memStore{}
	env := signInEnv(t, t.TempDir(), store, &bytes.Buffer{}, &bytes.Buffer{})
	err := run(t.Context(), []string{"login", f.URL}, env)
	if err == nil || !strings.Contains(err.Error(), "access_denied") {
		t.Errorf("login = %v, want access_denied", err)
	}
	if len(store) != 0 {
		t.Errorf("stored %v", store)
	}
}

// storedSignIn stores a sign-in at f for server's key, live at f unless
// it's been spent, expiring at expiry.
func storedSignIn(f *oauthtest.Server, store memStore, server string, expiry time.Time) oauth.Credential {
	u, _ := url.Parse(server)
	f.Grant("refresh-stored", strings.Repeat("a", 32))
	c := oauth.Credential{ClientID: oauthtest.ClientID, TokenEndpoint: f.URL + "/token", Resource: f.URL + "/v1",
		AccessToken: "access-stored-0123456789abcdef0123456789", RefreshToken: "refresh-stored", Expiry: expiry}
	store[credential.Key(u)] = c.Encode()
	return c
}

func TestLogoutRevokes(t *testing.T) {
	f := oauthtest.NewServer(t)
	store := memStore{}
	storedSignIn(f, store, f.URL, time.Now().Add(time.Hour))
	var stdout bytes.Buffer
	env := signInEnv(t, t.TempDir(), store, &stdout, &bytes.Buffer{})
	if err := run(t.Context(), []string{"logout", f.URL}, env); err != nil {
		t.Fatal(err)
	}
	if r := f.Revoked(); len(r) != 1 || r[0] != "refresh-stored" {
		t.Errorf("revoked %v, want the refresh token", r)
	}
	if len(store) != 0 || !strings.Contains(stdout.String(), "Logged out of") {
		t.Errorf("after logout, stored %v, said %q", store, stdout.String())
	}
}

func TestLogoutUnreachable(t *testing.T) {
	f := oauthtest.NewServer(t)
	store := memStore{}
	// A server that has gone: it's removed anyway, saying it wasn't
	// revoked.
	storedSignIn(f, store, "http://127.0.0.1:1", time.Now().Add(time.Hour))
	env := signInEnv(t, t.TempDir(), store, &bytes.Buffer{}, &bytes.Buffer{})
	err := run(t.Context(), []string{"logout", "http://127.0.0.1:1"}, env)
	if err == nil || !strings.Contains(err.Error(), "couldn't revoke") {
		t.Errorf("logout = %v, want it to say it couldn't revoke", err)
	}
	if len(store) != 0 {
		t.Errorf("stored %v, want nothing", store)
	}
}

// TestLogoutPlainHTTP checks that a sign-in an earlier version stored for an
// http server on another machine can be removed, and isn't sent to it.
func TestLogoutPlainHTTP(t *testing.T) {
	const server = "http://flarefs.example.com"
	f := oauthtest.NewServer(t)
	store := memStore{}
	storedSignIn(f, store, server, time.Now().Add(time.Hour))
	proxied := countRequests(t)
	env := signInEnv(t, t.TempDir(), store, &bytes.Buffer{}, &bytes.Buffer{})
	err := run(t.Context(), []string{"logout", server}, env)
	if err == nil || !strings.Contains(err.Error(), "couldn't revoke") || !strings.Contains(err.Error(), "unencrypted") {
		t.Errorf("logout = %v, want it to say it couldn't revoke over http", err)
	}
	if len(store) != 0 {
		t.Errorf("stored %v, want nothing", store)
	}
	if n := proxied.Load(); n != 0 || len(f.Revoked()) != 0 {
		t.Errorf("sent %d requests, and revoked %v, want none", n, f.Revoked())
	}
}

// countRequests counts the requests http.DefaultTransport makes until the
// test ends, and fails them.
func countRequests(t *testing.T) *atomic.Int32 {
	t.Helper()
	var n atomic.Int32
	was := http.DefaultTransport
	http.DefaultTransport = roundTripper(func(*http.Request) (*http.Response, error) {
		n.Add(1)
		return nil, errors.New("no requests in this test")
	})
	t.Cleanup(func() { http.DefaultTransport = was })
	return &n
}

type roundTripper func(*http.Request) (*http.Response, error)

func (f roundTripper) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestLogoutDamaged(t *testing.T) {
	const server = "https://flarefs.example.com"
	store := memStore{server: `{"type":"oauth"}`}
	env := signInEnv(t, t.TempDir(), store, &bytes.Buffer{}, &bytes.Buffer{})
	err := run(t.Context(), []string{"logout", server}, env)
	if err == nil || !strings.Contains(err.Error(), "couldn't revoke") || !strings.Contains(err.Error(), "damaged") {
		t.Errorf("logout = %v, want it to say it couldn't revoke the damaged sign-in", err)
	}
	if len(store) != 0 {
		t.Errorf("stored %v, want nothing", store)
	}
}

func TestMountReadsStoredSignIn(t *testing.T) {
	const server = "https://flarefs.example.com"
	f := oauthtest.NewServer(t)
	tests := []struct {
		name    string
		stored  func(memStore)
		wantErr string
	}{
		{name: "a sign-in", stored: func(m memStore) { storedSignIn(f, m, server, time.Now().Add(time.Hour)) }},
		{name: "a damaged sign-in", stored: func(m memStore) { m[server] = `{"type":"oauth"}` }, wantErr: "flarefs login"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			store := memStore{}
			tt.stored(store)
			env := signInEnv(t, t.TempDir(), store, &bytes.Buffer{}, &bytes.Buffer{})
			env.getenv = func(string) string { return "" }
			cfg, err := newMountConfig([]string{server, "home", "/mnt"}, defaultFlags(), env)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Errorf("err = %v, want it to say %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if cfg.signIn == nil || cfg.signIn.cred.RefreshToken != "refresh-stored" {
				t.Errorf("sign-in %+v; want the stored sign-in", cfg.signIn)
			}
		})
	}
}

// tokenDialer gets the token before each dial, as the WebSocket dialer
// does, then dials d.
type tokenDialer struct {
	tokens session.TokenSource
	d      *helloDialer
}

func (t tokenDialer) Dial(ctx context.Context) (session.Transport, error) {
	if _, err := t.tokens.Token(ctx); err != nil {
		return nil, err
	}
	return t.d.Dial(ctx)
}

func TestRunMountStopsWhenTheSignInIsRefused(t *testing.T) {
	tests := []struct {
		name string
		// expiry is when the stored access token expires: past, so the
		// Session's first dial renews it, or an hour away, so a 401 while
		// mounted does.
		expiry time.Duration
	}{
		{name: "at the first dial", expiry: -time.Minute},
		{name: "while mounted", expiry: time.Hour},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := oauthtest.NewServer(t)
			f.FailRefreshes("invalid_grant")
			store := memStore{}
			dir := t.TempDir()
			storedSignIn(f, store, f.URL, time.Now().Add(tt.expiry))
			env := signInEnv(t, dir, store, &bytes.Buffer{}, &bytes.Buffer{})
			env.getenv = func(string) string { return "" }
			env.newDialer = func(cfg mountConfig) session.Dialer {
				return tokenDialer{tokens: sessionTokens{cfg.tokens}, d: &helloDialer{}}
			}
			served := false
			env.serve = func(ctx context.Context, cfg mountConfig, _ *volume.Volume, _ *slog.Logger, _ opObserver) error {
				served = true
				// A chunk request refused with a 401.
				if _, err := cfg.tokens.Refresh(ctx, "access-stored-0123456789abcdef0123456789"); !errors.Is(err, oauth.ErrRefused) {
					t.Errorf("Refresh = %v, want ErrRefused", err)
				}
				select {
				case <-ctx.Done():
				case <-time.After(5 * time.Second):
					t.Error("the mount wasn't stopped")
				}
				return nil
			}
			err := run(t.Context(), []string{"mount", f.URL, "home", "/mnt", "--cache-dir", filepath.Join(dir, "cache")}, env)
			if !errors.Is(err, oauth.ErrRefused) || !strings.Contains(err.Error(), "run \"flarefs login "+f.URL+"\"") {
				t.Errorf("mount = %v, want it to say to run flarefs login", err)
			}
			if served != (tt.expiry > 0) {
				t.Errorf("served: %v", served)
			}
			if f.Refreshes() != 1 {
				t.Errorf("%d refreshes, want 1", f.Refreshes())
			}
		})
	}
}

func TestHistoryUsesStoredSignIn(t *testing.T) {
	tests := []struct {
		name    string
		refused bool
	}{
		{name: "signed in"},
		{name: "refused", refused: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := oauthtest.NewServer(t)
			expiry := time.Now().Add(time.Hour)
			if tt.refused {
				f.FailRefreshes("invalid_grant")
				expiry = time.Now().Add(-time.Minute)
			}
			store := memStore{}
			dir := t.TempDir()
			storedSignIn(f, store, f.URL, expiry)
			env := signInEnv(t, dir, store, &bytes.Buffer{}, &bytes.Buffer{})
			env.getenv = func(string) string { return "" }
			d := &helloDialer{}
			env.newDialer = func(cfg mountConfig) session.Dialer {
				if cfg.tokens == nil {
					t.Fatal("no token source for the stored sign-in")
				}
				return tokenDialer{tokens: sessionTokens{cfg.tokens}, d: d}
			}
			err := run(t.Context(), []string{"history", f.URL, "home", "Docs/report.docx"}, env)
			if tt.refused {
				if !errors.Is(err, oauth.ErrRefused) || !strings.Contains(err.Error(), "run \"flarefs login "+f.URL+"\"") {
					t.Errorf("history = %v, want it to say to run flarefs login", err)
				}
				return
			}
			// The fake server answers only the Hello, so the listing itself
			// fails; the Hello names the Device the sign-in is for.
			id, err := device.ID(t.Context(), filepath.Join(dir, "state"), "")
			if err != nil {
				t.Fatal(err)
			}
			if got, _ := d.device.Load().(string); got != id {
				t.Errorf("the Hello named Device %q, want %q", got, id)
			}
		})
	}
}
