//go:build !windows

package main

import (
	"fmt"
	"os"
	"os/exec"
	"strings"
	"syscall"
)

// newMountpoint makes the folder dir to mount on.
func newMountpoint(dir string, _ []string) (mountpoint, error) {
	if err := os.Mkdir(dir, 0o700); err != nil {
		return mountpoint{}, fmt.Errorf("making a mountpoint: %w", err)
	}
	return mountpoint{dir: dir, arg: dir, made: dir}, nil
}

// ownProcessGroup has cmd start in a process group of its own.
func ownProcessGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}

// interrupt asks a mount to unmount and end.
func interrupt(p *os.Process) error { return p.Signal(os.Interrupt) }

// clearMountpoint detaches what a mount that didn't end cleanly leaves. It
// fails if there's nothing, as when the mount never came up.
func clearMountpoint(p mountpoint) {
	_ = exec.Command("fusermount3", "-u", "-z", p.dir).Run()
}

// mountHint adds to why, which a mount ended with, what to check if it's
// FUSE that failed.
func mountHint(why string) string {
	if strings.HasPrefix(why, "mounting ") {
		return why + " (mounting needs FUSE: check that /dev/fuse is there, and fusermount3, from the fuse3 package)"
	}
	return why
}
