//go:build integration

package integration

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

const (
	// backedUpVolume is a Volume of its own, so other tests' files and lost
	// chunks aren't in its Backups.
	backedUpVolume = "backed-up"
	// backupAccount is the service account it lets read its export.
	backupAccount = "integration-backup"
)

// snapshotManifest is what the test reads of a snapshot's manifest.
type snapshotManifest struct {
	ID       string `json:"id"`
	Full     bool   `json:"full"`
	Complete bool   `json:"complete"`
	Chunks   struct {
		Count int `json:"count"`
		Added int `json:"added"`
	} `json:"chunks"`
}

// TestBackup backs a Volume up, changes it and backs it up again, and
// checks that the second run copied only the new chunks. It then lists what
// each snapshot holds. A run with a key the server refuses exits with the
// status for it. A chunk the Volume loses is put back from the Backup.
func TestBackup(t *testing.T) {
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
		// Not t.Context, which has ended by the time a cleanup runs.
		admin(context.Background(), t, http.MethodDelete, "service-accounts/"+backupAccount, nil, http.StatusOK)
	})
	key := issued.Key.Key

	folder := t.TempDir()
	backUp := func(want int) {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
		defer cancel()
		cmd := exec.CommandContext(ctx, env.bin, "backup", "run", "http://"+env.proxy.addr(), backedUpVolume, folder)
		cmd.Env = append(os.Environ(), "FLAREFS_SERVICE_KEY="+key)
		out, err := cmd.CombinedOutput()
		if cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != want {
			t.Fatalf("flarefs backup run: %v, want status %d:\n%s", err, want, out)
		}
		if strings.Contains(string(out), key) {
			t.Error("it logged the key")
		}
	}

	m := startMountOf(t, backedUpVolume, "")
	first, second := randomBytes(3<<20), randomBytes(2<<20)
	if err := writeFile(m.path("first-secret-name.bin"), first); err != nil {
		t.Fatal(err)
	}
	backUp(0)
	one := newestSnapshot(t, folder)
	before := backedUpChunks(t, folder)
	if !one.Full || !one.Complete || one.Chunks.Added == 0 || one.Chunks.Added != len(before) || one.Chunks.Count != len(before) {
		t.Errorf("the first snapshot is %+v, with %d chunks in the folder", one, len(before))
	}

	if err := os.Mkdir(m.path("folder"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := writeFile(m.path(filepath.Join("folder", "second.bin")), second); err != nil {
		t.Fatal(err)
	}
	// A deleted empty file's history has an empty Generation, which has no
	// extent list, and the snapshot is still complete and verifies.
	if err := writeFile(m.path(filepath.Join("folder", "empty")), nil); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(m.path(filepath.Join("folder", "empty"))); err != nil {
		t.Fatal(err)
	}
	backUp(0)
	two := newestSnapshot(t, folder)
	after := backedUpChunks(t, folder)
	if two.ID == one.ID || two.Full || !two.Complete {
		t.Errorf("the second snapshot is %+v, want an incremental, complete one", two)
	}
	if two.Chunks.Added == 0 || two.Chunks.Added != len(after)-len(before) || two.Chunks.Count != len(after) {
		t.Errorf("the second snapshot is %+v, with %d chunks in the folder and %d before", two, len(after), len(before))
	}
	for name, at := range before {
		if !after[name].Equal(at) {
			t.Errorf("the chunk %s was written again", name)
		}
	}

	// The master key opens it, and lists what each snapshot holds.
	list := func(args ...string) string {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
		defer cancel()
		cmd := exec.CommandContext(ctx, env.bin, append([]string{"backup", "list", folder, "--master-key-file", masterKeyFile(env.tmp, "")}, args...)...)
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("flarefs backup list %q: %v\n%s", args, err, stderr.String())
		}
		return string(out)
	}
	if out := list(); !strings.Contains(out, one.ID) || !strings.Contains(out, two.ID) {
		t.Errorf("the snapshots are\n%s", out)
	}
	for _, tt := range []struct {
		args []string
		want []string
	}{
		{args: []string{"/"}, want: []string{"- /", "3145728 /first-secret-name.bin", "- /folder/", "2097152 /folder/second.bin"}},
		{args: []string{"/", "--snapshot", one.ID}, want: []string{"- /", "3145728 /first-secret-name.bin"}},
		{args: []string{"FOLDER/Second.bin"}, want: []string{"2097152 /folder/second.bin"}},
	} {
		var got []string
		for _, line := range strings.Split(strings.TrimSpace(list(tt.args...)), "\n")[1:] {
			// The size, the date and time written, and the path.
			if f := strings.Fields(line); len(f) == 4 {
				got = append(got, f[0]+" "+f[3])
			} else {
				t.Errorf("flarefs backup list %q printed %q", tt.args, line)
			}
		}
		if !slices.Equal(got, tt.want) {
			t.Errorf("flarefs backup list %q lists %q, want %q", tt.args, got, tt.want)
		}
	}

	verifyBackup(t, folder, slices.Sorted(maps.Keys(before))[0])

	// Nothing in the folder shows a name.
	err := filepath.WalkDir(folder, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := os.ReadFile(path)
		if strings.Contains(string(b), "secret-name") {
			t.Errorf("%s holds a file's name", path)
		}
		return err
	})
	if err != nil {
		t.Error(err)
	}

	repairFromBackup(t, m, folder, "first-secret-name.bin", first, slices.Sorted(maps.Keys(before))[0])

	pruneBackup(t, folder, one.ID, two.ID, second)

	// A key of the right form that the server never issued.
	key = key[:len(key)-43] + strings.Repeat("A", 43)
	backUp(77)
}

