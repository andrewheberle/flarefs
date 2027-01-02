package main

import (
	"context"
	"fmt"
	"io"
	"runtime"

	"github.com/andrewheberle/flarefs/client/internal/buildinfo"
	"github.com/andrewheberle/simplecommand"
	"github.com/bep/simplecobra"
	"github.com/spf13/cobra"
)

// winfspNotice is WinFsp's copyright notice and the link to its repository,
// which its licence asks software that uses it to show in its user interface
// and documentation. packaging/windows/NOTICE.txt and the docs have the same.
const winfspNotice = `WinFsp - Windows File System Proxy, Copyright (C) Bill Zissimopoulos
https://github.com/winfsp/winfsp`

// printNotice prints before and then WinFsp's notice on Windows. The other
// clients don't use WinFsp, so there it prints nothing.
func printNotice(w io.Writer, before string) error {
	if runtime.GOOS != "windows" {
		return nil
	}
	_, err := fmt.Fprintln(w, before+winfspNotice)
	return err
}

// versionCommand prints the build's version.
type versionCommand struct {
	*simplecommand.Command
	env environment
}

func newVersionCommand(env environment) *versionCommand {
	return &versionCommand{
		Command: simplecommand.New("version", "Prints the version",
			simplecommand.WithLong("Prints the version of flarefs, the commit it was built from and when, and the Go version and platform it was built with."),
			simplecommand.WithArgs(cobra.NoArgs),
		),
		env: env,
	}
}

// Init sets the usage, as simplecobra's own says that it takes arguments.
func (c *versionCommand) Init(cd *simplecobra.Commandeer) error {
	if err := c.Command.Init(cd); err != nil {
		return err
	}
	cd.CobraCommand.Use = "version"
	return nil
}

// Run prints the version on the first line, which scripts may read, and
// WinFsp's notice below it on Windows.
func (c *versionCommand) Run(context.Context, *simplecobra.Commandeer, []string) error {
	if _, err := fmt.Fprintln(c.env.stdout, buildinfo.Get()); err != nil {
		return fmt.Errorf("printing the version: %w", err)
	}
	if err := printNotice(c.env.stdout, ""); err != nil {
		return fmt.Errorf("printing WinFsp's notice: %w", err)
	}
	return nil
}
