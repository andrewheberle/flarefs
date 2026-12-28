package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"iter"
	"log/slog"
	"slices"
	"strings"
	"text/tabwriter"

	"github.com/andrewheberle/flarefs/client/internal/backup"
	"github.com/andrewheberle/flarefs/client/internal/printable"
	"github.com/andrewheberle/simplecommand"
	"github.com/bep/simplecobra"
	"github.com/spf13/cobra"
)

// backupListCommand is `flarefs backup list <folder> [<path>]`: it lists a
// Backup's snapshots, or the files in one.
type backupListCommand struct {
	*simplecommand.Command

	env   environment
	flags backupListFlags
}

// backupListFlags holds the command's flags as given.
type backupListFlags struct {
	bucketFlags

	masterKeyFile string
	snapshot      string
}

// backupListConfig is a validated request.
type backupListConfig struct {
	place backupPlace
	// files is nil to list the snapshots.
	files *backupFilesConfig
}

// backupFilesConfig says which files of which snapshot to list.
type backupFilesConfig struct {
	path []string
	// snapshot is empty for the newest complete one.
	snapshot string
	master   backup.MasterKey
}

func newBackupListCommand(env environment) *backupListCommand {
	return &backupListCommand{
		Command: simplecommand.New("list", "Lists a Backup's snapshots, or the files in one",
			simplecommand.WithLong("Lists the snapshots in the Backup in <folder>, newest first. That needs no key.\n\n"+
				"With <path>, lists the file or folder there in one snapshot, and everything under it, with sizes in bytes and the times written. "+
				"<path> is from the Volume's root, with / or \\ between names, and / is the whole Volume. "+
				"It's the newest complete snapshot unless --snapshot names another, and the command says which it used.\n\n"+
				"The names are encrypted, so <path> needs the master key, from --master-key-file or else the "+masterKeyEnv+" environment variable. "+
				"Use it where you work as the operator, and never on the machine that takes the daily Backup.\n\n"+
				"It needs no server, changes nothing in the folder, and can run during a Backup."+bucketHelp),
			simplecommand.WithArgs(cobra.RangeArgs(1, 2)),
		),
		env: env,
	}
}

// Init adds the command's flags.
func (c *backupListCommand) Init(cd *simplecobra.Commandeer) error {
	if err := c.Command.Init(cd); err != nil {
		return fmt.Errorf("initialising the backup list command: %w", err)
	}
	cd.CobraCommand.Use = "list <folder> [<path>] [flags]"
	flags := cd.CobraCommand.Flags()
	c.flags.addPlace(flags)
	flags.StringVar(&c.flags.masterKeyFile, "master-key-file", "", "read the master key from this file instead of "+masterKeyEnv)
	flags.StringVar(&c.flags.snapshot, "snapshot", "", "list the files of the snapshot with this ID (default: the newest complete one)")
	return nil
}

// Run lists the snapshots or the files.
func (c *backupListCommand) Run(ctx context.Context, _ *simplecobra.Commandeer, args []string) error {
	cfg, err := newBackupListConfig(args, c.flags, c.env)
	if err != nil {
		return err
	}
	r, err := cfg.place.open(ctx, slog.New(slog.NewTextHandler(c.env.stderr, nil)))
	if err != nil {
		return err
	}
	if cfg.files == nil {
		return listSnapshots(ctx, r, c.env.stdout)
	}
	return listBackedUpFiles(ctx, r, *cfg.files, c.env.stdout, c.env.stderr)
}

// newBackupListConfig validates the command's arguments and flags, and
// reads the master key if it's needed.
func newBackupListConfig(args []string, flags backupListFlags, env environment) (backupListConfig, error) {
	if len(args) < 1 || len(args) > 2 {
		return backupListConfig{}, fmt.Errorf("want <folder> [<path>], got %d arguments", len(args))
	}
	place, err := flags.place(args[0], env)
	if err != nil {
		return backupListConfig{}, err
	}
	cfg := backupListConfig{place: place}
	if len(args) == 1 {
		if flags.snapshot != "" {
			return backupListConfig{}, errors.New("--snapshot needs a <path> to list, such as /")
		}
		return cfg, nil
	}
	if args[1] == "" {
		return backupListConfig{}, errors.New("the path is empty: use / for the whole Volume")
	}
	master, err := readMasterKey(flags.masterKeyFile, env)
	if err != nil {
		return backupListConfig{}, err
	}
	cfg.files = &backupFilesConfig{path: splitPath(args[1]), snapshot: flags.snapshot, master: master}
	return cfg, nil
}

