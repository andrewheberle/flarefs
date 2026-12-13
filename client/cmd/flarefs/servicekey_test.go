package main

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/andrewheberle/flarefs/client/internal/device"
	"github.com/andrewheberle/flarefs/client/internal/session"
	"github.com/andrewheberle/flarefs/client/internal/volume"
)

// testDevice is the Device testKey names.
const testDevice = "0123456789abcdef0123456789abcdef"

// testKey is a service account's key in the form the server issues.
const testKey = "flarefs_sa_" + testDevice + "_abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNO-_"

// keyEnv is fakeEnv with these environment variables, and these files.
func keyEnv(vars, files map[string]string, stderr *bytes.Buffer) environment {
	env := fakeEnv("", "", stderr)
	env.getenv = func(key string) string { return vars[key] }
	env.readFile = func(name string) ([]byte, error) {
		if v, ok := files[name]; ok {
			return []byte(v), nil
		}
		return nil, fs.ErrNotExist
	}
	return env
}

func TestReadCredentials(t *testing.T) {
	otherDevice := strings.Repeat("f", 32)
	otherKey := "flarefs_sa_" + otherDevice + "_" + strings.Repeat("Z", 43)
	tests := []struct {
		name           string
		vars, files    map[string]string
		serviceKeyFile string
		tokenFile      string
		wantDevice     string
		wantKey        string
		wantToken      string
		wantErr        string
	}{
		{name: "a key from the environment", vars: map[string]string{serviceKeyEnv: testKey}, wantDevice: testDevice, wantKey: testKey},
		{name: "a key from the environment, with spaces around it", vars: map[string]string{serviceKeyEnv: " " + testKey + "\n"}, wantDevice: testDevice, wantKey: testKey},
		{name: "a key from a file, with a line break after it", files: map[string]string{"/key": testKey + "\r\n"}, serviceKeyFile: "/key", wantDevice: testDevice, wantKey: testKey},
		{name: "a key from a file with a byte order mark", files: map[string]string{"/key": "\uFEFF" + testKey + "\n"}, serviceKeyFile: "/key", wantDevice: testDevice, wantKey: testKey},
		{name: "the file comes before the environment", vars: map[string]string{serviceKeyEnv: otherKey}, files: map[string]string{"/key": testKey}, serviceKeyFile: "/key", wantDevice: testDevice, wantKey: testKey},
		{name: "a key comes before the shared token", vars: map[string]string{serviceKeyEnv: testKey, tokenEnv: envToken}, wantDevice: testDevice, wantKey: testKey},
		{name: "without a key, the shared token", vars: map[string]string{tokenEnv: envToken}, wantToken: envToken},
		{name: "a key file and a token file", files: map[string]string{"/key": testKey, "/token": envToken}, serviceKeyFile: "/key", tokenFile: "/token", wantErr: "not both"},
		{name: "a key in the environment and a token file", vars: map[string]string{serviceKeyEnv: testKey}, files: map[string]string{"/token": envToken}, tokenFile: "/token", wantErr: "not both"},
		{name: "a key where the shared token goes", vars: map[string]string{tokenEnv: testKey}, wantErr: "not a token"},
		{name: "a key in the token file", files: map[string]string{"/token": testKey}, tokenFile: "/token", wantErr: "not a token"},
		{name: "a missing key file", serviceKeyFile: "/key", wantErr: "reading the service key file"},
		{name: "an empty key file", files: map[string]string{"/key": " \n"}, serviceKeyFile: "/key", wantErr: "is empty"},
		{name: "a token where the key goes", vars: map[string]string{serviceKeyEnv: envToken}, wantErr: "doesn't hold a service key"},
		{name: "a key cut short", vars: map[string]string{serviceKeyEnv: testKey[:len(testKey)-1]}, wantErr: "cut short"},
		{name: "a key with a line break in it", files: map[string]string{"/key": testKey[:40] + "\n" + testKey[40:]}, serviceKeyFile: "/key", wantErr: "cut short"},
		{name: "a key with an upper-case Device", vars: map[string]string{serviceKeyEnv: strings.Replace(testKey, "abcdef0", "ABCDEF0", 1)}, wantErr: "cut short"},
		{name: "a key with no Device", vars: map[string]string{serviceKeyEnv: "flarefs_sa_" + strings.Repeat("A", 43)}, wantErr: "cut short"},
	}
	server, err := url.Parse("https://flarefs.example.com")
	if err != nil {
		t.Fatal(err)
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			creds, err := readCredentials(tt.serviceKeyFile, tt.tokenFile, server, keyEnv(tt.vars, tt.files, &bytes.Buffer{}))
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("err = %v, want one mentioning %q", err, tt.wantErr)
				}
				// An error never shows the key, even a malformed one.
				if strings.Contains(err.Error(), "flarefs_sa_0") || strings.Contains(err.Error(), "abcdefghij") {
					t.Errorf("the error shows the key: %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			switch {
			case tt.wantKey != "":
				if creds.service == nil || creds.service.key != tt.wantKey || creds.service.device != tt.wantDevice {
					t.Fatalf("service key = %+v, want the key naming %s", creds.service, tt.wantDevice)
				}
				if creds.token != "" || creds.signIn != nil || creds.kind() != "service key" {
					t.Errorf("credentials %+v, want only the service key", creds)
				}
			default:
				if creds.service != nil || creds.token != tt.wantToken || creds.kind() != "token" {
					t.Errorf("credentials %+v, want the token", creds)
				}
			}
		})
	}
}

