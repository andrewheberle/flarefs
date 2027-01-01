//go:build integration

package integration

import (
	"bytes"
	"encoding/json"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/andrewheberle/flarefs/client/internal/credential"
	"github.com/andrewheberle/flarefs/client/internal/oauth"
	"github.com/andrewheberle/flarefs/client/internal/oauth/oauthtest"
)

// recoveredLine is the one WARN an upgrade may log: that changes an earlier
// client left unsaved were kept.
const recoveredLine = "the client stopped before these changes were saved: kept them as a Recovered copy beside the file"

// TestUpgrade checks that a machine can go from each of the last two
// releases' clients to the one under test (#889). The old client signs in and
// mounts, and the new one then uses what it left: its sign-in, its Device ID,
// what it cached, and the changes it hadn't saved. The old clients are those
// in the folder FLAREFS_PREVIOUS_CLIENTS names, each at <tag>/flarefs, or
// flarefs.exe, as packaging/linux/get-previous-client.sh leaves them.
//
// Each check starts on a machine that only the old client has used. On Windows
// that means emptying the places that every client of an account shares, so a
// pull request that has the client keep something in a new place there adds it
// to clientFolders, or to ownSignIns for a sign-in. Without that, what the new
// client left in one check could hide a break in the next, or cause one.
//
// A failure means that people who upgrade lose something, so fix the client
// rather than the test. If a release breaks upgrades on purpose, the pull
// request that breaks them adds what people must do to this test, such as a
// logIn with the new client, only for the old versions that need it:
//
//	if old.version == "v0.11.0" { ... }
//
// It goes beside the entry in docs/operating.md, "Upgrading from older
// versions", that tells them to. Take it out once neither of the last two
// releases needs it.
func TestUpgrade(t *testing.T) {
	const get = "packaging/linux/get-previous-client.sh gets them"
	dir := os.Getenv("FLAREFS_PREVIOUS_CLIENTS")
	if dir == "" {
		if os.Getenv("CI") != "" {
			t.Fatal("FLAREFS_PREVIOUS_CLIENTS is unset")
		}
		t.Skip("FLAREFS_PREVIOUS_CLIENTS doesn't name a folder of earlier releases' clients: " + get)
	}
	if _, err := os.Stat(dir); err != nil {
		t.Fatalf("FLAREFS_PREVIOUS_CLIENTS: %v: %s", err, get)
	}
	bins, err := filepath.Glob(filepath.Join(dir, "v*", "flarefs"+exeSuffix))
	if err != nil {
		t.Fatal(err)
	}
	if len(bins) == 0 {
		t.Skipf("%s has no clients, so there's no release to upgrade from: %s", dir, get)
	}
	folders, err := clientFolders()
	if err != nil {
		t.Fatal(err)
	}
	borrowFolders(t, folders, foldersAtStart)
	for _, bin := range bins {
		old := oldClient{version: filepath.Base(filepath.Dir(bin)), bin: bin}
		t.Run("from "+old.version, func(t *testing.T) { testUpgradeFrom(t, old) })
	}
}

// oldClient is an earlier release's client.
type oldClient struct{ version, bin string }

// run runs f with this client as the one the harness mounts and signs in
// with.
func (c oldClient) run(f func()) {
	current := env.bin
	env.bin = c.bin
	defer func() { env.bin = current }()
	f()
}

// upgrade is a machine of its own, signed in with the old client, to upgrade.
// Each check has one, so that the new client's first start on it is on what
// only the old one has used.
type upgrade struct {
	old     oldClient
	environ []string
	store   signInStore
}

func newUpgrade(t *testing.T, old oldClient) upgrade {
	t.Helper()
	server := "http://" + env.server
	environ, store := ownSignIns(t, server)
	folders, err := clientFolders()
	if err != nil {
		t.Fatal(err)
	}
	removeFolders(t, folders)
	old.run(func() { logIn(t, environ, server) })
	return upgrade{old: old, environ: environ, store: store}
}

// mountNew mounts with the client under test, on the default cache folder,
// whose place an upgrade mustn't change either: the last --cache-dir counts,
// and an empty one is the default.
func (u upgrade) mountNew(t *testing.T, flags ...string) *mount {
	t.Helper()
	return startMountWith(t, env.server, "", u.environ, append([]string{"--cache-dir", ""}, flags...)...)
}

// mountOld mounts as mountNew does, with the old client.
func (u upgrade) mountOld(t *testing.T) (m *mount) {
	t.Helper()
	u.old.run(func() { m = u.mountNew(t) })
	if version := " version=" + strings.TrimPrefix(u.old.version, "v") + " "; !strings.Contains(m.logText(), version) {
		t.Fatalf("the client in %s isn't %s", u.old.bin, u.old.version)
	}
	return m
}

