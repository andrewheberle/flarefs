//go:build integration

package integration

import (
	"os/exec"
	"syscall"
	"testing"
)

// interruptGroup interrupts cmd's whole process group, as Ctrl-C in a terminal
// does.
func interruptGroup(t *testing.T, cmd *exec.Cmd) {
	t.Helper()
	if err := syscall.Kill(-cmd.Process.Pid, syscall.SIGINT); err != nil {
		t.Fatal(err)
	}
}