func TestCacheDirFor(t *testing.T) {
	env := fakeEnv("", "", &bytes.Buffer{})
	key := credentials{service: &serviceKey{key: testKey, device: testDevice}}
	tests := []struct {
		name       string
		dir        string
		fromConfig bool
		creds      credentials
		want       string
	}{
		{name: "a person's mounts", creds: credentials{token: envToken}, want: filepath.Join("/home/u/.cache", "flarefs")},
		{name: "a person's mounts, with the config file's folder", dir: "/data/cache", fromConfig: true, creds: credentials{token: envToken}, want: "/data/cache"},
		{name: "a service key's Device has a folder of its own", creds: key, want: filepath.Join("/home/u/.cache", "flarefs", "service", testDevice)},
		{name: "--cache-dir is used as it is", dir: "/var/cache/ci", creds: key, want: "/var/cache/ci"},
		{name: "the config file's folder, a person's, isn't used for a key", dir: "/data/cache", fromConfig: true, creds: key, want: filepath.Join("/home/u/.cache", "flarefs", "service", testDevice)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := cacheDirFor(tt.dir, tt.fromConfig, tt.creds, env)
			if err != nil {
				t.Fatal(err)
			}
			if got != tt.want {
				t.Errorf("cache folder = %q, want %q", got, tt.want)
			}
		})
	}
}

