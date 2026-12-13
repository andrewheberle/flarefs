package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/andrewheberle/flarefs/client/internal/config"
	"github.com/andrewheberle/flarefs/client/internal/credential"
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

func (m memStore) Delete(server string) error {
	if _, ok := m[server]; !ok {
		return credential.ErrNotFound
	}
	delete(m, server)
	return nil
}

// loginEnv returns an environment whose config folder is dir and whose
// credentials are store, with stdin holding input. Its server accepts
// envToken alone.
func loginEnv(dir string, store memStore, input string, stdout, stderr *bytes.Buffer) environment {
	env := fakeEnv("", "", stderr)
	env.stdout = stdout
	env.userConfigDir = func() (string, error) { return dir, nil }
	env.credentials = func(got string) credentialStore {
		if got != filepath.Join(dir, "flarefs") {
			panic("credentials opened in " + got)
		}
		return store
	}
	env.stdin = strings.NewReader(input)
	env.checkToken = func(_ context.Context, _ *url.URL, token string) error {
		if token != envToken {
			return errors.New("refused")
		}
		return nil
	}
	return env
}

func TestLogin(t *testing.T) {
	const server = "https://flarefs.example.com"
	tests := []struct {
		name        string
		args        []string
		input       string
		terminal    bool
		stored      memStore
		config      string // "" for no config file
		wantErr     string
		wantStored  memStore
		wantDefault string
	}{
		{
			name:        "stores the token and makes the server the default",
			args:        []string{"login", "--token", server},
			input:       envToken + "\n",
			wantStored:  memStore{server: envToken},
			wantDefault: server,
		},
		{
			name:        "replaces a stored token",
			args:        []string{"login", "--token", server},
			input:       envToken,
			stored:      memStore{server: "old-token-0123456789abcdef0123456789", "https://other.example.com": "other-token-0123456789abcdef012345678"},
			wantStored:  memStore{server: envToken, "https://other.example.com": "other-token-0123456789abcdef012345678"},
			wantDefault: server,
		},
		{
			name:        "keys the server by its lower-case host",
			args:        []string{"login", "--token", "https://FlareFS.Example.com/"},
			input:       envToken,
			wantStored:  memStore{server: envToken},
			wantDefault: "https://FlareFS.Example.com",
		},
		{
			name:        "prompts on a terminal",
			args:        []string{"login", "--token", server},
			terminal:    true,
			wantStored:  memStore{server: envToken},
			wantDefault: server,
		},
		{
			name:        "--no-default leaves the default",
			args:        []string{"login", "--token", server, "--no-default"},
			input:       envToken,
			config:      `{"server": "https://other.example.com"}`,
			wantStored:  memStore{server: envToken},
			wantDefault: "https://other.example.com",
		},
		{
			name:       "a token the server refuses",
			args:       []string{"login", "--token", server},
			input:      fileToken,
			wantErr:    "refused",
			wantStored: memStore{},
		},
		{
			name:       "no token",
			args:       []string{"login", "--token", server},
			input:      "\n",
			wantErr:    "no token given",
			wantStored: memStore{},
		},
		{
			name:       "a service account's key",
			args:       []string{"login", "--token", server},
			input:      testKey + "\n",
			wantErr:    "not a token",
			wantStored: memStore{},
		},
		{
			name:       "a short token",
			args:       []string{"login", "--token", server},
			input:      "short",
			wantErr:    "shorter than 32",
			wantStored: memStore{},
		},
		{
			name:       "a token with a space",
			args:       []string{"login", "--token", server},
			input:      "half-a-token-0123456789 other-half-0123456789",
			wantErr:    "spaces or control characters",
			wantStored: memStore{},
		},
		{
			name:       "a token too long to store",
			args:       []string{"login", "--token", server},
			input:      strings.Repeat("t", maxTokenLength+1),
			wantErr:    "longer than 2560",
			wantStored: memStore{},
		},
		{
			name:       "a server URL that isn't one",
			args:       []string{"login", "--token", "flarefs.example.com"},
			input:      envToken,
			wantErr:    "must start with https://",
			wantStored: memStore{},
		},
		{
			name:        "a config file it can't read",
			args:        []string{"login", "--token", server},
			input:       envToken,
			config:      `{"servers": "x"}`,
			wantErr:     `unknown key "servers"`,
			wantStored:  memStore{},
			wantDefault: "-",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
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
			var stdout, stderr bytes.Buffer
			env := loginEnv(dir, store, tt.input, &stdout, &stderr)
			env.isTerminal = func() bool { return tt.terminal }
			env.readPassword = func(context.Context) ([]byte, error) { return []byte(envToken), nil }
			err := run(t.Context(), tt.args, env)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("err = %v, want one containing %q", err, tt.wantErr)
				}
			} else if err != nil {
				t.Fatal(err)
			} else if !strings.Contains(stdout.String(), "Logged in to") {
				t.Errorf("stdout = %q, want it to say it logged in", stdout.String())
			}
			if len(store) != len(tt.wantStored) {
				t.Errorf("stored %v, want %v", store, tt.wantStored)
			}
			for k, v := range tt.wantStored {
				if store[k] != v {
					t.Errorf("stored %v, want %v", store, tt.wantStored)
				}
			}
			if tt.wantDefault != "-" {
				file, err := config.Load(path)
				if err != nil {
					t.Fatal(err)
				}
				if file.Server != tt.wantDefault {
					t.Errorf("the default server = %q, want %q", file.Server, tt.wantDefault)
				}
			}
			if tt.terminal && !strings.Contains(stderr.String(), "Token for "+server+": ") {
				t.Errorf("stderr = %q, want a prompt", stderr.String())
			}
			if strings.Contains(stdout.String()+stderr.String(), envToken) {
				t.Errorf("the token was printed")
			}
		})
	}
}

