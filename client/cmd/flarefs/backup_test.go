package main

import (
	"bytes"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/andrewheberle/flarefs/client/internal/backup"
	"github.com/andrewheberle/iecbyte"
)

func TestNewBackupConfig(t *testing.T) {
	args := []string{"https://flarefs.example.com", "dev", "/backups/dev"}
	withKey := map[string]string{serviceKeyEnv: testKey}
	tests := []struct {
		name    string
		args    []string
		vars    map[string]string
		flags   backupFlags
		wantErr string
	}{
		{name: "a key from the environment", args: args, vars: withKey, flags: backupFlags{concurrency: 8}},
		{name: "a key from a file", args: args, flags: backupFlags{concurrency: 1, serviceKeyFile: "/key", full: true}},
		{name: "a limit", args: args, vars: withKey, flags: backupFlags{concurrency: 8, limitRate: iecbyte.NewFlag(5 << 20)}},
		{name: "no key, though there's a sign-in", args: args, flags: backupFlags{concurrency: 8}, wantErr: "needs a service account's key"},
		{name: "no server", args: []string{"nope", "dev", "/backups/dev"}, vars: withKey, flags: backupFlags{concurrency: 8}, wantErr: "server"},
		{name: "a server without HTTPS", args: []string{"http://flarefs.example.com", "dev", "/backups/dev"}, vars: withKey, flags: backupFlags{concurrency: 8}, wantErr: "must start with https://"},
		{name: "a local server without HTTPS", args: []string{"http://127.0.0.1:8787", "dev", "/backups/dev"}, vars: withKey, flags: backupFlags{concurrency: 8}},
		{name: "no folder", args: []string{"https://flarefs.example.com", "dev"}, vars: withKey, flags: backupFlags{concurrency: 8}, wantErr: "got 2 arguments"},
		{name: "a bad Volume ID", args: []string{args[0], "Dev", "/backups/dev"}, vars: withKey, flags: backupFlags{concurrency: 8}, wantErr: "volume ID"},
		{name: "no folder", args: []string{args[0], "dev", ""}, vars: withKey, flags: backupFlags{concurrency: 8}, wantErr: "folder"},
		{name: "no downloads at once", args: args, vars: withKey, wantErr: "--concurrency"},
		{name: "too many at once", args: args, vars: withKey, flags: backupFlags{concurrency: 65}, wantErr: "--concurrency"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg, err := newBackupConfig(tt.args, tt.flags, keyEnv(tt.vars, map[string]string{"/key": testKey}, &bytes.Buffer{}))
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("err = %v, want one mentioning %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if cfg.ServiceKey != testKey || cfg.Server.String() != tt.args[0] || cfg.Volume != "dev" || cfg.Folder != "/backups/dev" ||
				cfg.Concurrency != tt.flags.concurrency || cfg.Rate != tt.flags.limitRate.Get() || cfg.Full != tt.flags.full {
				t.Errorf("config %+v", cfg)
			}
		})
	}
}

// TestBackupWithoutRun checks that a job that leaves out "run" fails,
// rather than look as if it took a Backup.
func TestBackupWithoutRun(t *testing.T) {
	for _, args := range [][]string{{"backup"}, {"backup", "https://flarefs.example.com", "dev", "/backups/dev"}} {
		if err := run(t.Context(), args, keyEnv(nil, nil, &bytes.Buffer{})); err == nil {
			t.Errorf("flarefs %s did nothing, and reported no error", strings.Join(args, " "))
		}
	}
}

func TestBackupExitStatus(t *testing.T) {
	tests := []struct {
		err  error
		want int
	}{
		{errors.New("anything else"), 1},
		{fmt.Errorf("taking a Backup: %w", backup.ErrIncomplete), 65},
		{fmt.Errorf("checking the Backup: %w", backup.ErrProblems), 65},
		{fmt.Errorf("pruning the Backup: %w", backup.ErrLeft), 65},
		{fmt.Errorf("taking a Backup: %w", backup.ErrRefused), 77},
	}
	for _, tt := range tests {
		if got := exitStatus(tt.err); got != tt.want {
			t.Errorf("exitStatus(%v) = %d, want %d", tt.err, got, tt.want)
		}
	}
}
