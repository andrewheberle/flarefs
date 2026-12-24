package main

import (
	"bytes"
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/andrewheberle/flarefs/client/internal/backup"
)

func TestNewBackupVerifyConfig(t *testing.T) {
	key := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{7}, 32))
	tests := []struct {
		name       string
		args       []string
		vars       map[string]string
		flags      backupVerifyFlags
		wantMaster bool
		wantErr    string
	}{
		{name: "no key", args: []string{"/backups/dev"}, flags: backupVerifyFlags{read: true, snapshot: "20270102T030405Z"}},
		{name: "a key from the environment", args: []string{"/backups/dev"}, vars: map[string]string{masterKeyEnv: key}, wantMaster: true},
		{name: "a key from a file", args: []string{"/backups/dev"}, flags: backupVerifyFlags{masterKeyFile: "/key"}, wantMaster: true},
		{name: "a bad key", args: []string{"/backups/dev"}, vars: map[string]string{masterKeyEnv: "secret-value"}, wantErr: masterKeyEnv + " doesn't hold a master key"},
		{name: "an empty file", args: []string{"/backups/dev"}, flags: backupVerifyFlags{masterKeyFile: "/empty"}, wantErr: "/empty doesn't hold"},
		{name: "no folder", wantErr: "got 0 arguments"},
		{name: "an empty folder", args: []string{""}, wantErr: "the folder is empty"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			files := map[string]string{"/key": key + "\n", "/empty": ""}
			cfg, err := newBackupVerifyConfig(tt.args, tt.flags, keyEnv(tt.vars, files, &bytes.Buffer{}))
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
			if cfg.place.folder != "/backups/dev" || cfg.read != tt.flags.read || cfg.snapshot != tt.flags.snapshot || (cfg.master != nil) != tt.wantMaster {
				t.Errorf("config %+v", cfg)
			}
		})
	}
}

// TestBackupVerify checks a folder whose only manifest is damaged. The
// integration suite checks a real Backup.
func TestBackupVerify(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "snapshots"), 0o700); err != nil {
		t.Fatal(err)
	}
	for name, content := range map[string]string{
		"backup.json":                     `{"format": 1, "server": "https://flarefs.example.com", "volume": "dev"}`,
		"snapshots/20270102T030405Z.json": "damaged",
	} {
		if err := os.WriteFile(filepath.Join(dir, filepath.FromSlash(name)), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	env := keyEnv(nil, nil, &bytes.Buffer{})
	var out, notes bytes.Buffer
	env.stdout, env.stderr = &out, &notes
	err := run(t.Context(), []string{"backup", "verify", dir}, env)
	if got := exitStatus(err); got != 65 {
		t.Errorf("status %d, %v", got, err)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 2 || !strings.HasPrefix(lines[0], "20270102T030405Z: its manifest can't be read") ||
		lines[1] != "Checked the Backup of the Volume dev: snapshots 1, chunks there 0, problems 1; chunks not read, as that needs --read; nothing opened, as that needs the master key" {
		t.Errorf("it printed\n%s", out.String())
	}
}

func TestPrintVerified(t *testing.T) {
	var out bytes.Buffer
	if err := printProblem(&out, backup.Problem{Text: "no key"}); err != nil {
		t.Fatal(err)
	}
	done := backup.Verified{Snapshots: 2, Problems: 1, Chunks: 5, Read: 5, Bytes: 90, Records: 7, Opened: 4}
	if err := printVerified(&out, "dev", backupVerifyConfig{read: true, master: &backup.MasterKey{}}, done); err != nil {
		t.Fatal(err)
	}
	if err := printVerified(&out, "dev", backupVerifyConfig{master: &backup.MasterKey{}}, backup.Verified{Snapshots: 2, Chunks: 5, Records: 7, Opened: 4}); err != nil {
		t.Fatal(err)
	}
	want := "every snapshot: no key\nChecked the Backup of the Volume dev: snapshots 2, chunks there 5, problems 1; chunks read 5, bytes 90; records opened 7, chunks opened 4\n" +
		"Checked the Backup of the Volume dev: snapshots 2, chunks there 5, problems 0; not every chunk read or checked against its checksum, as that needs --read; records opened 7, chunks opened 4\n"
	if out.String() != want {
		t.Errorf("it printed %q, want %q", out.String(), want)
	}
	if err := printProblem(&failsOnce{}, backup.Problem{}); err == nil {
		t.Error("a failed write wasn't reported")
	}
}
