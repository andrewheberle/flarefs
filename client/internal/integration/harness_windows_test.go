//go:build integration && windows

package integration

import (
	"fmt"
	"os/exec"
	"path/filepath"
	"sync"
	"syscall"
	"testing"

	"golang.org/x/sys/windows"
)

const exeSuffix = ".exe"

// platformEnv adds nothing on Windows: the share checks mount the server
// directly.
type platformEnv struct{}

func setUpPlatform() error { return nil }

func tearDownPlatform() {}

// wranglerCommand runs the server's wrangler with args, through node, as
// node_modules\.bin holds only scripts for cmd.exe.
func wranglerCommand(server string, args ...string) *exec.Cmd {
	return exec.Command("node", append([]string{filepath.Join(server, "node_modules", "wrangler", "bin", "wrangler.js")}, args...)...)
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