// verifyBackup checks the Backup in folder, which has two snapshots that are
// whole and need chunk, and then again with that chunk damaged.
func verifyBackup(t *testing.T, folder, chunk string) {
	t.Helper()
	verify := func(want int, args ...string) string {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
		defer cancel()
		out, err := exec.CommandContext(ctx, env.bin, append([]string{"backup", "verify", folder}, args...)...).CombinedOutput()
		var exit *exec.ExitError
		if (err != nil && !errors.As(err, &exit)) || (exit == nil && want != 0) || (exit != nil && exit.ExitCode() != want) {
			t.Fatalf("flarefs backup verify %q: %v, want status %d:\n%s", args, err, want, out)
		}
		return string(out)
	}
	whole := []string{"--read", "--master-key-file", masterKeyFile(env.tmp, "")}
	for _, args := range [][]string{nil, whole} {
		if out := verify(0, args...); !strings.Contains(out, "snapshots 2,") || !strings.Contains(out, "problems 0;") {
			t.Errorf("flarefs backup verify %q printed\n%s", args, out)
		}
	}

	file := filepath.Join(folder, "chunks", chunk[:2], chunk)
	good, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	bad := slices.Clone(good)
	bad[len(bad)-1] ^= 1
	if err := os.WriteFile(file, bad, 0o600); err != nil {
		t.Fatal(err)
	}
	if out := verify(65, whole...); strings.Count(out, "the chunk "+chunk+" is damaged") != 2 {
		t.Errorf("with a damaged chunk, it printed\n%s", out)
	}
	if err := os.WriteFile(file, good, 0o600); err != nil {
		t.Fatal(err)
	}
}

// pruneBackup prunes the Backup in folder to its newest snapshot, last, and
// checks that it's whole, and restores the file whose content is given.
func pruneBackup(t *testing.T, folder, first, last string, content []byte) {
	t.Helper()
	flarefs := func(args ...string) string {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
		defer cancel()
		out, err := exec.CommandContext(ctx, env.bin, args...).CombinedOutput()
		if err != nil {
			t.Fatalf("flarefs %q: %v\n%s", args, err, out)
		}
		return string(out)
	}
	newest := []string{"backup", "prune", folder, "--keep-daily", "0", "--keep-monthly", "0"}
	for _, tt := range []struct {
		args []string
		want []string
	}{
		{args: []string{"backup", "prune", folder, "--dry-run"}, want: []string{"Would keep the snapshot " + last, "Dry run of pruning"}},
		{args: newest, want: []string{"Keeping the snapshot " + last, "Deleting the snapshot " + first, "snapshots kept 1, deleted 1;"}},
	} {
		out := flarefs(tt.args...)
		for _, want := range tt.want {
			if !strings.Contains(out, want) {
				t.Errorf("flarefs %q didn't print %q:\n%s", tt.args, want, out)
			}
		}
	}
	if out := flarefs("backup", "list", folder); strings.Contains(out, first) || !strings.Contains(out, last) {
		t.Errorf("after the prune, the snapshots are\n%s", out)
	}
	master := []string{"--master-key-file", masterKeyFile(env.tmp, "")}
	flarefs(append([]string{"backup", "verify", folder, "--read"}, master...)...)
	to := t.TempDir()
	flarefs(append([]string{"restore", folder, "/folder", "--to-folder", to}, master...)...)
	if !contentIs(filepath.Join(to, "folder", "second.bin"), content) {
		t.Error("the restored file doesn't have its content")
	}
}

