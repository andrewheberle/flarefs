package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"testing"

	"github.com/andrewheberle/flarefs/client/internal/backup"
	"github.com/andrewheberle/flarefs/client/internal/data"
	flarefsv1 "github.com/andrewheberle/flarefs/client/internal/gen/flarefs/v1"
	"github.com/andrewheberle/flarefs/client/internal/oauth"
	"github.com/bep/simplecobra"
	"github.com/spf13/cobra"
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
			if tt.flags.concurrency == 0 {
				tt.flags.concurrency = data.BulkTransfers
			}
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
			if cfg.place.folder != "/backups/dev" || !slices.Equal(cfg.files.path, []string{"Docs", "a"}) || cfg.files.snapshot != list.snapshot || cfg.toFolder != "/out" || !cfg.dryRun {
				t.Errorf("config %+v", cfg)
			}
		})
	}
}

// TestConcurrencyDefaults checks that --concurrency defaults to 8 for
// backup run and restore, as docs/operating.md says: a mount downloads more
// chunks at once since #505, but these commands don't.
func TestConcurrencyDefaults(t *testing.T) {
	env := keyEnv(nil, nil, &bytes.Buffer{})
	for _, tt := range []struct {
		name string
		cmd  simplecobra.Commander
	}{
		{"backup run", newBackupRunCommand(env)},
		{"restore", newRestoreCommand(env)},
	} {
		t.Run(tt.name, func(t *testing.T) {
			cd := &simplecobra.Commandeer{Command: tt.cmd, CobraCommand: &cobra.Command{}}
			if err := tt.cmd.Init(cd); err != nil {
				t.Fatal(err)
			}
			if got := cd.CobraCommand.Flags().Lookup("concurrency").DefValue; got != "8" {
				t.Errorf("--concurrency defaults to %s, want 8", got)
			}
		})
	}
}

func TestRestoreOutput(t *testing.T) {
	for _, dry := range []bool{false, true} {
		var out, notes bytes.Buffer
		o := newRestoreOutput(restoreConfig{toFolder: "/out", dryRun: dry}, &out, &notes)
		o.each([]string{"Docs"}, backup.Entry{Folder: true}, backup.Created, nil)
		o.each([]string{"Docs", "a"}, backup.Entry{Size: 5}, backup.Created, nil)
		o.each([]string{"Docs", "b"}, backup.Entry{Size: 6}, 0, errors.New("it's damaged"))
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
	o.each([]string{"a"}, backup.Entry{}, 0, errors.New("it's damaged"))
	o.each([]string{"b"}, backup.Entry{}, 0, errors.New("it's damaged"))
	if err := o.finish(backup.Restored{Skipped: 2}); !errors.Is(err, io.ErrShortWrite) {
		t.Errorf("a failed write of a skipped file: %v", err)
	}
}

func TestRestoreExitStatus(t *testing.T) {
	if got := exitStatus(fmt.Errorf("restoring: %w", backup.ErrSkipped)); got != 65 {
		t.Errorf("status %d, want 65", got)
	}
}

func TestRestoreToVolumeFlags(t *testing.T) {
	withKey := map[string]string{masterKeyEnv: base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{7}, 32))}
	for _, tt := range []struct {
		name    string
		flags   restoreFlags
		wantErr string
	}{
		{name: "to the Volume", flags: restoreFlags{toVolume: true, volumeRestoreFlags: volumeRestoreFlags{beside: true}}},
		{name: "both", flags: restoreFlags{toVolume: true, toFolder: "/out"}, wantErr: "only one of"},
		{name: "beside a folder", flags: restoreFlags{toFolder: "/out", volumeRestoreFlags: volumeRestoreFlags{beside: true}}, wantErr: "only for --to-volume"},
		{name: "into an existing Volume", flags: restoreFlags{toVolume: true, volumeRestoreFlags: volumeRestoreFlags{intoExisting: true}}},
		{name: "into an existing folder", flags: restoreFlags{toFolder: "/out", volumeRestoreFlags: volumeRestoreFlags{intoExisting: true}}, wantErr: "only for --to-volume"},
		{name: "a Volume for a folder", flags: restoreFlags{toFolder: "/out", volumeRestoreFlags: volumeRestoreFlags{volume: "dev"}}, wantErr: "only for --to-volume"},
		{name: "many at once", flags: restoreFlags{toVolume: true, concurrency: 64}},
		{name: "too many at once", flags: restoreFlags{toVolume: true, concurrency: 65}, wantErr: "--concurrency must be 1 to 64"},
		{name: "less than one at once", flags: restoreFlags{toVolume: true, concurrency: -1}, wantErr: "--concurrency must be 1 to 64"},
		{name: "several at once for a folder", flags: restoreFlags{toFolder: "/out", concurrency: 2}, wantErr: "only for --to-volume"},
		{name: "a server for a folder", flags: restoreFlags{toFolder: "/out", volumeRestoreFlags: volumeRestoreFlags{server: "https://x"}}, wantErr: "only for --to-volume"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if tt.flags.concurrency == 0 {
				tt.flags.concurrency = data.BulkTransfers
			}
			_, err := newRestoreConfig([]string{"/backups/dev", "/a"}, tt.flags, keyEnv(withKey, nil, &bytes.Buffer{}))
			if tt.wantErr == "" && err != nil || tt.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tt.wantErr)) {
				t.Errorf("err = %v, want %q", err, tt.wantErr)
			}
		})
	}
}

