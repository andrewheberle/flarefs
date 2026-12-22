//go:build integration && windows

package integration

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"syscall"
	"testing"

	"github.com/andrewheberle/flarefs/client/internal/credential"
	"github.com/andrewheberle/flarefs/client/internal/device"
	"github.com/andrewheberle/flarefs/client/internal/userdir"
	"golang.org/x/sys/windows"
)

const exeSuffix = ".exe"

// wranglerCommand runs the server's wrangler with args, through node, as
// node_modules\.bin holds only scripts for cmd.exe.
func wranglerCommand(server string, args ...string) *exec.Cmd {
	return exec.Command("node", append([]string{filepath.Join(server, "node_modules", "wrangler", "bin", "wrangler.js")}, args...)...)
}

// passthrough is the profile of the passthroughs: it adds nothing.
var passthrough = profile{name: "passthrough"}

// signIns holds the harness's Credential Manager entries, and the
// passthroughs that give each Device's mounts a server address of their
// own.
var signIns struct {
	mu sync.Mutex
	// passthroughs are by Device ID and the address they forward to.
	passthroughs map[string]*proxy
	// keys are the entries storeSignIn stored, which tearDownSignIns removes.
	keys map[string]bool
}

// mountServer returns the address a mount of the Device whose ID is kept
// in cache dials for the server at addr: a passthrough of the Device's own
// in front of addr. Credential Manager holds one sign-in for each server
// address, for this user, so mounts of two Devices at one address would
// share an entry, and a mount that read it again to renew, as after a 401,
// would take up the other Device's sign-in. The passthrough adds no delay,
// and faults the proxy behind it injects still reach the mount.
func mountServer(t *testing.T, addr, cache string) string {
	t.Helper()
	id, err := device.ID(t.Context(), cache)
	if err != nil {
		t.Fatal(err)
	}
	signIns.mu.Lock()
	defer signIns.mu.Unlock()
	key := id + " " + addr
	p, ok := signIns.passthroughs[key]
	if !ok {
		if p, err = newProxy(addr, passthrough); err != nil {
			t.Fatal(err)
		}
		if signIns.passthroughs == nil {
			signIns.passthroughs = map[string]*proxy{}
		}
		signIns.passthroughs[key] = p
	}
	return p.addr()
}

// proxyHops returns the proxies mounts' traffic passes: env.proxy, and the
// passthroughs in front of it, or of another server.
func proxyHops() []*proxy {
	signIns.mu.Lock()
	defer signIns.mu.Unlock()
	hops := []*proxy{env.proxy}
	for _, p := range signIns.passthroughs {
		hops = append(hops, p)
	}
	return hops
}

// storeSignIn stores signIn for the server at addr where a mount reads it,
// as flarefs login would: in Credential Manager, under the entry for addr,
// which mountServer makes the Device's own. The entries stay until
// tearDownSignIns, so a running mount can always store a renewal.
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

// tearDownSignIns closes the passthroughs, and removes the entries
// storeSignIn stored.
func tearDownSignIns() {
	signIns.mu.Lock()
	defer signIns.mu.Unlock()
	for _, p := range signIns.passthroughs {
		p.close()
	}
	store, err := keyringStore()
	if err != nil {
		return
	}
	for key := range signIns.keys {
		_ = store.Delete(key)
	}
}

// forgetSignIn drops the harness's sign-in for the Device whose ID is kept
// in cache, as after flarefs logout revokes it, so a later mount of that
// Device signs in again rather than using a revoked one.
func forgetSignIn(t *testing.T, cache string) {
	t.Helper()
	// It runs in a cleanup, after t.Context is cancelled.
	id, err := device.ID(context.Background(), cache)
	if err != nil {
		t.Error(err)
		return
	}
	env.mu.Lock()
	defer env.mu.Unlock()
	delete(env.signIns, id)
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
