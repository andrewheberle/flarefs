package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"io"
	"iter"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/andrewheberle/flarefs/client/internal/backup"
)

func TestNewBackupListConfig(t *testing.T) {
	key := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{7}, 32))
	withKey := map[string]string{masterKeyEnv: key}
	tests := []struct {
		name     string
		args     []string
		vars     map[string]string
		flags    backupListFlags
		wantPath []string
		wantErr  string
	}{
		{name: "the snapshots, with no key", args: []string{"/backups/dev"}},
		{name: "the whole Volume", args: []string{"/backups/dev", "/"}, vars: withKey, wantPath: []string{}},
		{name: "a path, and a key from a file", args: []string{"/backups/dev", `Docs\a/b`}, flags: backupListFlags{masterKeyFile: "/key", snapshot: "20270102T030405Z"}, wantPath: []string{"Docs", "a", "b"}},
		{name: "a file from Notepad", args: []string{"/backups/dev", "/"}, flags: backupListFlags{masterKeyFile: "/bom"}, wantPath: []string{}},
		{name: "no arguments", wantErr: "got 0 arguments"},
		{name: "no folder", args: []string{""}, wantErr: "folder is empty"},
		{name: "an empty path", args: []string{"/backups/dev", ""}, vars: withKey, wantErr: "use /"},
		{name: "a path without a key", args: []string{"/backups/dev", "/"}, wantErr: "needs the master key"},
		{name: "a key that isn't one", args: []string{"/backups/dev", "/"}, vars: map[string]string{masterKeyEnv: "secret-value"}, wantErr: masterKeyEnv + " doesn't hold a master key"},
		{name: "a file that isn't there", args: []string{"/backups/dev", "/"}, vars: withKey, flags: backupListFlags{masterKeyFile: "/nope"}, wantErr: "reading the master key file"},
		{name: "an empty file", args: []string{"/backups/dev", "/"}, vars: withKey, flags: backupListFlags{masterKeyFile: "/empty"}, wantErr: "/empty doesn't hold"},
		{name: "a snapshot without a path", args: []string{"/backups/dev"}, flags: backupListFlags{snapshot: "20270102T030405Z"}, wantErr: "--snapshot needs"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			files := map[string]string{"/key": key + "\n", "/bom": "\xEF\xBB\xBF" + key + "\r\n", "/empty": ""}
			cfg, err := newBackupListConfig(tt.args, tt.flags, keyEnv(tt.vars, files, &bytes.Buffer{}))
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("err = %v, want one mentioning %q", err, tt.wantErr)
				}
				if strings.Contains(err.Error(), "secret-value") {
					t.Errorf("the error quotes the key: %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if cfg.place.folder != "/backups/dev" || (cfg.files == nil) != (tt.wantPath == nil) {
				t.Fatalf("config %+v", cfg)
			}
			if cfg.files != nil && (!slices.Equal(cfg.files.path, tt.wantPath) || cfg.files.snapshot != tt.flags.snapshot || cfg.files.master.ID() == "") {
				t.Errorf("files %+v", cfg.files)
			}
		})
	}
}