// expireSignIn makes the stored sign-in's access token one that has run out,
// changing nothing else that the old client stored, and returns its refresh
// token.
func (u upgrade) expireSignIn(t *testing.T) (refreshToken string) {
	t.Helper()
	key := credential.Key(&url.URL{Scheme: "http", Host: env.server})
	v, err := u.store.Get(key)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]any
	if err := json.Unmarshal([]byte(v), &fields); err != nil {
		t.Fatal(err)
	}
	refreshToken, _ = fields["refresh_token"].(string)
	if refreshToken == "" || fields["expiry"] == nil {
		t.Fatal("the old client's sign-in has no refresh_token or expiry")
	}
	fields["expiry"] = time.Now().Add(-time.Minute).UTC()
	b, err := json.Marshal(fields)
	if err != nil {
		t.Fatal(err)
	}
	if err := u.store.Set(key, string(b)); err != nil {
		t.Fatal(err)
	}
	return refreshToken
}

// signIn returns the stored sign-in, as the client under test reads it.
func (u upgrade) signIn(t *testing.T) oauth.Credential {
	t.Helper()
	v, err := u.store.Get(credential.Key(&url.URL{Scheme: "http", Host: env.server}))
	if err != nil {
		t.Fatal(err)
	}
	c, err := oauth.Decode(v)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func testUpgradeFrom(t *testing.T, old oldClient) {
	mounted := false
	t.Run("uses the sign-in and the cache", func(t *testing.T) {
		u := newUpgrade(t, old)
		files := map[string][]byte{
			"small.txt": []byte("saved by " + old.version + "\n"),
			"large.bin": randomBytes(3 << 20),
			"later.bin": randomBytes(1 << 20),
		}
		folder := "upgrade-" + old.version
		m := u.mountOld(t)
		if err := os.Mkdir(m.path(folder), 0o755); err != nil {
			t.Fatal(err)
		}
		for name, content := range files {
			if err := writeFile(m.path(filepath.Join(folder, name)), content); err != nil {
				t.Fatal(err)
			}
		}
		readsAll(t, m, folder, files)
		unmounts(t, m)

		m = u.mountNew(t, "--metrics-addr", "127.0.0.1:0")
		mounted = true
		readsAll(t, m, folder, files)
		found := metricsAddr.FindStringSubmatch(m.logText())
		if found == nil {
			t.Fatal("no metrics address in the log")
		}
		for _, series := range []string{"flarefs_chunk_cache_requests_total", "flarefs_metadata_cache_requests_total"} {
			hits, misses := metric(t, found[1], series+`{result="hit"}`), metric(t, found[1], series+`{result="miss"}`)
			if hits == 0 || misses != 0 {
				t.Errorf("%s: %v hits and %v misses, want only hits: the new client doesn't use what the old one cached", series, hits, misses)
			}
		}
		logsNothing(t, m)
	})
	if !mounted {
		// The rest would fail the same way, each after a wait.
		return
	}

	t.Run("signs in through a browser", func(t *testing.T) {
		if runtime.GOOS != "linux" {
			t.Skip("only on Linux can a stand-in take the browser's place")
		}
		// It's signed in already, by pasting back the address.
		u := newUpgrade(t, old)
		pasted := u.signIn(t)
		u.old.run(func() { logInByBrowser(t, u.environ, "http://"+env.server) })
		if u.signIn(t).RefreshToken == pasted.RefreshToken {
			t.Fatal("login stored no new sign-in")
		}
		m := u.mountNew(t)
		if _, err := os.ReadDir(m.dir); err != nil {
			t.Error(err)
		}
		logsNothing(t, m)
	})

	t.Run("renews a sign-in that has run out", func(t *testing.T) {
		u := newUpgrade(t, old)
		expired := u.expireSignIn(t)
		m := u.mountNew(t)
		if _, err := os.ReadDir(m.dir); err != nil {
			t.Error(err)
		}
		if c := u.signIn(t); c.RefreshToken == expired || time.Until(c.Expiry) <= 0 {
			t.Error("the new client didn't renew the sign-in")
		}
		logsNothing(t, m)
	})

	t.Run("recovers unsaved changes", func(t *testing.T) {
		u := newUpgrade(t, old)
		// A change inside a file, so its Working copy needs the file's own
		// content for the rest.
		name, saved := "edited-"+old.version+".bin", randomBytes(3<<20)
		m := u.mountOld(t)
		if err := writeFile(m.path(name), saved); err != nil {
			t.Fatal(err)
		}
		f, err := os.OpenFile(m.path(name), os.O_RDWR, 0)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = f.Close() }()
		change := []byte("not saved")
		if _, err := f.WriteAt(change, 1<<20); err != nil {
			t.Fatal(err)
		}
		m.kill()
		_ = f.Close()

		want := bytes.Clone(saved)
		copy(want[1<<20:], change)
		m = u.mountNew(t)
		var found []string
		eventually(t, 10*time.Second, "a Recovered copy of what "+old.version+" left unsaved", func() bool {
			found, err = filepath.Glob(m.path("edited-" + old.version + " (* unsaved changes *).bin"))
			return err == nil && len(found) > 0
		})
		if len(found) != 1 || !contentIs(found[0], want) {
			t.Errorf("Recovered copies %q, want one, with the change", found)
		}
		if !contentIs(m.path(name), saved) {
			t.Error("the file doesn't have what was last saved")
		}
		logsNothing(t, m, recoveredLine)
	})

	t.Run("works beside the old client", func(t *testing.T) {
		u := newUpgrade(t, old)
		before := u.mountOld(t)
		// Two mounts of a Volume can't share a cache folder.
		after := u.mountNew(t, "--cache-dir", t.TempDir())
		for _, pass := range []struct {
			name     string
			from, to *mount
		}{{"old", before, after}, {"new", after, before}, {"old", before, after}} {
			// The third save replaces a file that the other has read.
			name, content := "beside-"+old.version+"-by-the-"+pass.name+".bin", randomBytes(100<<10)
			if err := writeFile(pass.from.path(name), content); err != nil {
				t.Fatal(err)
			}
			eventually(t, 10*time.Second, "the other client reads what the "+pass.name+" one saved", func() bool {
				return contentIs(pass.to.path(name), content)
			})
		}
		logsNothing(t, after)
	})
}

