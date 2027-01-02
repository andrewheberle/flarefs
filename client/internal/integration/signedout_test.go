//go:build integration

package integration

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/andrewheberle/flarefs/client/internal/credential"
	"github.com/andrewheberle/flarefs/client/internal/oauth"
)

// TestSignedOut checks that a mount whose sign-in ends stays mounted, Signed
// out, refusing every call, and goes on after flarefs login, with no remount
// (ADR 0044). It's on a server of its own whose access tokens last 60 s, so
// the mount finds out at its next call, and revoking a Grant there leaves the
// harness's sign-in alone.
func TestSignedOut(t *testing.T) {
	addr, _, _ := startOwnServer(t, "signed-out", fmt.Sprintf("FLAREFS_ACCESS_TOKEN_TTL:%d", shortTokenTTL))
	server := "http://" + addr
	environ, store := ownSignIns(t, server)
	logIn(t, environ, server)
	mount := func(t *testing.T, cache string) *mount {
		t.Helper()
		dir, point, extra := newMountpoint(t)
		return mountOn(t, addr, cache, dir, point, extra, environ, nil)
	}

	t.Run("revoked while mounted", func(t *testing.T) {
		m := mount(t, "")
		want := randomBytes(300 << 10)
		if err := writeFile(m.path("read.bin"), want); err != nil {
			t.Fatal(err)
		}
		if !contentIs(m.path("read.bin"), want) {
			t.Fatal("the file doesn't hold what was written")
		}
		f, err := os.Create(m.path("unsaved.bin"))
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = f.Close() }()
		if _, err := f.Write(want); err != nil {
			t.Fatal(err)
		}

		// The kernel has cached the content of a file that's open.
		open, err := os.Open(m.path("read.bin"))
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = open.Close() }()
		if _, err := io.Copy(io.Discard, open); err != nil {
			t.Fatal(err)
		}

		revokeGrants(t, server)
		if err := f.Sync(); !errors.Is(err, fs.ErrPermission) {
			t.Errorf("saving a file once signed out = %v, want access denied", err)
		}
		// Windows reports no failure at a close.
		_ = f.Close()
		refusesAll(t, m, "read.bin")
		saysToSignIn(t, m)
		eventually(t, 5*time.Second, "reads of a file already open being refused", func() bool {
			_, err := open.ReadAt(make([]byte, 100), 0)
			// Some Linux kernels make any failure to fill their cache EIO.
			return errors.Is(err, fs.ErrPermission) || runtime.GOOS == "linux" && errors.Is(err, syscall.EIO)
		})

		logIn(t, environ, server)
		resumesAfterLogin(t, m)
		if !contentIs(m.path("read.bin"), want) {
			t.Error("the mount doesn't read its file once signed in again")
		}
		if err := writeFile(m.path("after.txt"), []byte("after")); err != nil {
			t.Errorf("writing once signed in again: %v", err)
		}
		// Nothing here has touched the file since its close: another mount
		// finds that the first has saved it.
		other := mount(t, "")
		eventually(t, 20*time.Second, "the save made while Signed out", func() bool {
			return contentIs(other.path("unsaved.bin"), want)
		})
		if n := strings.Count(m.logText(), "msg=mounted"); n != 1 {
			t.Errorf("mounted %d times, want once", n)
		}
	})

	t.Run("refused at the start", func(t *testing.T) {
		// A crash leaves a change unsaved.
		m := mount(t, "")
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
		refusesAll(t, m, "read.bin")
		saysToSignIn(t, m)

		logIn(t, environ, server)
		resumesAfterLogin(t, m)
		found, err := filepath.Glob(m.path("crashed (* unsaved changes *).txt"))
		if err != nil || len(found) != 1 || !contentIs(found[0], []byte("not saved")) {
			t.Errorf("Recovered copies %q, %v; want one, of the change the crash left", found, err)
		}
	})

	t.Run("after flarefs logout", func(t *testing.T) {
		m := mount(t, "")
		cmd := exec.Command(env.bin, "logout", server)
		cmd.Env = environ
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("logout: %v\n%s", err, out)
		}
		refusesAll(t, m, "read.bin")
		saysToSignIn(t, m)
		logIn(t, environ, server)
		resumesAfterLogin(t, m)
	})
}

