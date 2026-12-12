package main

import (
	"slices"
	"testing"
)

func TestBrowserCommand(t *testing.T) {
	const address = "https://flarefs.example.com/authorize?a=1&b=2"
	tests := []struct {
		name     string
		goos     string
		env      map[string]string
		wantName string
		wantArgs []string
		wantErr  bool
	}{
		{name: "windows", goos: "windows", wantName: "rundll32", wantArgs: []string{"url.dll,FileProtocolHandler", address}},
		{name: "macOS", goos: "darwin", wantName: "open", wantArgs: []string{address}},
		{name: "X11", goos: "linux", env: map[string]string{"DISPLAY": ":0"}, wantName: "xdg-open", wantArgs: []string{address}},
		{name: "Wayland", goos: "linux", env: map[string]string{"WAYLAND_DISPLAY": "wayland-0"}, wantName: "xdg-open", wantArgs: []string{address}},
		{name: "no display", goos: "linux", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			name, args, err := browserCommand(tt.goos, func(k string) string { return tt.env[k] }, address)
			if tt.wantErr {
				if err == nil {
					t.Errorf("browserCommand = %q %q, want an error", name, args)
				}
				return
			}
			if err != nil || name != tt.wantName || !slices.Equal(args, tt.wantArgs) {
				t.Errorf("browserCommand = %q %q, %v; want %q %q", name, args, err, tt.wantName, tt.wantArgs)
			}
		})
	}
}
