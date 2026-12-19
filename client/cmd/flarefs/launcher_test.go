package main

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/andrewheberle/flarefs/client/internal/volume"
)

func TestParseRemoteName(t *testing.T) {
	tests := []struct {
		name         string
		arg          string
		wantLaunch   bool
		wantVolume   string
		wantInstance string
		wantErr      string
	}{
		{name: "a Volume ID", arg: "home"},
		{name: "a path", arg: "/mnt/home"},
		{name: "the remote name", arg: `\flarefs\home`, wantLaunch: true, wantVolume: "home", wantInstance: "home"},
		{name: "in another case", arg: `\FlareFS\Home-2`, wantLaunch: true, wantVolume: "home-2", wantInstance: "Home-2"},
		{name: "another class", arg: `\sshfs\home`, wantLaunch: true, wantErr: "must be"},
		{name: "no instance", arg: `\flarefs`, wantLaunch: true, wantErr: "must be"},
		{name: "an empty instance", arg: `\flarefs\`, wantLaunch: true, wantErr: "the Volume in the remote name"},
		{name: "a folder in the Volume", arg: `\flarefs\home\docs`, wantLaunch: true, wantErr: "the Volume in the remote name"},
		{name: "a name no Volume has", arg: `\flarefs\my_home`, wantLaunch: true, wantErr: "the Volume in the remote name"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			l, err := parseRemoteName(tt.arg)
			if (l != nil) != tt.wantLaunch {
				t.Fatalf("parseRemoteName(%q) = %+v, want a launch: %v", tt.arg, l, tt.wantLaunch)
			}
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("err = %v, want one containing %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if l != nil && (l.volume != tt.wantVolume || l.instance != tt.wantInstance) {
				t.Errorf("got the Volume %q as %q, want %q as %q", l.volume, l.instance, tt.wantVolume, tt.wantInstance)
			}
		})
	}
}

// TestRunMountFromLauncher checks a mount started with the WinFsp Launcher's
// arguments, the remote name and the drive letter, with the server from the
// config file, as "flarefs login" records it.
func TestRunMountFromLauncher(t *testing.T) {
	const config = `{"server": "https://flarefs.example.com", "volumes": {"home": {"cache-size": "1Gi"}}}`
	tests := []struct {
		name string
		// signIn is whether a sign-in is stored.
		signIn bool
		args   []string
		// logFile is --log-file under the test's folder, or "" for none.
		logFile string
		// logName is the default log file's name, if not home.log.
		logName string
		// config replaces the config file, with LOG for the log file the
		// test expects, which is then logFile under the test's folder.
		config string
		check  func(t *testing.T, cfg mountConfig, cacheDir string)
		// wantErr is the error the mount fails with, which the log file
		// must hold too.
		wantErr string
	}{
		{
			name:   "mounts the Volume under the instance name, logging under the cache folder",
			signIn: true,
			args:   []string{`\flarefs\Home`, "X:"},
			check: func(t *testing.T, cfg mountConfig, cacheDir string) {
				t.Helper()
				if cfg.server.String() != "https://flarefs.example.com" || cfg.volume != "home" || cfg.mountpoint != "X:" {
					t.Errorf("mounted %v %q on %q", cfg.server, cfg.volume, cfg.mountpoint)
				}
				if cfg.uncName != "Home" {
					t.Errorf("uncName = %q, want the instance name as given", cfg.uncName)
				}
				if cfg.cacheSize != 1<<30 {
					t.Errorf("cacheSize = %d, want the config file's for the Volume", cfg.cacheSize)
				}
				if want := filepath.Join(cacheDir, "flarefs", "logs", "home.log"); cfg.logFile != want {
					t.Errorf("logFile = %q, want %q", cfg.logFile, want)
				}
			},
		},
		{
			name:    "logs to --log-file if it's given",
			signIn:  true,
			args:    []string{`\flarefs\home`, "X:"},
			logFile: "given.log",
		},
		{
			name:   "takes a --unc-name that matches",
			signIn: true,
			args:   []string{`\flarefs\home`, "X:", "--unc-name", "HOME"},
			check: func(t *testing.T, cfg mountConfig, _ string) {
				t.Helper()
				if cfg.uncName != "home" {
					t.Errorf("uncName = %q, want the instance name", cfg.uncName)
				}
			},
		},
		{
			name:    "refuses a --unc-name that doesn't",
			signIn:  true,
			args:    []string{`\flarefs\home`, "X:", "--unc-name", "home-2"},
			wantErr: "which it can't change",
		},
		{
			name:    "no drive letter",
			signIn:  true,
			args:    []string{`\flarefs\home`, ""},
			wantErr: "no drive letter",
		},
		{
			name:    "a remote name that names no Volume",
			signIn:  true,
			args:    []string{`\flarefs\my_home`, "X:"},
			logName: "flarefs.log",
			wantErr: "the Volume in the remote name",
		},
		{
			name:    "no stored sign-in",
			args:    []string{`\flarefs\home`, "X:"},
			wantErr: "flarefs login",
		},
		{
			name:    "no server, logging where the config file says",
			signIn:  true,
			args:    []string{`\flarefs\home`, "X:"},
			config:  `{"volumes": {"home": {"log-file": "LOG"}}}`,
			logFile: "configured.log",
			wantErr: "no server",
		},
		{
			name:    "no stored sign-in, with --log-file",
			args:    []string{`\flarefs\home`, "X:"},
			logFile: "given.log",
			wantErr: "flarefs login",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			configDir, cacheDir := t.TempDir(), t.TempDir()
			path := filepath.Join(configDir, "flarefs", configFileName)
			if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
				t.Fatal(err)
			}
			args := append([]string{"mount"}, tt.args...)
			wantLog := filepath.Join(cacheDir, "flarefs", "logs", cmp.Or(tt.logName, "home.log"))
			content := config
			if tt.logFile != "" {
				wantLog = filepath.Join(t.TempDir(), tt.logFile)
				if tt.config == "" {
					args = append(args, "--log-file", wantLog)
				}
			}
			if tt.config != "" {
				// A JSON string, as Windows paths hold backslashes.
				quoted, err := json.Marshal(wantLog)
				if err != nil {
					t.Fatal(err)
				}
				content = strings.ReplaceAll(tt.config, `"LOG"`, string(quoted))
			}
			if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
				t.Fatal(err)
			}
			var stderr bytes.Buffer
			env := fakeEnv(tt.signIn, &stderr)
			env.userCacheDir = func() (string, error) { return cacheDir, nil }
			env.userConfigDir = func() (string, error) { return configDir, nil }
			var got mountConfig
			served := false
			env.serve = func(_ context.Context, cfg mountConfig, _ *volume.Volume, _ *slog.Logger, _ opObserver) error {
				got, served = cfg, true
				return errNotImplemented
			}
			err := run(t.Context(), args, env)
			if stderr.Len() > 0 {
				t.Errorf("the log went to standard error: %s", stderr.String())
			}
			b, readErr := os.ReadFile(wantLog)
			if readErr != nil {
				t.Fatalf("reading the log: %v", readErr)
			}
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("err = %v, want one containing %q", err, tt.wantErr)
				}
				if served {
					t.Error("the mount started")
				}
				if !strings.Contains(string(b), `msg="mount failed"`) || !strings.Contains(string(b), tt.wantErr) {
					t.Errorf("the log doesn't say why the mount failed:\n%s", b)
				}
				return
			}
			if !errors.Is(err, errNotImplemented) {
				t.Fatalf("err = %v, want the mount reached", err)
			}
			if got.logFile != wantLog {
				t.Errorf("logFile = %q, want %q", got.logFile, wantLog)
			}
			if !strings.Contains(string(b), `msg="mount requested"`) {
				t.Errorf("the log file doesn't hold the mount's log:\n%s", b)
			}
			if tt.check != nil {
				tt.check(t, got, cacheDir)
			}
		})
	}
}
