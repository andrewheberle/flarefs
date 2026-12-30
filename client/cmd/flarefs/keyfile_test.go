package main

import (
	"bytes"
	"encoding/base64"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/andrewheberle/flarefs/client/internal/data"
	"github.com/andrewheberle/flarefs/client/internal/session"
)

// openKeyFileWarning is in the warning of a key file that everyone can read.
const openKeyFileWarning = "every account on this machine can read"

// keyFileUse is a command given a key or token in a file.
type keyFileUse struct {
	name string
	// what is what the file holds, as the warning calls it, and content what
	// it holds here.
	what, content string
	// use runs the command, or its part that reads the file, and fails the
	// test if it couldn't use what the file holds.
	use func(t *testing.T, file string, env environment)
}

func keyFileUses() []keyFileUse {
	const adminToken = "the-admin-token"
	master := bytes.Repeat([]byte{7}, 32)
	masterKey := base64.StdEncoding.EncodeToString(master)
	const server = "https://flarefs.example.com"
	uses := []keyFileUse{
		{"mount", "service key", testKey, func(t *testing.T, file string, env environment) {
			cacheRoot := t.TempDir()
			env.userCacheDir = func() (string, error) { return cacheRoot, nil }
			if err := run(t.Context(), []string{"mount", "--service-key-file", file, server, "home", "/mnt"}, env); !errors.Is(err, errNotImplemented) {
				t.Errorf("err = %v, want the mount reached", err)
			}
		}},
		{"backup run", "service key", testKey, func(t *testing.T, file string, env environment) {
			cfg, err := newBackupConfig([]string{server, "dev", "/backups/dev"}, backupFlags{concurrency: 1, serviceKeyFile: file}, env)
			if err != nil || cfg.ServiceKey != testKey {
				t.Errorf("err = %v, want the key read", err)
			}
		}},
		{"restore --to-volume", "service key", testKey, func(t *testing.T, file string, env environment) {
			v := newRollbackVolume(t)
			v.credential = testKey
			env.getenv = func(key string) string { return map[string]string{masterKeyEnv: masterKey}[key] }
			env.newDialer = func(mountConfig) session.Dialer { return v }
			env.newFetcher = func(mountConfig, func(bool), data.PassSource, *slog.Logger) chunkClient { return v }
			args := []string{"restore", backUp(t, master, restoredFiles), "/", "--to-volume", "--server", server, "--volume", "dev", "--service-key-file", file}
			if err := run(t.Context(), args, env); err != nil {
				t.Error(err)
			}
		}},
		{"restore --to-folder", "master key", masterKey, func(t *testing.T, file string, env environment) {
			if err := run(t.Context(), []string{"restore", backUp(t, master, restoredFiles), "/", "--to-folder", t.TempDir(), "--master-key-file", file}, env); err != nil {
				t.Error(err)
			}
		}},
		{"backup list", "master key", masterKey, func(t *testing.T, file string, env environment) {
			if err := run(t.Context(), []string{"backup", "list", backUp(t, master, restoredFiles), "/", "--master-key-file", file}, env); err != nil {
				t.Error(err)
			}
		}},
		{"backup verify", "master key", masterKey, func(t *testing.T, file string, env environment) {
			if err := run(t.Context(), []string{"backup", "verify", backUp(t, master, restoredFiles), "--master-key-file", file}, env); err != nil {
				t.Error(err)
			}
		}},
		{"repair", "admin token", adminToken, func(t *testing.T, file string, env environment) {
			cfg, err := newRepairConfig([]string{"/backups/dev"}, repairFlags{server: server, adminTokenFile: file}, env)
			if err != nil || cfg.token != adminToken {
				t.Errorf("err = %v, want the token read", err)
			}
		}},
	}
	for _, command := range fileCommands {
		uses = append(uses, keyFileUse{command, "service key", testKey, func(t *testing.T, file string, env environment) {
			d := &helloDialer{}
			env.newDialer = func(mountConfig) session.Dialer { return d }
			// The stand-in server answers only Hello, so the listing itself fails.
			_ = run(t.Context(), []string{command, "--service-key-file", file, server, "home", "a.txt"}, env)
			if device, _ := d.device.Load().(string); device != testDevice {
				t.Errorf("Hello's device ID = %q, want the key's %q", device, testDevice)
			}
		}})
	}
	return uses
}

// check makes u's file, has prepare set who can read it, and checks that the
// command works, and warns once if warns is set, or else not at all.
func (u keyFileUse) check(t *testing.T, prepare func(t *testing.T, file string), warns bool) {
	t.Helper()
	file := filepath.Join(t.TempDir(), "key-file")
	if err := os.WriteFile(file, []byte(u.content+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	prepare(t, file)
	var logged, out bytes.Buffer
	env := keyEnv(nil, nil, &logged)
	env.readFile, env.stdout = os.ReadFile, &out
	u.use(t, file, env)
	var warnings []string
	for line := range strings.Lines(logged.String()) {
		if strings.Contains(line, openKeyFileWarning) {
			warnings = append(warnings, line)
		}
	}
	switch {
	case !warns && len(warnings) != 0:
		t.Errorf("warned: %q", warnings)
	case warns && len(warnings) != 1:
		t.Errorf("%d warnings, want 1; the log has:\n%s", len(warnings), logged.String())
	case warns:
		for _, want := range []string{"level=WARN", u.what, "key-file", keyFileFix} {
			if !strings.Contains(warnings[0], want) {
				t.Errorf("the warning lacks %q: %s", want, warnings[0])
			}
		}
	}
	if strings.Contains(logged.String()+out.String(), u.content) {
		t.Errorf("what the file holds was shown:\n%s", logged.String())
	}
}

// TestKeyFileModes checks that each command warns once of a key file that
// others can read, and goes on, and says nothing of one that only its owner
// or group can.
func TestKeyFileModes(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows has an access list, not a mode: see TestKeyFileAccessLists")
	}
	tests := []struct {
		name  string
		mode  os.FileMode
		warns bool
	}{
		{"0400", 0o400, false},
		{"0440", 0o440, false},
		{"0600", 0o600, false},
		{"0640", 0o640, false},
		{"0444", 0o444, true},
		{"0644", 0o644, true},
	}
	for _, u := range keyFileUses() {
		for _, tt := range tests {
			t.Run(u.name+"/"+tt.name, func(t *testing.T) {
				u.check(t, func(t *testing.T, file string) {
					if err := os.Chmod(file, tt.mode); err != nil {
						t.Fatal(err)
					}
				}, tt.warns)
			})
		}
	}
}
