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

// deleteLandsWithin is how long after a delete through a mount returns the
// server may still not have it: no time, as it waits for the server's reply.
const deleteLandsWithin = 0

// wranglerCommand runs the server's wrangler with args.
func wranglerCommand(server string, args ...string) *exec.Cmd {
	return exec.Command(filepath.Join(server, "node_modules", ".bin", "wrangler"), args...)
}

// isolateState has every client the tests run keep the Device's ID under
// tmp, so they leave the user's own alone.
func isolateState(tmp string) error {
	return os.Setenv("XDG_STATE_HOME", filepath.Join(tmp, "device-state"))
}

// clientFolders returns the folders every client of this account shares: none,
// as ownSignIns gives a test's clients folders of their own.
func clientFolders() ([]string, error) { return nil, nil }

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

// ownSignIns returns an environment whose clients are a Device of their own,
// with nothing signed in, and the store flarefs login keeps its sign-ins in.
func ownSignIns(t *testing.T, _ string) ([]string, signInStore) {
	t.Helper()
	config := t.TempDir()
	// The cache folder too, or an ID an earlier version left in the user's
	// would be carried over.
	return append(os.Environ(), "XDG_CONFIG_HOME="+config, "XDG_STATE_HOME="+t.TempDir(), "XDG_CACHE_HOME="+t.TempDir()),
		credential.FileStore{Path: filepath.Join(config, "flarefs", "credentials.json")}
}
