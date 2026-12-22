//go:build integration

package integration

import (
	"bytes"
	"io"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/andrewheberle/flarefs/client/internal/credential"
	"github.com/andrewheberle/flarefs/client/internal/oauth"
	"github.com/andrewheberle/flarefs/client/internal/oauth/oauthtest"
)

// signInStore is where flarefs login stores a sign-in.
type signInStore interface {
	Get(server string) (string, error)
	Set(server, signIn string) error
}

// TestTwoMountsShareOneSignIn signs in once with flarefs login, then
// mounts the Volume twice at once with a cache folder each. Each mount renews
// the sign-in and restarts without disturbing the other, even once its cache
// folder has been deleted (#597). CI's Windows job picks it by the start of
// its name.
func TestTwoMountsShareOneSignIn(t *testing.T) {
	server := "http://" + env.server
	environ, store := ownSignIns(t, server)
	logIn(t, environ, server)
	key := credential.Key(&url.URL{Scheme: "http", Host: env.server})
	stored := func() oauth.Credential {
		t.Helper()
		v, err := store.Get(key)
		if err != nil {
			t.Fatal(err)
		}
		c, err := oauth.Decode(v)
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	// start mounts with the stored access token expired, so the mount has to
	// renew the sign-in before it can connect.
	start := func(cache string) *mount {
		t.Helper()
		expired := stored()
		expired.Expiry = time.Now().Add(-time.Minute)
		if err := store.Set(key, expired.Encode()); err != nil {
			t.Fatal(err)
		}
		dir, point, extra := newMountpoint(t)
		m := mountOn(t, env.server, cache, dir, point, extra, environ, nil)
		if stored().RefreshToken == expired.RefreshToken {
			t.Fatal("the mount didn't renew the sign-in")
		}
		return m
	}
	// shares checks that what one mount writes, the other reads.
	shares := func(from, to *mount, name string) {
		t.Helper()
		want := randomBytes(1000)
		if err := writeFile(from.path(name), want); err != nil {
			t.Fatal(err)
		}
		eventually(t, 10*time.Second, "the other mount reads "+name, func() bool { return contentIs(to.path(name), want) })
	}

	cacheA, cacheB := t.TempDir(), t.TempDir()
	a := start(cacheA)
	b := start(cacheB)
	shares(a, b, "one-sign-in-1.bin")
	shares(b, a, "one-sign-in-2.bin")

	a.stop()
	a = start(cacheA)
	shares(b, a, "one-sign-in-3.bin")

	b.stop()
	if err := os.RemoveAll(cacheB); err != nil {
		t.Fatal(err)
	}
	b = start(cacheB)
	shares(a, b, "one-sign-in-4.bin")
	shares(b, a, "one-sign-in-5.bin")
}

// logIn runs flarefs login for server with no browser, pasting back the
// address the browser ends on, and leaves the default server as it is.
func logIn(t *testing.T, environ []string, server string) {
	t.Helper()
	cmd := exec.Command(env.bin, "login", "--no-browser", "--no-default", server)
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
	defer func() {
		// Only if the test failed before Wait.
		if cmd.ProcessState == nil {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}
	}()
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
