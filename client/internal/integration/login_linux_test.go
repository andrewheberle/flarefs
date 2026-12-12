//go:build integration

package integration

import (
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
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

	if out, err := flarefs(strings.Repeat("x", 64), "login", server); err == nil || !strings.Contains(out, "refused the token") {
		t.Fatalf("login with the wrong token = %v, want it refused:\n%s", err, out)
	}
	if _, err := os.Stat(credentials); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("a refused token was stored: %v", err)
	}
	if out, err := flarefs(env.token+"\n", "login", server); err != nil {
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
