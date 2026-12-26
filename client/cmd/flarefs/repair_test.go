package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/andrewheberle/flarefs/client/internal/backup"
)

func TestNewRepairConfig(t *testing.T) {
	const token = "the-admin-token"
	const server = "https://flarefs.example.com"
	args := []string{"/backups/dev"}
	withToken := map[string]string{adminTokenEnv: token}
	tests := []struct {
		name    string
		args    []string
		vars    map[string]string
		flags   repairFlags
		wantErr string
	}{
		{name: "a token from the environment", args: args, vars: withToken, flags: repairFlags{server: server, dryRun: true}},
		{name: "a token from a file", args: args, flags: repairFlags{server: server, adminTokenFile: "/token"}},
		{name: "a file from Notepad", args: args, flags: repairFlags{server: server, adminTokenFile: "/bom"}},
		{name: "a local server without HTTPS", args: args, vars: withToken, flags: repairFlags{server: "http://127.0.0.1:8787"}},
		{name: "no folder", vars: withToken, flags: repairFlags{server: server}, wantErr: "got 0 arguments"},
		{name: "an empty folder", args: []string{""}, vars: withToken, flags: repairFlags{server: server}, wantErr: "folder is empty"},
		{name: "no token", args: args, flags: repairFlags{server: server}, wantErr: "needs the server's admin token"},
		{name: "an empty file", args: args, vars: withToken, flags: repairFlags{server: server, adminTokenFile: "/empty"}, wantErr: "/empty doesn't hold"},
		{name: "a file that isn't there", args: args, vars: withToken, flags: repairFlags{server: server, adminTokenFile: "/nope"}, wantErr: "reading the admin token file"},
		{name: "a token of two lines", args: args, vars: map[string]string{adminTokenEnv: "secret-value\nanother"}, flags: repairFlags{server: server}, wantErr: adminTokenEnv + " doesn't hold"},
		{name: "a server without HTTPS", args: args, vars: withToken, flags: repairFlags{server: "http://flarefs.example.com"}, wantErr: "must start with https://"},
		{name: "a server that isn't one", args: args, vars: withToken, flags: repairFlags{server: "nope"}, wantErr: "server URL"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			files := map[string]string{"/token": token + "\n", "/bom": "\xEF\xBB\xBF" + token + "\r\n", "/empty": ""}
			cfg, err := newRepairConfig(tt.args, tt.flags, keyEnv(tt.vars, files, &bytes.Buffer{}))
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("err = %v, want one mentioning %q", err, tt.wantErr)
				}
				if strings.Contains(err.Error(), "secret-value") {
					t.Errorf("the error quotes the token: %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if cfg.place.folder != "/backups/dev" || cfg.token != token || cfg.server.String() != tt.flags.server || cfg.dryRun != tt.flags.dryRun || cfg.concurrency != 8 {
				t.Errorf("config %+v", cfg)
			}
		})
	}
}

// TestRepairCommand runs the command on a Backup of one chunk, written by
// hand, against a server that lists it as lost.
func TestRepairCommand(t *testing.T) {
	const token = "the-admin-token"
	name := strings.Repeat("ab", 32)
	tests := []struct {
		name string
		// answer is what the server answers the chunk with.
		answer   int
		token    string
		noServer bool
		dryRun   bool
		want     string
		// announced is what it says before its first request.
		announced string
		wantErr   string
		status    int
		requests  int32
	}{
		{name: "repaired", answer: http.StatusCreated, token: token, announced: "Repairing the Volume dev at http://", want: "lost chunks 1, repaired 1, bytes 6, no longer lost 0, lacking in the Backup 0, kept by the bucket lock 0", requests: 2},
		{name: "a dry run", answer: http.StatusCreated, token: token, dryRun: true, announced: "Dry run of repairing the Volume dev at http://", want: "can be repaired 1", requests: 1},
		{name: "locked", answer: http.StatusLocked, token: token, announced: "Repairing the Volume dev at http://", want: "for 7 days", wantErr: backup.ErrUnrepaired.Error(), status: 65, requests: 2},
		{name: "no longer lost", answer: http.StatusConflict, token: token, announced: "Repairing the Volume dev at http://", want: "repaired 0, bytes 0, no longer lost 1,", requests: 2},
		{name: "refused", token: "another", announced: "Repairing the Volume dev at http://", wantErr: "refused the admin token", status: 77, requests: 1},
		{name: "no server", token: token, noServer: true, wantErr: "with --server: the Backup's folder names https://recorded.example.com", status: 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var requests atomic.Int32
			var out, notes bytes.Buffer
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				// The command writes nothing while it waits for this answer.
				if requests.Add(1) == 1 && !strings.HasPrefix(notes.String(), tt.announced) {
					t.Errorf("before its first request, it said %q, want %q", notes.String(), tt.announced)
				}
				switch {
				case r.Header.Get("Authorization") != "Bearer "+token:
					w.WriteHeader(http.StatusUnauthorized)
				case r.Method == http.MethodPut:
					w.WriteHeader(tt.answer)
				default:
					_ = json.NewEncoder(w).Encode(map[string]any{"key": "k", "chunks": []map[string]string{{"name": name, "ref": "r"}}, "next": nil})
				}
			}))
			defer server.Close()
			dir := t.TempDir()
			for file, content := range map[string]string{
				"backup.json":         `{"format": 1, "server": "https://recorded.example.com", "volume": "dev", "key_id": "k"}`,
				"chunks/ab/" + name:   "sealed",
				"checksums/r1.sha256": fmt.Sprintf("%x  chunks/ab/%s\n", sha256.Sum256([]byte("sealed")), name),
			} {
				file = filepath.Join(dir, filepath.FromSlash(file))
				if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(file, []byte(content), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			args := []string{"repair", dir}
			if !tt.noServer {
				args = append(args, "--server", server.URL)
			}
			if tt.dryRun {
				args = append(args, "--dry-run")
			}
			env := keyEnv(map[string]string{adminTokenEnv: tt.token}, nil, &notes)
			env.stdout = &out
			err := run(t.Context(), args, env)
			if tt.wantErr == "" {
				if err != nil {
					t.Fatal(err)
				}
			} else if err == nil || !strings.Contains(err.Error(), tt.wantErr) || exitStatus(err) != tt.status {
				t.Fatalf("err = %v, with the status %d, want one mentioning %q, and %d", err, exitStatus(err), tt.wantErr, tt.status)
			}
			if !strings.Contains(out.String(), tt.want) {
				t.Errorf("it printed %q, want %q in it", out.String(), tt.want)
			}
			if got := requests.Load(); got != tt.requests {
				t.Errorf("it made %d requests, want %d", got, tt.requests)
			}
			if text := fmt.Sprint(out.String(), notes.String(), err); strings.Contains(text, tt.token) {
				t.Errorf("it printed the token: %s", text)
			}
		})
	}
}

// TestPrintRepairedWhenStopped checks that a repair that stopped early
// doesn't look finished.
func TestPrintRepairedWhenStopped(t *testing.T) {
	server, err := url.Parse("https://flarefs.example.com")
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := printRepaired(&out, repairConfig{server: server}, "dev", backup.Repaired{Lost: 3, Repaired: 2, Bytes: 10, NotLost: 1}, true); err != nil {
		t.Fatal(err)
	}
	want := "Stopped partway: Repaired the Volume dev at https://flarefs.example.com: lost chunks it got to 3, repaired 2, bytes 10, no longer lost 1, lacking in the Backup 0, kept by the bucket lock 0\n"
	if out.String() != want {
		t.Errorf("it printed %q, want %q", out.String(), want)
	}
}
