package cmd

import (
	"context"
	"fmt"
	"log/slog"
	"os"

	"github.com/andrewheberle/flarefs/pkg/filecache"
	"github.com/andrewheberle/flarefs/pkg/memory"
	"github.com/andrewheberle/flarefs/pkg/nimbus"
	"github.com/andrewheberle/simplecommand"
	"github.com/bep/simplecobra"
	"github.com/winfsp/cgofuse/fuse"
)

type mountCommand struct {
	cacheDir   string
	mountPoint string
	debug      bool

	*simplecommand.Command
}

func (c *mountCommand) Init(cd *simplecobra.Commandeer) error {
	if err := c.Command.Init(cd); err != nil {
		return err
	}

	cmd := cd.CobraCommand
	cmd.Flags().StringVar(&c.cacheDir, "cache", "", "Directory for caching of chunks")
	cmd.MarkFlagRequired("cache")
	cmd.Flags().StringVar(&c.mountPoint, "mount", "", "Mountpoint for filesystem")
	cmd.MarkFlagRequired("mount")
	cmd.Flags().BoolVar(&c.debug, "debug", false, "Enable debugging")

	return nil
}

func (c *mountCommand) Run(ctx context.Context, cd *simplecobra.Commandeer, args []string) error {
	cache, err := filecache.New(c.cacheDir)
	if err != nil {
		fmt.Printf("Error setting up cache: %s\n", err)
		os.Exit(1)
	}
	defer cache.Close()

	registry, err := memory.NewMemoryPathRegistry()
	if err != nil {
		fmt.Printf("Error setting up path registry: %s\n", err)
		os.Exit(1)
	}

	logLevel := new(slog.LevelVar)
	h := slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: logLevel})
	logger := slog.New(h)

	fs, err := nimbus.New(cache, registry, logger)
	if err != nil {
		fmt.Printf("Error setting up: %s\n", err)
		os.Exit(1)
	}

	// enable debug logging
	if c.debug {
		logLevel.Set(slog.LevelDebug)
	}

	host := fuse.NewFileSystemHost(fs)
	host.SetCapReaddirPlus(true)
	if !host.Mount(c.mountPoint, nil) {
		return fmt.Errorf("problem during mount")
	}

	return nil
}
