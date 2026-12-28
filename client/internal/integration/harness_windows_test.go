//go:build integration && windows

package integration

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/andrewheberle/flarefs/client/internal/credential"
	"github.com/andrewheberle/flarefs/client/internal/userdir"
	"golang.org/x/sys/windows"
)

const exeSuffix = ".exe"

// deleteLandsWithin is how long after a delete through a mount returns the
// server may still not have it. Windows' last close of a deleted file sends
// the Release that removes it and doesn't wait for the reply (#125), so a
// Session with another connection can ask first.
const deleteLandsWithin = 10 * time.Second

// wranglerCommand runs the server's wrangler with args, through node, as
// node_modules\.bin holds only scripts for cmd.exe.
func wranglerCommand(server string, args ...string) *exec.Cmd {
	return exec.Command("node", append([]string{filepath.Join(server, "node_modules", "wrangler", "bin", "wrangler.js")}, args...)...)
}

// signIns holds the harness's Credential Manager entries.
var signIns struct {
	mu sync.Mutex
	// keys are the entries storeSignIn stored, which tearDownSignIns removes.
	keys map[string]bool
}

// isolateState only notes which of clientFolders were there before the tests:
// the folder that holds the Device's ID can't be redirected, so the mounts are
// the user's own Device.
func isolateState(string) error {
	dirs, err := clientFolders()
	if err != nil {
		return err
	}
	foldersAtStart, err = present(dirs)
	return err
}

// clientFolders returns the folders every client of this account shares, as
// Windows has no way to give one its own: the default cache folder, with the
// Device ID in it, and the config folder.
func clientFolders() ([]string, error) {
	local, err := userdir.CacheDir()
	if err != nil {
		return nil, err
	}
	roaming, err := userdir.ConfigDir()
	if err != nil {
		return nil, err
	}
	return []string{filepath.Join(local, "flarefs"), filepath.Join(roaming, "flarefs")}, nil
}

// storeSignIn stores signIn for the server at addr where a mount reads it,
// as flarefs login would: in Credential Manager, under the entry for addr.
// The entries stay until tearDownSignIns, so a running mount can always
// store a renewal.
func storeSignIn(t *testing.T, addr, signIn string) []string {
	t.Helper()
	store, err := keyringStore()
	if err != nil {
		t.Fatal(err)
	}
	key := credential.Key(&url.URL{Scheme: "http", Host: addr})
	if err := store.Set(key, signIn); err != nil {
		t.Fatal(err)
	}
	signIns.mu.Lock()
	defer signIns.mu.Unlock()
	if signIns.keys == nil {
		signIns.keys = map[string]bool{}
	}
	signIns.keys[key] = true
	return nil
}

// tearDownSignIns removes the entries storeSignIn stored.
func tearDownSignIns() {
	signIns.mu.Lock()
	defer signIns.mu.Unlock()
	store, err := keyringStore()
	if err != nil {
		return
	}
	for key := range signIns.keys {
		_ = store.Delete(key)
	}
}

// forgetSignIn drops the mounts' sign-in, once something else has replaced
// or revoked it, such as flarefs login or logout on the same Device, so the
// next mount signs in again rather than using a revoked one.
func forgetSignIn() {
	env.mu.Lock()
	defer env.mu.Unlock()
	env.signIn = nil
}

// keyringStore is the store flarefs login keeps sign-ins in on Windows.
func keyringStore() (credential.KeyringStore, error) {
	dir, err := userdir.ConfigDir()
	if err != nil {
		return credential.KeyringStore{}, err
	}
	return credential.KeyringStore{Service: "flarefs", LockPath: filepath.Join(dir, "flarefs", "credentials.lock")}, nil
}

// newProcessGroup starts cmd in a process group of its own, which a
// CTRL_BREAK_EVENT can be sent to.
func newProcessGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: syscall.CREATE_NEW_PROCESS_GROUP}
}

// killTree kills pid and every process it started.
func killTree(pid int) {
	_ = exec.Command("taskkill", "/T", "/F", "/PID", fmt.Sprint(pid)).Run()
}