// TestBackupListSnapshots lists a folder whose manifests were written by
// hand. The integration suite lists a real one, with its files.
func TestBackupListSnapshots(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "snapshots"), 0o700); err != nil {
		t.Fatal(err)
	}
	for name, content := range map[string]string{
		"backup.json":                             `{"format": 1, "server": "https://flarefs.example.com", "volume": "dev"}`,
		"snapshots/20270102T030405Z.json":         `{"format": 1, "id": "20270102T030405Z", "started": "2027-01-02T03:04:05Z", "finished": "2027-01-02T03:05:05Z", "complete": true, "chunks": {"count": 12, "added_bytes": 345}, "records": {"bytes": 678}}`,
		"snapshots/20270103T030405Z.json":         `{"format": 1, "id": "20270103T030405Z", "started": "2027-01-03T03:04:05Z", "finished": "2027-01-03T03:05:05Z", "missing": ["aa", "bb"]}`,
		"snapshots/20270104T030405Z.partial.json": `{"format": 1, "id": "20270104T030405Z", "started": "2027-01-04T03:04:05Z"}`,
		"snapshots/20270105T030405Z.json":         "damaged",
	} {
		if err := os.WriteFile(filepath.Join(dir, filepath.FromSlash(name)), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	env := keyEnv(nil, nil, &bytes.Buffer{})
	var out, notes bytes.Buffer
	env.stdout, env.stderr = &out, &notes
	if err := run(t.Context(), []string{"backup", "list", dir}, env); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 6 || !strings.Contains(lines[0], "dev from https://flarefs.example.com") {
		t.Fatalf("it printed\n%s", out.String())
	}
	if got, want := strings.Fields(lines[2]), []string{"20270105T030405Z", "-", "unreadable", "-", "-", "-", "-"}; !slices.Equal(got, want) {
		t.Errorf("the damaged one is %q, want %q", got, want)
	}
	// Without the local time taken, which is two fields.
	for i, want := range [][]string{
		{"20270104T030405Z", "unfinished", "0", "-", "0", "0"},
		{"20270103T030405Z", "incomplete", "0", "2", "0", "0"},
		{"20270102T030405Z", "complete", "12", "0", "345", "678"},
	} {
		fields := strings.Fields(lines[i+3])
		if len(fields) != 8 || !slices.Equal(slices.Delete(fields, 1, 3), want) {
			t.Errorf("line %q, want %q", lines[i+3], want)
		}
	}
	if !strings.Contains(notes.String(), "20270105T030405Z.json") {
		t.Errorf("it didn't log the damaged manifest: %s", notes.String())
	}
}

// fakeFiles is a snapshot with one folder, Docs, holding a file.
type fakeFiles struct{}

func (fakeFiles) Find(path []string) (backup.Found, bool) {
	switch strings.ToLower(strings.Join(path, "/")) {
	case "":
		return backup.Found{Entry: backup.Entry{ID: 1, Folder: true}}, true
	case "docs":
		return backup.Found{Entry: backup.Entry{ID: 2, Folder: true}, Path: []string{"Docs"}}, true
	case "docs/a b.txt":
		return backup.Found{Entry: backup.Entry{ID: 3, Size: 12}, Path: []string{"Docs", "a b.txt"}}, true
	}
	return backup.Found{}, false
}

func (fakeFiles) Walk(at backup.Entry) iter.Seq2[[]string, backup.Entry] {
	return func(yield func([]string, backup.Entry) bool) {
		file := backup.Entry{ID: 3, Size: 12}
		switch at.ID {
		case 1:
			_ = yield([]string{"Docs"}, backup.Entry{ID: 2, Folder: true}) && yield([]string{"Docs", "a b.txt"}, file)
		case 2:
			yield([]string{"a b.txt"}, file)
		}
	}
}

func TestPrintFiles(t *testing.T) {
	for path, want := range map[string][]string{
		"/":            {"- /", "- /Docs/", "12 /Docs/a b.txt"},
		"docs":         {"- /Docs/", "12 /Docs/a b.txt"},
		"docs/A B.txt": {"12 /Docs/a b.txt"},
	} {
		var out bytes.Buffer
		if err := printFiles(t.Context(), fakeFiles{}, splitPath(path), &out); err != nil {
			t.Fatal(err)
		}
		lines := strings.Split(strings.TrimSpace(out.String()), "\n")
		var got []string
		for _, line := range lines[1:] {
			size, _, _ := strings.Cut(strings.TrimSpace(line), " ")
			_, name, _ := strings.Cut(line, "/")
			got = append(got, size+" /"+name)
		}
		if !slices.Equal(got, want) {
			t.Errorf("%s lists %q, want %q", path, got, want)
		}
	}

	if err := printFiles(t.Context(), fakeFiles{}, []string{"nope"}, io.Discard); err == nil || !strings.Contains(err.Error(), "no file or folder nope") {
		t.Errorf("a missing path: %v", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := printFiles(ctx, fakeFiles{}, nil, io.Discard); !errors.Is(err, context.Canceled) {
		t.Errorf("when cancelled: %v", err)
	}
}

// failsOnce fails its first write, and takes the rest.
type failsOnce struct{ failed bool }

func (w *failsOnce) Write(b []byte) (int, error) {
	if !w.failed {
		w.failed = true
		return 0, io.ErrShortWrite
	}
	return len(b), nil
}

func TestBackupListReportsAFailedWrite(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "backup.json"), []byte(`{"format": 1, "volume": "dev"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	env := keyEnv(nil, nil, &bytes.Buffer{})
	env.stdout = &failsOnce{}
	if err := run(t.Context(), []string{"backup", "list", dir}, env); !errors.Is(err, io.ErrShortWrite) {
		t.Errorf("err = %v", err)
	}
}
