package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"

	"github.com/andrewheberle/flarefs/client/internal/backup"
	"github.com/andrewheberle/flarefs/client/internal/printable"
	"github.com/andrewheberle/simplecommand"
	"github.com/bep/simplecobra"
	"github.com/spf13/cobra"
)

// How long `flarefs backup prune` keeps snapshots by default (ADR 0028), and
// the most it can be told to.
const (
	keepDaily      = 30
	keepMonthly    = 12
	maxKeepDaily   = 36500
	maxKeepMonthly = 1200
)

// backupPruneCommand is `flarefs backup prune <folder>`: it deletes a
// Backup's old snapshots, and the chunks only they needed.
type backupPruneCommand struct {
	*simplecommand.Command

	env   environment
	flags backupPruneFlags
}

// backupPruneFlags holds the command's flags as given.
type backupPruneFlags struct {
	daily, monthly int
	dryRun         bool
}

func newBackupPruneCommand(env environment) *backupPruneCommand {
	return &backupPruneCommand{
		Command: simplecommand.New("prune", "Deletes a Backup's old snapshots, and the chunks only they needed",
			simplecommand.WithLong("Deletes old snapshots from the Backup in <folder>, and then every chunk that none of the others needs. "+
				"It keeps one snapshot for each of the last --keep-daily days, and one for each of the last --keep-monthly months, counting today and this month. Days and months are in UTC. "+
				"For each, that's the newest complete one, or the newest incomplete one if none is complete.\n\n"+
				"It always keeps the newest complete snapshot, whatever its age, and one that isn't finished. "+
				"If a manifest, or the records of a snapshot it keeps, can't be read, it deletes nothing.\n\n"+
				"It prints what it does with each snapshot before it deletes anything. --dry-run prints that and how much it would free, and deletes nothing.\n\n"+
				"A file that can't be deleted, such as one that's locked, is left, and so are the chunks of a snapshot that can't be. The next prune tries again.\n\n"+
				"It needs no key and no server. It can't run during a Backup, as both use the folder's lock, but a dry run can.\n\n"+
				"Exits with 0 if it deleted all it meant to, 65 if some files couldn't be deleted, and 1 for anything else."),
			simplecommand.WithArgs(cobra.ExactArgs(1)),
		),
		env: env,
	}
}

// Init adds the command's flags.
func (c *backupPruneCommand) Init(cd *simplecobra.Commandeer) error {
	if err := c.Command.Init(cd); err != nil {
		return fmt.Errorf("initialising the backup prune command: %w", err)
	}
	cd.CobraCommand.Use = "prune <folder> [flags]"
	flags := cd.CobraCommand.Flags()
	flags.IntVar(&c.flags.daily, "keep-daily", keepDaily, "for how many days to keep one snapshot a day")
	flags.IntVar(&c.flags.monthly, "keep-monthly", keepMonthly, "for how many months to keep one snapshot a month")
	flags.BoolVar(&c.flags.dryRun, "dry-run", false, "print what would be deleted, and delete nothing")
	return nil
}

// Run prunes the Backup.
func (c *backupPruneCommand) Run(ctx context.Context, _ *simplecobra.Commandeer, args []string) error {
	cfg, err := newPruneConfig(args, c.flags, c.env)
	if err != nil {
		return err
	}
	done, err := backup.Prune(ctx, cfg)
	if err != nil {
		err = fmt.Errorf("pruning the Backup: %w", err)
	}
	stopped := err != nil && !errors.Is(err, backup.ErrLeft)
	if stopped && !done.Any() {
		return err
	}
	return errors.Join(err, printPruned(c.env.stdout, cfg, done, stopped))
}

// newPruneConfig validates the command's arguments and flags.
func newPruneConfig(args []string, flags backupPruneFlags, env environment) (backup.PruneConfig, error) {
	if len(args) != 1 {
		return backup.PruneConfig{}, fmt.Errorf("want <folder>, got %d arguments", len(args))
	}
	if args[0] == "" {
		return backup.PruneConfig{}, errors.New("the folder is empty")
	}
	if isBucket(args[0]) {
		return backup.PruneConfig{}, errors.New("a Backup in a bucket can't be pruned yet: only one in a folder on this machine can")
	}
	if flags.daily < 0 || flags.daily > maxKeepDaily {
		return backup.PruneConfig{}, fmt.Errorf("--keep-daily must be 0 to %d, not %d", maxKeepDaily, flags.daily)
	}
	if flags.monthly < 0 || flags.monthly > maxKeepMonthly {
		return backup.PruneConfig{}, fmt.Errorf("--keep-monthly must be 0 to %d, not %d", maxKeepMonthly, flags.monthly)
	}
	return backup.PruneConfig{
		Folder: args[0], Daily: flags.daily, Monthly: flags.monthly, DryRun: flags.dryRun,
		Report: func(s backup.Planned) error { return printPlanned(env.stdout, s, flags.dryRun) },
		Logger: slog.New(slog.NewTextHandler(env.stderr, nil)),
	}, nil
}

// printPlanned prints what's to be done with a snapshot, on a line.
func printPlanned(out io.Writer, s backup.Planned, dryRun bool) error {
	doing, why := "Deleting", ""
	if s.Keep != "" {
		doing, why = "Keeping", ": "+s.Keep
	}
	if dryRun {
		doing = map[string]string{"Deleting": "Would delete", "Keeping": "Would keep"}[doing]
	}
	state := ""
	if s.Finished && !s.Complete {
		state = ", incomplete"
	}
	if _, err := fmt.Fprintf(out, "%s the snapshot %s, taken %s%s%s\n", doing, printable.Line(s.ID), localTime(s.Taken.UnixNano()), state, printable.Line(why)); err != nil {
		return fmt.Errorf("printing a snapshot: %w", err)
	}
	return nil
}

// printPruned prints what was deleted, or would be, even if it stopped early.
func printPruned(out io.Writer, cfg backup.PruneConfig, done backup.Pruned, stopped bool) error {
	what, deleted := "Pruned", "deleted"
	if cfg.DryRun {
		what, deleted = "Dry run of pruning", "to delete"
	}
	if stopped {
		what = "Stopped partway: " + what
	}
	if _, err := fmt.Fprintf(out, "%s the Backup in %s: snapshots kept %d, %s %d; chunks %s %d; bytes freed %d; old wrapped keys %s %d; files that couldn't be deleted %d\n",
		what, cfg.Folder, done.Kept, deleted, done.Deleted, deleted, done.Chunks, done.Bytes, deleted, done.Keys, done.Left); err != nil {
		return fmt.Errorf("printing what was deleted: %w", err)
	}
	return nil
}
