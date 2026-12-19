//go:build integration

package integration

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/andrewheberle/flarefs/client/internal/work"
)

const (
	// restoredVolume is a Volume of its own, so its Backup holds only the
	// test's files, with a size the test can reach.
	restoredVolume     = "restored"
	restoredVolumeSize = 24 << 20
	// wholeVolume is backed up and restored, all of it, into newVolume, which
	// nothing else uses, so it's empty until then.
	wholeVolume = "whole"
	newVolume   = "new"
)

// TestRestoreToVolume backs a Volume up, changes it, and puts files back from
// the Backup, reading each through a mount.
func TestRestoreToVolume(t *testing.T) {
	issue := func(name, scope string) string {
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
	backupKey := issue(backupAccount, "backup")

	// Straight to the server: it moves a lot of data, and how it fares on a
	// slow link isn't what's tested.
	dir, point, extra := newMountpoint(t)
	m := mountVolumeOn(t, restoredVolume, env.server, "", dir, point, extra, nil, nil)
	server := mountServer(t, m.addr, m.cache)
	folder := t.TempDir()
	run := func(want int, environ []string, args ...string) string {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
		defer cancel()
		cmd := exec.CommandContext(ctx, env.bin, args...)
		cmd.Env = append(os.Environ(), environ...)
		out, err := cmd.CombinedOutput()
		if cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != want {
			t.Fatalf("flarefs %q: %v, want status %d:\n%s", args, err, want, out)
		}
		return string(out)
	}
	signIn := storeSignIn(t, server, signedIn(t, m.cache))
	toVolume := func(want int, environ []string, args ...string) string {
		t.Helper()
		return run(want, environ, append([]string{"restore", "--master-key-file", masterKeyFile(env.tmp, ""), "--to-volume", "--cache-dir", m.cache, folder}, args...)...)
	}
	write := func(name string, content []byte) {
		t.Helper()
		if err := writeFile(m.path(name), content); err != nil {
			t.Fatal(err)
		}
	}
	holds := func(name string, want []byte) {
		t.Helper()
		eventually(t, 10*time.Second, name+" has the content", func() bool { return contentIs(m.path(name), want) })
	}

	for _, dir := range []string{"Docs", "Docs/Gone"} {
		if err := os.Mkdir(m.path(dir), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	changed, deleted, since := randomBytes(3<<20), randomBytes(2<<20), randomBytes(1<<20)
	write("Docs/changed.bin", changed)
	write("Docs/Gone/deleted.bin", deleted)
	write("Docs/Gone/empty", nil)
	written := time.Date(2025, 3, 4, 5, 6, 7, 0, time.UTC)
	if err := os.Chtimes(m.path("Docs/Gone/deleted.bin"), time.Time{}, written); err != nil {
		t.Fatal(err)
	}
	run(0, []string{"FLAREFS_SERVICE_KEY=" + backupKey}, "backup", "run", "http://"+server, restoredVolume, folder)

	// The Volume still has every chunk, in the history or as garbage.
	write("Docs/changed.bin", since)
	write("Docs/since.txt", []byte("made since"))
	if err := os.RemoveAll(m.path("Docs/Gone")); err != nil {
		t.Fatal(err)
	}
	out := toVolume(0, signIn, "/Docs", "--dry-run")
	if !regexp.MustCompile(`(?m)^replace .* /Docs/changed.bin$`).MatchString(out) || !strings.Contains(out, "files created 2, replaced 1, unchanged 0, folders created 1,") ||
		!strings.Contains(out, "Dry run of restoring to the Volume "+restoredVolume+" at http://"+server+"\n") {
		t.Errorf("the dry run printed\n%s", out)
	}
	holds("Docs/changed.bin", since)
	out = toVolume(0, signIn, "/Docs")
	if !strings.Contains(out, "files created 2, replaced 1, unchanged 0, folders created 1,") || !strings.Contains(out, "chunks uploaded 0, bytes 0") {
		t.Errorf("the restore printed\n%s", out)
	}
	holds("Docs/changed.bin", changed)
	holds("Docs/Gone/deleted.bin", deleted)
	holds("Docs/Gone/empty", nil)
	holds("Docs/since.txt", []byte("made since"))
	if info, err := os.Stat(m.path("Docs/Gone/deleted.bin")); err != nil || !info.ModTime().Equal(written) {
		t.Errorf("the deleted file's times: %v, %v, want it written %v", info, err, written)
	}

	// What it replaced is in the file's history.
	history := []string{"history", "--cache-dir", m.cache, "http://" + server, restoredVolume, "Docs/changed.bin"}
	earlier := regexp.MustCompile(`(?m)^(\d+:\d+) +1048576 `).FindStringSubmatch(run(0, signIn, history...))
	if earlier == nil {
		t.Fatal("the history lacks the content that was replaced")
	}
	run(0, signIn, append(history, "--restore", earlier[1])...)
	holds("Docs/changed.bin", since)

	id := newestSnapshot(t, folder).ID
	toVolume(0, signIn, "/Docs/changed.bin", "--beside")
	holds("Docs/changed (restored "+id+").bin", changed)
	holds("Docs/changed.bin", since)

	// A file that can't be changed is skipped, and the rest are restored.
	if err := os.Remove(m.path("Docs/Gone/empty")); err != nil {
		t.Fatal(err)
	}
	open, err := os.OpenFile(m.path("Docs/changed.bin"), os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	out = toVolume(65, signIn, "/Docs")
	if !strings.Contains(out, "Skipped /Docs/changed.bin: it's open elsewhere") || !strings.Contains(out, "files created 1,") {
		t.Errorf("with the file open elsewhere, it printed\n%s", out)
	}
	if err := open.Close(); err != nil {
		t.Fatal(err)
	}
	holds("Docs/changed.bin", since)

	// Only those who could mount the Volume can restore to it: not a backup
	// key, nor an account that isn't on the Volume's users list, which is told
	// there's no such Volume.
	to := []string{"/Docs", "--server", "http://" + server, "--volume", restoredVolume}
	toVolume(77, []string{"FLAREFS_SERVICE_KEY=" + backupKey}, to...)
	if out := toVolume(1, []string{"FLAREFS_SERVICE_KEY=" + issue(serviceAccount, "client")}, to...); !strings.Contains(out, "404") {
		t.Errorf("an account that isn't on the users list got\n%s", out)
	}
	if out := toVolume(1, []string{"FLAREFS_SERVICE_KEY=" + backupKey}, "/Docs", "--server", "http://"+server); !strings.Contains(out, "needs --server and --volume") {
		t.Errorf("a service key without --volume got\n%s", out)
	}

	// Growth past the Volume's size stops it, and leaves no empty file.
	if err := os.RemoveAll(m.path("Docs/Gone")); err != nil {
		t.Fatal(err)
	}
	write("fill.bin", make([]byte, restoredVolumeSize-6<<20))
	if out := toVolume(1, signIn, "/Docs/Gone/deleted.bin"); !strings.Contains(out, "the Volume has reached its size") {
		t.Errorf("with the Volume full, it printed\n%s", out)
	}
	eventually(t, 10*time.Second, "the restored file's folder is there, and empty", func() bool {
		entries, err := os.ReadDir(filepath.Join(m.path("Docs"), "Gone"))
		return err == nil && len(entries) == 0
	})
}

// manyPages returns a file whose extent list takes several pages, and has
// only one chunk. A page ends after an extent whose SHA-256 has its low 10
// bits zero, once it has 64 (MIN_PAGE_EXTENTS in server/src/volume/extents.ts).
// Random content would take about 256 MiB for each page, so this repeats 8
// bytes that were found to make a chunk with such a hash.
func manyPages(t *testing.T) []byte {
	t.Helper()
	const seed = 353
	pattern := binary.BigEndian.AppendUint64(nil, seed*0x9E3779B97F4A7C15&(1<<64-1))
	b := bytes.Repeat(pattern, 140*1048576/len(pattern))
	pieces, err := work.Chunk(bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	if h := pieces[0].Hash; len(pieces) < 129 || h[31] != 0 || h[30]&3 != 0 || pieces[0].Hash != pieces[127].Hash {
		t.Fatalf("it has %d chunks, the first %x, so it doesn't take several pages", len(pieces), h)
	}
	return b
}

// TestRestoreWholeVolume backs a Volume up, restores all of it into a new
// one, and reads every file back through a mount of that.
func TestRestoreWholeVolume(t *testing.T) {
	var issued struct {
		Key struct {
			Key string `json:"key"`
		} `json:"key"`
	}
	b := admin(t.Context(), t, http.MethodPost, "service-accounts", map[string]any{"name": backupAccount, "scopes": []string{"backup"}, "days": 1}, http.StatusCreated)
	if err := json.Unmarshal(b, &issued); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		admin(context.Background(), t, http.MethodDelete, "service-accounts/"+backupAccount, nil, http.StatusOK)
	})
	flarefs := func(want int, environ []string, args ...string) string {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
		defer cancel()
		cmd := exec.CommandContext(ctx, env.bin, args...)
		cmd.Env = append(os.Environ(), environ...)
		out, err := cmd.CombinedOutput()
		if cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != want {
			t.Fatalf("flarefs %q: %v, want status %d:\n%s", args, err, want, out)
		}
		return string(out)
	}

	dir, point, extra := newMountpoint(t)
	m := mountVolumeOn(t, wholeVolume, env.server, "", dir, point, extra, nil, nil)
	files := map[string][]byte{
		"top.txt":                  []byte("at the top"),
		"empty.txt":                nil,
		"Docs/read-only.txt":       []byte("not to be changed"),
		"Docs/Deep/several.bin":    randomBytes(3 << 20),
		"Docs/Deep/many-pages.bin": manyPages(t),
	}
	for _, dir := range []string{"Docs/Deep", "Docs/Empty"} {
		if err := os.MkdirAll(m.path(dir), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	written := time.Date(2025, 3, 4, 5, 6, 7, 0, time.UTC)
	for name, content := range files {
		if err := writeFile(m.path(name), content); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(m.path(name), time.Time{}, written); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Chmod(m.path("Docs/read-only.txt"), 0o400); err != nil {
		t.Fatal(err)
	}
	m.stop()
	folder := t.TempDir()
	flarefs(0, []string{"FLAREFS_SERVICE_KEY=" + issued.Key.Key}, "backup", "run", "http://"+env.server, wholeVolume, folder)

	server := mountServer(t, env.server, m.cache)
	signIn := storeSignIn(t, server, signedIn(t, m.cache))
	restore := func(want int, key string, args ...string) string {
		t.Helper()
		return flarefs(want, signIn, append([]string{"restore", "--master-key-file", key, "--cache-dir", m.cache, folder, "/", "--to-volume", "--server", "http://" + server, "--volume", newVolume}, args...)...)
	}
	key := masterKeyFile(env.tmp, "")
	wrong := filepath.Join(t.TempDir(), "wrong-key")
	if err := os.WriteFile(wrong, []byte(base64.StdEncoding.EncodeToString(randomBytes(32))), 0o600); err != nil {
		t.Fatal(err)
	}
	restore(1, wrong)
	// It's refused if the wrong key left anything there.
	if out := restore(0, key); !strings.Contains(out, "files created 5, replaced 0, unchanged 0, folders created 3,") {
		t.Errorf("the restore printed\n%s", out)
	}
	if out := restore(1, key); !strings.Contains(out, "--into-existing") {
		t.Errorf("into a Volume that isn't empty, it printed\n%s", out)
	}
	if out := restore(0, key, "--into-existing"); !strings.Contains(out, "files created 0, replaced 0, unchanged 5, folders created 0,") {
		t.Errorf("with --into-existing, it printed\n%s", out)
	}

	dir, point, extra = newMountpoint(t)
	m = mountVolumeOn(t, newVolume, env.server, "", dir, point, extra, nil, nil)
	for name, want := range files {
		if !contentIs(m.path(name), want) {
			t.Errorf("%s wasn't restored as it was", name)
			continue
		}
		info, err := os.Stat(m.path(name))
		if err != nil {
			t.Fatal(err)
		}
		if !info.ModTime().Equal(written) {
			t.Errorf("%s was written %v, want %v", name, info.ModTime(), written)
		}
		if readOnly := info.Mode().Perm()&0o200 == 0; readOnly != (name == "Docs/read-only.txt") {
			t.Errorf("%s has the mode %v", name, info.Mode())
		}
	}
	if entries, err := os.ReadDir(m.path("Docs/Empty")); err != nil || len(entries) != 0 {
		t.Errorf("the empty folder has %v, %v", entries, err)
	}
}
