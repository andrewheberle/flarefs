//go:build integration

package integration

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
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

// TestServiceKeyRefusedInUse checks that a mount whose key is revoked while
// files on it are open refuses every call, unmounts by itself once they're
// closed, and leaves what it couldn't save to the next mount with another key
// of the same account (#929).
func TestServiceKeyRefusedInUse(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("an unmount on Windows doesn't wait for open files")
	}
	type key struct {
		ID  string `json:"id"`
		Key string `json:"key"`
	}
	var issued struct {
		Key key `json:"key"`
	}
	issue := func(path string, body map[string]any) key {
		t.Helper()
		if err := json.Unmarshal(admin(t.Context(), t, http.MethodPost, path, body, http.StatusCreated), &issued); err != nil {
			t.Fatal(err)
		}
		return issued.Key
	}
	first := issue("service-accounts", map[string]any{"name": serviceAccount, "scopes": []string{"client"}, "days": 1})
	t.Cleanup(func() {
		// Not t.Context, which has ended by the time a cleanup runs.
		admin(context.Background(), t, http.MethodDelete, "service-accounts/"+serviceAccount, nil, http.StatusOK)
	})
	second := issue("service-accounts/"+serviceAccount+"/keys", map[string]any{"days": 1})

	config := t.TempDir()
	environ := func(k key) []string {
		return append(os.Environ(), "FLAREFS_SERVICE_KEY="+k.Key, "XDG_CONFIG_HOME="+config)
	}
	dir, point, extra := newMountpoint(t)
	m := mountOn(t, env.proxy.addr(), "", dir, point, extra, environ(first), nil)

	stamp := time.Now().UnixNano()
	read, cached := fmt.Sprintf("in-use-read-%d.bin", stamp), fmt.Sprintf("in-use-cached-%d.bin", stamp)
	want := randomBytes(300 << 10)
	for _, name := range []string{read, cached} {
		if err := writeFile(m.path(name), want); err != nil {
			t.Fatal(err)
		}
		if !contentIs(m.path(name), want) {
			t.Fatalf("%s doesn't hold what was written", name)
		}
	}
	open, err := os.Open(m.path(read))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = open.Close() }()
	if _, err := io.Copy(io.Discard, open); err != nil {
		t.Fatal(err)
	}
	unsaved := fmt.Sprintf("in-use-unsaved-%d", stamp)
	f, err := os.Create(m.path(unsaved + ".txt"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	if _, err := f.Write(want); err != nil {
		t.Fatal(err)
	}

	admin(t.Context(), t, http.MethodDelete, "service-accounts/"+serviceAccount+"/keys/"+first.ID, nil, http.StatusOK)
	eventually(t, 30*time.Second, "the key being refused", func() bool { return strings.Contains(m.logText(), "the service key was refused") })
	if err := f.Sync(); !errors.Is(err, fs.ErrPermission) {
		t.Errorf("saving a file once the key was refused = %v, want access denied", err)
	}
	_ = f.Close()
	refusesAll(t, m, cached)
	eventually(t, 5*time.Second, "reads of the open file being refused", func() bool {
		_, err := open.ReadAt(make([]byte, 100), 0)
		// Some Linux kernels make any failure to fill their cache EIO.
		return errors.Is(err, fs.ErrPermission) || errors.Is(err, syscall.EIO)
	})
	// Past the first tries to unmount.
	time.Sleep(5 * time.Second)
	refusesAll(t, m, cached)

	_ = open.Close()
	exitsWith(t, m, 77)
	log := m.logText()
	if n := strings.Count(log, "can't unmount while files are in use"); n != 1 {
		t.Errorf("the log warns %d times that files are in use, want once", n)
	}
	if strings.Contains(log, "flarefs login") {
		t.Error("the log says to sign in again, which doesn't help")
	}

	m = mountOn(t, env.proxy.addr(), m.cache, dir, point, extra, environ(second), nil)
	found, err := filepath.Glob(m.path(unsaved + " (* unsaved changes *).txt"))
	if err != nil || len(found) != 1 || !contentIs(found[0], want) {
		t.Errorf("Recovered copies %q, %v; want one, of the change that couldn't be saved", found, err)
	}
}

// TestInterruptWhileInUse checks that a mount stopped with Ctrl-C while a file
// on it is open ends once the file is closed.
func TestInterruptWhileInUse(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("an unmount on Windows doesn't wait for open files")
	}
	m := startMount(t, "")
	name := m.path(fmt.Sprintf("interrupted-%d.txt", time.Now().UnixNano()))
	want := []byte("saved after Ctrl-C")
	f, err := os.Create(name)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	if err := m.cmd.Process.Signal(os.Interrupt); err != nil {
		t.Fatal(err)
	}
	eventually(t, 10*time.Second, "the failed unmount being logged", func() bool {
		return strings.Contains(m.logText(), "can't unmount while files are in use")
	})
	// It goes on as before until then.
	if _, err := f.Write(want); err != nil {
		t.Error(err)
	}
	if err := f.Close(); err != nil {
		t.Errorf("saving after Ctrl-C = %v", err)
	}
	exitsWith(t, m, 0)
	other := startMount(t, "")
	if !contentIs(other.path(filepath.Base(name)), want) {
		t.Error("another mount doesn't see the save made after Ctrl-C")
	}
}

// TestInterruptedMountDetached checks that a stopped mount whose folder is
// detached from it, with a file still open, leaves the next mount there alone.
func TestInterruptedMountDetached(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("an unmount on Windows doesn't wait for open files")
	}
	m := startMount(t, "")
	f, err := os.Create(m.path(fmt.Sprintf("detached-%d.txt", time.Now().UnixNano())))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	if err := m.cmd.Process.Signal(os.Interrupt); err != nil {
		t.Fatal(err)
	}
	eventually(t, 10*time.Second, "the failed unmount being logged", func() bool {
		return strings.Contains(m.logText(), "can't unmount while files are in use")
	})
	m.clear()
	next := mountOn(t, env.proxy.addr(), "", m.dir, m.point, m.extra, nil, nil)
	// Long enough for the first to have tried again.
	select {
	case <-next.done:
		t.Errorf("the first mount unmounted the next one:\n%s", next.logText())
	case <-time.After(5 * time.Second):
	}
	_ = f.Close()
	exitsWith(t, m, 0)
	if _, err := os.ReadDir(next.dir); err != nil {
		t.Errorf("the next mount = %v once the first has ended", err)
	}
}

// exitsWith waits for m to end by itself, and checks its exit status.
func exitsWith(t *testing.T, m *mount, status int) {
	t.Helper()
	select {
	case <-m.done:
	case <-time.After(15 * time.Second):
		t.Fatalf("the mount still runs 15 s after its files were closed:\n%s", m.logText())
	}
	if got := m.cmd.ProcessState.ExitCode(); got != status {
		t.Errorf("the mount exited with %d, want %d", got, status)
	}
}
