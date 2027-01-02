package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
	"syscall"

	"golang.org/x/sys/windows"
)

// newMountpoint picks a free drive letter that isn't in taken, and a UNC name
// of its own, as WinFsp refuses a second mount with the same one.
func newMountpoint(_ string, taken []string) (mountpoint, error) {
	used, err := windows.GetLogicalDrives()
	if err != nil {
		return mountpoint{}, fmt.Errorf("looking for a free drive letter: %w", err)
	}
	for c := 'Z'; c >= 'D'; c-- {
		drive := string(c) + ":"
		if used&(1<<(c-'A')) != 0 || slices.Contains(taken, drive) {
			continue
		}
		return mountpoint{dir: drive + `\`, arg: drive, flags: []string{"--unc-name", "flarefs-bench-" + strings.ToLower(string(c))}}, nil
	}
	return mountpoint{}, errors.New("no free drive letter to mount on")
}

// ownProcessGroup has cmd start in a process group of its own, which a
// CTRL_BREAK_EVENT can be sent to.
func ownProcessGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: syscall.CREATE_NEW_PROCESS_GROUP}
}

// interrupt asks a mount to unmount and end: it takes Ctrl-Break as Ctrl-C.
func interrupt(p *os.Process) error {
	return windows.GenerateConsoleCtrlEvent(windows.CTRL_BREAK_EVENT, uint32(p.Pid))
}

// clearMountpoint has nothing to do: WinFsp removes a mount when its process
// ends.
func clearMountpoint(mountpoint) {}

// mountHint adds to why, which a mount ended with, what to check if it's
// WinFsp that failed.
func mountHint(why string) string {
	if strings.HasPrefix(why, "mounting with WinFsp ") {
		return why + " (check that WinFsp is installed)"
	}
	return why
}
