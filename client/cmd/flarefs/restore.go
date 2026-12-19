package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"

	"github.com/andrewheberle/flarefs/client/internal/backup"
	"github.com/andrewheberle/simplecommand"
	"github.com/bep/simplecobra"
	"github.com/spf13/cobra"
)

// restoreCommand is `flarefs restore <folder> <path> --to-folder <dir>`: it
// gets files back out of a Backup. The `flarefs backup` commands are for
// the Backup itself (ADR 0028).
type restoreCommand struct {
	*simplecommand.Command

	env   environment
	flags restoreFlags
}

// restoreFlags holds the command's flags as given.
type restoreFlags struct {
	backupListFlags

	toFolder string
	dryRun   bool
}

// restoreConfig is a validated request.
type restoreConfig struct {
	folder   string
	files    backupFilesConfig
	toFolder string
	dryRun   bool
}

func newRestoreCommand(env environment) *restoreCommand {
	return &restoreCommand{
		Command: simplecommand.New("restore", "Restores files from a Backup",
			simplecommand.WithLong("Restores the file or folder at <path> from the Backup in <folder>, with everything under it, into the folder --to-folder names, which must exist. "+
				"<path> is from the Volume's root, with / or \\ between names, and / is the whole Volume. "+
				"It's as it was in the newest complete snapshot unless --snapshot names another, and the command says which it used.\n\n"+
				"It never overwrites: if anything it would write in that folder is there already, it writes nothing. "+
				"Each file is checked as it's restored, and has its name only once it's whole. "+
				"One that can't be restored, such as one whose chunk is missing or damaged, is skipped and named, and the rest are restored.\n\n"+
				"This needs the master key, from --master-key-file or else the "+masterKeyEnv+" environment variable. "+
				"Use it where you work as the operator, and never on the machine that takes the daily Backup.\n\n"+
				"It needs no server, changes nothing in the Backup, and can run during one. "+
				"flarefs backup list shows which snapshots and files there are to restore. "+
				"To get back an earlier Generation of a file from the Volume itself, see flarefs history.\n\n"+
				"Exits with 0 once everything is restored, 65 if some files were skipped, and 1 for anything else. A dry run exits as the restore would, as far as it can tell."),
			simplecommand.WithArgs(cobra.ExactArgs(2)),
		),
		env: env,
	}
}

// Init adds the command's flags.
func (c *restoreCommand) Init(cd *simplecobra.Commandeer) error {
	if err := c.Command.Init(cd); err != nil {
		return fmt.Errorf("initialising the restore command: %w", err)
	}
	cd.CobraCommand.Use = "restore <folder> <path> --to-folder <dir> [flags]"
	flags := cd.CobraCommand.Flags()
	flags.StringVar(&c.flags.toFolder, "to-folder", "", "restore into this folder, which must exist")
	flags.BoolVar(&c.flags.dryRun, "dry-run", false, "list what would be restored, and the files that lack chunks, and write nothing; it doesn't read the chunks, so it can't find every damaged one")
	flags.StringVar(&c.flags.masterKeyFile, "master-key-file", "", "read the master key from this file instead of "+masterKeyEnv)
	flags.StringVar(&c.flags.snapshot, "snapshot", "", "restore from the snapshot with this ID (default: the newest complete one)")
	return nil
}

// Run restores the files.
func (c *restoreCommand) Run(ctx context.Context, _ *simplecobra.Commandeer, args []string) error {
	cfg, err := newRestoreConfig(args, c.flags, c.env)
	if err != nil {
		return err
	}
	log := slog.New(slog.NewTextHandler(c.env.stderr, nil))
	r, err := backup.Open(ctx, cfg.folder, log)
	if err != nil {
		return fmt.Errorf("opening the Backup: %w", err)
	}
	s, err := openSnapshot(ctx, r, cfg.files, c.env.stderr)
	if err != nil {
		return err
	}
	defer func() { _ = s.Close() }()
	at, found := s.Find(cfg.files.path)
	if !found {
		return fmt.Errorf("the snapshot %s has no file or folder %s", s.ID, volumePath(cfg.files.path))
	}
	out := newRestoreOutput(cfg, c.env.stdout, c.env.stderr)
	done, err := s.Restore(ctx, at, backup.RestoreConfig{To: cfg.toFolder, DryRun: cfg.dryRun, Each: out.each, Logger: log})
	if err != nil && !errors.Is(err, backup.ErrSkipped) {
		return errors.Join(fmt.Errorf("restoring from the snapshot %s: %w", s.ID, err), out.flush())
	}
	if printErr := out.finish(done); printErr != nil {
		return printErr
	}
	if err != nil {
		return fmt.Errorf("restoring from the snapshot %s: %w", s.ID, err)
	}
	return nil
}

// newRestoreConfig validates the command's arguments and flags, and
// reads the master key.
func newRestoreConfig(args []string, flags restoreFlags, env environment) (restoreConfig, error) {
	if len(args) != 2 {
		return restoreConfig{}, fmt.Errorf("want <folder> <path>, got %d arguments", len(args))
	}
	if flags.toFolder == "" {
		return restoreConfig{}, errors.New("say where to restore to, with --to-folder <dir>")
	}
	list, err := newBackupListConfig(args, flags.backupListFlags, env)
	if err != nil {
		return restoreConfig{}, err
	}
	return restoreConfig{folder: list.folder, files: *list.files, toFolder: flags.toFolder, dryRun: flags.dryRun}, nil
}

// restoreOutput prints what a restore does: to w what it did, and to notes
// each file it skipped, as it goes.
type restoreOutput struct {
	cfg   restoreConfig
	w     *bufio.Writer
	notes io.Writer
	// notesErr is the first error writing to notes.
	notesErr error
}

func newRestoreOutput(cfg restoreConfig, out, notes io.Writer) *restoreOutput {
	o := &restoreOutput{cfg: cfg, w: bufio.NewWriter(out), notes: notes}
	if cfg.dryRun {
		printFileHeader(o.w)
	}
	return o
}

// each is told of each file and folder. An error writing comes back from
// flush.
func (o *restoreOutput) each(path []string, e backup.Entry, err error) {
	switch {
	case err != nil:
		if _, err := fmt.Fprintf(o.notes, "Skipped %s: %v\n", volumePath(path), err); err != nil && o.notesErr == nil {
			o.notesErr = err
		}
	case o.cfg.dryRun:
		printFile(o.w, path, e)
	}
}

func (o *restoreOutput) finish(done backup.Restored) error {
	did := "Restored"
	if o.cfg.dryRun {
		did = "Would restore"
	}
	_, _ = fmt.Fprintf(o.w, "%s to %s: files %d, folders %d, bytes %d, skipped %d\n", did, o.cfg.toFolder, done.Files, done.Folders, done.Bytes, done.Skipped)
	return o.flush()
}

// flush returns the first error printing any of it.
func (o *restoreOutput) flush() error {
	if err := errors.Join(o.w.Flush(), o.notesErr); err != nil {
		return fmt.Errorf("printing what was restored or skipped: %w", err)
	}
	return nil
}
