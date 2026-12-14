//go:build integration && windows

package integration

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
	"unsafe"

	"github.com/andrewheberle/flarefs/client/internal/config"
	"github.com/andrewheberle/flarefs/client/internal/userdir"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// launcherEnv names the variable that lets TestLauncher run. It changes the
// machine's WinFsp Launcher registration, and the user's stored sign-in and
// config file, so it runs only where that's wanted, as in CI.
const launcherEnv = "FLAREFS_INTEGRATION_LAUNCHER"

// launcherKey is the flarefs class's registration with the WinFsp Launcher.
const launcherKey = `SOFTWARE\WOW6432Node\WinFsp\Services\flarefs`

// TestLauncher mounts the Volume as a user would through the WinFsp Launcher
// (ADR 0032, #259): it registers the class with contrib/windows' script,
// stores a sign-in, maps \\flarefs\<volume> to a drive
// letter with net use, reads and writes a file, checks that another local
// account can't stop the mount, and disconnects. It stores the sign-in as
// flarefs login would, for the Device in the user's cache folder, which the
// Launcher's child uses.
func TestLauncher(t *testing.T) {
	if os.Getenv(launcherEnv) == "" {
		t.Skipf("%s is unset: this test changes the machine's WinFsp Launcher registration and the user's stored sign-in", launcherEnv)
	}
	if !windows.GetCurrentProcessToken().IsElevated() {
		t.Skip("registering with the WinFsp Launcher needs an elevated test")
	}

	registerLauncher(t)
	server := "http://" + env.server
	keepConfigFile(t)
	// The log a Launcher child writes by default, from its own offset, so
	// a log left by an earlier run doesn't count.
	cacheDir, err := userdir.CacheDir()
	if err != nil {
		t.Fatal(err)
	}
	// The Launcher's child dials the server the config file names, so its
	// sign-in is stored for that address rather than a passthrough's, and
	// the server made the default, as flarefs login does.
	userCache := filepath.Join(cacheDir, "flarefs")
	storeSignIn(t, env.server, signedIn(t, userCache))
	configDir, err := userdir.ConfigDir()
	if err != nil {
		t.Fatal(err)
	}
	if err := config.SetServer(filepath.Join(configDir, "flarefs", "config.json"), server); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		flarefs(t, "", "logout", server)
		forgetSignIn(t, userCache)
	})
	logPath := filepath.Join(cacheDir, "flarefs", "logs", volume+".log")
	var logStart int64
	if info, err := os.Stat(logPath); err == nil {
		logStart = info.Size()
	}
	logText := func() string {
		b, _ := os.ReadFile(logPath)
		if int64(len(b)) < logStart {
			return string(b)
		}
		return string(b[logStart:])
	}
	defer func() {
		if t.Failed() {
			t.Logf("--- the Launcher child's log, %s:\n%s", logPath, logText())
		}
	}()

	_, drive, _ := newMountpoint(t)
	unc := `\\flarefs\` + volume
	if out, err := exec.Command("net", "use", drive, unc, "/persistent:no").CombinedOutput(); err != nil {
		t.Fatalf("net use %s %s: %v\n%s", drive, unc, err, out)
	}
	mapped := true
	t.Cleanup(func() {
		if mapped {
			_ = exec.Command("net", "use", drive, "/delete", "/y").Run()
		}
	})
	eventually(t, 10*time.Second, "the mounted line in the log", func() bool {
		return strings.Contains(logText(), "msg=mounted")
	})

	path := drive + `\launcher.txt`
	want := randomBytes(100 << 10)
	if err := writeFile(path, want); err != nil {
		t.Fatalf("writing %s: %v", path, err)
	}
	if !contentIs(path, want) {
		t.Fatalf("%s doesn't hold what was written", path)
	}
	if !contentIs(unc+`\launcher.txt`, want) {
		t.Fatalf("%s doesn't hold what was written through %s", unc, drive)
	}

	other := newLocalUser(t)
	err = as(t, other, func() error { return launcherStop("flarefs", volume) })
	if !errors.Is(err, windows.ERROR_ACCESS_DENIED) {
		t.Errorf("stopping the mount as another local user = %v, want access denied", err)
	}
	if !contentIs(path, want) {
		t.Fatalf("%s is gone after another user tried to stop the mount", path)
	}

	if out, err := exec.Command("net", "use", drive, "/delete", "/y").CombinedOutput(); err != nil {
		t.Fatalf("net use %s /delete: %v\n%s", drive, err, out)
	}
	mapped = false
	eventually(t, 10*time.Second, "the mount stopping cleanly", func() bool {
		return strings.Contains(logText(), "msg=unmounted")
	})
	if _, err := os.Stat(drive + `\`); err == nil {
		t.Errorf("%s is still there after net use /delete", drive)
	}
}

// registerLauncher registers the client built for the tests as the flarefs
// class with contrib/windows' script, checks what it wrote, and unregisters
// it with the script when the test ends.
func registerLauncher(t *testing.T) {
	t.Helper()
	script, err := filepath.Abs(filepath.Join("..", "..", "contrib", "windows", "flarefs-launcher.ps1"))
	if err != nil {
		t.Fatal(err)
	}
	// Windows PowerShell, which every Windows has, rather than pwsh.
	ps := func(args ...string) {
		t.Helper()
		cmd := exec.Command("powershell.exe", append([]string{"-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-File", script}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%s %s: %v\n%s", filepath.Base(script), strings.Join(args, " "), err, out)
		}
	}
	ps("-Executable", env.bin)
	t.Cleanup(func() {
		ps("-Uninstall")
		if k, err := registry.OpenKey(registry.LOCAL_MACHINE, launcherKey, registry.QUERY_VALUE); err == nil {
			_ = k.Close()
			t.Error("the flarefs class is still registered after -Uninstall")
		}
	})

	k, err := registry.OpenKey(registry.LOCAL_MACHINE, launcherKey, registry.QUERY_VALUE)
	if err != nil {
		t.Fatalf("opening the registration: %v", err)
	}
	defer func() { _ = k.Close() }()
	for name, want := range map[string]string{
		"Executable":  env.bin,
		"CommandLine": "mount %1 %2",
		"RunAs":       ".",
		"Security":    "D:P(A;;RP;;;WD)",
	} {
		if got, _, err := k.GetStringValue(name); err != nil || !strings.EqualFold(got, want) {
			t.Errorf("%s = %q, %v; want %q", name, got, err, want)
		}
	}
	for name, want := range map[string]uint64{"Recovery": 1, "Credentials": 0} {
		if got, _, err := k.GetIntegerValue(name); err != nil || got != want {
			t.Errorf("%s = %d, %v; want %d", name, got, err, want)
		}
	}
}

// keepConfigFile renames the user's config file to a backup beside it, so
// the mount can't take a server or flags from a section of it, and renames
// it back when the test ends, failing the test if it can't. flarefs login
// then writes a new one, with its server as the default. A backup left by
// an earlier run fails the test rather than being overwritten.
func keepConfigFile(t *testing.T) {
	t.Helper()
	dir, err := userdir.ConfigDir()
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "flarefs", "config.json")
	backup := path + ".flarefs-test-backup"
	if _, err := os.Lstat(backup); err == nil {
		t.Fatalf("%s exists, left by an earlier run: move it back to %s, or remove it", backup, path)
	} else if !errors.Is(err, fs.ErrNotExist) {
		t.Fatal(err)
	}
	err = os.Rename(path, backup)
	existed := err == nil
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("moving the config file aside: %v", err)
	}
	t.Cleanup(func() {
		// The config file the test wrote.
		if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("removing the test's config file %s: %v", path, err)
			if existed {
				t.Errorf("the user's config file is still at %s", backup)
			}
			return
		}
		if existed {
			if err := os.Rename(backup, path); err != nil {
				t.Errorf("putting the user's config file back: %v; it's still at %s", err, backup)
			}
		}
	})
}

// flarefs runs the client with args and stdin.
func flarefs(t *testing.T, stdin string, args ...string) {
	t.Helper()
	cmd := exec.Command(env.bin, args...)
	cmd.Stdin = strings.NewReader(stdin)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("flarefs %s: %v\n%s", strings.Join(args, " "), err, out)
	}
}

// launcherStop asks the WinFsp Launcher to stop the instance of class, as
// launchctl's stop does, through the WinFsp DLL's FspLaunchStop. It returns
// the Launcher's error, such as ERROR_ACCESS_DENIED.
func launcherStop(class, instance string) error {
	dll, err := winfspDLL()
	if err != nil {
		return err
	}
	c, err := windows.UTF16PtrFromString(class)
	if err != nil {
		return err
	}
	i, err := windows.UTF16PtrFromString(instance)
	if err != nil {
		return err
	}
	var launcherErr uint32
	status, _, _ := dll.NewProc("FspLaunchStop").Call(uintptr(unsafe.Pointer(c)), uintptr(unsafe.Pointer(i)), uintptr(unsafe.Pointer(&launcherErr)))
	if status != 0 {
		return fmt.Errorf("FspLaunchStop: %w", windows.NTStatus(status))
	}
	if launcherErr != 0 {
		return fmt.Errorf("the Launcher: %w", windows.Errno(launcherErr))
	}
	return nil
}

// winfspDLL finds the WinFsp DLL for this architecture where WinFsp's
// installer records its folder.
func winfspDLL() (*windows.LazyDLL, error) {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, `SOFTWARE\WOW6432Node\WinFsp`, registry.QUERY_VALUE)
	if err != nil {
		return nil, fmt.Errorf("finding WinFsp: %w", err)
	}
	defer func() { _ = k.Close() }()
	dir, _, err := k.GetStringValue("InstallDir")
	if err != nil {
		return nil, fmt.Errorf("finding WinFsp's folder: %w", err)
	}
	arch := map[string]string{"amd64": "x64", "arm64": "a64", "386": "x86"}[runtime.GOARCH]
	return windows.NewLazyDLL(filepath.Join(dir, "bin", "winfsp-"+arch+".dll")), nil
}
