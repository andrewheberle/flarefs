package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net/url"
	"slices"
	"sync"

	"github.com/andrewheberle/flarefs/client/internal/backup"
	flarefsv1 "github.com/andrewheberle/flarefs/client/internal/gen/flarefs/v1"
	"github.com/andrewheberle/flarefs/client/internal/oauth"
	"github.com/andrewheberle/flarefs/client/internal/printable"
	"github.com/andrewheberle/flarefs/client/internal/session"
	"github.com/andrewheberle/flarefs/client/internal/tracing"
)

// volumeRestoreFlags holds the flags, as given, that are only for a restore
// to the Volume.
type volumeRestoreFlags struct {
	beside         bool
	intoExisting   bool
	server         string
	volume         string
	serviceKeyFile string
}

// volumeTarget is the Volume to restore to, and the credentials to open it
// with.
type volumeTarget struct {
	server *url.URL
	volume string
	creds  credentials
}

func (t volumeTarget) String() string {
	return fmt.Sprintf("the Volume %s at %s", t.volume, t.server)
}

// newVolumeTarget returns the Volume to restore to: the server and Volume
// given, or else those the Backup's folder names. It can be another Volume
// than the Backup is of. Nothing proves who wrote the folder's, so only a
// sign-in is used with them. One is stored for a server, and goes to no
// other, and someone is there to see which Volume it is. But a service key
// would be sent to any server, and the files to any Volume it can write to.
func newVolumeTarget(flags volumeRestoreFlags, recordedServer, recordedVolume string, env environment) (volumeTarget, error) {
	volume := flags.volume
	if volume == "" {
		volume = recordedVolume
		if !volumeID.MatchString(volume) {
			return volumeTarget{}, fmt.Errorf("the Backup's folder names the Volume %q, which isn't a Volume's ID", volume)
		}
	}
	if !volumeID.MatchString(volume) {
		return volumeTarget{}, fmt.Errorf("volume ID %q must be 1-63 lower-case letters, digits or dashes, starting with a letter or digit", volume)
	}
	raw := flags.server
	if raw == "" {
		raw = recordedServer
	}
	server, err := parseServerURL(raw)
	if err != nil {
		return volumeTarget{}, err
	}
	creds, err := readCredentials(flags.serviceKeyFile, server, env)
	if err != nil {
		return volumeTarget{}, err
	}
	t := volumeTarget{server: server, volume: volume, creds: creds}
	if creds.service != nil && (flags.server == "" || flags.volume == "") {
		return volumeTarget{}, fmt.Errorf("a service key needs --server and --volume as well, as the Backup's folder could have been changed: without them, this would restore to %s", t)
	}
	return t, nil
}

// toVolume restores what's at to a Volume.
func (c *restoreCommand) toVolume(ctx context.Context, cfg restoreConfig, r *backup.Reader, s *backup.Snapshot, at backup.Found, log *slog.Logger) error {
	recordedVolume, recordedServer := r.Volume()
	target, err := newVolumeTarget(cfg.volume, recordedServer, recordedVolume, c.env)
	if err != nil {
		return err
	}
	target.creds.warnOpenFile(log)
	out := newRestoreOutput(cfg, c.env.stdout, c.env.stderr)
	out.to = printable.Line(target.String())
	if cfg.volume.beside && len(at.Path) > 0 {
		out.to += ", as " + volumePath(slices.Concat(at.Path[:len(at.Path)-1], []string{s.BesideName(at.Entry)}))
	}
	// Before it signs in, so that a wrong one can be stopped.
	if err := out.announce(); err != nil {
		return err
	}
	// The person asking can read the files' names, so refusals may quote them.
	tracing.SetNames(true)
	dialCfg := mountConfig{server: target.server, volume: target.volume, reconnectTimeout: defaultReconnectTimeout}
	ctx, stop := context.WithCancelCause(ctx)
	defer stop(nil)
	deviceID, err := dialCfg.signInWith(ctx, target.creds, stop, c.env)
	if err != nil {
		return err
	}
	held := &heldHandles{handles: map[uint64]bool{}}
	// Only OnHello uses these, and it's called for one Hello at a time.
	connected, incarnation := false, []byte(nil)
	calls, err := session.Open(ctx, session.Config{
		Dialer:           c.env.newDialer(dialCfg),
		Machine:          machineName(c.env.hostname),
		DeviceID:         deviceID,
		ReconnectTimeout: dialCfg.reconnectTimeout,
		Logger:           log,
		// Uploading a large file can outlast the sign-in.
		Tokens:  sessionTokenSource(dialCfg),
		Handles: held.list,
		OnHello: func(info session.Info) {
			if connected && !bytes.Equal(info.Incarnation, incarnation) {
				// The calls first: those that settle a file outlast ctx.
				held.stop()
				stop(errRolledBack)
			}
			connected, incarnation = true, info.Incarnation
		},
	})
	if err != nil {
		return restoreRefused(ctx, target.server, fmt.Errorf("opening a session: %w", err))
	}
	defer func() { _ = calls.Close() }()
	held.calls = calls

	done, err := s.RestoreToVolume(ctx, at, backup.VolumeRestoreConfig{
		Calls: held, Uploads: c.env.newFetcher(dialCfg, nil, calls, log),
		Concurrency: cfg.concurrency, DryRun: cfg.dryRun, Beside: cfg.volume.beside, IntoExisting: cfg.volume.intoExisting, Each: out.each, Logger: log,
	})
	if errors.Is(err, backup.ErrNotEmpty) {
		err = fmt.Errorf("%w, and restoring / would replace those that differ from the snapshot: nothing was written. Give --into-existing to do that, or to carry on with a restore of / that was interrupted, with the --snapshot it was from", err)
	}
	if held.isStopped() {
		// Whatever err is, even nil: the files it restored may be gone.
		err = errRestoreRolledBack
		if cfg.dryRun {
			err = errRolledBack
		}
		return out.result(s.ID, done, err)
	}
	return out.result(s.ID, done, restoreRefused(ctx, target.server, err))
}

