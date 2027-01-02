package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/url"
	"path"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"text/tabwriter"
	"time"

	flarefsv1 "github.com/andrewheberle/flarefs/client/internal/gen/flarefs/v1"
	"github.com/andrewheberle/flarefs/client/internal/oauth"
	"github.com/andrewheberle/flarefs/client/internal/printable"
	"github.com/andrewheberle/flarefs/client/internal/session"
	"github.com/andrewheberle/flarefs/client/internal/tracing"
	"github.com/andrewheberle/simplecommand"
	"github.com/bep/simplecobra"
	"github.com/spf13/cobra"
)

// historyCommand is `flarefs history <server-url> <volume-id> <path>`: it
// lists the earlier Generations a file's history keeps (ADR 0022), and
// restores one. With --deleted <path-prefix> instead of a path, it lists
// the deleted files whose history is kept, and the deleted folders, and
// restores one, or with --restore-all, those deleted in a window of time.
type historyCommand struct {
	*simplecommand.Command

	env   environment
	flags historyFlags
}

// historyFlags holds the history command's flags as given.
type historyFlags struct {
	serviceKeyFile string
	restore        string
	beside         bool
	deleted        string
	// deletedSet is whether --deleted was given, as "" lists the whole Volume.
	deletedSet bool
	json       bool
	// These are only for --restore-all.
	restoreAll   bool
	since, until string
	dryRun       bool
}

// historyConfig is a validated history request.
type historyConfig struct {
	server *url.URL
	volume string
	// creds are what the command calls the server with. A stored sign-in
	// is tied to this machine's Device, and a service key to the Device it
	// names.
	creds credentials
	// path is the file's path from the Volume's root, one name per level.
	path []string
	// restore is the Generation to restore, or nil to list them.
	restore *generationRef
	beside  bool
	// deleted is set to list deleted files and folders, or restore one or
	// many, instead of a file's Generations.
	deleted *deletedConfig
	// json is set to print JSON objects, one a line, for scripts.
	json bool
}

// deletedConfig is a validated request about deleted files and folders.
type deletedConfig struct {
	// prefix is the folder from the Volume's root to list under, one name
	// per level; empty for the whole Volume.
	prefix []string
	// restore is the last ID of the deleted file or folder to restore, as the listing
	// shows it, or 0 to list them.
	restore uint64
	// window is set to restore everything deleted in it.
	window *deletedWindow
	// dryRun is whether to only print what that would restore.
	dryRun bool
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
				"With --beside as well, restores it into a new file beside the file instead, named \"<name> (restored <id>-<generation>)<extension>\". "+
				"Either way, the file takes the Generation's created and written times, and a new file its read-only, hidden and system attributes too.\n\n"+
				"With --deleted <path-prefix> in place of <path>, lists the deleted files at or under that folder whose history is still kept, and the deleted folders, "+
				"for 30 days after the delete, newest first, each by its last ID, empty files included; / lists the whole Volume. "+
				"With --restore <id> as well, restores that deleted file's newest kept Generation to the path it had, recreating its folders, "+
				"and refuses if the name is taken. The restored file gets the deleted file's history back, so its earlier Generations can then be listed and restored as above. "+
				"With --beside as well, restores it into a new file beside that path instead, leaving the history with the deleted file. "+
				"A deleted folder's <id> makes that folder again at its path, with its attributes and times, and none of what was in it: restore its files by their own IDs. "+
				"Folders made again on the way to a restored file or folder get theirs back too.\n\n"+
				"With --deleted <path-prefix> --restore-all --since <time>, restores everything deleted at or under that folder since then, or from then to --until: "+
				"files as --restore does, empty ones included, and folders. For each path, it restores only the newest delete in that time. "+
				"It leaves out Office's lock files, whose names start with ~$. It skips a file whose path is taken, or with --beside restores it into a new file beside that path. "+
				"It prints what it did with each, and why it left any out, and then a count. With --dry-run, it prints what it would do, and changes nothing. "+
				"One that fails doesn't stop the rest. If it's stopped part way, run it again to restore what's left, and with --beside if it was killed, as that can leave the file it was on empty. "+
				"A time is like \"2026-12-24 09:00\", which is local, or has a zone, like 2026-12-24T09:00:00Z.\n\n"+
				"With --json, prints each Generation, deleted file or folder, or restore as one JSON object a line, with times in UTC. "+
				"docs/using.md lists the fields.\n\n"+
				"Exits with 65 if --restore-all skipped anything it should have restored, 77 if the server refused the service key, 78 if the server URL isn't one it can use, and 1 for any other failure.\n\n"+
				"<path> and <path-prefix> are from the Volume's root, with / or \\ between names. "+
				credentialHelp),
			simplecommand.WithArgs(cobra.RangeArgs(2, 3)),
		),
		env: env,
	}
}

