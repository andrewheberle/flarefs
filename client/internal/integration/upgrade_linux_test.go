//go:build integration && linux

package integration

import (
	"bytes"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/andrewheberle/flarefs/client/internal/credential"
	"github.com/andrewheberle/flarefs/client/internal/oauth"
)

// recoveredLine is the one WARN an upgrade may log: that changes an earlier
// client left unsaved were kept.
const recoveredLine = "kept them as a Recovered copy beside the file"

// TestUpgrade checks that a machine can go from each of the last two
// releases' clients to the one under test (#889). The old client signs in and
// mounts, and the new one then uses what it left: its sign-in, its Device ID,
// what it cached, and the changes it hadn't saved. The old clients are those
// in the folder FLAREFS_PREVIOUS_CLIENTS names, each at <tag>/flarefs, as
// packaging/linux/get-previous-client.sh leaves them.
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
	bins, err := filepath.Glob(filepath.Join(dir, "v*", "flarefs"))
	if err != nil {
		t.Fatal(err)
	}
	if len(bins) == 0 {
		t.Skipf("%s has no clients, so there's no release to upgrade from: %s", dir, get)
	}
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

func testUpgradeFrom(t *testing.T, old oldClient) {
	server := "http://" + env.server
	environ, store := ownSignIns(t, server)
	old.run(func() { logIn(t, environ, server) })

	// start mounts on the default cache folder, whose place an upgrade
	// mustn't change either: the last --cache-dir counts, and an empty one is
	// the default.
	start := func(t *testing.T, flags ...string) *mount {
		t.Helper()
		return startMountWith(t, env.server, "", environ, append([]string{"--cache-dir", ""}, flags...)...)
	}
	mountOld := func(t *testing.T) (m *mount) {
		t.Helper()
		old.run(func() { m = start(t) })
		if version := " version=" + strings.TrimPrefix(old.version, "v") + " "; !strings.Contains(m.logText(), version) {
			t.Fatalf("the client in %s isn't %s", old.bin, old.version)
		}
		return m
	}
	folder := "upgrade-" + old.version

	mounted := false
	t.Run("uses the sign-in and the cache", func(t *testing.T) {
		files := map[string][]byte{
			"small.txt": []byte("saved by " + old.version + "\n"),
			"large.bin": randomBytes(3 << 20),
			"later.bin": randomBytes(1 << 20),
		}
		m := mountOld(t)
		if err := os.Mkdir(m.path(folder), 0o755); err != nil {
			t.Fatal(err)
		}
		for name, content := range files {
			if err := writeFile(m.path(filepath.Join(folder, name)), content); err != nil {
				t.Fatal(err)
			}
		}
		readsAll(t, m, folder, files)
		m.stop()

		m = start(t, "--metrics-addr", "127.0.0.1:0")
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
		stopsClean(t, m)
	})
	if !mounted {
		// The rest would fail the same way, each after a wait.
		return
	}

	t.Run("renews a sign-in that has run out", func(t *testing.T) {
		key := credential.Key(&url.URL{Scheme: "http", Host: env.server})
		stored := func() oauth.Credential {
			t.Helper()
			v, err := store.Get(key)
			if err != nil {
				t.Fatal(err)
			}
			c, err := oauth.Decode(v)
			if err != nil {
				t.Fatal(err)
			}
			return c
		}
		// Signed in again, so that it's the old client's sign-in that's
		// renewed.
		old.run(func() { logIn(t, environ, server) })
		expired := stored()
		expired.Expiry = time.Now().Add(-time.Minute)
		if err := store.Set(key, expired.Encode()); err != nil {
			t.Fatal(err)
		}
		m := start(t)
		if _, err := os.ReadDir(m.path(folder)); err != nil {
			t.Error(err)
		}
		if c := stored(); c.RefreshToken == expired.RefreshToken || time.Until(c.Expiry) <= 0 {
			t.Error("the new client didn't renew the sign-in")
		}
		stopsClean(t, m)
	})

	t.Run("recovers unsaved changes", func(t *testing.T) {
		// A change inside a file, so its Working copy needs the file's own
		// content for the rest.
		saved := randomBytes(3 << 20)
		m := mountOld(t)
		if err := writeFile(m.path(filepath.Join(folder, "edited.bin")), saved); err != nil {
			t.Fatal(err)
		}
		f, err := os.OpenFile(m.path(filepath.Join(folder, "edited.bin")), os.O_RDWR, 0)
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
		m = start(t)
		var found []string
		eventually(t, 10*time.Second, "a Recovered copy of what "+old.version+" left unsaved", func() bool {
			found, err = filepath.Glob(m.path(filepath.Join(folder, "edited (* unsaved changes *).bin")))
			return err == nil && len(found) > 0
		})
		if len(found) != 1 || !contentIs(found[0], want) {
			t.Errorf("Recovered copies %q, want one, with the change", found)
		}
		if !contentIs(m.path(filepath.Join(folder, "edited.bin")), saved) {
			t.Error("the file doesn't have what was last saved")
		}
		stopsClean(t, m, recoveredLine)
	})

	t.Run("works beside the old client", func(t *testing.T) {
		before := mountOld(t)
		// Two mounts of a Volume can't share a cache folder.
		after := start(t, "--cache-dir", t.TempDir())
		for _, pass := range []struct {
			name     string
			from, to *mount
		}{{"old", before, after}, {"new", after, before}, {"old", before, after}} {
			// The third save replaces a file that the other has read.
			path, content := filepath.Join(folder, "by-the-"+pass.name+".bin"), randomBytes(100<<10)
			if err := writeFile(pass.from.path(path), content); err != nil {
				t.Fatal(err)
			}
			eventually(t, 10*time.Second, "the other client reads what the "+pass.name+" one saved", func() bool {
				return contentIs(pass.to.path(path), content)
			})
		}
		stopsClean(t, after)
	})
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

// stopsClean unmounts m, and checks that it logged each of expected once, at
// WARN, and nothing else at WARN or ERROR.
func stopsClean(t *testing.T, m *mount, expected ...string) {
	t.Helper()
	m.stop()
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
