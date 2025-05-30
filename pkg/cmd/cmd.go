package cmd

import (
	"context"

	"github.com/andrewheberle/simplecommand"
	"github.com/bep/simplecobra"
)

func Execute(args []string) error {
	rootCommand := simplecommand.New("nimbusfs", "Cloud based distributed filesystem")
	rootCommand.SubCommands = []simplecobra.Commander{
		&mountCommand{
			Command: simplecommand.New("mount", "Mount filesystem"),
		},
	}

	x, err := simplecobra.New(rootCommand)
	if err != nil {
		return err
	}

	// run our simplecobra command with the provided args, in a real program args would be os.Args[1:]
	if _, err := x.Execute(context.Background(), args); err != nil {
		return err
	}

	return nil
}