// Init adds the history command's flags.
func (c *historyCommand) Init(cd *simplecobra.Commandeer) error {
	if err := c.Command.Init(cd); err != nil {
		return fmt.Errorf("initialising the history command: %w", err)
	}
	cd.CobraCommand.Use = "history <server-url> <volume-id> (<path> | --deleted <path-prefix>) [flags]"
	flags := cd.CobraCommand.Flags()
	flags.StringVar(&c.flags.serviceKeyFile, "service-key-file", "", "read a service account's key from this file instead of "+serviceKeyEnv)
	flags.StringVar(&c.flags.restore, "restore", "", "restore this Generation, as <id>:<generation> from the listing, or <generation> for one of the file's own; with --deleted, the deleted file or folder with this <id>")
	flags.BoolVar(&c.flags.beside, "beside", false, "with --restore, restore into a new file beside the file, leaving it as it is; with --restore-all, do so for each file whose path is taken")
	flags.StringVar(&c.flags.deleted, "deleted", "", "list the deleted files and folders at or under this folder, or / for the whole Volume, instead of a file's Generations")
	flags.BoolVar(&c.flags.restoreAll, "restore-all", false, "with --deleted and --since, restore everything deleted at or under the folder since then")
	flags.StringVar(&c.flags.since, "since", "", "with --restore-all, when the deleting to undo began, such as \"2026-12-24 09:00\", which is local, or 2026-12-24T09:00:00Z")
	flags.StringVar(&c.flags.until, "until", "", "with --restore-all, the last moment to restore deletes from, as --since (default: now)")
	flags.BoolVar(&c.flags.dryRun, "dry-run", false, "with --restore-all, print what would be restored, and what would be left out, and change nothing")
	flags.BoolVar(&c.flags.json, "json", false, "print one JSON object a line, for scripts, instead of a table or a message")
	return nil
}

// Run validates the request, opens a Session, and lists the file's
// Generations or restores one.
func (c *historyCommand) Run(ctx context.Context, cd *simplecobra.Commandeer, args []string) error {
	c.flags.deletedSet = cd.CobraCommand.Flags().Changed("deleted")
	cfg, err := newHistoryConfig(args, c.flags, c.env)
	if err != nil {
		return err
	}
	// The person asking knows the file's name, so refusals may quote it.
	tracing.SetNames(true)
	ctx, stop := withRollback(ctx)
	defer stop(nil)
	s, err := openSession(ctx, stop, cfg.server, cfg.volume, cfg.creds, c.env)
	if err != nil {
		return err
	}
	defer func() { _ = s.Close() }()
	err = rolledBack(ctx, runHistory(ctx, s, cfg, c.env.stdout))
	if d := cfg.deleted; d != nil && d.window != nil {
		if errors.Is(err, errRolledBack) && !d.dryRun {
			return errRestoreRolledBack
		}
		// Restoring many files can outlast the sign-in.
		return restoreRefused(ctx, cfg.server, err)
	}
	if errors.Is(err, errRolledBack) && (cfg.restore != nil || cfg.deleted != nil && cfg.deleted.restore != 0) {
		return errHistoryRolledBack
	}
	return err
}

// errRolledBack ends a command whose Volume was rolled back while it ran.
var errRolledBack = errors.New("the Volume was rolled back while this ran, so what it found may be out of date: run it again")

// errHistoryRolledBack ends a restore from history whose Volume was rolled back
// while it ran. Unlike errRolledBack it doesn't say to run it again, as the ID
// it was given may now be another file's.
var errHistoryRolledBack = errors.New("the Volume was rolled back while this ran, so the restore may have been undone, and the IDs in an earlier listing may now be other files': list the history again, and check what to restore")

// rolledBack returns errRolledBack in place of err, if err came of
// openSession stopping ctx for a Rollback.
func rolledBack(ctx context.Context, err error) error {
	if err != nil && isRolledBack(ctx) {
		return errRolledBack
	}
	return err
}

// rollbackKey is the context key of whether withRollback's stop was called for
// a Rollback, an *atomic.Bool.
type rollbackKey struct{}

// withRollback is context.WithCancelCause for a command whose clean-up calls
// outlast its context. A context keeps only its first cause, so if Ctrl-C had
// ended it, a Rollback noticed during those calls would be lost: isRolledBack
// reports that one too.
func withRollback(parent context.Context) (context.Context, context.CancelCauseFunc) {
	noticed := new(atomic.Bool)
	ctx, cancel := context.WithCancelCause(context.WithValue(parent, rollbackKey{}, noticed))
	return ctx, func(cause error) {
		if errors.Is(cause, errRolledBack) {
			noticed.Store(true)
		}
		cancel(cause)
	}
}

// isRolledBack reports whether openSession has stopped ctx for a Rollback.
func isRolledBack(ctx context.Context) bool {
	noticed, ok := ctx.Value(rollbackKey{}).(*atomic.Bool)
	return ok && noticed.Load() || errors.Is(context.Cause(ctx), errRolledBack)
}

// commandSession is a Session that a command opens for its calls. It keeps its
// Handles if its connection drops (ADR 0040), and makes no call once the Volume
// has been rolled back.
type commandSession struct {
	*heldHandles
	session *session.Session
}

// Close ends the Session.
func (s commandSession) Close() error {
	return s.session.Close() //nolint:wrapcheck // it stands in for the Session.
}

