package main

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"runtime"
)

// openBrowser opens address in the user's browser, returning once the
// opener has started. It fails on Linux without a display, so the address
// is printed for the user to open elsewhere.
func openBrowser(_ context.Context, address string) error {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		// Not through cmd.exe, which would read the & in the address.
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", address)
	case "darwin":
		cmd = exec.Command("open", address)
	default:
		if os.Getenv("DISPLAY") == "" && os.Getenv("WAYLAND_DISPLAY") == "" {
			return errors.New("no display to open a browser on")
		}
		cmd = exec.Command("xdg-open", address)
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	// Reaped in the background: some openers wait for the browser.
	go func() { _ = cmd.Wait() }()
	return nil
}