// drives holds the drive letters this process has handed out, as a mount
// may not show in GetLogicalDrives yet.
var drives struct {
	mu    sync.Mutex
	taken uint32
}

// newMountpoint returns a free drive letter to mount on, and a UNC name of
// its own: WinFsp refuses a second mount with the same one.
func newMountpoint(t *testing.T) (dir, point string, flags []string) {
	t.Helper()
	drives.mu.Lock()
	defer drives.mu.Unlock()
	used, err := windows.GetLogicalDrives()
	if err != nil {
		t.Fatal(err)
	}
	for i := 'Z' - 'A'; i >= 'D'-'A'; i-- {
		bit := uint32(1) << i
		if used&bit != 0 || drives.taken&bit != 0 {
			continue
		}
		drives.taken |= bit
		t.Cleanup(func() {
			drives.mu.Lock()
			drives.taken &^= bit
			drives.mu.Unlock()
		})
		point = string(rune('A'+i)) + ":"
		return point + `\`, point, []string{"--unc-name", fmt.Sprintf("%s-%c", volume, 'a'+i)}
	}
	t.Fatal("no free drive letter")
	return "", "", nil
}

// unmount sends the client Ctrl-Break, which it takes as Ctrl-C.
func (m *mount) unmount() {
	if err := windows.GenerateConsoleCtrlEvent(windows.CTRL_BREAK_EVENT, uint32(m.cmd.Process.Pid)); err != nil {
		m.t.Logf("sending Ctrl-Break: %v; killing the client", err)
		_ = m.cmd.Process.Kill()
	}
}

// clear has nothing to do: WinFsp removes a mount when its process ends.
func (m *mount) clear() {}

// kill ends the client at once, as a crash would. WinFsp removes the mount
// when its process ends.
func (m *mount) kill() {
	_ = m.cmd.Process.Kill()
	<-m.done
}

// saveFailsPastTimeout writes b to path while the connection stays down
// past --reconnect-timeout, and checks that the failed save is reported. A
// close can't fail on Windows, as WinFsp's Cleanup reports nothing, so the
// failure shows only at FlushFileBuffers, as ERROR_UNEXP_NET_ERR; the
// close that follows succeeds.
func saveFailsPastTimeout(t *testing.T, path string, b []byte) {
	t.Helper()
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.Write(b); err != nil {
		t.Fatal(err)
	}
	if err := f.Sync(); !errors.Is(err, windows.ERROR_UNEXP_NET_ERR) {
		t.Errorf("FlushFileBuffers across the outage = %v, want ERROR_UNEXP_NET_ERR", err)
	}
	if err := f.Close(); err != nil {
		t.Fatalf("closing after the failed save = %v, want success", err)
	}
}

// saveAgain opens path and flushes it, which commits what its Working copy
// holds, and reports whether that worked: on Windows only FlushFileBuffers
// can say.
func saveAgain(path string) bool {
	f, err := os.OpenFile(path, os.O_WRONLY, 0)
	if err != nil {
		return false
	}
	defer func() { _ = f.Close() }()
	return f.Sync() == nil
}

// isBusy reports whether err is the refusal of an open, delete or rename
// of a file another Session has open for writing (ADR 0043): a Sharing
// violation, or for a rename onto it, access denied (ADR 0007).
func isBusy(err error) bool {
	return errors.Is(err, windows.ERROR_SHARING_VIOLATION) || errors.Is(err, windows.ERROR_ACCESS_DENIED)
}

// ownSignIns returns the environment to run flarefs login for server in, and
// the store it keeps its sign-ins in. Its clients are the same Device as
// every other mount, so the sign-in replaces the harness's, which is made
// again after the test.
func ownSignIns(t *testing.T, server string) ([]string, signInStore) {
	t.Helper()
	store, err := keyringStore()
	if err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(server)
	if err != nil {
		t.Fatal(err)
	}
	remove := func() {
		forgetSignIn()
		if err := store.Delete(credential.Key(u)); err != nil && !errors.Is(err, credential.ErrNotFound) {
			t.Errorf("removing the test's sign-in: %v", err)
		}
	}
	remove()
	t.Cleanup(remove)
	return os.Environ(), store
}
