//go:build integration

package integration

import (
	"os/exec"
	"testing"

	"golang.org/x/sys/windows"
)

// interruptGroup interrupts cmd's whole process group. Only Ctrl-Break can be
// sent to one, and Go takes it as Ctrl-C.
func interruptGroup(t *testing.T, cmd *exec.Cmd) {
	t.Helper()
	if err := windows.GenerateConsoleCtrlEvent(windows.CTRL_BREAK_EVENT, uint32(cmd.Process.Pid)); err != nil {
		t.Fatal(err)
	}
}
