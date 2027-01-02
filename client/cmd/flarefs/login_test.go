package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/andrewheberle/flarefs/client/internal/config"
	"github.com/andrewheberle/flarefs/client/internal/credential"
	"github.com/andrewheberle/flarefs/client/internal/oauth/oauthtest"
)

// memStore is a credential store in memory.
type memStore map[string]string

func (m memStore) Get(server string) (string, error) {
	token, ok := m[server]
	if !ok {
		return "", credential.ErrNotFound
	}
	return token, nil
}

func (m memStore) Set(server, token string) error {
	m[server] = token
	return nil
}

func (m memStore) Replace(server, old, token string) error {
	current, ok := m[server]
	switch {
	case !ok:
		return credential.ErrNotFound
	case current != old:
		return credential.ErrChanged
	}
	m[server] = token
	return nil
}

func (m memStore) Renew(_ context.Context, server string, renew func(string) (string, error)) error {
	current, ok := m[server]
	if !ok {
		return credential.ErrNotFound
	}
	next, err := renew(current)
	if err != nil {
		return err
	}
	m[server] = next
	return nil
}

func (m memStore) Remove(_ context.Context, server string, revoke func(string)) error {
	current, ok := m[server]
	if !ok {
		return credential.ErrNotFound
	}
	revoke(current)
	delete(m, server)
	return nil
}

// loginEnv returns an environment whose config folder is dir and whose
// credentials are store, with stdin holding input.
func loginEnv(dir string, store memStore, input string, stdout, stderr *bytes.Buffer) environment {
	env := fakeEnv(false, stderr)
	env.stdout = stdout
	env.userConfigDir = func() (string, error) { return dir, nil }
	env.credentials = func(got string) credentialStore {
		if got != filepath.Join(dir, "flarefs") {
			panic("credentials opened in " + got)
		}
		return store
	}
	env.stdin = strings.NewReader(input)
	return env
}

// TestLogin checks what login stores, and where, around the sign-in
// TestLoginSignsIn covers.
func TestLogin(t *testing.T) {
	const other = "https://other.example.com"
	tests := []struct {
		name   string
		args   []string
		stored memStore
		config string // "" for no config file
		// server is the server to sign in to, "" for the stand-in's.
		server  string
		wantErr string
		// wantStored is how many servers have something stored afterwards.
		wantStored int
		// wantDefault is the default server afterwards: "" for the
		// stand-in's, "-" for no config file.
		wantDefault string
	}{
		{
			name:       "replaces what's stored for the server, and leaves the others",
			stored:     memStore{other: oldToken},
			wantStored: 2,
		},
		{
			name:        "--no-default leaves the default",
			args:        []string{"--no-default"},
			config:      `{"server": "` + other + `"}`,
			wantStored:  1,
			wantDefault: other,
		},
		{
			name:        "a config file it can't read",
			config:      `{"servers": "x"}`,
			wantErr:     `unknown key "servers"`,
			wantDefault: "-",
		},
		{
			name:        "a server URL that isn't one",
			server:      "flarefs.example.com",
			wantErr:     "must start with https://",
			wantDefault: "-",
		},
		{
			name:        "the shared token, which is no longer taken (#338)",
			args:        []string{"--token"},
			wantErr:     "unknown flag: --token",
			wantDefault: "-",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := oauthtest.NewServer(t)
			dir := t.TempDir()
			path := filepath.Join(dir, "flarefs", configFileName)
			if tt.config != "" {
				if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(tt.config), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			store := memStore{}
			for k, v := range tt.stored {
				store[k] = v
			}
			server := tt.server
			if server == "" {
				server = f.URL
			}
			var stdout bytes.Buffer
			env := signInEnv(t, dir, store, &stdout, &bytes.Buffer{})
			err := run(t.Context(), append([]string{"login", server}, tt.args...), env)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("err = %v, want one containing %q", err, tt.wantErr)
				}
			} else if err != nil {
				t.Fatal(err)
			}
			if len(store) != tt.wantStored {
				t.Errorf("stored %v, want %d", store, tt.wantStored)
			}
			for k, v := range tt.stored {
				if store[k] != v {
					t.Errorf("stored %v, want %s left as it was", store, k)
				}
			}
			switch tt.wantDefault {
			case "-":
				if _, err := os.Stat(path); tt.config == "" && !errors.Is(err, os.ErrNotExist) {
					t.Errorf("made a config file: %v", err)
				}
			default:
				want := tt.wantDefault
				if want == "" {
					want = f.URL
				}
				file, err := config.Load(path)
				if err != nil {
					t.Fatal(err)
				}
				if file.Server != want {
					t.Errorf("the default server = %q, want %q", file.Server, want)
				}
			}
		})
	}
}

