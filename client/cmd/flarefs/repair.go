package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/url"
	"strings"

	"github.com/andrewheberle/flarefs/client/internal/backup"
	"github.com/andrewheberle/flarefs/client/internal/data"
	"github.com/andrewheberle/flarefs/client/internal/printable"
	"github.com/andrewheberle/simplecommand"
	"github.com/bep/simplecobra"
	"github.com/spf13/cobra"
)

// adminTokenEnv names the environment variable that holds the server's admin
// token (ADR 0027). It's never a flag's value, which would show in the
// process list.
const adminTokenEnv = "FLAREFS_ADMIN_TOKEN" //nolint:gosec // a variable's name, not a token.

// repairCommand is `flarefs repair <folder>`: it puts a Volume's lost chunks
// back from a Backup (ADR 0030).
type repairCommand struct {
	*simplecommand.Command

	env   environment
	flags repairFlags
}

// repairFlags holds the command's flags as given.
type repairFlags struct {
	bucketFlags

	server         string
	adminTokenFile string
	dryRun         bool
}

// repairConfig is a validated request.
type repairConfig struct {
	place  backupPlace
	server *url.URL
	token  string
	dryRun bool
	// concurrency is how many chunks to send at once: 8, as before a
	// mount downloaded more at once (#505).
	concurrency int
}

func newRepairCommand(env environment) *repairCommand {
	return &repairCommand{
		Command: simplecommand.New("repair", "Puts a Volume's lost chunks back from a Backup",
			simplecommand.WithLong("Puts back the chunks that the Volume has lost, from the Backup of it in <folder>. "+
				"A chunk is lost when its object in R2 is missing or damaged, and every file that uses it can't be read until it's back. "+
				"The server logs when it finds one.\n\n"+
				"The Volume is always the one the Backup was taken from, and the command says which before it starts. "+
				"No other can be repaired from it, as each Volume's chunks are encrypted with a key of its own: to put files into another Volume, see flarefs restore.\n\n"+
				"It changes only lost chunks: no file, name or history changes, and no healthy chunk is written over. "+
				"Each chunk is checked against the Backup's checksum before it's sent, and by the server before it's stored.\n\n"+
				"Needs the server's admin token, from --admin-token-file or else the "+adminTokenEnv+" environment variable. "+
				"--server has to say where to send it, as the address in the Backup's folder could have been changed. "+
				"It needs no master key.\n\n"+
				"It writes nothing to the folder, and can run during a Backup. If it's interrupted, run it again.\n\n"+
				"It prints how many chunks were lost, and how many it repaired. Of the rest, some may be no longer lost, such as those a client that had them healed meanwhile. "+
				"Some the Backup may lack, or have only damaged. "+
				"And the bucket lock keeps a damaged object for 7 days after it was written, so one it still keeps can be repaired by a later run.\n\n"+
				"Exits with 0 if no chunk it found is still lost, 65 if some are, 77 if the server refused the admin token, 78 if the server URL isn't one it can use, and 1 for anything else. "+
				"A dry run repairs nothing: its status is 0 if every chunk it found looks repairable, and 65 if the Backup can't repair some. "+
				"It can't tell which chunks the bucket lock keeps, or the server would refuse."+bucketHelp),
			simplecommand.WithArgs(cobra.ExactArgs(1)),
		),
		env: env,
	}
}

// Init adds the command's flags.
func (c *repairCommand) Init(cd *simplecobra.Commandeer) error {
	if err := c.Command.Init(cd); err != nil {
		return fmt.Errorf("initialising the repair command: %w", err)
	}
	cd.CobraCommand.Use = "repair <folder> --server <server-url> [flags]"
	flags := cd.CobraCommand.Flags()
	c.flags.addPlace(flags)
	flags.StringVar(&c.flags.server, "server", "", "the server's URL, which the admin token is sent to (required)")
	flags.StringVar(&c.flags.adminTokenFile, "admin-token-file", "", "read the admin token from this file instead of "+adminTokenEnv)
	flags.BoolVar(&c.flags.dryRun, "dry-run", false, "check which lost chunks the Backup can repair, and send nothing")
	return nil
}

