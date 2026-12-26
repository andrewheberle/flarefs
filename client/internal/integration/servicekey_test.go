//go:build integration

package integration

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"
)

// serviceAccount is the service account the Volume lets in (ADR 0036).
const serviceAccount = "integration"

// adminTimeout bounds each admin request, so a server that stops answering
// fails the test rather than hanging it.
const adminTimeout = 30 * time.Second

// issueKey makes a service account with one scope, which is deleted when the
// test ends, and returns its key.
func issueKey(t *testing.T, name, scope string) string {
	t.Helper()
	var issued struct {
		Key struct {
			Key string `json:"key"`
		} `json:"key"`
	}
	b := admin(t.Context(), t, http.MethodPost, "service-accounts", map[string]any{"name": name, "scopes": []string{scope}, "days": 1}, http.StatusCreated)
	if err := json.Unmarshal(b, &issued); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		// Not t.Context, which has ended by the time a cleanup runs.
		admin(context.Background(), t, http.MethodDelete, "service-accounts/"+name, nil, http.StatusOK)
	})
	return issued.Key.Key
}

// admin calls the admin route at path with body, if it isn't nil, and
// returns the answer's body, failing the test unless its status is want.
func admin(ctx context.Context, t *testing.T, method, path string, body any, want int) []byte {
	t.Helper()
	return adminAt(ctx, t, env.server, method, path, body, want)
}

// adminAt is admin on the server at addr.
func adminAt(ctx context.Context, t *testing.T, addr, method, path string, body any, want int) []byte {
	t.Helper()
	ctx, cancel := context.WithTimeout(ctx, adminTimeout)
	defer cancel()
	var r io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		r = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, "http://"+addr+"/v1/admin/"+path, r)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+env.adminToken)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != want {
		t.Fatalf("%s %s = %s, want %d: %s", method, path, resp.Status, want, b)
	}
	return b
}

// TestServiceKey issues a service account through the admin routes, mounts
// the Volume with its key, reads and writes a file, and checks that the
// mount ends, with the status that says not to restart it, once the
// account is revoked.
func TestServiceKey(t *testing.T) {
	var issued struct {
		Account struct {
			Device string `json:"device"`
		} `json:"account"`
		Key struct {
			Key string `json:"key"`
		} `json:"key"`
	}
	b := admin(t.Context(), t, http.MethodPost, "service-accounts", map[string]any{"name": serviceAccount, "scopes": []string{"client"}, "days": 1}, http.StatusCreated)
	if err := json.Unmarshal(b, &issued); err != nil {
		t.Fatal(err)
	}
	revoked := false
	t.Cleanup(func() {
		if !revoked {
			// Not t.Context, which has ended by the time a cleanup runs.
			admin(context.Background(), t, http.MethodDelete, "service-accounts/"+serviceAccount, nil, http.StatusOK)
		}
	})
	if !strings.HasPrefix(issued.Key.Key, "flarefs_sa_"+issued.Account.Device+"_") {
		t.Fatalf("the key doesn't name the account's Device %s", issued.Account.Device)
	}

	dir, point, extra := newMountpoint(t)
	// No sign-in and no shared token: only the key, from the environment,
	// and a config folder of its own, so a developer's config file can't
	// change the mount.
	var environ []string
	for _, v := range os.Environ() {
		if !strings.HasPrefix(v, "FLAREFS_") && !strings.HasPrefix(v, "XDG_CONFIG_HOME=") {
			environ = append(environ, v)
		}
	}
	environ = append(environ, "FLAREFS_SERVICE_KEY="+issued.Key.Key, "XDG_CONFIG_HOME="+t.TempDir())
	m := mountOn(t, env.proxy.addr(), "", dir, point, extra, environ, nil)
	if !strings.Contains(m.logText(), `credential="service key"`) {
		t.Errorf("the mount doesn't say it used the service key:\n%s", m.logText())
	}
	if strings.Contains(m.logText(), issued.Key.Key) {
		t.Errorf("the mount logged the key")
	}

	name := fmt.Sprintf("service-key-%d.txt", time.Now().UnixNano())
	want := randomBytes(100 << 10)
	if err := writeFile(m.path(name), want); err != nil {
		t.Fatalf("writing through the mount: %v", err)
	}
	// Read back from the server, past the mount's own caches.
	other := startMount(t, "")
	eventually(t, 10*time.Second, "the file reaches another mount", func() bool { return contentIs(other.path(name), want) })
	if !contentIs(m.path(name), want) {
		t.Fatal("the mount reads back something else")
	}

	admin(t.Context(), t, http.MethodDelete, "service-accounts/"+serviceAccount, nil, http.StatusOK)
	revoked = true
	select {
	case <-m.done:
	case <-time.After(30 * time.Second):
		t.Fatalf("the mount still runs 30 s after its account was revoked:\n%s", m.logText())
	}
	if got := m.cmd.ProcessState.ExitCode(); got != 77 {
		t.Errorf("the mount exited with %d, want 77:\n%s", got, m.logText())
	}
	if !strings.Contains(m.logText(), "the service key was refused") {
		t.Errorf("the log doesn't say the key was refused:\n%s", m.logText())
	}
}
