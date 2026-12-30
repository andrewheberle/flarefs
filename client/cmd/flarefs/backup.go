package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"

	"github.com/andrewheberle/flarefs/client/internal/backup"
	"github.com/andrewheberle/flarefs/client/internal/data"
	"github.com/andrewheberle/iecbyte"
	"github.com/andrewheberle/simplecommand"
	"github.com/bep/simplecobra"
	"github.com/spf13/cobra"
)

// exitIncomplete is the status `flarefs backup run` exits with when its
// snapshot lacks chunks, `flarefs backup verify` when it finds a problem,
// `flarefs backup prune` when it left files it couldn't delete,
// `flarefs restore` when it skipped files, and
// `flarefs repair` when chunks are still lost: EX_DATAERR from sysexits.h.
const exitIncomplete = 65

// maxConcurrency bounds --concurrency, here and for `flarefs restore`. Each
// download holds a chunk of up to 4 MiB in memory, and each upload one of up
// to 1 MiB.
const maxConcurrency = 64

// backupCommand is `flarefs backup`, which groups the commands for Backups
// (ADR 0028).
type backupCommand struct {
	*simplecommand.Command
}

func newBackupCommand(env environment) *backupCommand {
	return &backupCommand{
		Command: simplecommand.New("backup", "Takes Backups of a Volume, lists what they hold, checks them and prunes them",
			simplecommand.WithLong("Takes Backups of a Volume, which are encrypted copies kept outside Cloudflare, lists what they hold, checks that they're whole, and deletes old ones. To restore from one, see flarefs restore."),
			simplecommand.WithSubCommands(newBackupRunCommand(env), newBackupListCommand(env), newBackupVerifyCommand(env), newBackupPruneCommand(env)),
		),
	}
}

// Run refuses to do nothing: a scheduled job that left out "run" would
// otherwise look as if it took Backups.
func (c *backupCommand) Run(context.Context, *simplecobra.Commandeer, []string) error {
	return errors.New("want a command: flarefs backup run <server-url> <volume-id> <folder>, flarefs backup list <folder> [<path>], flarefs backup verify <folder>, or flarefs backup prune <folder>; to restore from a Backup, flarefs restore")
}

// backupRunCommand is `flarefs backup run <server-url> <volume-id>
// <folder>`.
type backupRunCommand struct {
	*simplecommand.Command

	env   environment
	flags backupFlags
}

// backupFlags holds the command's flags as given.
type backupFlags struct {
	bucketFlags

	serviceKeyFile string
	concurrency    int
	limitRate      iecbyte.Flag
	full           bool
}

func newBackupRunCommand(env environment) *backupRunCommand {
	return &backupRunCommand{
		Command: simplecommand.New("run", "Takes a Backup into a folder or a bucket",
			simplecommand.WithLong("Takes a Backup of the Volume <volume-id> served at <server-url> into <folder>, which must exist, and holds the Backups of one Volume. "+
				"Each run adds a snapshot, and copies only the chunks the folder lacks. A run that was interrupted is finished by the next.\n\n"+
				"Everything is copied as Cloudflare stores it, encrypted: restoring it needs the master key, which this command never sees.\n\n"+
				"Needs a service account's key with the backup scope, from --service-key-file or else the "+serviceKeyEnv+" environment variable.\n\n"+
				"Exits with 0 once the snapshot is complete, 65 if some of its chunks couldn't be had, which the next run tries again, "+
				"77 if the server refused the key, 78 if the server URL isn't one it can use, and 1 for anything else."+bucketHelp+"\n\n"+
				"A bucket has no lock that goes when a run dies, so after one was killed, the next can start 30 minutes later. "+
				"A run into a bucket keeps temporary copies of a snapshot's records in --temp-dir, about 2 GB for 1 TiB of files."),
			simplecommand.WithArgs(cobra.ExactArgs(3)),
		),
		env: env,
	}
}

// Init adds the command's flags.
func (c *backupRunCommand) Init(cd *simplecobra.Commandeer) error {
	if err := c.Command.Init(cd); err != nil {
		return fmt.Errorf("initialising the backup run command: %w", err)
	}
	cd.CobraCommand.Use = "run <server-url> <volume-id> <folder> [flags]"
	flags := cd.CobraCommand.Flags()
	c.flags.addPlace(flags)
	flags.StringVar(&c.flags.serviceKeyFile, "service-key-file", "", "read the service account's key from this file instead of "+serviceKeyEnv)
	flags.IntVar(&c.flags.concurrency, "concurrency", data.BulkTransfers, "how many chunks to download at once")
	flags.Var(&c.flags.limitRate, "limit-rate", "the most to download a second, such as 5Mi (default: no limit)")
	flags.BoolVar(&c.flags.full, "full", false, "read all of the Volume's metadata again, rather than what changed since the last snapshot; chunks the folder has aren't downloaded again")
	return nil
}

// Run takes the Backup.
func (c *backupRunCommand) Run(ctx context.Context, _ *simplecobra.Commandeer, args []string) error {
	cfg, err := newBackupConfig(args, c.flags, c.env)
	if err != nil {
		return err
	}
	if err := backup.Run(ctx, cfg); err != nil {
		return fmt.Errorf("taking a Backup: %w", err)
	}
	return nil
}

// newBackupConfig validates the command's arguments and flags, and reads
// the service key.
func newBackupConfig(args []string, flags backupFlags, env environment) (backup.Config, error) {
	if len(args) != 3 {
		return backup.Config{}, fmt.Errorf("want <server-url> <volume-id> <folder>, got %d arguments", len(args))
	}
	server, err := parseServerURL(args[0])
	if err != nil {
		return backup.Config{}, err
	}
	if !volumeID.MatchString(args[1]) {
		return backup.Config{}, fmt.Errorf("volume ID %q must be 1-63 lower-case letters, digits or dashes, starting with a letter or digit", args[1])
	}
	place, err := flags.place(args[2], env)
	if err != nil {
		return backup.Config{}, err
	}
	if flags.concurrency < 1 || flags.concurrency > maxConcurrency {
		return backup.Config{}, fmt.Errorf("--concurrency must be 1 to %d, not %d", maxConcurrency, flags.concurrency)
	}
	if flags.limitRate.Get() > math.MaxInt64 {
		return backup.Config{}, fmt.Errorf("--limit-rate %s is too large", flags.limitRate)
	}
	key, err := readServiceKey(flags.serviceKeyFile, env)
	if err != nil {
		return backup.Config{}, err
	}
	if key == nil {
		return backup.Config{}, fmt.Errorf("a Backup needs a service account's key with the backup scope: give it in %s or a file named by --service-key-file", serviceKeyEnv)
	}
	log := slog.New(slog.NewTextHandler(env.stderr, nil))
	warnOpenKeyFile(log, "service key", key.file)
	return backup.Config{
		Server: server, Volume: args[1], ServiceKey: key.key, Folder: place.folder, Bucket: place.bucket,
		Concurrency: flags.concurrency, Rate: flags.limitRate.Get(), Full: flags.full,
		Logger: log,
	}, nil
}