// TestExpiredSignIn checks that a mount whose sign-in has expired renews it
// before it answers from its caches (#943), though no call needs the server:
// its first read then shows what another Session changed meanwhile, and once
// the provider refuses the user, a cached read, open and listing are refused
// and the mount is Signed out. On Linux, the kernel's own caches last a second.
func TestExpiredSignIn(t *testing.T) {
	addr, _, _ := startOwnServer(t, "expired-sign-in", fmt.Sprintf("FLAREFS_ACCESS_TOKEN_TTL:%d", shortTokenTTL))
	server := "http://" + addr
	environ, _ := ownSignIns(t, server)
	logIn(t, environ, server)
	mount := func() *mount {
		t.Helper()
		dir, point, extra := newMountpoint(t)
		return mountOn(t, addr, "", dir, point, extra, environ, nil)
	}
	idle, other := mount(), mount()
	const name = "read.bin"
	first, second := randomBytes(300<<10), randomBytes(200<<10)
	cached := func(want []byte) {
		t.Helper()
		if _, err := os.ReadDir(idle.dir); err != nil {
			t.Fatal(err)
		}
		if !contentIs(idle.path(name), want) {
			t.Fatal("the file doesn't hold what was written")
		}
	}
	if err := writeFile(idle.path(name), first); err != nil {
		t.Fatal(err)
	}
	cached(first)

	time.Sleep((shortTokenTTL + 5) * time.Second)
	if err := writeFile(other.path(name), second); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(idle.path(name)); err != nil || !bytes.Equal(got, second) {
		t.Errorf("the first read after the expiry has %d bytes, %v; want the %d another mount saved meanwhile", len(got), err, len(second))
	}
	cached(second)

	env.provider.refuse()
	defer env.provider.allow()
	time.Sleep((shortTokenTTL + 5) * time.Second)
	if _, err := os.ReadFile(idle.path(name)); !errors.Is(err, fs.ErrPermission) {
		t.Errorf("the first read once the provider refuses the user = %v, want access denied", err)
	}
	refusesAll(t, idle, name)
	saysToSignIn(t, idle)
}