// Run repairs the chunks.
func (c *repairCommand) Run(ctx context.Context, _ *simplecobra.Commandeer, args []string) error {
	cfg, err := newRepairConfig(args, c.flags, c.env)
	if err != nil {
		return err
	}
	r, err := cfg.place.open(ctx, slog.New(slog.NewTextHandler(c.env.stderr, nil)))
	if err != nil {
		return err
	}
	volume, recorded := r.Volume()
	if !volumeID.MatchString(volume) {
		return fmt.Errorf("the Backup's folder names the Volume %q, which isn't a Volume's ID", volume)
	}
	if cfg.server == nil {
		return fmt.Errorf("say which server to send the admin token to, with --server: the Backup's folder names %s, but could have been changed", printable.Line(recorded))
	}
	// Before it starts, so that a wrong one can be stopped.
	if err := announceRepair(c.env.stderr, cfg, volume); err != nil {
		return err
	}
	done, err := r.Repair(ctx, backup.RepairConfig{Server: cfg.server, AdminToken: cfg.token, Concurrency: cfg.concurrency, DryRun: cfg.dryRun})
	if err != nil {
		err = fmt.Errorf("repairing the Volume %s at %s: %w", volume, cfg.server, err)
	}
	stopped := err != nil && !errors.Is(err, backup.ErrUnrepaired)
	if stopped && done.Lost == 0 {
		return err
	}
	// Even if it stopped, as the next run lists only the chunks still lost.
	return errors.Join(err, printRepaired(c.env.stdout, cfg, volume, done, stopped))
}

// announceRepair says which Volume it's about to repair.
func announceRepair(notes io.Writer, cfg repairConfig, volume string) error {
	doing := "Repairing"
	if cfg.dryRun {
		doing = "Dry run of repairing"
	}
	if _, err := fmt.Fprintf(notes, "%s the Volume %s at %s\n", doing, volume, cfg.server); err != nil {
		return fmt.Errorf("printing what it repairs: %w", err)
	}
	return nil
}

// printRepaired prints what came of the lost chunks, or of those it got to if
// it stopped early.
func printRepaired(out io.Writer, cfg repairConfig, volume string, done backup.Repaired, stopped bool) error {
	what, lost, repaired := "Repaired", "lost chunks", "repaired"
	if cfg.dryRun {
		what, repaired = "Dry run of repairing", "can be repaired"
	}
	if stopped {
		what, lost = "Stopped partway: "+what, "lost chunks it got to"
	}
	text := fmt.Sprintf("%s the Volume %s at %s: %s %d, %s %d, bytes %d, no longer lost %d, lacking in the Backup %d, kept by the bucket lock %d\n",
		what, volume, cfg.server, lost, done.Lost, repaired, done.Repaired, done.Bytes, done.NotLost, done.Lacking, done.Locked)
	if done.Locked > 0 {
		text += "The bucket lock keeps an object for 7 days after it was written: run this again after that to repair those chunks.\n"
	}
	if _, err := io.WriteString(out, text); err != nil {
		return fmt.Errorf("printing what was repaired: %w", err)
	}
	return nil
}

// newRepairConfig validates the command's arguments and flags, and reads the
// admin token. The server is nil if none is given, for Run to say which the
// Backup names.
func newRepairConfig(args []string, flags repairFlags, env environment) (repairConfig, error) {
	if len(args) != 1 {
		return repairConfig{}, fmt.Errorf("want <folder>, got %d arguments", len(args))
	}
	place, err := flags.place(args[0], env)
	if err != nil {
		return repairConfig{}, err
	}
	cfg := repairConfig{place: place, dryRun: flags.dryRun, concurrency: data.BulkTransfers}
	if flags.server == "" {
		return cfg, nil
	}
	if cfg.server, err = parseServerURL(flags.server); err != nil {
		return repairConfig{}, err
	}
	if cfg.token, err = readAdminToken(flags.adminTokenFile, env); err != nil {
		return repairConfig{}, err
	}
	return cfg, nil
}

// readAdminToken reads the admin token from file if it's given, and otherwise
// from the environment. Its errors never quote the token. It warns of a file
// that everyone can read.
func readAdminToken(file string, env environment) (string, error) {
	text, where := env.getenv(adminTokenEnv), adminTokenEnv
	if file != "" {
		b, err := env.readFile(file)
		if err != nil {
			return "", fmt.Errorf("reading the admin token file: %w", err)
		}
		// A byte order mark, as Windows Notepad may write, isn't part of it.
		text, where = strings.TrimPrefix(string(b), "\xEF\xBB\xBF"), "the admin token file "+file
	}
	token := strings.TrimSpace(text)
	if token == "" && file == "" {
		return "", fmt.Errorf("a repair needs the server's admin token: give it in %s or a file named by --admin-token-file", adminTokenEnv)
	}
	if token == "" || strings.ContainsFunc(token, func(r rune) bool { return r <= ' ' || r > '~' }) {
		return "", fmt.Errorf("%s doesn't hold an admin token", where)
	}
	warnOpenKeyFile(slog.New(slog.NewTextHandler(env.stderr, nil)), "admin token", file)
	return token, nil
}
