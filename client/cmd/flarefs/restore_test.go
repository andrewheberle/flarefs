package main

import (
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"testing"

	"github.com/andrewheberle/flarefs/client/internal/backup"
)

func TestNewRestoreConfig(t *testing.T) {
	withKey := map[string]string{masterKeyEnv: base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{7}, 32))}
	list := backupListFlags{snapshot: "20270102T030405Z"}
	for _, tt := range []struct {
		name    string
		args    []string
		vars    map[string]string
		flags   restoreFlags
		wantErr string
	}{
		{name: "a path", args: []string{"/backups/dev", "/Docs/a"}, vars: withKey, flags: restoreFlags{backupListFlags: list, toFolder: "/out", dryRun: true}},
		{name: "no destination", args: []string{"/backups/dev", "/"}, vars: withKey, wantErr: "--to-folder"},
		{name: "no path", args: []string{"/backups/dev"}, vars: withKey, flags: restoreFlags{toFolder: "/out"}, wantErr: "got 1 arguments"},
		{name: "no key", args: []string{"/backups/dev", "/"}, flags: restoreFlags{toFolder: "/out"}, wantErr: "needs the master key"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			cfg, err := newRestoreConfig(tt.args, tt.flags, keyEnv(tt.vars, nil, &bytes.Buffer{}))
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("err = %v, want one mentioning %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if cfg.folder != "/backups/dev" || !slices.Equal(cfg.files.path, []string{"Docs", "a"}) || cfg.files.snapshot != list.snapshot || cfg.toFolder != "/out" || !cfg.dryRun {
				t.Errorf("config %+v", cfg)
			}
		})
	}
}

func TestRestoreOutput(t *testing.T) {
	for _, dry := range []bool{false, true} {
		var out, notes bytes.Buffer
		o := newRestoreOutput(restoreConfig{toFolder: "/out", dryRun: dry}, &out, &notes)
		o.each([]string{"Docs"}, backup.Entry{Folder: true}, nil)
		o.each([]string{"Docs", "a"}, backup.Entry{Size: 5}, nil)
		o.each([]string{"Docs", "b"}, backup.Entry{Size: 6}, errors.New("it's damaged"))
		if err := o.finish(backup.Restored{Files: 1, Folders: 1, Skipped: 1, Bytes: 5}); err != nil {
			t.Fatal(err)
		}
		if want := "Skipped /Docs/b: it's damaged\n"; notes.String() != want {
			t.Errorf("dry %v: notes %q, want %q", dry, notes.String(), want)
		}
		did, lines := "Restored", 1
		if dry {
			did, lines = "Would restore", 4
		}
		if got := out.String(); !strings.HasSuffix(got, did+" to /out: files 1, folders 1, bytes 5, skipped 1\n") ||
			strings.Count(got, "\n") != lines || strings.Contains(got, "/Docs/a\n") != dry || strings.Contains(got, "/Docs/b") {
			t.Errorf("dry %v: it printed\n%s", dry, got)
		}
	}
	o := newRestoreOutput(restoreConfig{}, &failsOnce{}, io.Discard)
	if err := o.finish(backup.Restored{}); !errors.Is(err, io.ErrShortWrite) {
		t.Errorf("a failed write: %v", err)
	}
	o = newRestoreOutput(restoreConfig{}, io.Discard, &failsOnce{})
	o.each([]string{"a"}, backup.Entry{}, errors.New("it's damaged"))
	o.each([]string{"b"}, backup.Entry{}, errors.New("it's damaged"))
	if err := o.finish(backup.Restored{Skipped: 2}); !errors.Is(err, io.ErrShortWrite) {
		t.Errorf("a failed write of a skipped file: %v", err)
	}
}

func TestRestoreExitStatus(t *testing.T) {
	if got := exitStatus(fmt.Errorf("restoring: %w", backup.ErrSkipped)); got != 65 {
		t.Errorf("status %d, want 65", got)
	}
}
