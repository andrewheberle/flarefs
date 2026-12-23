package main

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/andrewheberle/flarefs/client/internal/otlptest"
	"github.com/andrewheberle/flarefs/client/internal/volume"
)

// mountWithConfig runs the mount command with args, the config file holding
// content ("" for none), these environment variables, and store as the
// stored credentials. It returns the configuration the mount got.
func mountWithConfig(t *testing.T, content string, vars map[string]string, store credentialStore, args ...string) (mountConfig, error) {
	t.Helper()
	dir := t.TempDir()
	if content != "" {
		path := filepath.Join(dir, "flarefs", configFileName)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	env := fakeEnv(false, &bytes.Buffer{})
	env.getenv = func(key string) string { return vars[key] }
	env.userCacheDir = func() (string, error) { return t.TempDir(), nil }
	env.userConfigDir = func() (string, error) { return dir, nil }
	env.credentials = func(string) credentialStore { return store }
	var got mountConfig
	env.serve = func(_ context.Context, cfg mountConfig, _ *volume.Volume, _ *slog.Logger, _ opObserver) error {
		got = cfg
		return errNotImplemented
	}
	err := run(t.Context(), append([]string{"mount"}, args...), env)
	if errors.Is(err, errNotImplemented) {
		err = nil
	}
	return got, err
}

func TestMountConfigFile(t *testing.T) {
	const (
		dflt  = "https://default.example.com"
		other = "https://other.example.com"
		given = "https://given.example.com"
	)
	tests := []struct {
		name    string
		config  string
		args    []string
		check   func(t *testing.T, cfg mountConfig)
		wantErr string
		// push says the mount pushes metrics, to a receiver the test starts.
		push bool
	}{
		{
			name:   "two arguments take the default server",
			config: `{"server": "` + dflt + `"}`,
			args:   []string{"home", "/mnt"},
			check: func(t *testing.T, cfg mountConfig) {
				if cfg.server.String() != dflt || cfg.volume != "home" || cfg.mountpoint != "/mnt" {
					t.Errorf("mounted %s %s on %s, want %s home on /mnt", cfg.server, cfg.volume, cfg.mountpoint, dflt)
				}
			},
		},
		{
			name:   "the Volume's server comes before the default",
			config: `{"server": "` + dflt + `", "volumes": {"home": {"server": "` + other + `"}}}`,
			args:   []string{"home", "/mnt"},
			check: func(t *testing.T, cfg mountConfig) {
				if cfg.server.String() != other {
					t.Errorf("server = %s, want %s", cfg.server, other)
				}
			},
		},
		{
			name:   "three arguments name the server",
			config: `{"server": "` + dflt + `", "volumes": {"home": {"server": "` + other + `"}}}`,
			args:   []string{given, "home", "/mnt"},
			check: func(t *testing.T, cfg mountConfig) {
				if cfg.server.String() != given {
					t.Errorf("server = %s, want %s", cfg.server, given)
				}
			},
		},
		{
			name:    "two arguments with no server",
			config:  `{"volumes": {"home": {"cache-size": "1Gi"}}}`,
			args:    []string{"home", "/mnt"},
			wantErr: `no server for the Volume "home"`,
		},
		{
			name:    "two arguments with no config file",
			args:    []string{"home", "/mnt"},
			wantErr: "flarefs login <server-url>",
		},
		{
			name:   "the Volume's section sets flags",
			config: `{"volumes": {"home": {"cache-size": "1Gi", "reconnect-timeout": "1m", "trace-names": true, "log-level": "debug"}}}`,
			args:   []string{given, "home", "/mnt"},
			check: func(t *testing.T, cfg mountConfig) {
				if cfg.cacheSize != 1<<30 || cfg.reconnectTimeout != time.Minute || !cfg.names || cfg.logLevel != slog.LevelDebug {
					t.Errorf("cache size %d, reconnect timeout %v, names %v, log level %v, want 1Gi, 1m, true, debug",
						cfg.cacheSize, cfg.reconnectTimeout, cfg.names, cfg.logLevel)
				}
			},
		},
		{
			name:   "the Volume's section turns the metrics push on",
			config: `{"volumes": {"home": {"metrics": true}}}`,
			args:   []string{given, "home", "/mnt"},
			push:   true,
			check: func(t *testing.T, cfg mountConfig) {
				if !cfg.metrics || !cfg.metricsSet {
					t.Errorf("metrics %v, metricsSet %v, want both", cfg.metrics, cfg.metricsSet)
				}
			},
		},
		{
			name:   "the command line overrides the section",
			config: `{"volumes": {"home": {"cache-size": "1Gi", "reconnect-timeout": "1m"}}}`,
			args:   []string{given, "home", "/mnt", "--cache-size", "2Gi"},
			check: func(t *testing.T, cfg mountConfig) {
				if cfg.cacheSize != 2<<30 || cfg.reconnectTimeout != time.Minute {
					t.Errorf("cache size %d, reconnect timeout %v, want 2Gi from the flag and 1m from the section", cfg.cacheSize, cfg.reconnectTimeout)
				}
			},
		},
		{
			name:   "another Volume's section doesn't apply",
			config: `{"volumes": {"work": {"cache-size": "1Gi"}}}`,
			args:   []string{given, "home", "/mnt"},
			check: func(t *testing.T, cfg mountConfig) {
				if cfg.cacheSize != int64(defaultCacheSize) {
					t.Errorf("cache size %d, want the default", cfg.cacheSize)
				}
			},
		},
		{
			name:    "a section can't set the token",
			config:  `{"volumes": {"home": {"token-file": "/token"}}}`,
			args:    []string{given, "home", "/mnt"},
			wantErr: `unknown key "token-file"`,
		},
		{
			name:    "a key that isn't a flag",
			config:  `{"volumes": {"work": {"cache": "1Gi"}}}`,
			args:    []string{given, "home", "/mnt"},
			wantErr: `the Volume "work": unknown key "cache"`,
		},
		{
			name:    "a value the flag refuses",
			config:  `{"volumes": {"home": {"cache-size": "big"}}}`,
			args:    []string{given, "home", "/mnt"},
			wantErr: `the Volume "home": cache-size`,
		},
		{
			name:    "a value the mount refuses",
			config:  `{"volumes": {"home": {"reconnect-timeout": "-1s"}}}`,
			args:    []string{given, "home", "/mnt"},
			wantErr: "must be positive",
		},
		{
			name:    "a default server that isn't one",
			config:  `{"server": "flarefs.example.com"}`,
			args:    []string{given, "home", "/mnt"},
			wantErr: "the default server",
		},
		{
			name:    "a Volume's server that isn't one",
			config:  `{"volumes": {"home": {"server": "ftp://flarefs.example.com"}}}`,
			args:    []string{given, "home", "/mnt"},
			wantErr: "must start with https://",
		},
		{
			name:    "a Volume ID that isn't one",
			config:  `{"volumes": {"Home": {}}}`,
			args:    []string{given, "home", "/mnt"},
			wantErr: `volume ID "Home"`,
		},
		{
			name:    "a default server over plain HTTP",
			config:  `{"server": "http://flarefs.example.com"}`,
			args:    []string{given, "home", "/mnt"},
			wantErr: `the default server: server URL "http://flarefs.example.com" must start with https://`,
		},
		{
			name:    "a Volume's server over plain HTTP, for another Volume",
			config:  `{"volumes": {"work": {"server": "http://192.168.1.2:8787"}}}`,
			args:    []string{given, "home", "/mnt"},
			wantErr: `the Volume "work": server URL "http://192.168.1.2:8787" must start with https://`,
		},
		{
			name:    "a file that isn't JSON",
			config:  `server = "x"`,
			args:    []string{given, "home", "/mnt"},
			wantErr: "isn't a JSON object",
		},
		{
			name:    "an unknown key",
			config:  `{"default": "x"}`,
			args:    []string{given, "home", "/mnt"},
			wantErr: `unknown key "default"`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var r *otlptest.Receiver
			if tt.push {
				r = otlptest.New(t)
				t.Setenv("OTEL_EXPORTER_OTLP_METRICS_ENDPOINT", r.URL())
			}
			cfg, err := mountWithConfig(t, tt.config, nil, signedIn(), tt.args...)
			if r != nil && len(r.Requests()) == 0 {
				t.Error("no metrics were pushed")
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
			tt.check(t, cfg)
		})
	}
}

// TestMountWithoutAConfigFolder checks that a mount named in full, with a
// service key, needs no config folder, as before there was a config file.
func TestMountWithoutAConfigFolder(t *testing.T) {
	key := map[string]string{serviceKeyEnv: testKey}
	tests := []struct {
		name    string
		vars    map[string]string
		args    []string
		wantErr string
	}{
		{name: "named in full, with a service key", vars: key, args: []string{"https://flarefs.example.com", "home", "/mnt"}},
		{name: "no server", vars: key, args: []string{"home", "/mnt"}, wantErr: "finding the user config folder"},
		{name: "no sign-in", args: []string{"https://flarefs.example.com", "home", "/mnt"}, wantErr: "no sign-in: finding the user config folder"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			env := fakeEnv(false, &bytes.Buffer{})
			env.getenv = func(key string) string { return tt.vars[key] }
			env.userCacheDir = func() (string, error) { return t.TempDir(), nil }
			env.userConfigDir = func() (string, error) { return "", errors.New("neither $XDG_CONFIG_HOME nor $HOME are defined") }
			err := run(t.Context(), append([]string{"mount"}, tt.args...), env)
			if tt.wantErr == "" {
				if !errors.Is(err, errNotImplemented) {
					t.Fatalf("err = %v, want the mount reached", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("err = %v, want one containing %q", err, tt.wantErr)
			}
		})
	}
}

func TestMountSignIn(t *testing.T) {
	const server = "https://flarefs.example.com"
	stored := signedIn().(everyServer).value
	tests := []struct {
		name    string
		vars    map[string]string
		store   memStore
		args    []string
		wantErr string
	}{
		{name: "the stored sign-in", store: memStore{server: stored}, args: []string{server, "home", "/mnt"}},
		{name: "stored by the server's lower-case host", store: memStore{server: stored}, args: []string{"https://FlareFS.example.com", "home", "/mnt"}},
		{name: "the stored sign-in, whatever FLAREFS_TOKEN holds", vars: map[string]string{"FLAREFS_TOKEN": oldToken}, store: memStore{server: stored}, args: []string{server, "home", "/mnt"}},
		{
			name:    "none stored for the server",
			store:   memStore{"https://other.example.com": stored},
			args:    []string{server, "home", "/mnt"},
			wantErr: `no sign-in for https://flarefs.example.com: run "flarefs login https://flarefs.example.com", or give a service key`,
		},
		{
			name:    "none stored, and FLAREFS_TOKEN set (#338)",
			vars:    map[string]string{"FLAREFS_TOKEN": oldToken},
			store:   memStore{},
			args:    []string{server, "home", "/mnt"},
			wantErr: "FLAREFS_TOKEN is set, but the shared token is no longer taken",
		},
		{
			name:    "a shared token an earlier version stored (#338)",
			store:   memStore{server: oldToken},
			args:    []string{server, "home", "/mnt"},
			wantErr: `a shared token, which the server no longer takes: run "flarefs login https://flarefs.example.com"`,
		},
		{
			name:    "the shared token's file, which is no longer read (#338)",
			store:   memStore{server: stored},
			args:    []string{server, "home", "/mnt", "--token-file", "/token"},
			wantErr: "unknown flag: --token-file",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg, err := mountWithConfig(t, "", tt.vars, tt.store, tt.args...)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("err = %v, want one containing %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if cfg.signIn == nil || cfg.signIn.cred.AccessToken != testAccess {
				t.Errorf("sign-in %+v, want the stored one", cfg.signIn)
			}
		})
	}
}