// repairFromBackup deletes the object of a chunk of the file name, whose
// content is given, behind the server's back, has a mount find it lost, and
// puts it back from the Backup in folder (ADR 0030).
func repairFromBackup(t *testing.T, m *mount, folder, name string, content []byte, chunk string) {
	t.Helper()
	repair := func(want int, token string, args ...string) string {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
		defer cancel()
		cmd := exec.CommandContext(ctx, env.bin, append([]string{"repair", folder, "--server", "http://" + env.proxy.addr()}, args...)...)
		cmd.Env = append(os.Environ(), "FLAREFS_ADMIN_TOKEN="+token)
		out, err := cmd.CombinedOutput()
		if cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != want {
			t.Fatalf("flarefs repair %q: %v, want status %d:\n%s", args, err, want, out)
		}
		return string(out)
	}
	if out := repair(0, env.adminToken); !strings.Contains(out, "lost chunks 0, repaired 0,") {
		t.Errorf("with nothing lost, the repair printed\n%s", out)
	}

	_, _ = explorer(t, http.MethodDelete, "/r2/buckets/"+chunkBucket+"/objects/"+url.PathEscape("vol/"+backedUpVolume+"/c/"+chunk), nil)
	// A mount without the chunk cached, in another data centre than the one
	// whose edge cache the upload filled, whose download tells the server.
	env.proxy.forgetCache()
	b := startMountOf(t, backedUpVolume, "")
	if _, err := os.ReadFile(b.path(name)); err == nil {
		t.Fatal("the file read back whole with a chunk's object deleted")
	}
	eventually(t, 10*time.Second, "the server marks the chunk lost", func() bool { return lostChunksIn(t, backedUpVolume) == 1 })

	repair(77, "not-the-admin-token")
	if out := repair(0, env.adminToken, "--dry-run"); !strings.Contains(out, "lost chunks 1, can be repaired 1,") {
		t.Errorf("the dry run printed\n%s", out)
	}
	if n := lostChunksIn(t, backedUpVolume); n != 1 {
		t.Errorf("%d chunks are lost after a dry run, not 1", n)
	}
	if out := repair(0, env.adminToken); !strings.Contains(out, "lost chunks 1, repaired 1,") || strings.Contains(out, env.adminToken) {
		t.Errorf("the repair printed\n%s", out)
	}
	if n := lostChunksIn(t, backedUpVolume); n != 0 {
		t.Errorf("%d chunks are lost after the repair", n)
	}
	eventually(t, 10*time.Second, "the mount without the chunk reads the file", func() bool { return contentIs(b.path(name), content) })
	if !contentIs(m.path(name), content) {
		t.Error("the mount that wrote the file can't read it")
	}
}

// newestSnapshot reads the manifest of the folder's newest snapshot.
func newestSnapshot(t *testing.T, folder string) snapshotManifest {
	t.Helper()
	names, err := filepath.Glob(filepath.Join(folder, "snapshots", "*.json"))
	if err != nil || len(names) == 0 {
		t.Fatalf("no snapshot: %v", err)
	}
	b, err := os.ReadFile(slices.Max(names))
	if err != nil {
		t.Fatal(err)
	}
	var m snapshotManifest
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	return m
}

// backedUpChunks returns when each chunk in the folder was written.
func backedUpChunks(t *testing.T, folder string) map[string]time.Time {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(folder, "chunks", "*", "*"))
	if err != nil {
		t.Fatal(err)
	}
	chunks := make(map[string]time.Time, len(files))
	for _, file := range files {
		info, err := os.Stat(file)
		if err != nil {
			t.Fatal(err)
		}
		chunks[filepath.Base(file)] = info.ModTime()
	}
	return chunks
}
