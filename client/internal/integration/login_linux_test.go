//go:build integration

package integration

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/andrewheberle/flarefs/client/internal/oauth"
	"github.com/andrewheberle/flarefs/client/internal/oauth/oauthtest"
)

// TestLoginStoresTheTokenCommandsRead checks flarefs login against the
// server, and that a command given no token then reads the one it stored.
// It runs on Linux, where the store is a file under XDG_CONFIG_HOME, so it
// leaves the user's own credentials alone.
func TestLoginStoresTheTokenCommandsRead(t *testing.T) {
	configHome := t.TempDir()
	server := "http://" + env.server
	flarefs := func(stdin string, args ...string) (string, error) {
		cmd := exec.Command(env.bin, args...)
		for _, kv := range os.Environ() {
			if !strings.HasPrefix(kv, "FLAREFS_TOKEN=") {
				cmd.Env = append(cmd.Env, kv)
			}
		}
		cmd.Env = append(cmd.Env, "XDG_CONFIG_HOME="+configHome)
		cmd.Stdin = strings.NewReader(stdin)
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	credentials := filepath.Join(configHome, "flarefs", "credentials.json")

	if out, err := flarefs(strings.Repeat("x", 64), "login", "--token", server); err == nil || !strings.Contains(out, "refused the token") {
		t.Fatalf("login with the wrong token = %v, want it refused:\n%s", err, out)
	}
	if _, err := os.Stat(credentials); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("a refused token was stored: %v", err)
	}
	if out, err := flarefs(env.token+"\n", "login", "--token", server); err != nil {
		t.Fatalf("login: %v\n%s", err, out)
	}
	if info, err := os.Stat(credentials); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("the credentials file: %v, %v, want mode 0600", info, err)
	}
	if out, err := flarefs("", "history", server, volume, "--deleted", "/"); err != nil {
		t.Fatalf("history with the stored token: %v\n%s", err, out)
	}
	if out, err := flarefs("", "logout", server); err != nil {
		t.Fatalf("logout: %v\n%s", err, out)
	}
	if out, err := flarefs("", "history", server, volume, "--deleted", "/"); err == nil || !strings.Contains(out, "flarefs login") {
		t.Fatalf("history after logout = %v, want it to say to run flarefs login:\n%s", err, out)
	}
}

