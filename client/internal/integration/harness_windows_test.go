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

	"github.com/andrewheberle/flarefs/client/internal/credential"
	"github.com/andrewheberle/flarefs/client/internal/userdir"
	"golang.org/x/sys/windows"
)

const exeSuffix = ".exe"

// wranglerCommand runs the server's wrangler with args, through node, as
// node_modules\.bin holds only scripts for cmd.exe.
func wranglerCommand(server string, args ...string) *exec.Cmd {
	return exec.Command("node", append([]string{filepath.Join(server, "node_modules", "wrangler", "bin", "wrangler.js")}, args...)...)
}

// storeSignIn stores signIn for the server at addr where a mount reads it,
// as flarefs login would: in Credential Manager, which holds one sign-in a
// server for this user, so it replaces another Device's. A running mount
// reads it again only to renew its sign-in, which signedIn's margin keeps
// from happening during a test. It's removed when the test ends.
func storeSignIn(t *testing.T, addr, signIn string) []string {
	t.Helper()
	dir, err := userdir.ConfigDir()
	if err != nil {
		t.Fatal(err)
	}
	store := credential.KeyringStore{Service: "flarefs", LockPath: filepath.Join(dir, "flarefs", "credentials.lock")}
	key := credential.Key(&url.URL{Scheme: "http", Host: addr})
	if err := store.Set(key, signIn); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Delete(key) })
	return nil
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
