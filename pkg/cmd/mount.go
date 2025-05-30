package cmd

import (
	"context"
	"fmt"
	"os"

	"github.com/andrewheberle/flarefs/pkg/filecache"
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

	fs, err := nimbus.New(cache)
	if err != nil {
		fmt.Printf("Error setting up: %s\n", err)
		os.Exit(1)
	}

	opts := make([]string, 0)
	if c.debug {
		opts = append(opts, "-o", "debug")
	}

	host := fuse.NewFileSystemHost(fs)
	host.SetCapReaddirPlus(true)
	if !host.Mount(c.mountPoint, opts) {
		return fmt.Errorf("problem during mount")
	}

	return nil
}