// TestLoginCancelled checks that login returns once its context is
// cancelled, as by Ctrl-C, while standard input is still open.
func TestLoginCancelled(t *testing.T) {
	store := memStore{}
	env := loginEnv(t.TempDir(), store, "", &bytes.Buffer{}, &bytes.Buffer{})
	r, w := io.Pipe()
	defer func() { _ = w.Close() }()
	env.stdin = r
	ctx, cancel := context.WithCancel(t.Context())
	time.AfterFunc(50*time.Millisecond, cancel)
	done := make(chan error, 1)
	go func() { done <- run(ctx, []string{"login", "--token", "https://flarefs.example.com"}, env) }()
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

func TestLogout(t *testing.T) {
	const server = "https://flarefs.example.com"
	store := memStore{server: envToken, "https://other.example.com": fileToken}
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

func TestHTTPTokenCheck(t *testing.T) {
	tests := []struct {
		name    string
		status  int
		wantErr string
	}{
		{"accepted", http.StatusNotFound, ""},
		{"refused", http.StatusUnauthorized, "refused the token"},
		{"forbidden", http.StatusForbidden, "refused the token"},
		{"a redirect to a sign-in page", http.StatusFound, "answered 302 Found"},
		{"a page", http.StatusOK, "answered 200 OK"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var gotPath, gotAuth string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				gotPath, gotAuth = r.URL.Path, r.Header.Get("Authorization")
				if tt.status == http.StatusFound {
					w.Header().Set("Location", "/sign-in")
				}
				w.WriteHeader(tt.status)
			}))
			defer srv.Close()
			u, err := url.Parse(srv.URL)
			if err != nil {
				t.Fatal(err)
			}
			err = httpTokenCheck(t.Context(), u, envToken)
			if tt.wantErr == "" && err != nil {
				t.Fatalf("err = %v, want none", err)
			}
			if tt.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tt.wantErr)) {
				t.Fatalf("err = %v, want one containing %q", err, tt.wantErr)
			}
			if gotPath != tokenCheckPath || gotAuth != "Bearer "+envToken {
				t.Errorf("request to %q with %q, want %q with the token", gotPath, gotAuth, tokenCheckPath)
			}
		})
	}
}
