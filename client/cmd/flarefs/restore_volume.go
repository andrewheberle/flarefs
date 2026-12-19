package main

import (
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
	"github.com/andrewheberle/flarefs/client/internal/session"
	"github.com/andrewheberle/flarefs/client/internal/tracing"
)

// volumeRestoreFlags holds the flags, as given, that are only for a restore
// to the Volume.
type volumeRestoreFlags struct {
	beside         bool
	server         string
	serviceKeyFile string
	cacheDir       string
}

// restoreServer returns the server to restore to and the credentials to call
// it with. It's the one given, or else recorded, the one the Backup's folder
// names. Nothing proves who wrote that, so only a sign-in is used with it: one
// is stored for a server, and goes to no other, but a service key would be
// sent to any, and the files after it.
func restoreServer(flags volumeRestoreFlags, recorded string, env environment) (*url.URL, credentials, error) {
	raw := flags.server
	if raw == "" {
		raw = recorded
	}
	server, err := parseServerURL(raw)
	if err != nil {
		return nil, credentials{}, err
	}
	if server.Scheme != "https" && !isLoopback(server.Hostname()) {
		return nil, credentials{}, fmt.Errorf("the server URL %s must start with https://, or the credentials and the files could be read on the way", server)
	}
	creds, err := readCredentials(flags.serviceKeyFile, server, env)
	if err != nil {
		return nil, credentials{}, err
	}
	if flags.server == "" && creds.service != nil {
		return nil, credentials{}, fmt.Errorf("a service key needs --server as well: the Backup's folder names %s, so give that if it's the right server", server)
	}
	return server, creds, nil
}

// toVolume restores what's at to the Volume the Backup is of.
func (c *restoreCommand) toVolume(ctx context.Context, cfg restoreConfig, r *backup.Reader, s *backup.Snapshot, at backup.Found, log *slog.Logger) error {
	volume, recorded := r.Volume()
	if !volumeID.MatchString(volume) {
		return fmt.Errorf("the Backup's folder names the Volume %q, which isn't a Volume's ID", volume)
	}
	server, creds, err := restoreServer(cfg.volume, recorded, c.env)
	if err != nil {
		return err
	}
	// The person asking can read the files' names, so refusals may quote them.
	tracing.SetNames(true)
	dialCfg := mountConfig{server: server, volume: volume, reconnectTimeout: defaultReconnectTimeout}
	ctx, stop := context.WithCancelCause(ctx)
	defer stop(nil)
	deviceID, err := dialCfg.signInWith(ctx, creds, cfg.volume.cacheDir, stop, c.env)
	if err != nil {
		return err
	}
	held := &heldHandles{handles: map[uint64]bool{}}
	calls, err := session.Open(ctx, session.Config{
		Dialer:           c.env.newDialer(dialCfg),
		Machine:          machineName(c.env.hostname),
		DeviceID:         deviceID,
		ReconnectTimeout: dialCfg.reconnectTimeout,
		Logger:           log,
		// Uploading a large file can outlast the sign-in.
		Tokens:  sessionTokenSource(dialCfg),
		Handles: held.list,
	})
	if err != nil {
		return restoreRefused(ctx, server, fmt.Errorf("opening a session: %w", err))
	}
	defer func() { _ = calls.Close() }()
	held.calls = calls

	out := newRestoreOutput(cfg, c.env.stdout, c.env.stderr)
	out.to = fmt.Sprintf("the Volume %s at %s", volume, server)
	if cfg.volume.beside && len(at.Path) > 0 {
		out.to += ", as " + volumePath(slices.Concat(at.Path[:len(at.Path)-1], []string{s.BesideName(at.Entry)}))
	}
	done, err := s.RestoreToVolume(ctx, at, backup.VolumeRestoreConfig{
		Calls: held, Uploads: c.env.newFetcher(dialCfg, nil),
		DryRun: cfg.dryRun, Beside: cfg.volume.beside, Each: out.each, Logger: log,
	})
	return out.result(s.ID, done, restoreRefused(ctx, server, err))
}

// heldHandles makes calls on a Session, and keeps which Handles they opened
// and haven't released, for the Session to be resumed with if its connection
// drops (ADR 0040).
type heldHandles struct {
	calls backup.Caller

	mu      sync.Mutex
	handles map[uint64]bool
}

// Call implements backup.Caller.
func (h *heldHandles) Call(ctx context.Context, msg *flarefsv1.ClientMessage) (*flarefsv1.Reply, error) {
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