// TestRunMountWithServiceKey checks that a mount with a service key sends
// the key as its bearer token and names the key's Device in its Hello,
// without making or reading a Device ID of its own.
func TestRunMountWithServiceKey(t *testing.T) {
	var stderr bytes.Buffer
	env := keyEnv(map[string]string{serviceKeyEnv: testKey, tokenEnv: envToken}, nil, &stderr)
	cacheRoot := t.TempDir()
	env.userCacheDir = func() (string, error) { return cacheRoot, nil }
	d := &helloDialer{}
	var got mountConfig
	env.newDialer = func(cfg mountConfig) session.Dialer {
		got = cfg
		return d
	}
	err := run(t.Context(), []string{"mount", "https://flarefs.example.com", "home", "/mnt"}, env)
	if !errors.Is(err, errNotImplemented) {
		t.Fatalf("err = %v, want the mount reached", err)
	}
	if got.keys == nil || got.token != "" || got.tokens != nil {
		t.Fatalf("dialled with keys %v, token %q, sign-in %v; want the service key alone", got.keys, got.token, got.tokens)
	}
	if token, err := got.keys.Token(t.Context()); err != nil || token != testKey {
		t.Errorf("bearer token = %q, %v; want the service key", token, err)
	}
	if device, _ := d.device.Load().(string); device != testDevice {
		t.Errorf("Hello's device ID = %q, want the key's %q", device, testDevice)
	}
	if want := filepath.Join(cacheRoot, "flarefs", "service", testDevice); got.cacheDir != want {
		t.Errorf("cache folder = %q, want %q", got.cacheDir, want)
	}
	for _, dir := range []string{filepath.Join(cacheRoot, "flarefs"), got.cacheDir} {
		if _, err := os.Stat(filepath.Join(dir, device.FileName)); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("a Device ID was made in %s: %v", dir, err)
		}
	}
	if !strings.Contains(stderr.String(), `credential="service key"`) {
		t.Errorf("the log doesn't say a service key was used:\n%s", stderr.String())
	}
	if strings.Contains(stderr.String(), testKey) {
		t.Errorf("the key was logged:\n%s", stderr.String())
	}
}

// TestRunMountServiceKeyRefused checks that a refused service key ends the
// mount with errServiceKeyRefused, which exits with exitKeyRefused, whether
// the server refuses it at the start or once the mount is serving.
func TestRunMountServiceKeyRefused(t *testing.T) {
	refusing := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "The sign-in was revoked", http.StatusUnauthorized)
	}))
	defer refusing.Close()
	tests := []struct {
		name  string
		setup func(env *environment)
	}{
		{
			name: "at the start",
			setup: func(env *environment) {
				env.newDialer = func(cfg mountConfig) session.Dialer {
					cfg.server, _ = url.Parse(refusing.URL)
					return webSocketDialer(cfg)
				}
			},
		},
		{
			name: "while serving",
			setup: func(env *environment) {
				env.serve = func(ctx context.Context, cfg mountConfig, _ *volume.FS, _ *slog.Logger, _ opObserver) error {
					// As the dialer does when the server answers a reconnect with 401.
					if _, err := cfg.keys.Refresh(ctx, testKey); !errors.Is(err, session.ErrRejected) {
						t.Errorf("Refresh = %v, want ErrRejected", err)
					}
					<-ctx.Done()
					return nil
				}
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			env := keyEnv(map[string]string{serviceKeyEnv: testKey}, nil, &bytes.Buffer{})
			env.userCacheDir = func() (string, error) { return t.TempDir(), nil }
			tt.setup(&env)
			err := run(t.Context(), []string{"mount", "--reconnect-timeout", "2s", "https://flarefs.example.com", "home", "/mnt"}, env)
			if !errors.Is(err, errServiceKeyRefused) {
				t.Fatalf("err = %v, want errServiceKeyRefused", err)
			}
			if got := exitStatus(err); got != exitKeyRefused {
				t.Errorf("exit status = %d, want %d", got, exitKeyRefused)
			}
		})
	}
}

