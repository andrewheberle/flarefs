package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"path"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	flarefsv1 "github.com/andrewheberle/flarefs/client/internal/gen/flarefs/v1"
	"github.com/andrewheberle/flarefs/client/internal/session"
	"github.com/andrewheberle/flarefs/client/internal/tracing"
	"github.com/andrewheberle/simplecommand"
	"github.com/bep/simplecobra"
	"github.com/spf13/cobra"
)

// historyCommand is `flarefs history <server-url> <volume-id> <path>`: it
// lists the earlier Generations a file's history keeps (ADR 0022), and
// restores one.
type historyCommand struct {
	*simplecommand.Command

	env   environment
	flags historyFlags
}

// historyFlags holds the history command's flags as given.
type historyFlags struct {
	tokenFile string
	restore   string
	beside    bool
}

// historyConfig is a validated history request.
type historyConfig struct {
	server *url.URL
	volume string
	token  string
	// path is the file's path from the Volume's root, one name per level.
	path []string
	// restore is the Generation to restore, or nil to list them.
	restore *generationRef
	beside  bool
}

// generationRef names an earlier Generation as the listing shows it: the
// file whose Generation it was, and its number.
type generationRef struct {
	id         uint64
	generation uint64
}

func (r generationRef) String() string {
	return fmt.Sprintf("%d:%d", r.id, r.generation)
}

func newHistoryCommand(env environment) *historyCommand {
	return &historyCommand{
		Command: simplecommand.New("history", "Lists and restores a file's earlier Generations",
			simplecommand.WithLong("Lists the earlier Generations the Volume <volume-id> served at <server-url> keeps of the file at <path>, "+
				"newest first, each as <id>:<generation>. History follows the file's name, so it can hold Generations of files that had the name before, "+
				"such as those an Office save replaced.\n\n"+
				"With --restore, makes that Generation the file's next one, so the content it replaces joins the history and the restore can be undone. "+
				"With --beside as well, restores it into a new file beside the file instead, named \"<name> (restored <id>-<generation>)<extension>\".\n\n"+
				"<path> is from the Volume's root, with / or \\ between names. "+
				"The bearer token comes from --token-file, or else from the "+tokenEnv+" environment variable."),
			simplecommand.WithArgs(cobra.ExactArgs(3)),
		),
		env: env,
	}
}

// Init adds the history command's flags.
func (c *historyCommand) Init(cd *simplecobra.Commandeer) error {
	if err := c.Command.Init(cd); err != nil {
		return fmt.Errorf("initialising the history command: %w", err)
	}
	cd.CobraCommand.Use = "history <server-url> <volume-id> <path> [flags]"
	flags := cd.CobraCommand.Flags()
	flags.StringVar(&c.flags.tokenFile, "token-file", "", "read the bearer token from this file instead of "+tokenEnv)
	flags.StringVar(&c.flags.restore, "restore", "", "restore this Generation, as <id>:<generation> from the listing, or <generation> for one of the file's own")
	flags.BoolVar(&c.flags.beside, "beside", false, "with --restore, restore into a new file beside the file, leaving it as it is")
	return nil
}

// Run validates the request, opens a Session, and lists the file's
// Generations or restores one.
func (c *historyCommand) Run(ctx context.Context, _ *simplecobra.Commandeer, args []string) error {
	cfg, err := newHistoryConfig(args, c.flags, c.env)
	if err != nil {
		return err
	}
	// The person asking knows the file's name, so refusals may quote it.
	tracing.SetNames(true)
	s, err := session.Open(ctx, session.Config{
		Dialer:           c.env.newDialer(mountConfig{server: cfg.server, volume: cfg.volume, token: cfg.token}),
		Machine:          machineName(c.env.hostname),
		ReconnectTimeout: defaultReconnectTimeout,
	})
	if err != nil {
		return fmt.Errorf("opening a session: %w", err)
	}
	defer func() { _ = s.Close() }()
	return runHistory(ctx, s, cfg, c.env.stdout)
}

