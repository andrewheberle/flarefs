package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"

	"github.com/andrewheberle/flarefs/client/internal/backup"
	"github.com/andrewheberle/flarefs/client/internal/data"
	"github.com/andrewheberle/simplecommand"
	"github.com/bep/simplecobra"
	"github.com/spf13/cobra"
)

// restoreCommand is `flarefs restore <folder> <path>` with --to-folder <dir>
// or --to-volume: it gets files back out of a Backup. The `flarefs backup`
// commands are for the Backup itself (ADR 0028).
type restoreCommand struct {
	*simplecommand.Command

	env   environment
	flags restoreFlags
}

// restoreFlags holds the command's flags as given.
type restoreFlags struct {
	backupListFlags

	toFolder string
	toVolume bool
	dryRun   bool
	// concurrency is only for a restore to the Volume too, but has a default.
	concurrency int
	volumeRestoreFlags
}

// restoreConfig is a validated request.
type restoreConfig struct {
	folder string
	files  backupFilesConfig
	// toFolder is empty to restore to the Volume.
	toFolder string
	volume   volumeRestoreFlags
	// concurrency is how many files to restore to the Volume at once.
	concurrency int
	dryRun      bool
}

func newRestoreCommand(env environment) *restoreCommand {
	return &restoreCommand{
		Command: simplecommand.New("restore", "Restores files from a Backup",
			simplecommand.WithLong("Restores the file or folder at <path> from the Backup in <folder>, with everything under it, into a local folder with --to-folder, or into a Volume with --to-volume. "+
				"<path> is from the Volume's root, with / or \\ between names, and / is the whole Volume. "+
				"It's as it was in the newest complete snapshot unless --snapshot names another, and the command says which it used.\n\n"+
				"Each file is checked as it's restored. "+
				"One that can't be restored, such as one whose chunk is missing or damaged, is skipped and named, and the rest are restored.\n\n"+
				"With --to-folder, it needs no server. The folder must exist, and nothing in it is overwritten: if anything it would write there is there already, it writes nothing.\n\n"+
				"With --to-volume, it saves the files to the Volume the Backup is of, as a mount would, uploading only the chunks the Volume lacks. "+
				"--server and --volume name another Volume to restore to instead, which must exist already. It says which Volume it's restoring to before it starts. "+
				"A file that's there gets the restored content as its next Generation, so flarefs history can undo it, and one with the same content is left alone. "+
				"A file that's gone comes back at its path. Files the snapshot hasn't got are left alone. "+
				"A file that's open elsewhere in a way that conflicts, or is read-only, is skipped. "+
				"With --beside as well, it restores to a new file or folder beside the old one instead, named \"<name> (restored <snapshot ID>)<extension>\". "+
				"Restoring / needs an empty Volume, or --into-existing. "+
				"It restores several files at once, as many as --concurrency says. "+
				"The server is the one the Backup was first taken from, unless --server gives another. "+
				credentialHelp+" A service key needs --server and --volume as well, as it would otherwise be used with whichever ones the Backup's folder names.\n\n"+
				"This needs the master key, from --master-key-file or else the "+masterKeyEnv+" environment variable. "+
				"Use it where you work as the operator, and never on the machine that takes the daily Backup.\n\n"+
				"It changes nothing in the Backup, and can run during one. "+
				"flarefs backup list shows which snapshots and files there are to restore. "+
				"To get back an earlier Generation of a file from the Volume itself, see flarefs history.\n\n"+
				"Exits with 0 once everything is restored, 65 if some files were skipped, 77 if the server refused the service key, and 1 for anything else. A dry run exits as the restore would, as far as it can tell."),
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
	cd.CobraCommand.Use = "restore <folder> <path> (--to-folder <dir> | --to-volume) [flags]"
	flags := cd.CobraCommand.Flags()
	flags.StringVar(&c.flags.toFolder, "to-folder", "", "restore into this folder, which must exist")
	flags.BoolVar(&c.flags.toVolume, "to-volume", false, "restore into a Volume: the one that was backed up, unless --server or --volume names another")
	flags.BoolVar(&c.flags.beside, "beside", false, "with --to-volume, restore to a new file or folder beside the old one, leaving it as it is")
	flags.BoolVar(&c.flags.intoExisting, "into-existing", false, "with --to-volume, let / be restored into a Volume that has files in it already, such as after a restore that was interrupted")
	flags.StringVar(&c.flags.server, "server", "", "with --to-volume, the server's URL (default: the one the Backup was first taken from); needed with a service key")
	flags.StringVar(&c.flags.volume, "volume", "", "with --to-volume, the ID of the Volume to restore to (default: the one the Backup is of); needed with a service key")
	flags.StringVar(&c.flags.serviceKeyFile, "service-key-file", "", "with --to-volume, read a service account's key from this file instead of "+serviceKeyEnv)
	flags.StringVar(&c.flags.cacheDir, "cache-dir", "", "with --to-volume, the cache folder of the mounts the sign-in was made for, which holds the Device's ID (default: the user cache directory); unused with a service key, which names its Device")
	flags.IntVar(&c.flags.concurrency, "concurrency", data.MaxTransfers, "with --to-volume, how many files to restore at once, and how many chunks to upload at once for all of them")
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
	if cfg.toFolder == "" {
		return c.toVolume(ctx, cfg, r, s, at, log)
	}
	out := newRestoreOutput(cfg, c.env.stdout, c.env.stderr)
	done, err := s.Restore(ctx, at, backup.RestoreConfig{To: cfg.toFolder, DryRun: cfg.dryRun, Each: out.each, Logger: log})
	return out.result(s.ID, done, err)
}

// result prints what a restore from the snapshot id did, and returns its
// error, err, or one from printing.
func (o *restoreOutput) result(id string, done backup.Restored, err error) error {
	if err != nil && !errors.Is(err, backup.ErrSkipped) {
		return errors.Join(fmt.Errorf("restoring from the snapshot %s: %w", id, err), o.flush())
	}
	if printErr := o.finish(done); printErr != nil {
		return printErr
	}
	if err != nil {
		return fmt.Errorf("restoring from the snapshot %s: %w", id, err)
	}
	return nil
}

// newRestoreConfig validates the command's arguments and flags, and
// reads the master key.
func newRestoreConfig(args []string, flags restoreFlags, env environment) (restoreConfig, error) {
	if len(args) != 2 {
		return restoreConfig{}, fmt.Errorf("want <folder> <path>, got %d arguments", len(args))
	}
	switch {
	case flags.toFolder == "" && !flags.toVolume:
		return restoreConfig{}, errors.New("say where to restore to, with --to-folder <dir> or --to-volume")
	case flags.toFolder != "" && flags.toVolume:
		return restoreConfig{}, errors.New("give only one of --to-folder and --to-volume")
	case !flags.toVolume && flags.volumeRestoreFlags != volumeRestoreFlags{}:
		return restoreConfig{}, errors.New("--beside, --into-existing, --server, --volume, --service-key-file and --cache-dir are only for --to-volume")
	case !flags.toVolume && flags.concurrency != data.MaxTransfers:
		return restoreConfig{}, errors.New("--concurrency is only for --to-volume")
	case flags.concurrency < 1 || flags.concurrency > maxConcurrency:
		return restoreConfig{}, fmt.Errorf("--concurrency must be 1 to %d, not %d", maxConcurrency, flags.concurrency)
	}
	list, err := newBackupListConfig(args, flags.backupListFlags, env)
	if err != nil {
		return restoreConfig{}, err
	}
	return restoreConfig{folder: list.folder, files: *list.files, toFolder: flags.toFolder, volume: flags.volumeRestoreFlags, concurrency: flags.concurrency, dryRun: flags.dryRun}, nil
}

// restoreOutput prints what a restore does: to w what it did, and to notes
// each file it skipped, as it goes.
type restoreOutput struct {
	cfg restoreConfig
	// to says which Volume a restore to one is to.
	to    string
	w     *bufio.Writer
	notes io.Writer
	// notesErr is the first error writing to notes.
	notesErr error
}

func newRestoreOutput(cfg restoreConfig, out, notes io.Writer) *restoreOutput {
	o := &restoreOutput{cfg: cfg, w: bufio.NewWriter(out), notes: notes}
	if cfg.dryRun {
		if cfg.toFolder == "" {
			_, _ = fmt.Fprintf(o.w, "%-9s  ", "DOES")
		}
		printFileHeader(o.w)
	}
	return o
}

// announce says which Volume it's about to restore to.
func (o *restoreOutput) announce() error {
	doing := "Restoring to"
	if o.cfg.dryRun {
		doing = "Dry run of restoring to"
	}
	if _, err := fmt.Fprintf(o.notes, "%s %s\n", doing, o.to); err != nil {
		return fmt.Errorf("printing where it restores to: %w", err)
	}
	return nil
}

// each is told of each file and folder. An error writing comes back from
// flush.
func (o *restoreOutput) each(path []string, e backup.Entry, did backup.Action, err error) {
	switch {
	case err != nil:
		if _, err := fmt.Fprintf(o.notes, "Skipped %s: %v\n", volumePath(path), err); err != nil && o.notesErr == nil {
			o.notesErr = err
		}
	case o.cfg.dryRun:
		if o.cfg.toFolder == "" {
			_, _ = fmt.Fprintf(o.w, "%-9s  ", doesWhat(did))
		}
		printFile(o.w, path, e)
	}
}

func (o *restoreOutput) finish(done backup.Restored) error {
	did := "Restored"
	if o.cfg.dryRun {
		did = "Would restore"
	}
	if o.cfg.toFolder == "" {
		uploaded := "uploaded"
		if o.cfg.dryRun {
			uploaded = "to upload"
		}
		_, _ = fmt.Fprintf(o.w, "%s to %s: files created %d, replaced %d, unchanged %d, folders created %d, bytes %d, skipped %d; chunks %s %d, bytes %d\n", did, o.to,
			done.Files-done.Replaced, done.Replaced, done.Unchanged, done.Folders, done.Bytes, done.Skipped, uploaded, done.Uploaded, done.UploadedBytes)
		return o.flush()
	}
	_, _ = fmt.Fprintf(o.w, "%s to %s: files %d, folders %d, bytes %d, skipped %d\n", did, o.cfg.toFolder, done.Files, done.Folders, done.Bytes, done.Skipped)
	return o.flush()
}

// doesWhat is a dry run's word for did.
func doesWhat(did backup.Action) string {
	switch did {
	case backup.Replaced:
		return "replace"
	case backup.Unchanged:
		return "unchanged"
	default:
		return "create"
	}
}

// flush returns the first error printing any of it.
func (o *restoreOutput) flush() error {
	if err := errors.Join(o.w.Flush(), o.notesErr); err != nil {
		return fmt.Errorf("printing what was restored or skipped: %w", err)
	}
	return nil
}
