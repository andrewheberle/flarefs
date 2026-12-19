//go:build integration && linux

package integration

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/andrewheberle/flarefs/client/internal/work"
)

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

// TestRestoreWithoutTheServer takes a Backup from a server of its own, stops
// the server, and restores every file from the Backup alone.
func TestRestoreWithoutTheServer(t *testing.T) {
	addr, key, stop := startOwnServer(t, "restore")
	// The dev Volume lets this service account in.
	b := adminAt(t.Context(), t, addr, http.MethodPost, "service-accounts", map[string]any{"name": serviceAccount, "scopes": []string{"backup"}, "days": 1}, http.StatusCreated)
	var issued struct {
		Key struct {
			Key string `json:"key"`
		} `json:"key"`
	}
	if err := json.Unmarshal(b, &issued); err != nil {
		t.Fatal(err)
	}

	m := mountSignedInAt(t, addr)
	files := map[string][]byte{
		"empty.txt":                nil,
		"Docs/small.txt":           []byte("a small file"),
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
	m.stop()

	folder, to := t.TempDir(), t.TempDir()
	flarefs := func(environ string, args ...string) {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
		defer cancel()
		cmd := exec.CommandContext(ctx, env.bin, args...)
		cmd.Env = append(os.Environ(), environ)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("flarefs %q: %v\n%s", args, err, out)
		}
	}
	flarefs("FLAREFS_SERVICE_KEY="+issued.Key.Key, "backup", "run", "http://"+addr, volume, folder)
	stop()
	if _, err := http.Get("http://" + addr); err == nil { //nolint:bodyclose // it's meant to fail.
		t.Fatal("the server is still there")
	}
	flarefs("", "backup", "restore", "--master-key-file", key, folder, "/", "--to-folder", to)

	for name, want := range files {
		path := filepath.Join(to, name)
		if !contentIs(path, want) {
			t.Errorf("%s wasn't restored as it was", name)
			continue
		}
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if !info.ModTime().Equal(written) {
			t.Errorf("%s was written %v, want %v", name, info.ModTime(), written)
		}
	}
	if entries, err := os.ReadDir(filepath.Join(to, "Docs", "Empty")); err != nil || len(entries) != 0 {
		t.Errorf("the empty folder has %v, %v", entries, err)
	}
	count := 0
	if err := filepath.WalkDir(to, func(_ string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			count++
		}
		return err
	}); err != nil || count != len(files) {
		t.Errorf("there are %d files, %v, want %d", count, err, len(files))
	}
}
