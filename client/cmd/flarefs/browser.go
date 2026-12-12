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
	name, args, err := browserCommand(runtime.GOOS, os.Getenv, address)
	if err != nil {
		return err
	}
	cmd := exec.Command(name, args...)
	if err := cmd.Start(); err != nil {
		return err
	}
	// Reaped in the background: some openers wait for the browser.
	go func() { _ = cmd.Wait() }()
	return nil
}

// browserCommand returns the command that opens address in a browser on
// goos.
func browserCommand(goos string, getenv func(string) string, address string) (string, []string, error) {
	switch goos {
	case "windows":
		// Not through cmd.exe, which would read the & in the address.
		return "rundll32", []string{"url.dll,FileProtocolHandler", address}, nil
	case "darwin":
		return "open", []string{address}, nil
	default:
		if getenv("DISPLAY") == "" && getenv("WAYLAND_DISPLAY") == "" {
			return "", nil, errors.New("no display to open a browser on")
		}
		return "xdg-open", []string{address}, nil
	}
}
