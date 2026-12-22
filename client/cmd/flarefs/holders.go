package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"strings"
	"text/tabwriter"

	flarefsv1 "github.com/andrewheberle/flarefs/client/internal/gen/flarefs/v1"
	"github.com/andrewheberle/flarefs/client/internal/session"
	"github.com/andrewheberle/flarefs/client/internal/tracing"
	"github.com/andrewheberle/simplecommand"
	"github.com/bep/simplecobra"
	"github.com/spf13/cobra"
)

// holdersCommand is `flarefs holders <server-url> <volume-id> <path>`: it
// lists the Handles on a file and who holds each, for someone whose open was
// refused because the file is in use (ADR 0043).
type holdersCommand struct {
	*simplecommand.Command

	env   environment
	flags holdersFlags
}

// holdersFlags holds the holders command's flags as given.
type holdersFlags struct {
	serviceKeyFile string
}

// holdersConfig is a validated request for a file's holders.
type holdersConfig struct {
	server *url.URL
	volume string
	creds  credentials
	// path is the file's path from the Volume's root, one name per level.
	path []string
}

func newHoldersCommand(env environment) *holdersCommand {
	return &holdersCommand{
		Command: simplecommand.New("holders", "Lists who has a file open",
			simplecommand.WithLong("Lists who has the file at <path> open on the Volume <volume-id> served at <server-url>, "+
				"to find who to ask when a program says the file is in use. "+
				"Each line is one open of the file: who has it open, on which machine, and whether for reading, writing or deleting. "+
				"One open for reading and writing shows as writing.\n\n"+
				"An open that only reads the file, and lets others read, write and delete it, isn't listed: it can't stop anyone else using the file. "+
				"A machine that lost its connection is listed until the server gives up its open files, 90 seconds later.\n\n"+
				"<path> is from the Volume's root, with / or \\ between names. "+
				credentialHelp),
			simplecommand.WithArgs(cobra.ExactArgs(3)),
		),
		env: env,
	}
}

// Init adds the holders command's flags.
func (c *holdersCommand) Init(cd *simplecobra.Commandeer) error {
	if err := c.Command.Init(cd); err != nil {
		return fmt.Errorf("initialising the holders command: %w", err)
	}
	cd.CobraCommand.Use = "holders <server-url> <volume-id> <path> [flags]"
	cd.CobraCommand.Flags().StringVar(&c.flags.serviceKeyFile, "service-key-file", "", "read a service account's key from this file instead of "+serviceKeyEnv)
	return nil
}

// Run validates the request, opens a Session, and lists the file's holders.
func (c *holdersCommand) Run(ctx context.Context, _ *simplecobra.Commandeer, args []string) error {
	cfg, err := newHoldersConfig(args, c.flags, c.env)
	if err != nil {
		return err
	}
	// The person asking knows the file's name, so refusals may quote it.
	tracing.SetNames(true)
	ctx, stop := context.WithCancelCause(ctx)
	defer stop(nil)
	s, err := openSession(ctx, stop, cfg.server, cfg.volume, cfg.creds, c.env)
	if err != nil {
		return err
	}
	defer func() { _ = s.Close() }()
	return rolledBack(ctx, runHolders(ctx, s, cfg.path, c.env.stdout))
}

// newHoldersConfig validates the holders command's arguments and flags, and
// reads the credentials.
func newHoldersConfig(args []string, flags holdersFlags, env environment) (holdersConfig, error) {
	if len(args) != 3 {
		return holdersConfig{}, fmt.Errorf("want <server-url> <volume-id> <path>, got %d arguments", len(args))
	}
	server, err := parseServerURL(args[0])
	if err != nil {
		return holdersConfig{}, err
	}
	if server.Scheme != "https" && !isLoopback(server.Hostname()) {
		return holdersConfig{}, fmt.Errorf("the server URL %s must start with https://, or the credentials could be read on the way", server)
	}
	if !volumeID.MatchString(args[1]) {
		return holdersConfig{}, fmt.Errorf("volume ID %q must be 1-63 lower-case letters, digits or dashes, starting with a letter or digit", args[1])
	}
	p := splitPath(args[2])
	if len(p) == 0 {
		return holdersConfig{}, errors.New("the path names no file")
	}
	creds, err := readCredentials(flags.serviceKeyFile, server, env)
	if err != nil {
		return holdersConfig{}, err
	}
	return holdersConfig{server: server, volume: args[1], creds: creds, path: p}, nil
}

// runHolders lists to out who has the file at path open.
func runHolders(ctx context.Context, c caller, path []string, out io.Writer) error {
	name := strings.Join(path, "/")
	quoted := tracing.Quote(name)
	reply, err := c.Call(ctx, &flarefsv1.ClientMessage{Call: &flarefsv1.ClientMessage_Lookup{Lookup: &flarefsv1.Lookup{Path: path}}})
	if err != nil {
		if isMissing(err) {
			return fmt.Errorf("there's no file %s on the Volume: %w", quoted, err)
		}
		return fmt.Errorf("looking up %s: %w", quoted, err)
	}
	file := reply.GetLookup().GetEntry()
	// A folder's own Handles don't say who has the files in it open.
	if file.GetKind() != flarefsv1.Kind_KIND_FILE {
		return fmt.Errorf("%s is a folder: give the path of a file in it", quoted)
	}
	reply, err = c.Call(ctx, &flarefsv1.ClientMessage{Call: &flarefsv1.ClientMessage_ListHolders{ListHolders: &flarefsv1.ListHolders{Id: file.GetId()}}})
	if err != nil {
		if isMissing(err) {
			return fmt.Errorf("%s was deleted or replaced just now: %w", quoted, err)
		}
		return fmt.Errorf("listing who has %s open: %w", quoted, err)
	}
	return printHolders(out, name, reply.GetListHolders().GetHolders())
}

// isMissing reports whether err is the server's refusal of a path or an ID
// that doesn't exist.
func isMissing(err error) bool {
	var refusal *session.RefusalError
	return errors.As(err, &refusal) &&
		(refusal.Code == flarefsv1.Code_CODE_NOT_FOUND || refusal.Code == flarefsv1.Code_CODE_PATH_NOT_FOUND)
}

// printHolders prints a line for each Handle on the file name, or that there
// are none.
func printHolders(out io.Writer, name string, holders []*flarefsv1.Holder) error {
	if len(holders) == 0 {
		if _, err := fmt.Fprintf(out, "No one has %s open in a way that stops others using it\n", name); err != nil {
			return fmt.Errorf("printing that no one has the file open: %w", err)
		}
		return nil
	}
	// The tabwriter buffers, and any error writing to out comes back from Flush.
	w := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	_, _ = fmt.Fprintln(w, "WHO\tMACHINE\tOPEN FOR")
	for _, h := range holders {
		_, _ = fmt.Fprintf(w, "%s\t%s\t%s\n", h.GetPrincipal(), h.GetMachine(), openFor(h.GetAccess()))
	}
	if err := w.Flush(); err != nil {
		return fmt.Errorf("printing who has the file open: %w", err)
	}
	return nil
}

// openFor says what a Handle with access is for. Writing comes first, as it's
// what stops others writing the file (ADR 0043).
func openFor(access *flarefsv1.Access) string {
	switch {
	case access.GetWrite():
		return "writing"
	case access.GetDelete() && !access.GetRead():
		return "deleting"
	default:
		return "reading"
	}
}