// TestVolumeTarget checks that it can be another Volume than the Backup's,
// and that a service key is never used with what only the folder names.
func TestVolumeTarget(t *testing.T) {
	const recorded, other = "https://recorded.example.com", "https://new.example.com"
	serviceKeys := map[string]string{serviceKeyEnv: "flarefs_sa_" + strings.Repeat("a", 32) + "_" + strings.Repeat("b", 43)}
	for _, tt := range []struct {
		name    string
		flags   volumeRestoreFlags
		vars    map[string]string
		signIn  bool
		folder  string
		want    string
		wantErr string
	}{
		{name: "a sign-in, to the Backup's Volume", signIn: true, want: "the Volume dev at " + recorded},
		{name: "a sign-in, to another server", flags: volumeRestoreFlags{server: other}, signIn: true, want: "the Volume dev at " + other},
		{name: "a sign-in, to another Volume", flags: volumeRestoreFlags{volume: "dev-test"}, signIn: true, want: "the Volume dev-test at " + recorded},
		{name: "a service key, to those given", flags: volumeRestoreFlags{server: other, volume: "dev-test"}, vars: serviceKeys, want: "the Volume dev-test at " + other},
		{name: "a service key alone", vars: serviceKeys, wantErr: "needs --server and --volume"},
		{name: "a service key without a server", flags: volumeRestoreFlags{volume: "dev"}, vars: serviceKeys, wantErr: "needs --server and --volume"},
		{name: "a service key without a Volume", flags: volumeRestoreFlags{server: recorded}, vars: serviceKeys, wantErr: "would restore to the Volume dev at " + recorded},
		{name: "no credentials", wantErr: "no sign-in"},
		{name: "a server without HTTPS", flags: volumeRestoreFlags{server: "http://new.example.com", volume: "dev"}, vars: serviceKeys, wantErr: "must start with https://"},
		{name: "a local server without HTTPS", flags: volumeRestoreFlags{server: "http://127.0.0.1:8787", volume: "dev"}, vars: serviceKeys, want: "the Volume dev at http://127.0.0.1:8787"},
		{name: "a wrong Volume ID", flags: volumeRestoreFlags{volume: "Dev/../x"}, signIn: true, wantErr: "volume ID"},
		{name: "a wrong Volume ID in the folder", folder: "Dev/../x", signIn: true, wantErr: "folder names the Volume"},
		{name: "a wrong one in the folder, and another given", folder: "Dev/../x", flags: volumeRestoreFlags{volume: "dev-test"}, signIn: true, want: "the Volume dev-test at " + recorded},
	} {
		t.Run(tt.name, func(t *testing.T) {
			env := fakeEnv(tt.signIn, &bytes.Buffer{})
			env.getenv = func(name string) string { return tt.vars[name] }
			folder := tt.folder
			if folder == "" {
				folder = "dev"
			}
			target, err := newVolumeTarget(tt.flags, recorded, folder, env)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Errorf("err = %v, want one mentioning %q", err, tt.wantErr)
				}
				return
			}
			if err != nil || target.String() != tt.want {
				t.Errorf("it's %v, %v, want %s", target, err, tt.want)
			}
		})
	}
}

