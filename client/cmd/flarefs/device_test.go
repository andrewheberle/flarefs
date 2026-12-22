package main

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/andrewheberle/flarefs/client/internal/device"
	"github.com/andrewheberle/flarefs/client/internal/session"
)

// TestMountsShareTheDevice checks that every mount says Hello as this
// machine's Device, whatever its cache folder and once its caches are
// deleted, and that only an ID in the default cache folder is carried over
// (#597).
func TestMountsShareTheDevice(t *testing.T) {
	const inDefault, inCustom = "0123456789abcdef0123456789abcdef", "fedcba9876543210fedcba9876543210"
	tests := []struct {
		name    string
		carried bool
	}{
		{name: "a new machine"},
		{name: "one with an ID in its default cache folder", carried: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cacheRoot, custom, state := t.TempDir(), t.TempDir(), t.TempDir()
			keep := func(dir, id string) {
				t.Helper()
				if err := os.MkdirAll(dir, 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(dir, device.FileName), []byte(id+"\n"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			keep(custom, inCustom)
			if tt.carried {
				keep(filepath.Join(cacheRoot, "flarefs"), inDefault)
			}
			hello := func(args ...string) string {
				t.Helper()
				env := fakeEnv(true, &bytes.Buffer{})
				env.userCacheDir = func() (string, error) { return cacheRoot, nil }
				env.stateDir = func() (string, error) { return state, nil }
				d := &helloDialer{}
				env.newDialer = func(mountConfig) session.Dialer { return d }
				err := run(t.Context(), append([]string{"mount", "https://flarefs.example.com", "home", "/mnt"}, args...), env)
				if !errors.Is(err, errNotImplemented) {
					t.Fatalf("err = %v, want the mount reached", err)
				}
				id, _ := d.device.Load().(string)
				return id
			}

			first := hello("--cache-dir", custom)
			switch {
			case first == inCustom:
				t.Error("the mount took the ID in its custom cache folder")
			case tt.carried && first != inDefault:
				t.Errorf("the mount's Device = %q, want the default cache folder's %q", first, inDefault)
			}
			if got := hello(); got != first {
				t.Errorf("with the default cache folder, the Device = %q, want %q", got, first)
			}
			if err := os.RemoveAll(filepath.Join(cacheRoot, "flarefs")); err != nil {
				t.Fatal(err)
			}
			if got := hello(); got != first {
				t.Errorf("with the default cache folder deleted, the Device = %q, want %q", got, first)
			}
			if b, err := os.ReadFile(filepath.Join(custom, device.FileName)); err != nil || string(b) != inCustom+"\n" {
				t.Errorf("the custom cache folder's ID is now %q, %v", b, err)
			}
		})
	}
}

// TestCacheDirIsOnlyForMounts checks that the commands that used a cache
// folder only to find the Device no longer take one.
func TestCacheDirIsOnlyForMounts(t *testing.T) {
	for _, args := range [][]string{
		{"login", "https://flarefs.example.com"},
		{"history", "https://flarefs.example.com", "home", "a.txt"},
		{"holders", "https://flarefs.example.com", "home", "a.txt"},
		{"restore", "/backup", "/", "--to-volume"},
	} {
		t.Run(args[0], func(t *testing.T) {
			err := run(t.Context(), append(args, "--cache-dir", t.TempDir()), fakeEnv(true, &bytes.Buffer{}))
			if err == nil || !strings.Contains(err.Error(), "unknown flag: --cache-dir") {
				t.Errorf("err = %v, want an unknown flag", err)
			}
		})
	}
}

// TestMachineDeviceFails checks that a machine with no state folder is an
// error, rather than a Device that changes at each run.
func TestMachineDeviceFails(t *testing.T) {
	env := fakeEnv(true, &bytes.Buffer{})
	env.stateDir = func() (string, error) { return "", errors.New("no home") }
	if id, err := machineDevice(t.Context(), env); err == nil || !strings.Contains(err.Error(), "finding the folder for the device ID") {
		t.Errorf("machineDevice() = %q, %v; want an error finding the folder", id, err)
	}
}

// TestMachineDeviceWithoutACacheFolder checks that a machine with no default
// cache folder to carry an ID over from still gets one.
func TestMachineDeviceWithoutACacheFolder(t *testing.T) {
	env := fakeEnv(true, &bytes.Buffer{})
	state := t.TempDir()
	env.stateDir = func() (string, error) { return state, nil }
	env.userCacheDir = func() (string, error) { return "", errors.New("no cache folder") }
	id, err := machineDevice(t.Context(), env)
	if err != nil {
		t.Fatal(err)
	}
	if again, err := machineDevice(t.Context(), env); err != nil || again != id {
		t.Errorf("a second machineDevice() = %q, %v; want %q", again, err, id)
	}
}
