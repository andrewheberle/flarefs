package main

import (
	"context"
	"os/exec"
	"syscall"
)

// shellCommand runs line with cmd.exe. cmd.exe parses its own command
// line, and doesn't understand the backslash-escaped quotes Go writes
// around an argument, so the line goes to it as written: /S takes off
// the outer quotes and leaves the rest alone.
func shellCommand(ctx context.Context, line string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, "cmd")
	cmd.SysProcAttr = &syscall.SysProcAttr{CmdLine: `cmd /S /C "` + line + `"`}
	return cmd
}