func TestRestoreAnnounce(t *testing.T) {
	for dry, want := range map[bool]string{false: "Restoring to the Volume dev at https://x\n", true: "Dry run of restoring to the Volume dev at https://x\n"} {
		var notes bytes.Buffer
		o := newRestoreOutput(restoreConfig{dryRun: dry}, io.Discard, &notes)
		o.to = "the Volume dev at https://x"
		if err := o.announce(); err != nil || notes.String() != want {
			t.Errorf("dry %v: it printed %q, %v", dry, notes.String(), err)
		}
	}
	if err := newRestoreOutput(restoreConfig{}, io.Discard, &failsOnce{}).announce(); !errors.Is(err, io.ErrShortWrite) {
		t.Errorf("a failed write: %v", err)
	}
}

func TestRestoreToVolumeOutput(t *testing.T) {
	for _, dry := range []bool{false, true} {
		var out, notes bytes.Buffer
		o := newRestoreOutput(restoreConfig{dryRun: dry}, &out, &notes)
		o.to = "the Volume dev at https://x"
		o.each([]string{"a"}, backup.Entry{Size: 5}, backup.Replaced, nil)
		if err := o.finish(backup.Restored{Files: 3, Replaced: 1, Unchanged: 2, Folders: 4, Bytes: 50, Skipped: 5, Uploaded: 6, UploadedBytes: 40}); err != nil {
			t.Fatal(err)
		}
		did, uploaded := "Restored", "uploaded"
		if dry {
			did, uploaded = "Would restore", "to upload"
		}
		want := did + " to the Volume dev at https://x: files created 2, replaced 1, unchanged 2, folders created 4, bytes 50, skipped 5; chunks " + uploaded + " 6, bytes 40\n"
		if got := out.String(); !strings.HasSuffix(got, want) || strings.Contains(got, "\nreplace ") != dry {
			t.Errorf("dry %v: it printed\n%s\nwant\n%s", dry, got, want)
		}
	}
}

// callFunc is a Session's Call.
type callFunc func(*flarefsv1.ClientMessage) (*flarefsv1.Reply, error)

func (f callFunc) Call(_ context.Context, msg *flarefsv1.ClientMessage) (*flarefsv1.Reply, error) {
	return f(msg)
}

func TestHeldHandles(t *testing.T) {
	var next uint64
	h := &heldHandles{handles: map[uint64]bool{}}
	h.calls = callFunc(func(msg *flarefsv1.ClientMessage) (*flarefsv1.Reply, error) {
		if msg.GetRelease() != nil {
			if got := h.list(); !slices.Equal(got, []uint64{2}) {
				t.Errorf("as it's released, it holds %v", got)
			}
			return nil, errors.New("the connection dropped")
		}
		next++
		return &flarefsv1.Reply{Result: &flarefsv1.Reply_Open{Open: &flarefsv1.OpenResult{Handle: next}}}, nil
	})
	for range 2 {
		if _, err := h.Call(t.Context(), &flarefsv1.ClientMessage{Call: &flarefsv1.ClientMessage_Open{}}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := h.Call(t.Context(), &flarefsv1.ClientMessage{Call: &flarefsv1.ClientMessage_Release{Release: &flarefsv1.Release{Handle: 1}}}); err == nil {
		t.Error("it hid the error")
	}
	if got := h.list(); !slices.Equal(got, []uint64{2}) {
		t.Errorf("it holds %v, want only 2", got)
	}
}

// TestRestoreRefused checks that a refusal found by an upload, whose own
// error only quotes it, still says what to do.
func TestRestoreRefused(t *testing.T) {
	server, err := parseServerURL("https://x.example.com")
	if err != nil {
		t.Fatal(err)
	}
	ctx, stop := context.WithCancelCause(t.Context())
	stop(fmt.Errorf("renewing: %w", oauth.ErrRefused))
	if err := restoreRefused(ctx, server, errors.New("uploading a chunk")); !strings.Contains(err.Error(), "flarefs login https://x.example.com") {
		t.Errorf("a sign-in: %v", err)
	}
	ctx, stop = context.WithCancelCause(t.Context())
	stop(errServiceKeyRefused)
	if err := restoreRefused(ctx, server, errors.New("uploading a chunk")); exitStatus(err) != exitKeyRefused {
		t.Errorf("a service key: %v", err)
	}
}
