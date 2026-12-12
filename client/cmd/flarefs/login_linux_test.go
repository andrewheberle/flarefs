package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// openPTY opens a pseudo-terminal, returning its controlling side and the
// terminal a program reads from.
func openPTY(t *testing.T) (ptmx, tty *os.File) {
	t.Helper()
	ptmx, err := os.OpenFile("/dev/ptmx", os.O_RDWR, 0)
	if err != nil {
		t.Skipf("no pseudo-terminals: %v", err)
	}
	t.Cleanup(func() { _ = ptmx.Close() })
	fd := int(ptmx.Fd()) //nolint:gosec // a file descriptor fits in an int.
	if err := unix.IoctlSetPointerInt(fd, unix.TIOCSPTLCK, 0); err != nil {
		t.Fatalf("unlocking the pseudo-terminal: %v", err)
	}
	n, err := unix.IoctlGetInt(fd, unix.TIOCGPTN)
	if err != nil {
		t.Fatalf("naming the pseudo-terminal: %v", err)
	}
	tty, err = os.OpenFile(fmt.Sprintf("/dev/pts/%d", n), os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = tty.Close() })
	return ptmx, tty
}

// echoes reports whether tty echoes what's typed, as it does unless a
// program has changed its mode.
func echoes(t *testing.T, tty *os.File) bool {
	t.Helper()
	termios, err := unix.IoctlGetTermios(int(tty.Fd()), unix.TCGETS) //nolint:gosec // a file descriptor fits in an int.
	if err != nil {
		t.Fatal(err)
	}
	return termios.Lflag&unix.ECHO != 0
}

func TestReadTerminalPassword(t *testing.T) {
	tests := []struct {
		name string
		// typed is what's typed, after a pause; "" types nothing.
		typed string
		// cancelAfter cancels the context after that long; 0 never.
		cancelAfter time.Duration
		want        string
		wantErr     error
	}{
		{name: "a line", typed: "a-token\r", want: "a-token"},
		{name: "a line edited", typed: "a-tokem\x7fn\r", want: "a-token"},
		{name: "Ctrl-C", typed: "a-tok\x03", wantErr: errTokenCancelled},
		{name: "Ctrl-D", typed: "\x04", wantErr: errTokenCancelled},
		{name: "cancelled at once", cancelAfter: time.Nanosecond, wantErr: context.Canceled},
		{name: "cancelled while waiting", cancelAfter: 50 * time.Millisecond, wantErr: context.Canceled},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ptmx, tty := openPTY(t)
			if !echoes(t, tty) {
				t.Fatal("a new terminal doesn't echo")
			}
			// Drain what the read writes, so it never blocks on output.
			go func() { _, _ = io.Copy(io.Discard, ptmx) }()
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			if tt.cancelAfter > 0 {
				time.AfterFunc(tt.cancelAfter, cancel)
			}
			if tt.typed != "" {
				time.AfterFunc(50*time.Millisecond, func() { _, _ = ptmx.WriteString(tt.typed) })
			}
			got, err := readTerminalPassword(ctx, tty, tty)
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("err = %v, want %v", err, tt.wantErr)
			}
			if string(got) != tt.want {
				t.Errorf("read %q, want %q", got, tt.want)
			}
			// What the read left behind mustn't change the terminal after
			// it returned.
			time.Sleep(50 * time.Millisecond)
			if !echoes(t, tty) {
				t.Error("the terminal was left without echo")
			}
		})
	}
}
