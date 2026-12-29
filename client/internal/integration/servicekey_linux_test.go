//go:build integration && linux

package integration

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// These are for Linux alone, as an unmount on Windows doesn't wait for open
// files.

// TestServiceKeyRefusedInUse checks that a mount whose key is revoked while
// files on it are open refuses every call, unmounts by itself once they're
// closed, and leaves what it couldn't save to the next mount with another key
// of the same account (#929).
func TestServiceKeyRefusedInUse(t *testing.T) {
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
	m := startMount(t, "")
	name := m.path(fmt.Sprintf("interrupted-%d.txt", time.Now().UnixNano()))
	want := []byte("saved after Ctrl-C")
	f, err := os.Create(name)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	interruptInUse(t, m)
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

// TestInterruptedMountFollowsSignIn checks that a mount stopped with Ctrl-C
// while files on it are open still follows its sign-in, whether that ended
// before the stop or after: it refuses every call, goes on after flarefs login,
// saves what it couldn't, and ends once the files are closed (#975).
func TestInterruptedMountFollowsSignIn(t *testing.T) {
	addr, _, _ := startOwnServer(t, "interrupted-sign-in", fmt.Sprintf("FLAREFS_ACCESS_TOKEN_TTL:%d", shortTokenTTL))
	server := "http://" + addr
	environ, store := ownSignIns(t, server)
	logIn(t, environ, server)
	mount := func(t *testing.T) *mount {
		t.Helper()
		dir, point, extra := newMountpoint(t)
		return mountOn(t, addr, "", dir, point, extra, environ, nil)
	}
	for i, tt := range []struct {
		name         string
		stoppedFirst bool
	}{
		{"signed out before the stop", false},
		{"signed out after the stop", true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			m := mount(t)
			want := randomBytes(300 << 10)
			read := fmt.Sprintf("read-%d.bin", i)
			if err := writeFile(m.path(read), want); err != nil {
				t.Fatal(err)
			}
			if !contentIs(m.path(read), want) {
				t.Fatal("the file doesn't hold what was written")
			}
			create := func(name string) *os.File {
				t.Helper()
				f, err := os.Create(m.path(name))
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = f.Close() })
				if _, err := f.Write(want); err != nil {
					t.Fatal(err)
				}
				return f
			}
			// One stays open throughout, and one is closed while Signed out.
			openName, closedName := fmt.Sprintf("open-%d.bin", i), fmt.Sprintf("closed-%d.bin", i)
			open, closed := create(openName), create(closedName)

			if tt.stoppedFirst {
				interruptInUse(t, m)
			}
			revokeGrants(t, server)
			if err := open.Sync(); !errors.Is(err, fs.ErrPermission) {
				t.Errorf("saving a file once signed out = %v, want access denied", err)
			}
			_ = closed.Close()
			refusesAll(t, m, read)
			saysToSignIn(t, m)
			if !tt.stoppedFirst {
				interruptInUse(t, m)
			}

			logIn(t, environ, server)
			resumesAfterLogin(t, m)
			if !contentIs(m.path(read), want) {
				t.Error("the mount doesn't read its file once signed in again")
			}
			if err := open.Sync(); err != nil {
				t.Errorf("saving the file still open once signed in again: %v", err)
			}
			other := mount(t)
			for _, name := range []string{openName, closedName} {
				eventually(t, 20*time.Second, "the save of "+name, func() bool { return contentIs(other.path(name), want) })
			}
			if err := open.Close(); err != nil {
				t.Errorf("closing the last open file: %v", err)
			}
			exitsWith(t, m, 0)
		})
	}

	// Its first Session opens only after the stop, and does what waited for
	// one.
	t.Run("refused at the start", func(t *testing.T) {
		m := mount(t)
		f, err := os.Create(m.path("crashed.txt"))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.Write([]byte("not saved")); err != nil {
			t.Fatal(err)
		}
		m.kill()
		_ = f.Close()

		revokeGrants(t, server)
		expire(t, store, addr)
		m = mountOn(t, addr, m.cache, m.dir, m.point, m.extra, environ, nil)
		// Nothing can be opened for reading, so this holds the folder alone,
		// as a program does whose current folder it is.
		dir, err := unix.Open(m.dir, unix.O_PATH|unix.O_CLOEXEC, 0)
		if err != nil {
			t.Fatal(err)
		}
		held := os.NewFile(uintptr(dir), m.dir)
		defer func() { _ = held.Close() }()
		interruptInUse(t, m)
		saysToSignIn(t, m)

		logIn(t, environ, server)
		resumesAfterLogin(t, m)
		found, err := filepath.Glob(m.path("crashed (* unsaved changes *).txt"))
		if err != nil || len(found) != 1 || !contentIs(found[0], []byte("not saved")) {
			t.Errorf("Recovered copies %q, %v; want one, of the change the crash left", found, err)
		}
		_ = held.Close()
		exitsWith(t, m, 0)
	})
}

// TestInterruptedMountDetached checks that a stopped mount whose folder is
// detached from it, with a file still open, leaves the next mount there alone.
func TestInterruptedMountDetached(t *testing.T) {
	m := startMount(t, "")
	f, err := os.Create(m.path(fmt.Sprintf("detached-%d.txt", time.Now().UnixNano())))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	interruptInUse(t, m)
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

// interruptInUse stops m with Ctrl-C while something on it is in use, and
// waits for it to find that it can't unmount.
func interruptInUse(t *testing.T, m *mount) {
	t.Helper()
	if err := m.cmd.Process.Signal(os.Interrupt); err != nil {
		t.Fatal(err)
	}
	eventually(t, 10*time.Second, "the failed unmount being logged", func() bool {
		return strings.Contains(m.logText(), "can't unmount while files are in use")
	})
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