// openSession opens a Session on the Volume at server with creds, for a
// command that makes its calls and closes it. It calls stop, which has to
// end the context of those calls, if a reconnect finds that the Volume's
// Incarnation has changed: a file ID from before the Rollback may now be
// another file's (ADR 0027).
func openSession(ctx context.Context, stop context.CancelCauseFunc, server *url.URL, volume string, creds credentials, env environment) (*commandSession, error) {
	creds.warnOpenFile(slog.New(slog.NewTextHandler(env.stderr, nil)))
	dialCfg := mountConfig{server: server, volume: volume}
	deviceID, err := dialCfg.signInWith(ctx, creds, nil, env)
	if err != nil {
		return nil, err
	}
	held := &heldHandles{handles: map[uint64]bool{}}
	// Only OnHello uses these, and it's called for one Hello at a time.
	connected, incarnation := false, []byte(nil)
	s, err := session.Open(ctx, session.Config{
		Dialer:           env.newDialer(dialCfg),
		Machine:          machineName(env.hostname),
		DeviceID:         deviceID,
		ReconnectTimeout: defaultReconnectTimeout,
		// Restoring many files can outlast the sign-in.
		Tokens:  sessionTokenSource(dialCfg),
		Handles: held.list,
		OnHello: func(info session.Info) {
			if connected && !bytes.Equal(info.Incarnation, incarnation) {
				// The calls first: those that tidy up outlast ctx.
				held.stop()
				stop(errRolledBack)
			}
			connected, incarnation = true, info.Incarnation
		},
	})
	if err != nil {
		if errors.Is(err, oauth.ErrRefused) {
			return nil, signInAgain(server, err)
		}
		return nil, fmt.Errorf("opening a session: %w", err)
	}
	held.calls = s
	return &commandSession{heldHandles: held, session: s}, nil
}

// signInWith has the configuration call the server with creds, and returns
// the ID of the Device to say Hello as. A sign-in works only on its Device,
// this machine's (ADR 0034), and a service key only on the Device it names
// (ADR 0036). onRefused, if it's set, is called once the
// server refuses the credentials for good.
func (c *mountConfig) signInWith(ctx context.Context, creds credentials, onRefused func(error), env environment) (string, error) {
	if creds.service != nil {
		c.keys = &serviceKeySource{key: creds.service.key, onRefused: onRefused}
		return creds.service.device, nil
	}
	if creds.signIn == nil {
		return "", nil
	}
	c.tokens = creds.signIn.source(nil, onRefused)
	return machineDevice(ctx, env)
}

// newHistoryConfig validates the history command's arguments and flags,
// and reads the token.
func newHistoryConfig(args []string, flags historyFlags, env environment) (historyConfig, error) {
	if flags.deletedSet && len(args) != 2 {
		return historyConfig{}, fmt.Errorf("want <server-url> <volume-id> with --deleted, got %d arguments", len(args))
	}
	if !flags.deletedSet && len(args) != 3 {
		return historyConfig{}, fmt.Errorf("want <server-url> <volume-id> <path>, got %d arguments", len(args))
	}
	server, err := parseServerURL(args[0])
	if err != nil {
		return historyConfig{}, err
	}
	if !volumeID.MatchString(args[1]) {
		return historyConfig{}, fmt.Errorf("volume ID %q must be 1-63 lower-case letters, digits or dashes, starting with a letter or digit", args[1])
	}
	if flags.deletedSet {
		return newDeletedConfig(server, args[1], flags, env)
	}
	if flags.restoreAll {
		return historyConfig{}, errors.New("--restore-all needs --deleted <path-prefix>, the folder to restore what was deleted from")
	}
	if err := flags.checkForAll(); err != nil {
		return historyConfig{}, err
	}
	p := splitPath(args[2])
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
	creds, err := readCredentials(flags.serviceKeyFile, server, env)
	if err != nil {
		return historyConfig{}, err
	}
	return historyConfig{server: server, volume: args[1], creds: creds, path: p, restore: ref, beside: flags.beside, json: flags.json}, nil
}

// checkForAll refuses the flags that are only for --restore-all without it.
func (f historyFlags) checkForAll() error {
	if !f.restoreAll && (f.since != "" || f.until != "" || f.dryRun) {
		return errors.New("--since, --until and --dry-run are only for --restore-all")
	}
	return nil
}

// newDeletedConfig validates a request about deleted files, and reads
// the token.
func newDeletedConfig(server *url.URL, volume string, flags historyFlags, env environment) (historyConfig, error) {
	d := &deletedConfig{prefix: splitPath(flags.deleted), dryRun: flags.dryRun}
	if err := flags.checkForAll(); err != nil {
		return historyConfig{}, err
	}
	if flags.restoreAll {
		if flags.restore != "" {
			return historyConfig{}, errors.New("give only one of --restore and --restore-all")
		}
		window, err := newDeletedWindow(flags.since, flags.until)
		if err != nil {
			return historyConfig{}, err
		}
		d.window = &window
	} else if flags.restore != "" {
		id, err := strconv.ParseUint(flags.restore, 10, 64)
		if err != nil || id == 0 {
			return historyConfig{}, fmt.Errorf("--restore %q must be a deleted file's or folder's <id>, as the listing shows", flags.restore)
		}
		d.restore = id
	} else if flags.beside {
		return historyConfig{}, errors.New("--beside needs --restore or --restore-all")
	}
	creds, err := readCredentials(flags.serviceKeyFile, server, env)
	if err != nil {
		return historyConfig{}, err
	}
	return historyConfig{server: server, volume: volume, creds: creds, beside: flags.beside, deleted: d, json: flags.json}, nil
}

// splitPath splits a path from the Volume's root into its names, with / or
// \ between them.
func splitPath(p string) []string {
	return strings.FieldsFunc(p, func(r rune) bool { return r == '/' || r == '\\' })
}

