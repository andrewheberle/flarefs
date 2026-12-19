//go:build integration

package integration

import (
	"context"
	"encoding/json"
	"net/http"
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
// checks that the second run copied only the new chunks. A run with a key
// the server refuses exits with the status for it.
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

	if err := writeFile(m.path("second.bin"), second); err != nil {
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

	// A key of the right form that the server never issued.
	key = key[:len(key)-43] + strings.Repeat("A", 43)
	backUp(77)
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
