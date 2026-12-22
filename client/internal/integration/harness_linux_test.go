//go:build integration && linux

package integration

import (
	"errors"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/andrewheberle/flarefs/client/internal/credential"
)

const exeSuffix = ""

// wranglerCommand runs the server's wrangler with args.
func wranglerCommand(server string, args ...string) *exec.Cmd {
	return exec.Command(filepath.Join(server, "node_modules", ".bin", "wrangler"), args...)
}

// mountServer returns the address a mount of the Device whose ID is kept
// in cache dials for the server at addr: addr itself, as each mount on
// Linux has a credentials file of its own.
func mountServer(_ *testing.T, addr, _ string) string {
	return addr
}

// proxyHops returns the proxies mounts' traffic passes: only env.proxy.
func proxyHops() []*proxy { return []*proxy{env.proxy} }

// tearDownSignIns removes what storeSignIn stored: nothing, as each mount's
// credentials file is in a temporary folder of the test's.
func tearDownSignIns() {}

// storeSignIn stores signIn for the server at addr where a mount reads it,
// as flarefs login would: in credentials.json in a config folder of its
// own, which the environment it returns names, so a developer's config
// file can't change the mount either.
func storeSignIn(t *testing.T, addr, signIn string) []string {
	t.Helper()
	home := t.TempDir()
	store := credential.FileStore{Path: filepath.Join(home, "flarefs", "credentials.json")}
	if err := store.Set(credential.Key(&url.URL{Scheme: "http", Host: addr}), signIn); err != nil {
		t.Fatal(err)
	}
	return []string{"XDG_CONFIG_HOME=" + home}
}

// newProcessGroup starts cmd in a process group of its own.
func newProcessGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}

// killTree kills the process group pid leads.
func killTree(pid int) {
	_ = syscall.Kill(-pid, syscall.SIGKILL)
}

// newMountpoint returns an empty folder to mount on.
func newMountpoint(t *testing.T) (dir, point string, flags []string) {
	t.Helper()
	dir = t.TempDir()
	return dir, dir, nil
}

// unmount asks the client to unmount.
func (m *mount) unmount() {
	_ = exec.Command("fusermount3", "-u", m.dir).Run()
}

// clear lazily unmounts whatever is left once the client has gone.
func (m *mount) clear() {
	_ = exec.Command("fusermount3", "-u", "-z", m.dir).Run()
}

// kill ends the client with SIGKILL, as a crash would, and clears the
// mountpoint it leaves behind.
func (m *mount) kill() {
	_ = m.cmd.Process.Signal(syscall.SIGKILL)
	<-m.done
	m.clear()
}

// saveFailsPastTimeout writes b to path while the connection stays down
// past --reconnect-timeout, and checks that the failed save is reported:
// on Linux, by close (FUSE flush) as EIO.
func saveFailsPastTimeout(t *testing.T, path string, b []byte) {
	t.Helper()
	if err := writeFile(path, b); !errors.Is(err, syscall.EIO) {
		t.Fatalf("saving across the outage = %v, want EIO", err)
	}
}

// saveAgain opens path and closes it, which commits what its Working copy
// holds, and reports whether that worked.
func saveAgain(path string) bool {
	f, err := os.OpenFile(path, os.O_WRONLY, 0)
	if err != nil {
		return false
	}
	return f.Close() == nil
}

// isBusy reports whether err is the refusal of an open, delete or rename
// of a file another Session has open for writing (ADR 0043): EBUSY.
func isBusy(err error) bool {
	return errors.Is(err, syscall.EBUSY)
}
