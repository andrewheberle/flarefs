package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strings"

	"github.com/andrewheberle/flarefs/client/internal/backup"
	"github.com/andrewheberle/flarefs/client/internal/printable"
	"github.com/andrewheberle/simplecommand"
	"github.com/bep/simplecobra"
	"github.com/spf13/cobra"
)

// backupVerifyCommand is `flarefs backup verify <folder>`: it checks that a
// Backup is whole and can be opened.
type backupVerifyCommand struct {
	*simplecommand.Command

	env   environment
	flags backupVerifyFlags
}

// backupVerifyFlags holds the command's flags as given.
type backupVerifyFlags struct {
	bucketFlags

	masterKeyFile string
	snapshot      string
	read          bool
}

// backupVerifyConfig is a validated request.
type backupVerifyConfig struct {
	place    backupPlace
	snapshot string
	read     bool
	// master is nil to check without opening anything.
	master *backup.MasterKey
}

func newBackupVerifyCommand(env environment) *backupVerifyCommand {
	return &backupVerifyCommand{
		Command: simplecommand.New("verify", "Checks that a Backup is whole and can be opened",
			simplecommand.WithLong("Checks every finished snapshot in the Backup in <folder>, or the one --snapshot names. "+
				"It checks that their manifests and records can be read and agree, that each has every record it needs, that every chunk they need is there and has a checksum, and that the Volume's wrapped key is there. "+
				"That needs no key, and doesn't read the chunks, so it doesn't notice a damaged one.\n\n"+
				"With --read, it also reads every chunk they need, once each, and checks it against its checksum. That takes as long as reading the whole Backup.\n\n"+
				"With the master key, from --master-key-file or else the "+masterKeyEnv+" environment variable, it also unwraps the Volume's key, opens every record, checks each chunk's size, and opens a sample of 100 chunks and checks their content. "+
				"It has to be the newest master key, which opens every snapshot. "+
				"Use it where you work as the operator, and never on the machine that takes the daily Backup.\n\n"+
				"It prints every problem on a line of its own, after the ID of the snapshot it's in. "+
				"A chunk that was missing when a snapshot was taken counts, as that snapshot can't be restored whole.\n\n"+
				"It needs no server, changes nothing in the folder, and can run during a Backup.\n\n"+
				"Exits with 0 if it finds no problems, 65 if it finds any, and 1 if it can't check, such as with the wrong master key."+bucketHelp),
			simplecommand.WithArgs(cobra.ExactArgs(1)),
		),
		env: env,
	}
}

// Init adds the command's flags.
func (c *backupVerifyCommand) Init(cd *simplecobra.Commandeer) error {
	if err := c.Command.Init(cd); err != nil {
		return fmt.Errorf("initialising the backup verify command: %w", err)
	}
	cd.CobraCommand.Use = "verify <folder> [flags]"
	flags := cd.CobraCommand.Flags()
	c.flags.addPlace(flags)
	flags.StringVar(&c.flags.masterKeyFile, "master-key-file", "", "read the master key from this file instead of "+masterKeyEnv)
	flags.StringVar(&c.flags.snapshot, "snapshot", "", "check only the finished snapshot with this ID (default: all of them)")
	flags.BoolVar(&c.flags.read, "read", false, "read every chunk too, and check it against its checksum")
	return nil
}

// Run checks the Backup.
func (c *backupVerifyCommand) Run(ctx context.Context, _ *simplecobra.Commandeer, args []string) error {
	cfg, err := newBackupVerifyConfig(args, c.flags, c.env)
	if err != nil {
		return err
	}
	r, err := cfg.place.open(ctx, slog.New(slog.NewTextHandler(c.env.stderr, nil)))
	if err != nil {
		return err
	}
	done, err := r.Verify(ctx, backup.VerifyConfig{
		Snapshot: cfg.snapshot, Read: cfg.read, Master: cfg.master,
		Report: func(p backup.Problem) error { return printProblem(c.env.stdout, p) },
	})
	if err != nil && !errors.Is(err, backup.ErrProblems) {
		return fmt.Errorf("checking the Backup: %w", err)
	}
	volume, _ := r.Volume()
	if printErr := printVerified(c.env.stdout, volume, cfg, done); printErr != nil {
		return printErr
	}
	if err != nil {
		return fmt.Errorf("checking the Backup: %w", err)
	}
	return nil
}

// newBackupVerifyConfig validates the command's arguments and flags, and
// reads the master key if there's one.
func newBackupVerifyConfig(args []string, flags backupVerifyFlags, env environment) (backupVerifyConfig, error) {
	if len(args) != 1 {
		return backupVerifyConfig{}, fmt.Errorf("want <folder>, got %d arguments", len(args))
	}
	place, err := flags.place(args[0], env)
	if err != nil {
		return backupVerifyConfig{}, err
	}
	cfg := backupVerifyConfig{place: place, snapshot: flags.snapshot, read: flags.read}
	if flags.masterKeyFile == "" && strings.TrimSpace(env.getenv(masterKeyEnv)) == "" {
		return cfg, nil
	}
	master, err := readMasterKey(flags.masterKeyFile, env)
	if err != nil {
		return backupVerifyConfig{}, err
	}
	cfg.master = &master
	return cfg, nil
}

// printProblem prints a problem on a line of its own.
func printProblem(out io.Writer, p backup.Problem) error {
	in := p.Snapshot
	if in == "" {
		in = "every snapshot"
	}
	if _, err := fmt.Fprintf(out, "%s: %s\n", printable.Line(in), printable.Line(p.Text)); err != nil {
		return fmt.Errorf("printing a problem: %w", err)
	}
	return nil
}

// printVerified prints what was checked, and what wasn't.
func printVerified(out io.Writer, volume string, cfg backupVerifyConfig, done backup.Verified) error {
	read, opened := "chunks not read, as that needs --read", "nothing opened, as that needs the master key"
	if cfg.read {
		read = fmt.Sprintf("chunks read %d, bytes %d", done.Read, done.Bytes)
	}
	if cfg.master != nil {
		if !cfg.read {
			read = "not every chunk read or checked against its checksum, as that needs --read"
		}
		opened = fmt.Sprintf("records opened %d, chunks opened %d", done.Records, done.Opened)
	}
	if _, err := fmt.Fprintf(out, "Checked the Backup of the Volume %s: snapshots %d, chunks there %d, problems %d; %s; %s\n",
		printable.Line(volume), done.Snapshots, done.Chunks, done.Problems, read, opened); err != nil {
		return fmt.Errorf("printing what was checked: %w", err)
	}
	return nil
}