// errRestoreRolledBack ends a restore whose Volume was rolled back while it
// ran. A dry run ends with errRolledBack, as it restored nothing.
var errRestoreRolledBack = errors.New("the Volume was rolled back while this ran, so files it restored may be gone: check that they're still wanted, then run it again")

// heldHandles makes calls on a Session, and keeps which Handles they opened
// and haven't released, for the Session to be resumed with if its connection
// drops (ADR 0040). It makes none once the Volume has been rolled back, as the
// IDs they carry may then be other files' (ADR 0027).
type heldHandles struct {
	calls backup.Caller

	mu      sync.Mutex
	handles map[uint64]bool
	// calling holds what cancels each call in progress, by its context.
	calling map[context.Context]context.CancelFunc
	// stopped is whether the Volume was rolled back.
	stopped bool
}

// stop ends the calls in progress, and refuses any made later. Once it
// returns, none of them is sent on a new connection.
func (h *heldHandles) stop() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.stopped = true
	for _, cancel := range h.calling {
		cancel()
	}
}

func (h *heldHandles) isStopped() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.stopped
}

// begin returns the context for a call, which stop cancels, and what to call
// once it's done.
func (h *heldHandles) begin(ctx context.Context) (context.Context, func(), error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.stopped {
		return nil, nil, errRolledBack
	}
	ctx, cancel := context.WithCancel(ctx)
	if h.calling == nil {
		h.calling = map[context.Context]context.CancelFunc{}
	}
	h.calling[ctx] = cancel
	return ctx, func() {
		cancel()
		h.mu.Lock()
		defer h.mu.Unlock()
		delete(h.calling, ctx)
	}, nil
}

// Call implements backup.Caller.
func (h *heldHandles) Call(ctx context.Context, msg *flarefsv1.ClientMessage) (*flarefsv1.Reply, error) {
	ctx, done, err := h.begin(ctx)
	if err != nil {
		return nil, err
	}
	defer done()
	if r := msg.GetRelease(); r != nil {
		// Before it's sent: if the connection drops, the server releases
		// those the resume doesn't list.
		h.mu.Lock()
		delete(h.handles, r.GetHandle())
		h.mu.Unlock()
	}
	reply, err := h.calls.Call(ctx, msg)
	if handle := reply.GetOpen().GetHandle(); err == nil && handle != 0 {
		h.mu.Lock()
		h.handles[handle] = true
		h.mu.Unlock()
	}
	return reply, err //nolint:wrapcheck // it stands in for the Session.
}

func (h *heldHandles) list() []uint64 {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Collect(maps.Keys(h.handles))
}

// restoreRefused returns err, with what to do about it if it's because the
// server refused the credentials.
func restoreRefused(ctx context.Context, server *url.URL, err error) error {
	if err == nil {
		return nil
	}
	// It ended ctx, so err may say no more than that.
	if cause := refusedCredentials(ctx); cause != nil {
		err = cause
	}
	if errors.Is(err, oauth.ErrRefused) {
		return signInAgain(server, err)
	}
	return err
}
