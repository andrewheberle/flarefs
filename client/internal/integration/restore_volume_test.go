//go:build integration

package integration

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

const (
	// restoredVolume is a Volume of its own, so its Backup holds only the
	// test's files, with a size the test can reach.
	restoredVolume     = "restored"
	restoredVolumeSize = 24 << 20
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
