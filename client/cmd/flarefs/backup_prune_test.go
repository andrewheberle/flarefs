package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/andrewheberle/flarefs/client/internal/backup"
	"github.com/bep/simplecobra"
	"github.com/spf13/cobra"
)

func TestNewPruneConfig(t *testing.T) {
	for _, tt := range []struct {
		name    string
		args    []string
		flags   backupPruneFlags
		wantErr string
	}{
		{name: "the defaults", args: []string{"/backups/dev"}, flags: backupPruneFlags{daily: 30, monthly: 12}},
		{name: "only the newest", args: []string{"/backups/dev"}, flags: backupPruneFlags{dryRun: true}},
		{name: "no folder", wantErr: "got 0 arguments"},
		{name: "an empty folder", args: []string{""}, wantErr: "the folder is empty"},
		{name: "fewer than no days", args: []string{"/backups/dev"}, flags: backupPruneFlags{daily: -1}, wantErr: "--keep-daily"},
		{name: "too many days", args: []string{"/backups/dev"}, flags: backupPruneFlags{daily: maxKeepDaily + 1}, wantErr: "--keep-daily"},
		{name: "fewer than no months", args: []string{"/backups/dev"}, flags: backupPruneFlags{monthly: -1}, wantErr: "--keep-monthly"},
		{name: "too many months", args: []string{"/backups/dev"}, flags: backupPruneFlags{monthly: maxKeepMonthly + 1}, wantErr: "--keep-monthly"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			cfg, err := newPruneConfig(tt.args, tt.flags, keyEnv(nil, nil, &bytes.Buffer{}))
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("err = %v, want one mentioning %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if cfg.Folder != "/backups/dev" || cfg.Daily != tt.flags.daily || cfg.Monthly != tt.flags.monthly || cfg.DryRun != tt.flags.dryRun {
				t.Errorf("config %+v", cfg)
			}
		})
	}
}

// TestBackupPruneDefaults checks that a prune keeps 30 days and 12 months by
// default, as docs/operating.md says. They're written out, so changing one by
// accident, which would delete snapshots for good, fails.
func TestBackupPruneDefaults(t *testing.T) {
	cmd := newBackupPruneCommand(keyEnv(nil, nil, &bytes.Buffer{}))
	cd := &simplecobra.Commandeer{Command: cmd, CobraCommand: &cobra.Command{}}
	if err := cmd.Init(cd); err != nil {
		t.Fatal(err)
	}
	for flag, want := range map[string]string{"keep-daily": "30", "keep-monthly": "12"} {
		t.Run(flag, func(t *testing.T) {
			if got := cd.CobraCommand.Flags().Lookup(flag).DefValue; got != want {
				t.Errorf("--%s defaults to %s, want %s", flag, got, want)
			}
		})
	}
}

// TestBackupPrune prunes a folder with a damaged manifest, which deletes
// nothing. The integration suite prunes a real one.
func TestBackupPrune(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "snapshots"), 0o700); err != nil {
		t.Fatal(err)
	}
	manifest := filepath.Join(dir, "snapshots", "20270102T030405Z.json")
	for path, content := range map[string]string{filepath.Join(dir, "backup.json"): `{"format": 1, "volume": "dev"}`, manifest: "damaged"} {
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	env := keyEnv(nil, nil, &bytes.Buffer{})
	var out, notes bytes.Buffer
	env.stdout, env.stderr = &out, &notes
	err := run(t.Context(), []string{"backup", "prune", dir}, env)
	if exitStatus(err) != 1 || !strings.Contains(err.Error(), "nothing was deleted") || out.Len() > 0 {
		t.Errorf("err = %v, and it printed %q", err, out.String())
	}
	if _, err := os.Stat(manifest); err != nil {
		t.Error(err)
	}
}

func TestPrintPruned(t *testing.T) {
	taken := time.Date(2027, 1, 2, 3, 4, 5, 0, time.UTC)
	at := localTime(taken.UnixNano())
	keep := backup.Planned{SnapshotInfo: backup.SnapshotInfo{ID: "A", Taken: taken, Finished: true, Complete: true}, Keep: "newest"}
	gone := backup.Planned{SnapshotInfo: backup.SnapshotInfo{ID: "B", Taken: taken, Finished: true}}
	done := backup.Pruned{Kept: 1, Deleted: 2, Chunks: 3, Bytes: 4, Keys: 5, Left: 6}
	for _, tt := range []struct {
		name            string
		dryRun, stopped bool
		want            []string
	}{
		{name: "a prune", want: []string{
			"Keeping the snapshot A, taken " + at + ": newest", "Deleting the snapshot B, taken " + at + ", incomplete",
			"Pruned the Backup in /b: snapshots kept 1, deleted 2; chunks deleted 3; bytes freed 4; old wrapped keys deleted 5; files that couldn't be deleted 6",
		}},
		{name: "a dry run", dryRun: true, want: []string{
			"Would keep the snapshot A, taken " + at + ": newest", "Would delete the snapshot B, taken " + at + ", incomplete",
			"Dry run of pruning the Backup in /b: snapshots kept 1, to delete 2; chunks to delete 3; bytes freed 4; old wrapped keys to delete 5; files that couldn't be deleted 6",
		}},
		{name: "one that stopped", stopped: true, want: []string{
			"Keeping the snapshot A, taken " + at + ": newest", "Deleting the snapshot B, taken " + at + ", incomplete",
			"Stopped partway: Pruned the Backup in /b: snapshots kept 1, deleted 2; chunks deleted 3; bytes freed 4; old wrapped keys deleted 5; files that couldn't be deleted 6",
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var out bytes.Buffer
			for _, s := range []backup.Planned{keep, gone} {
				if err := printPlanned(&out, s, tt.dryRun); err != nil {
					t.Fatal(err)
				}
			}
			if err := printPruned(&out, backup.PruneConfig{Folder: "/b", DryRun: tt.dryRun}, done, tt.stopped); err != nil {
				t.Fatal(err)
			}
			if want := strings.Join(tt.want, "\n") + "\n"; out.String() != want {
				t.Errorf("it printed\n%swant\n%s", out.String(), want)
			}
		})
	}
	if err := printPlanned(&failsOnce{}, keep, false); err == nil {
		t.Error("a failed write wasn't reported")
	}
}