// parseGenerationRef parses <id>:<generation>, or a bare <generation>,
// whose ID is left 0 for the file's own. Generation 0, the empty one a
// deleted empty file's history keeps, needs its ID, as the listing gives it.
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
	if r.generation, err = strconv.ParseUint(gen, 10, 64); err != nil || (!found && r.generation == 0) {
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
	if cfg.deleted != nil {
		return runDeleted(ctx, c, cfg, out)
	}
	if cfg.restore == nil {
		return listHistory(ctx, c, cfg.path, cfg.json, out)
	}
	file, err := lookUpFile(ctx, c, cfg.path)
	if err != nil {
		return err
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
	return printRestored(ctx, out, cfg.json, restoredLine{Generation: ref.String(), Path: strings.Join(target, "/")})
}

// lookUpFile returns the file at path from the Volume's root.
func lookUpFile(ctx context.Context, c caller, path []string) (*flarefsv1.Entry, error) {
	reply, err := c.Call(ctx, &flarefsv1.ClientMessage{Call: &flarefsv1.ClientMessage_Lookup{Lookup: &flarefsv1.Lookup{Path: path}}})
	if err != nil {
		return nil, fmt.Errorf("looking up %s: %w", shownPath(path), err)
	}
	file := reply.GetLookup().GetEntry()
	if file.GetKind() != flarefsv1.Kind_KIND_FILE {
		return nil, fmt.Errorf("%s is a folder", shownPath(path))
	}
	return file, nil
}

// historyTries is how many times findHistory looks before it gives up.
const historyTries = 3

// findHistory returns the file at path, the earlier Generations its history
// keeps, newest first, and its current Generation as the history's call
// gives it, which a server from before it gave one leaves nil. They take a
// call each, so if the history already holds the Generation the file was
// found at, the file changed in between, and it looks again.
func findHistory(ctx context.Context, c caller, path []string) (*flarefsv1.Entry, []*flarefsv1.HistoricGeneration, *flarefsv1.HistoricGeneration, error) {
	for range historyTries {
		file, err := lookUpFile(ctx, c, path)
		if err != nil {
			return nil, nil, nil, err
		}
		reply, err := c.Call(ctx, &flarefsv1.ClientMessage{Call: &flarefsv1.ClientMessage_ListGenerations{ListGenerations: &flarefsv1.ListGenerations{Id: file.GetId()}}})
		if err != nil {
			return nil, nil, nil, fmt.Errorf("listing the Generations: %w", err)
		}
		earlier := reply.GetListGenerations().GetGenerations()
		// A later Generation counts too, as an empty one leaves no history when it's replaced.
		if slices.ContainsFunc(earlier, func(g *flarefsv1.HistoricGeneration) bool {
			return g.GetId() == file.GetId() && g.GetGeneration() >= file.GetGeneration()
		}) {
			continue
		}
		current := reply.GetListGenerations().GetCurrent()
		if current != nil && current.GetGeneration() != file.GetGeneration() {
			continue
		}
		return file, earlier, current, nil
	}
	return nil, nil, nil, fmt.Errorf("%s is being saved again and again, so its Generations can't be listed: try again later", shownPath(path))
}

// listHistory prints the current Generation of the file at path, then those
// its history keeps, newest first.
func listHistory(ctx context.Context, c caller, path []string, asJSON bool, out io.Writer) error {
	file, earlier, current, err := findHistory(ctx, c, path)
	if err != nil {
		return err
	}
	if asJSON {
		return printGenerationsJSON(out, file, current, earlier)
	}
	// The tabwriter buffers, and any error writing to out comes back from Flush.
	w := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	_, _ = fmt.Fprintln(w, "GENERATION\tSIZE\tWRITTEN\tSAVED\tSUPERSEDED\tBY\tMACHINE\tNAME")
	_, _ = fmt.Fprintf(w, "%d:%d (current)\t%d\t%s\t%s\t\t%s\t%s\t%s\n", file.GetId(), file.GetGeneration(), file.GetSize(), localTime(file.GetWrittenNs()),
		localTime(current.GetBecameNs()), printable.Line(current.GetPrincipal()), printable.Line(current.GetMachine()), printable.Line(file.GetName()))
	for _, g := range earlier {
		_, _ = fmt.Fprintf(w, "%d:%d\t%d\t%s\t%s\t%s\t%s\t%s\t%s\n",
			g.GetId(), g.GetGeneration(), g.GetSize(), localTime(g.GetWrittenNs()), localTime(g.GetBecameNs()), localTime(g.GetSupersededNs()),
			printable.Line(g.GetPrincipal()), printable.Line(g.GetMachine()), printable.Line(g.GetName()))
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
// while it's open. It takes the Generation's read-only, hidden and system
// attributes, which the server sets with the content, so a read-only file
// is never left empty. If the server refuses the restore, the file is
// marked Delete pending through the same Handle, by its ID, and goes as the
// Handle is released. If the connection drops before the server answers, it
// tries again, once it knows that a restore didn't land.
//
// DISPOSITION_OPEN_IF is for a name that only a restore gives a file. It goes on
// with an empty file that one left there, and is refused with errPathTaken if
// the file has ever been saved.
func restoreInto(ctx context.Context, c caller, target []string, disposition flarefsv1.Disposition, history uint64, ref generationRef) (err error) {
	creating := disposition != flarefsv1.Disposition_DISPOSITION_OPEN
	share := &flarefsv1.Access{Read: true, Write: true, Delete: true}
	if creating {
		share = &flarefsv1.Access{Read: true}
	}
	open := &flarefsv1.Open{
		Path:        target,
		Disposition: disposition,
		Want:        flarefsv1.Want_WANT_FILE,
		Access:      &flarefsv1.Access{Write: true, Delete: creating},
		Share:       share,
	}
	reply, err := c.Call(ctx, &flarefsv1.ClientMessage{Call: &flarefsv1.ClientMessage_Open{Open: open}})
	if creating && errors.Is(err, session.ErrConnectionLost) {
		reply, err = c.Call(ctx, &flarefsv1.ClientMessage{Call: &flarefsv1.ClientMessage_Open{Open: open}})
		if isCode(err, flarefsv1.Code_CODE_EXISTS) {
			return fmt.Errorf("opening %s: %w", shownPath(target), errMaybeMade)
		}
	}
	if err != nil {
		return fmt.Errorf("opening %s: %w", shownPath(target), err)
	}
	opened := reply.GetOpen()
	defer func() {
		_, rerr := c.Call(context.WithoutCancel(ctx), &flarefsv1.ClientMessage{Call: &flarefsv1.ClientMessage_Release{Release: &flarefsv1.Release{Handle: opened.GetHandle()}}})
		// If the connection dropped, the server releases the Handle itself.
		if rerr != nil && err == nil && !errors.Is(rerr, session.ErrConnectionLost) {
			err = fmt.Errorf("closing %s: %w", shownPath(target), rerr)
		}
	}()
	created := creating && (opened.GetCreated() || disposition == flarefsv1.Disposition_DISPOSITION_OPEN_IF && opened.GetEntry().GetGeneration() == 0)
	if creating && !created {
		return fmt.Errorf("opening %s: %w", shownPath(target), errPathTaken)
	}
	restore := &flarefsv1.ClientMessage{Call: &flarefsv1.ClientMessage_Restore{Restore: &flarefsv1.Restore{
		Id:             opened.GetEntry().GetId(),
		Handle:         opened.GetHandle(),
		BaseGeneration: opened.GetEntry().GetGeneration(),
		HistoryId:      history,
		FromId:         ref.id,
		FromGeneration: ref.generation,
		// A file made for the restore takes the Generation's attributes too.
		Created: created,
	}}}
	_, err = c.Call(ctx, restore)
	if created && errors.Is(err, session.ErrConnectionLost) {
		// This changes nothing, and is answered only if the Handle is still held.
		// Nothing else could have saved the file then. If it isn't, such as after
		// a reconnect that didn't resume the Session, anyone could have.
		now, heldErr := c.Call(ctx, &flarefsv1.ClientMessage{Call: &flarefsv1.ClientMessage_SetDelete{SetDelete: &flarefsv1.SetDelete{
			Id: opened.GetEntry().GetId(), Handle: opened.GetHandle(), DeletePending: false,
		}}})
		if heldErr == nil {
			if now.GetSetDelete().GetGeneration() != opened.GetEntry().GetGeneration() {
				return nil
			}
			_, err = c.Call(ctx, restore)
		}
	}
	if err != nil {
		err = fmt.Errorf("restoring %s: %w", ref, err)
		// A refusal means the server changed nothing, so a file this open
		// created is still empty and goes. After any other failure, such as
		// a lost connection, the restore may have landed, so it stays.
		var refusal *session.RefusalError
		if created && errors.As(err, &refusal) {
			if _, derr := c.Call(context.WithoutCancel(ctx), &flarefsv1.ClientMessage{Call: &flarefsv1.ClientMessage_SetDelete{SetDelete: &flarefsv1.SetDelete{
				Id:            opened.GetEntry().GetId(),
				Handle:        opened.GetHandle(),
				DeletePending: true,
			}}}); derr != nil {
				return errors.Join(err, fmt.Errorf("removing the empty %s: %w", shownPath(target), derr))
			}
		}
		return err
	}
	return nil
}

// runDeleted lists the deleted files and folders under cfg's prefix to out, or
// restores the one cfg names.
func runDeleted(ctx context.Context, c caller, cfg historyConfig, out io.Writer) error {
	d := cfg.deleted
	if d.window != nil {
		return restoreAllDeleted(ctx, c, cfg, out)
	}
	if d.restore == 0 {
		if cfg.json {
			return listDeletedJSON(ctx, c, d.prefix, out)
		}
		return listDeleted(ctx, c, d.prefix, out)
	}
	var found *flarefsv1.DeletedFile
	err := eachDeleted(ctx, c, d.prefix, func(f *flarefsv1.DeletedFile) bool {
		if f.GetId() == d.restore {
			found = f
		}
		return found == nil
	})
	if err != nil {
		return err
	}
	if found == nil {
		return fmt.Errorf("no deleted file or folder with ID %d is listed under /%s", d.restore, shownPath(d.prefix))
	}
	if found.GetFolder() != nil {
		return restoreFolder(ctx, c, found, cfg, out)
	}
	newest := found.GetNewest()
	ref := generationRef{id: newest.GetId(), generation: newest.GetGeneration()}
	target := found.GetPath()
	if len(target) == 0 {
		return fmt.Errorf("deleted file %d has no path", found.GetId())
	}
	if cfg.beside {
		target = slices.Concat(parentOf(target), []string{besideName(target[len(target)-1], ref)})
	}
	parent, err := makeFolders(ctx, c, parentOf(target))
	if err != nil {
		return err
	}
	err = restoreInto(ctx, c, target, flarefsv1.Disposition_DISPOSITION_CREATE, found.GetId(), ref)
	var folderErr error
	if parent != nil {
		// Making the file moved the time the folder has just got back, and so
		// did removing it, if the restore was refused. ctx ends at a Rollback,
		// after which the folder's ID may be another's.
		if folderErr = setWritten(ctx, c, parent); folderErr != nil {
			folderErr = fmt.Errorf("setting the written time of the folder %s: %w", shownPath(target[:len(target)-1]), folderErr)
		}
	}
	if err != nil {
		var refusal *session.RefusalError
		if !cfg.beside && errors.As(err, &refusal) && refusal.Code == flarefsv1.Code_CODE_EXISTS {
			err = fmt.Errorf("%s exists, so restore the deleted file beside it with --beside: %w", shownPath(target), err)
		}
		return errors.Join(err, folderErr)
	}
	// The file is back, whatever became of its folder's time.
	return errors.Join(printRestored(ctx, out, cfg.json, restoredLine{ID: found.GetId(), Kind: kindFile, Generation: ref.String(), Path: strings.Join(target, "/")}), folderErr)
}

// restoreFolder makes the deleted folder f again at the path it had, with any
// missing above it, and none of what was in it.
func restoreFolder(ctx context.Context, c caller, f *flarefsv1.DeletedFile, cfg historyConfig, out io.Writer) error {
	target := shownPath(f.GetPath())
	if cfg.beside {
		return fmt.Errorf("%d is a deleted folder, %s, and --beside is only for files: nothing that was in a folder comes back with it, so beside its path it would only be a new empty folder", f.GetId(), target)
	}
	if _, err := c.Call(ctx, &flarefsv1.ClientMessage{Call: &flarefsv1.ClientMessage_RestoreFolder{RestoreFolder: &flarefsv1.RestoreFolder{Id: f.GetId()}}}); err != nil {
		var refusal *session.RefusalError
		if errors.As(err, &refusal) && refusal.Code == flarefsv1.Code_CODE_EXISTS {
			return fmt.Errorf("%s exists, so the deleted folder can't be restored there: %w", target, err)
		}
		return fmt.Errorf("restoring the folder %s: %w", target, err)
	}
	return printRestored(ctx, out, cfg.json, restoredLine{ID: f.GetId(), Kind: kindFolder, Path: strings.Join(f.GetPath(), "/")})
}

// setWritten gives folder its written time again.
func setWritten(ctx context.Context, c caller, folder *flarefsv1.Entry) error {
	written := folder.GetWrittenNs()
	_, err := c.Call(ctx, &flarefsv1.ClientMessage{Call: &flarefsv1.ClientMessage_SetInfo{SetInfo: &flarefsv1.SetInfo{Id: folder.GetId(), WrittenNs: &written}}})
	return err
}

// listDeleted prints the deleted files and folders under prefix, newest first.
func listDeleted(ctx context.Context, c caller, prefix []string, out io.Writer) error {
	// The tabwriter buffers, and any error writing to out comes back from Flush.
	w := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	_, _ = fmt.Fprintln(w, "ID\tDELETED\tBY\tMACHINE\tSIZE\tWRITTEN\tPATH")
	err := eachDeleted(ctx, c, prefix, func(f *flarefsv1.DeletedFile) bool {
		size, written := strconv.FormatUint(f.GetNewest().GetSize(), 10), f.GetNewest().GetWrittenNs()
		if folder := f.GetFolder(); folder != nil {
			size, written = "folder", folder.GetWrittenNs()
		}
		_, _ = fmt.Fprintf(w, "%d\t%s\t%s\t%s\t%s\t%s\t%s\n", f.GetId(), localTime(f.GetDeletedNs()), printable.Line(f.GetPrincipal()), printable.Line(f.GetMachine()),
			size, localTime(written), shownPath(f.GetPath()))
		return true
	})
	if err != nil {
		return err
	}
	if err := w.Flush(); err != nil {
		return fmt.Errorf("printing the deleted files and folders: %w", err)
	}
	return nil
}

// listDeletedJSON prints the deleted files and folders under prefix as JSON lines,
// newest first, each page as it arrives.
func listDeletedJSON(ctx context.Context, c caller, prefix []string, out io.Writer) error {
	var printErr error
	err := eachDeleted(ctx, c, prefix, func(f *flarefsv1.DeletedFile) bool {
		if folder := f.GetFolder(); folder != nil {
			printErr = printJSON(out, deletedFolderLine{
				ID:        f.GetId(),
				Kind:      kindFolder,
				Path:      strings.Join(f.GetPath(), "/"),
				Deleted:   jsonTime(f.GetDeletedNs()),
				DeletedBy: deletedBy(f),
				Created:   jsonTime(folder.GetCreatedNs()),
				Written:   jsonTime(folder.GetWrittenNs()),
			})
			return printErr == nil
		}
		n := f.GetNewest()
		printErr = printJSON(out, deletedLine{
			ID:         f.GetId(),
			Kind:       kindFile,
			Path:       strings.Join(f.GetPath(), "/"),
			Deleted:    jsonTime(f.GetDeletedNs()),
			DeletedBy:  deletedBy(f),
			Generation: generationRef{id: n.GetId(), generation: n.GetGeneration()}.String(),
			Size:       n.GetSize(),
			Created:    jsonTime(n.GetCreatedNs()),
			Written:    jsonTime(n.GetWrittenNs()),
			Saved:      savedTime(n),
			changedBy:  changedBy{Principal: n.GetPrincipal(), Device: n.GetDevice(), Machine: n.GetMachine()},
		})
		return printErr == nil
	})
	if err != nil {
		return err
	}
	if printErr != nil {
		return fmt.Errorf("printing the deleted files and folders: %w", printErr)
	}
	return nil
}

// eachDeleted calls fn with each deleted file and folder under prefix, newest
// first, a page at a time, until fn returns false or there are no more. A
// server from before it recorded folders gives only files.
func eachDeleted(ctx context.Context, c caller, prefix []string, fn func(*flarefsv1.DeletedFile) bool) error {
	page := &flarefsv1.ListDeleted{Path: prefix, Folders: true}
	for {
		reply, err := c.Call(ctx, &flarefsv1.ClientMessage{Call: &flarefsv1.ClientMessage_ListDeleted{ListDeleted: page}})
		if err != nil {
			return fmt.Errorf("listing the deleted files and folders: %w", err)
		}
		result := reply.GetListDeleted()
		files := result.GetFiles()
		for _, f := range files {
			if !fn(f) {
				return nil
			}
		}
		if !result.GetMore() || len(files) == 0 {
			return nil
		}
		last := files[len(files)-1]
		page = &flarefsv1.ListDeleted{Path: prefix, AfterDeletedNs: last.GetDeletedNs(), AfterId: last.GetId(), Folders: true}
	}
}

// makeFolders creates each folder on path from the Volume's root that's
// missing, as a deleted file's folders may have gone with it. Those whose
// delete the server recorded get the attributes and times they had. It returns
// the last on the path if it's one of those, as making anything in it moves its
// written time again, or nil.
func makeFolders(ctx context.Context, c caller, path []string) (*flarefsv1.Entry, error) {
	if len(path) == 0 {
		return nil, nil
	}
	made, err := restoreFolders(ctx, c, path)
	// If any was missing, the last was.
	if err != nil || len(made) == 0 || !made[len(made)-1].GetRecorded() {
		return nil, err
	}
	return made[len(made)-1].GetEntry(), nil
}

// restoreFolders makes the folder at path, and any missing above it, and
// returns those it made, the highest first. A server from before it recorded
// deleted folders doesn't say.
func restoreFolders(ctx context.Context, c caller, path []string) ([]*flarefsv1.RestoredFolder, error) {
	reply, err := c.Call(ctx, &flarefsv1.ClientMessage{Call: &flarefsv1.ClientMessage_RestoreFolder{RestoreFolder: &flarefsv1.RestoreFolder{Path: path}}})
	var refusal *session.RefusalError
	if errors.As(err, &refusal) && refusal.Code == flarefsv1.Code_CODE_BAD_MESSAGE {
		return nil, makePlainFolders(ctx, c, path)
	}
	if err != nil {
		return nil, fmt.Errorf("making the folder %s: %w", shownPath(path), err)
	}
	return reply.GetRestoreFolder().GetFolders(), nil
}

// makePlainFolders is makeFolders for a server from before it recorded
// deleted folders, which doesn't know RestoreFolder.
func makePlainFolders(ctx context.Context, c caller, path []string) error {
	for i := 1; i <= len(path); i++ {
		reply, err := c.Call(ctx, &flarefsv1.ClientMessage{Call: &flarefsv1.ClientMessage_Open{Open: &flarefsv1.Open{
			Path:        path[:i],
			Disposition: flarefsv1.Disposition_DISPOSITION_OPEN_IF,
			Want:        flarefsv1.Want_WANT_FOLDER,
			Access:      &flarefsv1.Access{},
			Share:       &flarefsv1.Access{Read: true, Write: true, Delete: true},
		}}})
		if err != nil {
			return fmt.Errorf("making the folder %s: %w", shownPath(path[:i]), err)
		}
		// An open asking for no access registers no Handle, but one that did would need releasing.
		if h := reply.GetOpen().GetHandle(); h != 0 {
			if _, err := c.Call(ctx, &flarefsv1.ClientMessage{Call: &flarefsv1.ClientMessage_Release{Release: &flarefsv1.Release{Handle: h}}}); err != nil {
				return fmt.Errorf("closing the folder %s: %w", shownPath(path[:i]), err)
			}
		}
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

// The lines --json prints. Their field names are part of the command's
// interface, listed in docs/using.md: adding one is fine, and renaming or
// removing one breaks scripts. A value that isn't known is left out. Every
// time a Generation or a deleted file or folder has is known, so a time of 0 is 1970,
// except when a Generation was saved, which isn't for one saved before the
// server recorded it.

// generationLine is one Generation of a file.
type generationLine struct {
	// Generation is what --restore takes.
	Generation string `json:"generation"`
	Current    bool   `json:"current"`
	Size       uint64 `json:"size"`
	Created    string `json:"created"`
	Written    string `json:"written"`
	// Saved is when it became the file's content.
	Saved string `json:"saved,omitempty"`
	// Superseded is left out for the current Generation.
	Superseded string `json:"superseded,omitempty"`
	changedBy
	Name string `json:"name,omitempty"`
}

// changedBy is who made a change: the Principal, Device and machine of the
// Session that made it.
type changedBy struct {
	Principal string `json:"principal,omitempty"`
	Device    string `json:"device,omitempty"`
	Machine   string `json:"machine,omitempty"`
}

// The kinds a deletedLine, a deletedFolderLine and a restoredLine say they are.
const (
	kindFile   = "file"
	kindFolder = "folder"
)

// deletedFolderLine is one deleted folder, listed among the files.
type deletedFolderLine struct {
	// ID is what --restore takes with --deleted.
	ID        uint64     `json:"id"`
	Kind      string     `json:"kind"`
	Path      string     `json:"path"`
	Deleted   string     `json:"deleted"`
	DeletedBy *changedBy `json:"deleted_by,omitempty"`
	Created   string     `json:"created"`
	Written   string     `json:"written"`
}

// deletedLine is one deleted file.
type deletedLine struct {
	// ID is what --restore takes with --deleted.
	ID      uint64 `json:"id"`
	Kind    string `json:"kind"`
	Path    string `json:"path,omitempty"`
	Deleted string `json:"deleted"`
	// DeletedBy is who deleted it.
	DeletedBy *changedBy `json:"deleted_by,omitempty"`
	// Generation is the newest its history keeps, which a restore gives, and
	// the fields after it are that Generation's.
	Generation string `json:"generation"`
	Size       uint64 `json:"size"`
	Created    string `json:"created"`
	Written    string `json:"written"`
	Saved      string `json:"saved,omitempty"`
	changedBy
}

// restoredLine is the result of a restore.
type restoredLine struct {
	// ID is the deleted file's or folder's, left out when a file's Generation was restored.
	ID uint64 `json:"id,omitempty"`
	// Kind is set for a deleted file or folder.
	Kind string `json:"kind,omitempty"`
	// Generation is the one restored, left out for a folder.
	Generation string `json:"generation,omitempty"`
	// Path is where it was restored to.
	Path string `json:"path"`
}

// printGenerationsJSON prints file's current Generation, with what current
// says of it, which can be nil, then its earlier ones, as JSON lines.
func printGenerationsJSON(out io.Writer, file *flarefsv1.Entry, current *flarefsv1.HistoricGeneration, earlier []*flarefsv1.HistoricGeneration) error {
	if err := printJSON(out, generationLine{
		Generation: generationRef{id: file.GetId(), generation: file.GetGeneration()}.String(),
		Current:    true,
		Size:       file.GetSize(),
		Created:    jsonTime(file.GetCreatedNs()),
		Written:    jsonTime(file.GetWrittenNs()),
		Saved:      savedTime(current),
		changedBy:  changedBy{Principal: current.GetPrincipal(), Device: current.GetDevice(), Machine: current.GetMachine()},
		Name:       file.GetName(),
	}); err != nil {
		return fmt.Errorf("printing the Generations: %w", err)
	}
	for _, g := range earlier {
		if err := printJSON(out, generationLine{
			Generation: generationRef{id: g.GetId(), generation: g.GetGeneration()}.String(),
			Size:       g.GetSize(),
			Created:    jsonTime(g.GetCreatedNs()),
			Written:    jsonTime(g.GetWrittenNs()),
			Saved:      savedTime(g),
			Superseded: jsonTime(g.GetSupersededNs()),
			changedBy:  changedBy{Principal: g.GetPrincipal(), Device: g.GetDevice(), Machine: g.GetMachine()},
			Name:       g.GetName(),
		}); err != nil {
			return fmt.Errorf("printing the Generations: %w", err)
		}
	}
	return nil
}

// printRestored prints the result of a restore, as a JSON line or a message.
// If openSession has stopped ctx for a Rollback, which may have undone the
// restore, it prints nothing and returns errRolledBack. The calls that tidy up
// after a restore outlast ctx, so they can succeed after one.
func printRestored(ctx context.Context, out io.Writer, asJSON bool, line restoredLine) error {
	if isRolledBack(ctx) {
		return errRolledBack
	}
	var err error
	switch {
	case asJSON:
		err = printJSON(out, line)
	case line.Kind == kindFolder:
		_, err = fmt.Fprintf(out, "Restored deleted folder %d to %s, without anything that was in it\n", line.ID, printable.Line(line.Path))
	case line.ID != 0:
		_, err = fmt.Fprintf(out, "Restored deleted file %d, as %s, to %s\n", line.ID, line.Generation, printable.Line(line.Path))
	default:
		_, err = fmt.Fprintf(out, "Restored %s to %s\n", line.Generation, printable.Line(line.Path))
	}
	if err != nil {
		return fmt.Errorf("printing the result: %w", err)
	}
	return nil
}

// shownPath is path, from the server, as the messages and tables show it.
func shownPath(path []string) string { return printable.Line(strings.Join(path, "/")) }

// printJSON prints v to out as one line of JSON, with <, > and & in names as
// they are, and what a terminal shouldn't be sent escaped.
func printJSON(out io.Writer, v any) error {
	enc := json.NewEncoder(printable.JSON(out))
	enc.SetEscapeHTML(false)
	return enc.Encode(v)
}

// jsonTime formats nanoseconds since the Unix epoch as RFC 3339 in UTC, always
// with nine decimals, so that times sort as text.
func jsonTime(ns int64) string {
	return time.Unix(0, ns).UTC().Format("2006-01-02T15:04:05.000000000Z07:00")
}

// deletedBy is who deleted f, or nil where that isn't known.
func deletedBy(f *flarefsv1.DeletedFile) *changedBy {
	by := changedBy{Principal: f.GetPrincipal(), Device: f.GetDevice(), Machine: f.GetMachine()}
	if by == (changedBy{}) {
		return nil
	}
	return &by
}

// savedTime formats when g became its file's content as jsonTime does, or
// gives "" where that isn't known, or g is nil.
func savedTime(g *flarefsv1.HistoricGeneration) string {
	if g == nil || g.BecameNs == nil {
		return ""
	}
	return jsonTime(g.GetBecameNs())
}
