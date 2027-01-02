// Command flarefs mounts a FlareFS Volume.
package main

import (
	"context"
	"fmt"
	"io"
	"log"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/andrewheberle/flarefs/client/internal/data"
	"github.com/andrewheberle/flarefs/client/internal/printable"
	"github.com/andrewheberle/flarefs/client/internal/session"
	"github.com/andrewheberle/flarefs/client/internal/userdir"
	"github.com/andrewheberle/flarefs/client/internal/volume"
	"github.com/andrewheberle/simplecommand"
	"github.com/bep/simplecobra"
	"github.com/spf13/cobra"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	log.SetOutput(httpLog{os.Stderr})

	env := environment{
		getenv:        os.Getenv,
		readFile:      os.ReadFile,
		userCacheDir:  userdir.CacheDir,
		userConfigDir: userdir.ConfigDir,
		stateDir:      userdir.StateDir,
		credentials:   openCredentials,
		openBrowser:   openBrowser,
		hostname:      os.Hostname,
		newDialer:     webSocketDialer,
		newFetcher:    httpFetcher,
		serve:         serve,
		stdin:         os.Stdin,
		stdout:        os.Stdout,
		stderr:        os.Stderr,
	}
	if err := run(ctx, os.Args[1:], env); err != nil {
		printError(os.Stderr, err)
		stop()
		os.Exit(exitStatus(err))
	}
}

// printError prints the error a command ended with, which may quote the server,
// a Backup or a bucket.
func printError(w io.Writer, err error) {
	_, _ = fmt.Fprintf(w, "flarefs: %s\n", printable.Error(err))
}

// environment is what the commands take from the process, so tests can
// supply their own.
type environment struct {
	getenv       func(key string) string
	readFile     func(name string) ([]byte, error)
	userCacheDir func() (string, error)
	// userConfigDir returns the user's config folder, which holds the
	// client's config file, and its credentials outside Windows.
	userConfigDir func() (string, error)
	// stateDir returns the folder that holds the Device's ID.
	stateDir func() (string, error)
	// credentials opens the store `flarefs login` keeps credentials in,
	// given the client's config folder.
	credentials func(dir string) credentialStore
	// openBrowser opens an address in the user's browser, for login.
	openBrowser func(ctx context.Context, address string) error
	hostname    func() (string, error)
	newDialer   func(mountConfig) session.Dialer
	// newFetcher returns the chunk client, which tells onRetry of each
	// request it tries again, and warns logger of each that stalls.
	newFetcher func(cfg mountConfig, onRetry func(upload bool), passes data.PassSource, logger *slog.Logger) chunkClient
	// serve mounts the Volume and returns once it's unmounted, telling obs
	// how long each file system callback took.
	serve  func(ctx context.Context, cfg mountConfig, fsys *volume.Volume, logger *slog.Logger, obs opObserver) error
	stdin  io.Reader
	stdout io.Writer
	stderr io.Writer
}

// opObserver is told how long each file system callback took, as the
// adapters' Observer interfaces are, and where to read the Windows
// adapter's counts of refused opens: of replaced files, and of files whose
// older version may still be mapped.
type opObserver interface {
	ObserveOp(ctx context.Context, op string, d time.Duration, err error)
	WatchReplacedFiles(refusals func() uint64)
	WatchOlderViews(refusals func() uint64)
}

// chunkClient downloads and uploads chunks.
type chunkClient interface {
	data.Fetcher
	data.Uploader
}

// rootCommand is flarefs itself, which holds the other commands.
type rootCommand struct {
	*simplecommand.Command
}

// Init has flarefs --help end with WinFsp's notice on Windows.
func (c *rootCommand) Init(cd *simplecobra.Commandeer) error {
	if err := c.Command.Init(cd); err != nil {
		return err
	}
	root := cd.CobraCommand
	help := root.HelpFunc()
	// The other commands inherit this, so it checks which one it's for.
	root.SetHelpFunc(func(cmd *cobra.Command, args []string) {
		help(cmd, args)
		if cmd == root {
			_ = printNotice(cmd.OutOrStdout(), "\n")
		}
	})
	return nil
}

// newRootCommand returns flarefs with every command it has.
func newRootCommand(env environment) *rootCommand {
	return &rootCommand{Command: simplecommand.New("flarefs", "Mounts a FlareFS Volume",
		simplecommand.WithSubCommands(newLoginCommand(env), newLogoutCommand(env), newMountCommand(env), newHistoryCommand(env), newHoldersCommand(env), newBackupCommand(env), newRestoreCommand(env), newRepairCommand(env), newVersionCommand(env)),
	)}
}

// run builds the command tree and executes it with args.
func run(ctx context.Context, args []string, env environment) error {
	x, err := simplecobra.New(newRootCommand(env))
	if err != nil {
		return fmt.Errorf("building the commands: %w", err)
	}
	_, err = x.Execute(ctx, args)
	return err
}