// logInByBrowser runs flarefs login for server on Linux with a browser, a
// stand-in for xdg-open that hands the address to the test, which signs in
// there, ending at the command's loopback address.
func logInByBrowser(t *testing.T, environ []string, server string) {
	t.Helper()
	dir := t.TempDir()
	opened := filepath.Join(dir, "address")
	script := "#!/bin/sh\nprintf %s \"$1\" >'" + opened + ".new' && mv '" + opened + ".new' '" + opened + "'\n"
	if err := os.WriteFile(filepath.Join(dir, "xdg-open"), []byte(script), 0o700); err != nil { //nolint:gosec // it has to be run.
		t.Fatal(err)
	}
	cmd := exec.Command(env.bin, "login", "--no-default", server)
	cmd.Env = append(slices.Clone(environ), "DISPLAY=:0", "PATH="+dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		// Only if the test failed before Wait.
		if cmd.ProcessState == nil {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}
	}()
	var address []byte
	eventually(t, 30*time.Second, "login opens the browser", func() bool {
		var err error
		address, err = os.ReadFile(opened)
		return err == nil
	})
	if err := oauthtest.Browser(t.Context(), string(address)); err != nil {
		t.Fatalf("signing in at %s: %v", address, err)
	}
	if err := cmd.Wait(); err != nil {
		t.Fatalf("login: %v\n%s", err, &out)
	}
}

// readsAll checks that the folder in m's root lists files, and that each has
// its content.
func readsAll(t *testing.T, m *mount, folder string, files map[string][]byte) {
	t.Helper()
	list := func(dir string) (names []string) {
		t.Helper()
		entries, err := os.ReadDir(dir)
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range entries {
			names = append(names, e.Name())
		}
		return names
	}
	if names := list(m.dir); !slices.Contains(names, folder) {
		t.Errorf("the root lists %q, without %s", names, folder)
	}
	if names := list(m.path(folder)); len(names) != len(files) {
		t.Errorf("%s lists %q, want %d files", folder, names, len(files))
	}
	for name, content := range files {
		if !contentIs(m.path(filepath.Join(folder, name)), content) {
			t.Errorf("%s doesn't have what was saved", name)
		}
	}
}

// unmounts unmounts m, and checks that it ended by itself.
func unmounts(t *testing.T, m *mount) {
	t.Helper()
	m.stop()
	if !strings.Contains(m.logText(), "msg=unmounted") {
		t.Errorf("the mount on %s didn't unmount cleanly", m.dir)
	}
}

// logsNothing unmounts m, and checks that it logged nothing at WARN or ERROR
// but each of expected, once, at WARN.
func logsNothing(t *testing.T, m *mount, expected ...string) {
	t.Helper()
	unmounts(t, m)
	left := slices.Clone(expected)
	for line := range strings.Lines(m.logText()) {
		if !strings.Contains(line, "level=WARN") && !strings.Contains(line, "level=ERROR") {
			continue
		}
		i := slices.IndexFunc(left, func(want string) bool {
			return strings.Contains(line, "level=WARN") && strings.Contains(line, want)
		})
		if i < 0 {
			t.Errorf("the new client logged: %s", line)
			continue
		}
		left = slices.Delete(left, i, i+1)
	}
	for _, want := range left {
		t.Errorf("the new client didn't log %q", want)
	}
}