// TestLoginCancelled checks that login returns once its context is
// cancelled, as by Ctrl-C, while it waits for an address to be pasted.
func TestLoginCancelled(t *testing.T) {
	f := oauthtest.NewServer(t)
	store := memStore{}
	env := signInEnv(t, t.TempDir(), store, &bytes.Buffer{}, &bytes.Buffer{})
	r, w := io.Pipe()
	defer func() { _ = w.Close() }()
	env.stdin = r
	ctx, cancel := context.WithCancel(t.Context())
	time.AfterFunc(50*time.Millisecond, cancel)
	done := make(chan error, 1)
	go func() { done <- run(ctx, []string{"login", f.URL, "--no-browser"}, env) }()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Errorf("err = %v, want context.Canceled", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("login didn't return after its context was cancelled")
	}
	if len(store) != 0 {
		t.Errorf("stored %v, want nothing", store)
	}
}

// oldToken is a shared token an earlier version's `flarefs login --token`
// stored, which the server no longer takes (#338).
const oldToken = "old-token-0123456789abcdef0123456789"

func TestLogout(t *testing.T) {
	const server = "https://flarefs.example.com"
	// A shared token an earlier version stored is removed as a sign-in is.
	store := memStore{server: oldToken, "https://other.example.com": oldToken}
	var stdout bytes.Buffer
	env := loginEnv(t.TempDir(), store, "", &stdout, &bytes.Buffer{})
	if err := run(t.Context(), []string{"logout", "https://FLAREFS.example.com"}, env); err != nil {
		t.Fatal(err)
	}
	if _, ok := store[server]; ok || len(store) != 1 {
		t.Errorf("after logout, stored %v, want only the other server's token", store)
	}
	if !strings.Contains(stdout.String(), "Logged out of") {
		t.Errorf("stdout = %q, want it to say it logged out", stdout.String())
	}
	err := run(t.Context(), []string{"logout", server}, env)
	if err == nil || !strings.Contains(err.Error(), "no token is stored for "+server) {
		t.Errorf("a second logout = %v, want no token stored", err)
	}
}

// TestLogoutCancelled checks that cancelling logout, as with Ctrl-C, ends its
// wait for a renewal by another process, leaving the sign-in as it was, and
// ends the requests it makes once it has the sign-in to itself, which is then
// still removed.
func TestLogoutCancelled(t *testing.T) {
	tests := []struct {
		name string
		// renewing is whether a mount holds the sign-in's lock throughout.
		renewing bool
		wantErr  string
		// wantStored is whether the sign-in is left stored.
		wantStored bool
	}{
		{name: "waiting for a renewal", renewing: true, wantErr: "waiting for another process", wantStored: true},
		{name: "asking the server", wantErr: "couldn't revoke"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := oauthtest.NewServer(t)
			u, err := url.Parse(f.URL)
			if err != nil {
				t.Fatal(err)
			}
			key := credential.Key(u)
			signIn := memStore{}
			storedSignIn(f, signIn, f.URL, time.Now().Add(time.Hour))
			store := realStore(t, key)
			if err := store.Set(key, signIn[key]); err != nil {
				t.Fatal(err)
			}
			env := signInEnv(t, t.TempDir(), signIn, &bytes.Buffer{}, &bytes.Buffer{})
			env.credentials = func(string) credentialStore { return store }
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			// The server doesn't answer before logout is cancelled.
			onLoginRequest(t, func(r *http.Request) {
				cancel()
				<-r.Context().Done()
			})
			if tt.renewing {
				inside, release, done := make(chan struct{}), make(chan struct{}), make(chan error, 1)
				go func() {
					done <- store.Renew(context.Background(), key, func(current string) (string, error) {
						close(inside)
						<-release
						return current, nil
					})
				}()
				<-inside
				defer func() {
					close(release)
					if err := <-done; err != nil {
						t.Error(err)
					}
				}()
				time.AfterFunc(100*time.Millisecond, cancel)
			}

			ended := make(chan error, 1)
			go func() { ended <- run(ctx, []string{"logout", f.URL}, env) }()
			select {
			case err := <-ended:
				if !errors.Is(err, context.Canceled) || !strings.Contains(err.Error(), tt.wantErr) {
					t.Errorf("logout = %v, want context.Canceled, with %q", err, tt.wantErr)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("logout didn't return after its context was cancelled")
			}
			if _, err := store.Get(key); tt.wantStored != (err == nil) || err != nil && !errors.Is(err, credential.ErrNotFound) {
				t.Errorf("Get after logout = %v, want it stored: %t", err, tt.wantStored)
			}
			if r := f.Revoked(); len(r) != 0 {
				t.Errorf("revoked %v, want nothing", r)
			}
		})
	}
}