// listSnapshots prints the Backup's snapshots to out, newest first.
func listSnapshots(ctx context.Context, r *backup.Reader, out io.Writer) error {
	snapshots, err := r.Snapshots(ctx)
	if err != nil {
		return fmt.Errorf("listing the snapshots: %w", err)
	}
	volume, server := r.Volume()
	// The tabwriter can lose an error from before its Flush, so write through
	// a bufio.Writer, whose Flush returns the first one.
	buf := bufio.NewWriter(out)
	w := tabwriter.NewWriter(buf, 0, 0, 2, ' ', 0)
	_, _ = fmt.Fprintf(w, "Backup of the Volume %s from %s\n", printable.Line(volume), printable.Line(server))
	_, _ = fmt.Fprintln(w, "SNAPSHOT\tTAKEN\tSTATE\tCHUNKS\tMISSING\tBYTES ADDED\tBYTES OF RECORDS")
	for _, s := range snapshots {
		if s.Unreadable {
			_, _ = fmt.Fprintf(w, "%s\t-\tunreadable\t-\t-\t-\t-\n", printable.Line(s.ID))
			continue
		}
		state, missing := "complete", fmt.Sprint(s.Missing)
		switch {
		case !s.Finished:
			// Which it lacks isn't known until it's finished.
			state, missing = "unfinished", "-"
		case !s.Complete:
			state = "incomplete"
		}
		_, _ = fmt.Fprintf(w, "%s\t%s\t%s\t%d\t%s\t%d\t%d\n",
			printable.Line(s.ID), localTime(s.Taken.UnixNano()), state, s.Chunks, missing, s.AddedBytes, s.RecordsBytes)
	}
	if err := errors.Join(w.Flush(), buf.Flush()); err != nil {
		return fmt.Errorf("printing the snapshots: %w", err)
	}
	return nil
}

// listBackedUpFiles prints the files that cfg asks for to out, and which
// snapshot they're from to notes, so that out holds only files.
func listBackedUpFiles(ctx context.Context, r *backup.Reader, cfg backupFilesConfig, out, notes io.Writer) error {
	s, err := openSnapshot(ctx, r, cfg, notes)
	if err != nil {
		return err
	}
	defer func() { _ = s.Close() }()
	if err := printFiles(ctx, s, cfg.path, out); err != nil {
		return fmt.Errorf("listing the files of the snapshot %s: %w", s.ID, err)
	}
	return nil
}

// openSnapshot opens the snapshot that cfg asks for, and prints which it is
// to notes. The caller closes it.
func openSnapshot(ctx context.Context, r *backup.Reader, cfg backupFilesConfig, notes io.Writer) (*backup.Snapshot, error) {
	s, err := r.Snapshot(ctx, cfg.snapshot, cfg.master)
	if err != nil {
		return nil, fmt.Errorf("opening the snapshot: %w", err)
	}
	lacks := ""
	if !s.Complete {
		lacks = fmt.Sprintf(", which is incomplete: %d of its chunks are missing", s.Missing)
	}
	if _, err := fmt.Fprintf(notes, "Snapshot %s, taken %s%s\n", printable.Line(s.ID), localTime(s.Taken.UnixNano()), lacks); err != nil {
		_ = s.Close()
		return nil, fmt.Errorf("printing the snapshot: %w", err)
	}
	return s, nil
}

// snapshotFiles is what's in a snapshot, as backup.Snapshot has it.
type snapshotFiles interface {
	Find(path []string) (backup.Found, bool)
	Walk(at backup.Entry) iter.Seq2[[]string, backup.Entry]
}

// printFiles prints the file or folder at path, and everything under it.
func printFiles(ctx context.Context, s snapshotFiles, path []string, out io.Writer) error {
	at, found := s.Find(path)
	if !found {
		return fmt.Errorf("there's no file or folder %s", strings.Join(path, "/"))
	}
	// Columns of a fixed width, and the path last, so that a whole Volume
	// needn't be held to line them up. An error comes back from Flush.
	w := bufio.NewWriter(out)
	printFileHeader(w)
	printFile(w, at.Path, at.Entry)
	for under, e := range s.Walk(at.Entry) {
		if err := ctx.Err(); err != nil {
			return err //nolint:wrapcheck // the caller says what was interrupted.
		}
		printFile(w, slices.Concat(at.Path, under), e)
	}
	if err := w.Flush(); err != nil {
		return fmt.Errorf("printing them: %w", err)
	}
	return nil
}

func printFileHeader(w *bufio.Writer) {
	_, _ = fmt.Fprintf(w, "%15s  %-19s  %s\n", "SIZE", "WRITTEN", "PATH")
}

// printFile prints a file or folder on a line of its own.
func printFile(w *bufio.Writer, path []string, e backup.Entry) {
	size, name := fmt.Sprint(e.Size), volumePath(path)
	if e.Folder {
		size = "-"
		name = strings.TrimSuffix(name, "/") + "/"
	}
	_, _ = fmt.Fprintf(w, "%15s  %-19s  %s\n", size, localTime(e.WrittenNs), name)
}

// volumePath is path as the commands print it, from the Volume's root.
func volumePath(path []string) string { return "/" + shownPath(path) }
