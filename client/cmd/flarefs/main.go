// Command flarefs mounts a FlareFS Volume.
package main

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/url"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/andrewheberle/flarefs/client/internal/data"
	"github.com/andrewheberle/flarefs/client/internal/session"
	"github.com/andrewheberle/flarefs/client/internal/userdir"
	"github.com/andrewheberle/flarefs/client/internal/volume"
	"github.com/andrewheberle/simplecommand"
	"github.com/bep/simplecobra"
	"golang.org/x/term"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	env := environment{
		getenv:        os.Getenv,
		readFile:      os.ReadFile,
		userCacheDir:  userdir.CacheDir,
		userConfigDir: userdir.ConfigDir,
		credentials:   openCredentials,
		checkToken:    httpTokenCheck,
		openBrowser:   openBrowser,
		hostname:      os.Hostname,
		newDialer:     webSocketDialer,
		newFetcher:    httpFetcher,
		serve:         serve,
		stdin:         os.Stdin,
		isTerminal:    func() bool { return term.IsTerminal(int(os.Stdin.Fd())) }, //nolint:gosec // a file descriptor or handle fits in an int.
		readPassword:  terminalPassword,
		stdout:        os.Stdout,
		stderr:        os.Stderr,
	}
	if err := run(ctx, os.Args[1:], env); err != nil {
		fmt.Fprintf(os.Stderr, "flarefs: %v\n", err)
		stop()
		os.Exit(exitStatus(err))
	}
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
	// credentials opens the store `flarefs login` keeps credentials in,
	// given the client's config folder.
	credentials func(dir string) credentialStore
	// checkToken checks a token with the server before login stores it.
	checkToken func(ctx context.Context, server *url.URL, token string) error
	// openBrowser opens an address in the user's browser, for login.
	openBrowser func(ctx context.Context, address string) error
	hostname    func() (string, error)
	newDialer   func(mountConfig) session.Dialer
	// newFetcher returns the chunk client, which tells onRetry of each
	// request it tries again.
	newFetcher func(cfg mountConfig, onRetry func(upload bool)) chunkClient
	// serve mounts the Volume and returns once it's unmounted, telling obs
	// how long each file system callback took.
	serve func(ctx context.Context, cfg mountConfig, fsys *volume.FS, logger *slog.Logger, obs opObserver) error
	stdin io.Reader
	// isTerminal reports whether stdin is a terminal, and readPassword reads
	// a line from it without echo, returning once ctx is cancelled.
	isTerminal   func() bool
	readPassword func(ctx context.Context) ([]byte, error)
	stdout       io.Writer
	stderr       io.Writer
}

// opObserver is told how long each file system callback took, as the
// adapters' Observer interfaces are.
type opObserver interface {
	ObserveOp(ctx context.Context, op string, d time.Duration, err error)
}

// chunkClient downloads and uploads chunks.
type chunkClient interface {
	data.Fetcher
	data.Uploader
}

// run builds the command tree and executes it with args.
func run(ctx context.Context, args []string, env environment) error {
	root := simplecommand.New("flarefs", "Mounts a FlareFS Volume",
		simplecommand.WithSubCommands(newLoginCommand(env), newLogoutCommand(env), newMountCommand(env), newHistoryCommand(env), newVersionCommand(env)),
	)
	x, err := simplecobra.New(root)
	if err != nil {
		return fmt.Errorf("building the commands: %w", err)
	}
	_, err = x.Execute(ctx, args)
	return err
}
