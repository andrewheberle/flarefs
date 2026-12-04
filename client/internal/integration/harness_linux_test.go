//go:build integration && linux

package integration

import (
	"crypto/rand"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

const exeSuffix = ""

// platformEnv is the proxy the Linux tests mount through, which adds
// latency and injects faults.
type platformEnv struct {
	proxy *proxy
}

// setUpPlatform puts the proxy in front of wrangler dev.
func setUpPlatform() error {
	var err error
	env.proxy, err = newProxy(env.server, 30*time.Millisecond)
	return err
}

// tearDownPlatform stops the proxy.
func tearDownPlatform() {
	if env.proxy != nil {
		env.proxy.close()
	}
}

// startMount mounts the Volume through the proxy, with its cache in cache
// (a new one if empty), and unmounts it when the test ends.
func startMount(t *testing.T, cache string, flags ...string) *mount {
	t.Helper()
	return startMountAt(t, env.proxy.addr(), cache, flags...)
}

func (m *mount) path(name string) string { return filepath.Join(m.dir, name) }

// wranglerCommand runs the server's wrangler with args.
func wranglerCommand(server string, args ...string) *exec.Cmd {
	return exec.Command(filepath.Join(server, "node_modules", ".bin", "wrangler"), args...)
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

// randomBytes returns n random bytes.
func randomBytes(n int) []byte {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return b
}

// writeFile writes b to path through the mount, and closes it, which
// commits.
func writeFile(path string, b []byte) error {
	return os.WriteFile(path, b, 0o644)
}

// contentIs reports whether path holds want.
func contentIs(path string, want []byte) bool {
	b, err := os.ReadFile(path)
	return err == nil && string(b) == string(want)
}
