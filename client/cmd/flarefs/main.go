// Command flarefs mounts a FlareFS Volume.
package main

import (
	"context"
	"fmt"
	"io"
	"log/slog"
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
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	env := environment{
		getenv:       os.Getenv,
		readFile:     os.ReadFile,
		userCacheDir: userdir.CacheDir,
		hostname:     os.Hostname,
		newDialer:    webSocketDialer,
		newFetcher:   httpFetcher,
		serve:        serve,
		stdout:       os.Stdout,
		stderr:       os.Stderr,
	}
	if err := run(ctx, os.Args[1:], env); err != nil {
		fmt.Fprintf(os.Stderr, "flarefs: %v\n", err)
		stop()
		os.Exit(1)
	}
}

// environment is what the commands take from the process, so tests can
// supply their own.
type environment struct {
	getenv       func(key string) string
	readFile     func(name string) ([]byte, error)
	userCacheDir func() (string, error)
	hostname     func() (string, error)
	newDialer    func(mountConfig) session.Dialer
	// newFetcher returns the chunk client, which tells onRetry of each
	// request it tries again.
	newFetcher func(cfg mountConfig, onRetry func(upload bool)) chunkClient
	// serve mounts the Volume and returns once it's unmounted, telling obs
	// how long each file system callback took.
	serve  func(ctx context.Context, cfg mountConfig, fsys *volume.FS, logger *slog.Logger, obs opObserver) error
	stdout io.Writer
	stderr io.Writer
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
		simplecommand.WithSubCommands(newMountCommand(env), newHistoryCommand(env), newVersionCommand(env)),
	)
	x, err := simplecobra.New(root)
	if err != nil {
		return fmt.Errorf("building the commands: %w", err)
	}
	_, err = x.Execute(ctx, args)
	return err
}