// newHistoryConfig validates the history command's arguments and flags,
// and reads the token.
func newHistoryConfig(args []string, flags historyFlags, env environment) (historyConfig, error) {
	if len(args) != 3 {
		return historyConfig{}, fmt.Errorf("want <server-url> <volume-id> <path>, got %d arguments", len(args))
	}
	server, err := parseServerURL(args[0])
	if err != nil {
		return historyConfig{}, err
	}
	if !volumeID.MatchString(args[1]) {
		return historyConfig{}, fmt.Errorf("volume ID %q must be 1-63 lower-case letters, digits or dashes, starting with a letter or digit", args[1])
	}
	p := strings.FieldsFunc(args[2], func(r rune) bool { return r == '/' || r == '\\' })
	if len(p) == 0 {
		return historyConfig{}, errors.New("the path names no file")
	}
	var ref *generationRef
	if flags.restore != "" {
		r, err := parseGenerationRef(flags.restore)
		if err != nil {
			return historyConfig{}, err
		}
		ref = &r
	} else if flags.beside {
		return historyConfig{}, errors.New("--beside needs --restore")
	}
	token, err := readToken(flags.tokenFile, env)
	if err != nil {
		return historyConfig{}, err
	}
	return historyConfig{server: server, volume: args[1], token: token, path: p, restore: ref, beside: flags.beside}, nil
}

// parseGenerationRef parses <id>:<generation>, or a bare <generation>,
// whose ID is left 0 for the file's own.
func parseGenerationRef(s string) (generationRef, error) {
	id, gen, found := strings.Cut(s, ":")
	if !found {
		id, gen = "0", s
	}
	r := generationRef{}
	var err error
	if r.id, err = strconv.ParseUint(id, 10, 64); err != nil || (found && r.id == 0) {
		return generationRef{}, fmt.Errorf("--restore %q must be <id>:<generation> or <generation>, as the listing shows", s)
	}
	if r.generation, err = strconv.ParseUint(gen, 10, 64); err != nil || r.generation == 0 {
		return generationRef{}, fmt.Errorf("--restore %q must be <id>:<generation> or <generation>, as the listing shows", s)
	}
	return r, nil
}

// caller makes calls on a Session.
type caller interface {
	Call(ctx context.Context, msg *flarefsv1.ClientMessage) (*flarefsv1.Reply, error)
}

// runHistory lists the file's Generations to out, or restores the one cfg
// names.
func runHistory(ctx context.Context, c caller, cfg historyConfig, out io.Writer) error {
	reply, err := c.Call(ctx, &flarefsv1.ClientMessage{Call: &flarefsv1.ClientMessage_Lookup{Lookup: &flarefsv1.Lookup{Path: cfg.path}}})
	if err != nil {
		return fmt.Errorf("looking up %s: %w", strings.Join(cfg.path, "/"), err)
	}
	file := reply.GetLookup().GetEntry()
	if file.GetKind() != flarefsv1.Kind_KIND_FILE {
		return fmt.Errorf("%s is a folder", strings.Join(cfg.path, "/"))
	}
	if cfg.restore == nil {
		return listHistory(ctx, c, file, out)
	}
	ref := *cfg.restore
	if ref.id == 0 {
		ref.id = file.GetId()
	}
	target := cfg.path
	disposition := flarefsv1.Disposition_DISPOSITION_OPEN
	if cfg.beside {
		target = append(cfg.path[:len(cfg.path)-1:len(cfg.path)-1], besideName(file.GetName(), ref))
		disposition = flarefsv1.Disposition_DISPOSITION_CREATE
	}
	if err := restoreInto(ctx, c, target, disposition, file.GetId(), ref); err != nil {
		return err
	}
	if _, err := fmt.Fprintf(out, "Restored %s to %s\n", ref, strings.Join(target, "/")); err != nil {
		return fmt.Errorf("printing the result: %w", err)
	}
	return nil
}

// listHistory prints the Generations file's history keeps, newest first.
func listHistory(ctx context.Context, c caller, file *flarefsv1.Entry, out io.Writer) error {
	reply, err := c.Call(ctx, &flarefsv1.ClientMessage{Call: &flarefsv1.ClientMessage_ListGenerations{ListGenerations: &flarefsv1.ListGenerations{Id: file.GetId()}}})
	if err != nil {
		return fmt.Errorf("listing the Generations: %w", err)
	}
	// The tabwriter buffers, and any error writing to out comes back from Flush.
	w := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	_, _ = fmt.Fprintln(w, "GENERATION\tSIZE\tWRITTEN\tSUPERSEDED\tMACHINE\tNAME")
	_, _ = fmt.Fprintf(w, "%d:%d (current)\t%d\t%s\t\t\t%s\n", file.GetId(), file.GetGeneration(), file.GetSize(), localTime(file.GetWrittenNs()), file.GetName())
	for _, g := range reply.GetListGenerations().GetGenerations() {
		_, _ = fmt.Fprintf(w, "%d:%d\t%d\t%s\t%s\t%s\t%s\n",
			g.GetId(), g.GetGeneration(), g.GetSize(), localTime(g.GetWrittenNs()), localTime(g.GetSupersededNs()), g.GetMachine(), g.GetName())
	}
	if err := w.Flush(); err != nil {
		return fmt.Errorf("printing the Generations: %w", err)
	}
	return nil
}