// TestRunMountServiceKeyIgnoresConfigCacheDir checks that a mount with a
// service key keeps its caches apart even when the config file, which is
// a person's, names a cache folder for the Volume, and that --cache-dir on
// the command line is still used.
func TestRunMountServiceKeyIgnoresConfigCacheDir(t *testing.T) {
	tests := []struct {
		name        string
		commandLine bool
	}{
		{name: "from the config file"},
		{name: "on the command line", commandLine: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			env := keyEnv(map[string]string{serviceKeyEnv: testKey}, nil, &bytes.Buffer{})
			cacheRoot, configRoot := t.TempDir(), t.TempDir()
			configured := filepath.Join(t.TempDir(), "person")
			env.userCacheDir = func() (string, error) { return cacheRoot, nil }
			env.userConfigDir = func() (string, error) { return configRoot, nil }
			if err := os.MkdirAll(filepath.Join(configRoot, "flarefs"), 0o700); err != nil {
				t.Fatal(err)
			}
			config := `{"volumes":{"home":{"cache-dir":` + strconv.Quote(configured) + `}}}`
			if err := os.WriteFile(filepath.Join(configRoot, "flarefs", configFileName), []byte(config), 0o600); err != nil {
				t.Fatal(err)
			}
			var got string
			env.newDialer = func(cfg mountConfig) session.Dialer {
				got = cfg.cacheDir
				return &helloDialer{}
			}
			args := []string{"mount"}
			want := filepath.Join(cacheRoot, "flarefs", "service", testDevice)
			if tt.commandLine {
				want = filepath.Join(t.TempDir(), "ci")
				args = append(args, "--cache-dir", want)
			}
			args = append(args, "https://flarefs.example.com", "home", "/mnt")
			if err := run(t.Context(), args, env); !errors.Is(err, errNotImplemented) {
				t.Fatalf("err = %v, want the mount reached", err)
			}
			if got != want {
				t.Errorf("cache folder = %q, want %q", got, want)
			}
		})
	}
}

// TestRunHistoryServiceKeyRefused checks that history exits with
// exitKeyRefused when the server refuses its service key.
func TestRunHistoryServiceKeyRefused(t *testing.T) {
	refusing := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "The sign-in was revoked", http.StatusUnauthorized)
	}))
	defer refusing.Close()
	env := keyEnv(map[string]string{serviceKeyEnv: testKey}, nil, &bytes.Buffer{})
	env.newDialer = func(cfg mountConfig) session.Dialer {
		cfg.server, _ = url.Parse(refusing.URL)
		return webSocketDialer(cfg)
	}
	err := run(t.Context(), []string{"history", "https://flarefs.example.com", "home", "a.txt"}, env)
	if !errors.Is(err, errServiceKeyRefused) {
		t.Fatalf("err = %v, want errServiceKeyRefused", err)
	}
	if got := exitStatus(err); got != exitKeyRefused {
		t.Errorf("exit status = %d, want %d", got, exitKeyRefused)
	}
}

// TestRunHistoryWithServiceKey checks that history sends a service key as
// its bearer token and names the key's Device in its Hello.
func TestRunHistoryWithServiceKey(t *testing.T) {
	env := keyEnv(map[string]string{serviceKeyEnv: testKey}, nil, &bytes.Buffer{})
	cacheRoot := t.TempDir()
	env.userCacheDir = func() (string, error) { return cacheRoot, nil }
	d := &helloDialer{}
	var got mountConfig
	env.newDialer = func(cfg mountConfig) session.Dialer {
		got = cfg
		return d
	}
	// The stand-in server answers only Hello, so the listing itself fails.
	_ = run(t.Context(), []string{"history", "https://flarefs.example.com", "home", "a.txt"}, env)
	if got.keys == nil || got.token != "" || got.tokens != nil {
		t.Fatalf("dialled with keys %v, token %q, sign-in %v; want the service key alone", got.keys, got.token, got.tokens)
	}
	if device, _ := d.device.Load().(string); device != testDevice {
		t.Errorf("Hello's device ID = %q, want the key's %q", device, testDevice)
	}
	if _, err := os.Stat(filepath.Join(cacheRoot, "flarefs", device.FileName)); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("a Device ID was made: %v", err)
	}
}

func TestExitStatus(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want int
	}{
		{name: "a refused service key", err: errServiceKeyRefused, want: exitKeyRefused},
		{name: "a refused service key, wrapped", err: errors.Join(errors.New("opening a session"), errServiceKeyRefused), want: exitKeyRefused},
		{name: "anything else", err: session.ErrRejected, want: 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := exitStatus(tt.err); got != tt.want {
				t.Errorf("exitStatus(%v) = %d, want %d", tt.err, got, tt.want)
			}
		})
	}
}
