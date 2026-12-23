package main

import (
	"bytes"
	"io/fs"
	"strings"
	"testing"
)

func TestParseServerURL(t *testing.T) {
	tests := []struct {
		raw     string
		wantErr string
	}{
		{raw: "https://flarefs.example.com"},
		{raw: "https://192.168.1.2:8443/"},
		{raw: "http://localhost:8787"},
		{raw: "http://127.0.0.1:8787/"},
		{raw: "http://127.1.2.3"},
		{raw: "http://[::1]:8787"},
		{raw: "http://flarefs.example.com", wantErr: "must start with https://, as http://"},
		{raw: "HTTP://flarefs.example.com", wantErr: "must start with https://, as http://"},
		{raw: "http://192.168.1.2:8787", wantErr: "must start with https://, as http://"},
		{raw: "http://0.0.0.0:8787", wantErr: "must start with https://, as http://"},
		// Names that only start or end like this machine's.
		{raw: "http://127.0.0.1.example.com", wantErr: "must start with https://, as http://"},
		{raw: "http://localhost.example.com", wantErr: "must start with https://, as http://"},
		{raw: "ftp://flarefs.example.com", wantErr: "must start with https://"},
		{raw: "https://", wantErr: "has no host"},
		{raw: "https://flarefs.example.com/v1", wantErr: "only a scheme and host"},
	}
	for _, tt := range tests {
		t.Run(tt.raw, func(t *testing.T) {
			u, err := parseServerURL(tt.raw)
			if tt.wantErr == "" {
				if err != nil || u.String() != strings.TrimSuffix(tt.raw, "/") {
					t.Errorf("parseServerURL() = %v, %v", u, err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("err = %v, want one mentioning %q", err, tt.wantErr)
			}
			if got := exitStatus(err); got != exitBadServer {
				t.Errorf("exit status = %d, want %d", got, exitBadServer)
			}
		})
	}
}

// TestCommandsRefusePlainHTTP checks that each command that sends a
// credential refuses an http server on another machine, before it reads the
// credential, and takes one on this machine.
func TestCommandsRefusePlainHTTP(t *testing.T) {
	for _, tt := range []struct {
		name string
		args func(server string) []string
	}{
		{"mount", func(s string) []string { return []string{"mount", "--service-key-file", "key", s, "home", "/mnt"} }},
		{"history", func(s string) []string { return []string{"history", "--service-key-file", "key", s, "home", "a.txt"} }},
		{"holders", func(s string) []string { return []string{"holders", "--service-key-file", "key", s, "home", "a.txt"} }},
		{"backup run", func(s string) []string {
			return []string{"backup", "run", "--service-key-file", "key", s, "home", "/backup"}
		}},
		{"repair", func(s string) []string {
			return []string{"repair", "--admin-token-file", "key", "--server", s, "/backup"}
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			for server, wantRead := range map[string]bool{"http://flarefs.example.com": false, "http://127.0.0.1:1": true} {
				read := false
				env := fakeEnv(false, &bytes.Buffer{})
				env.readFile = func(string) ([]byte, error) {
					read = true
					return nil, fs.ErrPermission
				}
				err := run(t.Context(), tt.args(server), env)
				if err == nil || read != wantRead {
					t.Errorf("%s: err = %v, credential read %v, want %v", server, err, read, wantRead)
				}
				if got := exitStatus(err); (got == exitBadServer) == wantRead {
					t.Errorf("%s: exit status = %d for %v", server, got, err)
				}
			}
		})
	}
}

// TestLoginRefusesPlainHTTP checks that login sends nothing to an http server
// on another machine, and stores nothing.
func TestLoginRefusesPlainHTTP(t *testing.T) {
	store := memStore{}
	requests := countRequests(t)
	env := signInEnv(t, t.TempDir(), store, &bytes.Buffer{}, &bytes.Buffer{})
	err := run(t.Context(), []string{"login", "http://flarefs.example.com"}, env)
	if err == nil || exitStatus(err) != exitBadServer {
		t.Errorf("login = %v, want the server URL refused", err)
	}
	if n := requests.Load(); n != 0 || len(store) != 0 {
		t.Errorf("sent %d requests and stored %v, want none", n, store)
	}
}