// restoreInto opens target with disposition for write, restores the
// Generation ref from history's history into it, and releases the Handle.
//
// A file it creates is opened for delete as well, sharing only read, so no
// other Session can write it, delete it or rename another file onto it
// while it's open. If the server refuses the restore, the file is marked
// Delete pending through the same Handle, by its ID, and goes as the Handle
// is released.
func restoreInto(ctx context.Context, c caller, target []string, disposition flarefsv1.Disposition, history uint64, ref generationRef) (err error) {
	creating := disposition == flarefsv1.Disposition_DISPOSITION_CREATE
	share := &flarefsv1.Access{Read: true, Write: true, Delete: true}
	if creating {
		share = &flarefsv1.Access{Read: true}
	}
	reply, err := c.Call(ctx, &flarefsv1.ClientMessage{Call: &flarefsv1.ClientMessage_Open{Open: &flarefsv1.Open{
		Path:        target,
		Disposition: disposition,
		Want:        flarefsv1.Want_WANT_FILE,
		Access:      &flarefsv1.Access{Write: true, Delete: creating},
		Share:       share,
	}}})
	if err != nil {
		return fmt.Errorf("opening %s: %w", strings.Join(target, "/"), err)
	}
	opened := reply.GetOpen()
	defer func() {
		_, rerr := c.Call(context.WithoutCancel(ctx), &flarefsv1.ClientMessage{Call: &flarefsv1.ClientMessage_Release{Release: &flarefsv1.Release{Handle: opened.GetHandle()}}})
		if rerr != nil && err == nil {
			err = fmt.Errorf("closing %s: %w", strings.Join(target, "/"), rerr)
		}
	}()
	if _, err := c.Call(ctx, &flarefsv1.ClientMessage{Call: &flarefsv1.ClientMessage_Restore{Restore: &flarefsv1.Restore{
		Id:             opened.GetEntry().GetId(),
		Handle:         opened.GetHandle(),
		BaseGeneration: opened.GetEntry().GetGeneration(),
		HistoryId:      history,
		FromId:         ref.id,
		FromGeneration: ref.generation,
	}}}); err != nil {
		err = fmt.Errorf("restoring %s: %w", ref, err)
		// A refusal means the server changed nothing, so a file this open
		// created is still empty and goes. After any other failure, such as
		// a lost connection, the restore may have landed, so it stays.
		var refusal *session.RefusalError
		if creating && opened.GetCreated() && errors.As(err, &refusal) {
			if _, derr := c.Call(context.WithoutCancel(ctx), &flarefsv1.ClientMessage{Call: &flarefsv1.ClientMessage_SetDelete{SetDelete: &flarefsv1.SetDelete{
				Id:            opened.GetEntry().GetId(),
				Handle:        opened.GetHandle(),
				DeletePending: true,
			}}}); derr != nil {
				return errors.Join(err, fmt.Errorf("removing the empty %s: %w", strings.Join(target, "/"), derr))
			}
		}
		return err
	}
	return nil
}

// besideName is the name a Generation restored beside the file name gets:
// "<name> (restored <id>-<generation>)<extension>".
func besideName(name string, ref generationRef) string {
	ext := path.Ext(name)
	if ext == name {
		ext = ""
	}
	return fmt.Sprintf("%s (restored %d-%d)%s", strings.TrimSuffix(name, ext), ref.id, ref.generation, ext)
}

// localTime formats nanoseconds since the Unix epoch in the local time
// zone, or "" for 0.
func localTime(ns int64) string {
	if ns == 0 {
		return ""
	}
	return time.Unix(0, ns).Local().Format("2006-01-02 15:04:05")
}