// TestLoginSignsInThroughTheProvider signs in with flarefs login, pasting
// back the address the browser ends on, through the server's OAuth server
// and the stand-in provider. Commands and a mount then use the stored
// sign-in, renewing it once it expires, until it's refused at the provider
// or revoked by flarefs logout.
func TestLoginSignsInThroughTheProvider(t *testing.T) {
	configHome := t.TempDir()
	// The Device: login and the mounts use its cache folder.
	cache, err := os.MkdirTemp(env.tmp, "cache-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(cache) })
	server := "http://" + env.server
	environ := []string{"XDG_CONFIG_HOME=" + configHome}
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "FLAREFS_TOKEN=") && !strings.HasPrefix(kv, "XDG_CONFIG_HOME=") {
			environ = append(environ, kv)
		}
	}
	flarefs := func(args ...string) (string, error) {
		cmd := exec.Command(env.bin, args...)
		cmd.Env = environ
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	credentials := filepath.Join(configHome, "flarefs", "credentials.json")
	stored := func() oauth.Credential {
		t.Helper()
		b, err := os.ReadFile(credentials)
		if err != nil {
			t.Fatal(err)
		}
		var creds map[string]string
		if err := json.Unmarshal(b, &creds); err != nil {
			t.Fatal(err)
		}
		c, err := oauth.Decode(creds[server])
		if err != nil {
			t.Fatalf("the stored sign-in: %v", err)
		}
		return c
	}
	store := func(c oauth.Credential) {
		t.Helper()
		b, err := json.Marshal(map[string]string{server: c.Encode()})
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(credentials, b, 0o600); err != nil {
			t.Fatal(err)
		}
	}

	// Sign in with no browser, pasting back where the browser ends.
	cmd := exec.Command(env.bin, "login", "--no-browser", "--cache-dir", cache, server)
	cmd.Env = environ
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	prompts := newAddressWriter()
	cmd.Stderr, cmd.Stdout = prompts, prompts
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	select {
	case address := <-prompts.address:
		landed, err := oauthtest.Landing(t.Context(), address)
		if err != nil {
			t.Fatalf("signing in at %s: %v", address, err)
		}
		_, _ = io.WriteString(stdin, landed+"\n")
	case <-time.After(30 * time.Second):
		t.Fatalf("login printed no address:\n%s", prompts)
	}
	_ = stdin.Close()
	if err := cmd.Wait(); err != nil {
		t.Fatalf("login: %v\n%s", err, prompts)
	}
	first := stored()

	// A command, and a mount, use the stored sign-in.
	if out, err := flarefs("history", server, volume, "--deleted", "/", "--cache-dir", cache); err != nil {
		t.Fatalf("history with the stored sign-in: %v\n%s", err, out)
	}
	m := startMountWith(t, env.server, cache, environ)
	want := randomBytes(1000)
	if err := writeFile(m.path("signed-in.bin"), want); err != nil {
		t.Fatal(err)
	}
	m.stop()
	m = startMountWith(t, env.server, cache, environ)
	if !contentIs(m.path("signed-in.bin"), want) {
		t.Error("a mount on the stored sign-in didn't read back what it wrote")
	}
	m.stop()

	// Once the access token has expired, a command renews it, storing
	// the rotated refresh token.
	expired := first
	expired.Expiry = time.Now().Add(-time.Minute)
	store(expired)
	if out, err := flarefs("history", server, volume, "--deleted", "/", "--cache-dir", cache); err != nil {
		t.Fatalf("history with an expired access token: %v\n%s", err, out)
	}
	renewed := stored()
	if renewed.RefreshToken == first.RefreshToken || renewed.AccessToken == first.AccessToken || time.Until(renewed.Expiry) < 50*time.Minute {
		t.Errorf("after renewing, stored %+v, want new tokens for an hour", renewed)
	}

	// A user the provider refuses can't renew it: the command says to
	// sign in again, and the sign-in is kept, as the refusal may pass.
	env.provider.refuse()
	expired = renewed
	expired.Expiry = time.Now().Add(-time.Minute)
	store(expired)
	out, err := flarefs("history", server, volume, "--deleted", "/", "--cache-dir", cache)
	env.provider.allow()
	if err == nil || !strings.Contains(out, "flarefs login") {
		t.Errorf("history refused at the provider = %v, want it to say to run flarefs login:\n%s", err, out)
	}
	store(renewed)

	// flarefs logout revokes the sign-in, so a copy of it is refused too.
	if out, err := flarefs("logout", server); err != nil {
		t.Fatalf("logout: %v\n%s", err, out)
	}
	if out, err := flarefs("history", server, volume, "--deleted", "/", "--cache-dir", cache); err == nil || !strings.Contains(out, "flarefs login") {
		t.Errorf("history after logout = %v, want it to say to run flarefs login:\n%s", err, out)
	}
	store(renewed)
	if out, err := flarefs("history", server, volume, "--deleted", "/", "--cache-dir", cache); err == nil || !strings.Contains(out, "flarefs login") {
		t.Errorf("history with a revoked sign-in = %v, want it to say to run flarefs login:\n%s", err, out)
	}
}

// addressWriter collects what a command prints, and sends the first
// address in it to address.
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

// startMountWith mounts the Volume from the server at addr, as
// startMountAt does, with environ as its whole environment, such as for a
// mount that reads the sign-in flarefs login stored for addr, rather than
// one the harness made.
func startMountWith(t *testing.T, addr, cache string, environ []string, flags ...string) *mount {
	t.Helper()
	dir, point, extra := newMountpoint(t)
	return mountOn(t, addr, cache, dir, point, extra, environ, flags)
}

// refuse makes the stand-in provider refuse every refresh from now on, as
// for a user disabled at the provider.
func (p *provider) refuse() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.refused = true
}

// allow lets refreshes through again.
func (p *provider) allow() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.refused = false
}