// TestSignedOutOffTheUsersList checks that a mount whose user is taken off the
// Volume's users list stays mounted with No access, refusing every call, and
// goes on once they're put back, with no remount and no new sign-in (ADR
// 0044).
func TestSignedOutOffTheUsersList(t *testing.T) {
	const name = "users-list"
	addr, key, stop := startOwnServer(t, name)
	server := "http://" + addr
	environ, _ := ownSignIns(t, server)
	logIn(t, environ, server)
	mount := func() *mount {
		t.Helper()
		dir, point, extra := newMountpoint(t)
		return mountOn(t, addr, "", dir, point, extra, environ, nil)
	}
	m := mount()
	want := randomBytes(300 << 10)
	if err := writeFile(m.path("read.bin"), want); err != nil {
		t.Fatal(err)
	}
	if !contentIs(m.path("read.bin"), want) {
		t.Fatal("the file doesn't hold what was written")
	}
	f, err := os.Create(m.path("unsaved.bin"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	if _, err := f.Write(want); err != nil {
		t.Fatal(err)
	}

	// Restarting the server stands in for a deploy.
	stop()
	stop = restartOwnServer(t, name, addr, key, fmt.Sprintf(`FLAREFS_VOLUMES:[{"id":%q,"label":"FlareFS dev","users":["someone-else@example.com"]}]`, volume))
	// The mount waits up to 10 s between reconnects, and its calls up to 30 s
	// for one.
	eventually(t, time.Minute, "the mount being refused", func() bool { return strings.Contains(m.logText(), `msg="no access: `) })
	if err := f.Sync(); !errors.Is(err, fs.ErrPermission) {
		t.Errorf("saving a file with No access = %v, want access denied", err)
	}
	// Windows reports no failure at a close.
	_ = f.Close()
	refusesAll(t, m, "read.bin")

	stop()
	restartOwnServer(t, name, addr, key)
	// It asks at most once a minute.
	took := eventually(t, 100*time.Second, "the mount going on once its user is back on the list", func() bool {
		_, err := os.ReadDir(m.dir)
		return err == nil
	})
	t.Logf("let in %s after the server was back", took.Round(time.Millisecond))
	if !contentIs(m.path("read.bin"), want) {
		t.Error("the mount doesn't read its file once let in again")
	}
	if err := writeFile(m.path("after.txt"), []byte("after")); err != nil {
		t.Errorf("writing once let in again: %v", err)
	}
	other := mount()
	eventually(t, 20*time.Second, "the save made with No access", func() bool {
		return contentIs(other.path("unsaved.bin"), want)
	})
	log := m.logText()
	if n := strings.Count(log, "msg=mounted"); n != 1 {
		t.Errorf("mounted %d times, want once", n)
	}
	// Errors of calls refused meanwhile, which may be logged too, start alike.
	if n := strings.Count(log, `msg="no access: `); n != 1 {
		t.Errorf("the log says %d times that access was lost, want once", n)
	}
	if strings.Contains(log, "flarefs login") {
		t.Error("the log says to sign in again, which doesn't help")
	}
}

// saysToSignIn checks that m's log says to run flarefs login.
func saysToSignIn(t *testing.T, m *mount) {
	t.Helper()
	if !strings.Contains(m.logText(), "flarefs login http://"+m.addr) {
		t.Errorf("the log doesn't say to run flarefs login:\n%s", m.logText())
	}
}

// refusesAll checks that m stays mounted and refuses every call but for the
// root's attributes, and name, a file in its root.
func refusesAll(t *testing.T, m *mount, name string) {
	t.Helper()
	// The kernel answers from its own caches for up to a second.
	eventually(t, 10*time.Second, "the mount refusing calls", func() bool {
		_, err := os.Stat(m.path(name))
		return errors.Is(err, fs.ErrPermission)
	})
	if _, err := os.ReadFile(m.path(name)); !errors.Is(err, fs.ErrPermission) {
		t.Errorf("reading a file while shut out = %v, want access denied", err)
	}
	if err := writeFile(m.path("refused.txt"), []byte("x")); !errors.Is(err, fs.ErrPermission) {
		t.Errorf("creating a file while shut out = %v, want access denied", err)
	}
	if _, err := os.ReadDir(m.dir); !errors.Is(err, fs.ErrPermission) {
		t.Errorf("listing the root while shut out = %v, want access denied", err)
	}
	if info, err := os.Stat(m.dir); err != nil || !info.IsDir() {
		t.Errorf("the root's attributes while shut out = %v, %v; want them answered", info, err)
	}
	select {
	case <-m.done:
		t.Fatalf("the mount exited:\n%s", m.logText())
	default:
	}
}

// resumesAfterLogin waits for m to go on with a new sign-in, which its calls
// have it look for at most once every 5 s.
func resumesAfterLogin(t *testing.T, m *mount) {
	t.Helper()
	took := eventually(t, 20*time.Second, "the mount going on after flarefs login", func() bool {
		_, err := os.ReadDir(m.dir)
		return err == nil
	})
	t.Logf("resumed %s after flarefs login", took.Round(time.Millisecond))
}

// revokeGrants revokes testUser's Grants at server, as an operator does.
func revokeGrants(t *testing.T, server string) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodDelete, server+"/v1/admin/grants?principal="+url.QueryEscape(testUser), nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+env.adminToken)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode/100 != 2 {
		t.Fatalf("revoking the Grants: %s", resp.Status)
	}
}

// expire makes the access token of the sign-in stored for the server at addr
// expired, so whatever uses it next has to renew it.
func expire(t *testing.T, store signInStore, addr string) {
	t.Helper()
	key := credential.Key(&url.URL{Scheme: "http", Host: addr})
	v, err := store.Get(key)
	if err != nil {
		t.Fatal(err)
	}
	c, err := oauth.Decode(v)
	if err != nil {
		t.Fatal(err)
	}
	c.Expiry = time.Now().Add(-time.Minute)
	if err := store.Set(key, c.Encode()); err != nil {
		t.Fatal(err)
	}
}
