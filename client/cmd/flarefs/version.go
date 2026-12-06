package main

import (
	"context"
	"fmt"

	"github.com/andrewheberle/flarefs/client/internal/buildinfo"
	"github.com/andrewheberle/simplecommand"
	"github.com/bep/simplecobra"
	"github.com/spf13/cobra"
)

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

// Run prints the version.
func (c *versionCommand) Run(context.Context, *simplecobra.Commandeer, []string) error {
	if _, err := fmt.Fprintln(c.env.stdout, buildinfo.Get()); err != nil {
		return fmt.Errorf("printing the version: %w", err)
	}
	return nil
}
