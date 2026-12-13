package main

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"math"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync/atomic"
	"time"

	"github.com/andrewheberle/flarefs/client/internal/credential"
	"github.com/andrewheberle/flarefs/client/internal/data"
	"github.com/andrewheberle/flarefs/client/internal/device"
	flarefsv1 "github.com/andrewheberle/flarefs/client/internal/gen/flarefs/v1"
	"github.com/andrewheberle/flarefs/client/internal/logfile"
	"github.com/andrewheberle/flarefs/client/internal/metrics"
	"github.com/andrewheberle/flarefs/client/internal/oauth"
	"github.com/andrewheberle/flarefs/client/internal/session"
	"github.com/andrewheberle/flarefs/client/internal/tracing"
	"github.com/andrewheberle/flarefs/client/internal/volume"
	"github.com/andrewheberle/flarefs/client/internal/work"
	"github.com/andrewheberle/iecbyte"
	"github.com/andrewheberle/simplecommand"
	"github.com/bep/simplecobra"
	"github.com/spf13/cobra"
)

// tokenEnv names the environment variable that holds the bearer token. The
// token is never a flag's value, which would show in the process list.
const tokenEnv = "FLAREFS_TOKEN"

// minTokenLength is the shortest token the Worker accepts as its secret, so a
// shorter one can never authenticate.
const minTokenLength = 32

// defaultReconnectTimeout is how long calls wait for a dropped Session to
// reconnect before failing (milestone 3 grilling, #64).
const defaultReconnectTimeout = 30 * time.Second

// defaultCacheSize bounds the chunk cache on disk (milestone 3 grilling,
// #64).
const defaultCacheSize = 10 * iecbyte.Gigabyte

// minCacheSize is the smallest chunk cache allowed: room for the chunks of
// every transfer and readahead in flight, with plenty to spare.
const minCacheSize = 64 << 20

// traceShutdownTimeout bounds how long an unmount waits to export the spans
// it still holds.
const traceShutdownTimeout = 5 * time.Second

// defaultMetricsPath is where metrics are served by default.
const defaultMetricsPath = "/metrics"

// metricsShutdownTimeout bounds how long an unmount waits for scrapes in
// flight.
const metricsShutdownTimeout = 5 * time.Second

// volumeID matches the IDs the Worker accepts: lower-case letters, digits and
// dashes, starting with a letter or digit (server/src/config.ts).
var volumeID = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,62}$`)

// uncName matches the names --unc-name accepts: letters, digits, dots,
// dashes and underscores, as a share name in a UNC path, not starting with
// a dot.
var uncName = regexp.MustCompile(`^[A-Za-z0-9_-][A-Za-z0-9._-]{0,79}$`)

// exemplarLabel is a Prometheus label name that isn't reserved, as
// --metrics-exemplar-label takes. Names starting with __ are Prometheus's.
var exemplarLabel = regexp.MustCompile(`^(?:[A-Za-z]|_[A-Za-z0-9])[A-Za-z0-9_]{0,62}$`)

// errNotImplemented is returned where the client can't mount a Volume yet.
var errNotImplemented = errors.New("mounting isn't implemented on this platform yet")

// mountCommand is `flarefs mount [<server-url>] <volume-id> <mountpoint>`.
type mountCommand struct {
	*simplecommand.Command

	env   environment
	flags mountFlags
}

// mountFlags holds the mount command's flags as given.
type mountFlags struct {
	serviceKeyFile string
	tokenFile      string
	cacheDir       string
	// cacheDirFromConfig says cacheDir came from the config file, not the
	// command line.
	cacheDirFromConfig bool
	logLevel           string
	logFile            string
	reconnectTimeout   time.Duration
	cacheSize          iecbyte.Flag
	uncName            string
	fileInfoTimeout    time.Duration
	trace              bool
	traceFile          string
	traceNames         bool
	traceMinDuration   time.Duration
	metricsAddr        string
	metricsPath        string
	exemplarLabel      string
}

// mountConfig is a validated mount request.
type mountConfig struct {
	server     *url.URL
	volume     string
	mountpoint string
	// service is a service account's key, and keys its source once the
	// mount has made it. Without one, token is a token given as it is, or
	// else signIn is the stored sign-in, and tokens its Source once the
	// mount has made it.
	service   *serviceKey
	keys      *serviceKeySource
	token     string
	signIn    *signIn
	tokens    *oauth.Source
	cacheDir  string
	cacheSize int64
	logLevel  slog.Level
	// logFile is where the log goes, rotated by size; "" for standard
	// error.
	logFile          string
	reconnectTimeout time.Duration
	// uncName is the <name> in \\flarefs\<name>, on Windows.
	uncName string
	// fileInfoTimeout is how long WinFsp may cache metadata, on Windows:
	// 0 for its default.
	fileInfoTimeout time.Duration
	// trace is nil unless tracing is on.
	trace *tracing.Options
	// names lets file names appear in spans, logs and error text, not only
	// their extensions.
	names bool
	// metricsAddr is where metrics are served, at metricsPath; "" serves
	// none.
	metricsAddr string
	metricsPath string
	// exemplarLabel is the label exemplars carry their trace ID in.
	exemplarLabel string
}

func newMountCommand(env environment) *mountCommand {
	return &mountCommand{
		Command: simplecommand.New("mount", "Mounts a Volume",
			simplecommand.WithLong("Mounts the Volume <volume-id> served at <server-url> on <mountpoint>. Without <server-url>, "+
				"the server is the one the Volume's section in the config file names, or else the default \"flarefs login\" recorded.\n\n"+
				"Started by the WinFsp Launcher, <volume-id> is the remote name \\flarefs\\<volume-id> and <mountpoint> the drive letter, "+
				"and the log goes to logs\\<volume-id>.log under the cache folder unless --log-file is given.\n\n"+
				"Flags the command line doesn't give come from the Volume's section in the config file, if it sets them.\n\n"+
				tokenHelp),
			simplecommand.WithArgs(cobra.RangeArgs(2, 3)),
		),
		env: env,
	}
}

// Init adds the mount command's flags.
func (c *mountCommand) Init(cd *simplecobra.Commandeer) error {
	if err := c.Command.Init(cd); err != nil {
		return fmt.Errorf("initialising the mount command: %w", err)
	}
	cd.CobraCommand.Use = "mount [<server-url>] <volume-id> <mountpoint> [flags]"
	flags := cd.CobraCommand.Flags()
	flags.StringVar(&c.flags.serviceKeyFile, "service-key-file", "", "read a service account's key from this file instead of "+serviceKeyEnv)
	flags.StringVar(&c.flags.tokenFile, "token-file", "", "read the bearer token from this file instead of "+tokenEnv)
	flags.StringVar(&c.flags.cacheDir, "cache-dir", "", "where to keep cached chunks and Working copies (default: the user cache directory, or a folder in it for a service key's Device)")
	c.flags.cacheSize = iecbyte.NewFlag(defaultCacheSize)
	flags.Var(&c.flags.cacheSize, "cache-size", "the most cached file content to keep on disk for each Volume, in bytes or with a Ki, Mi, Gi or Ti suffix")
	flags.StringVar(&c.flags.logLevel, "log-level", "info", "debug, info, warn or error")
	flags.StringVar(&c.flags.logFile, "log-file", "", "append the log to this file instead of standard error, moving it to <file>.1 at 10Mi")
	flags.DurationVar(&c.flags.reconnectTimeout, "reconnect-timeout", defaultReconnectTimeout, "how long calls wait for a dropped connection to come back before failing")
	flags.StringVar(&c.flags.uncName, "unc-name", "", `on Windows, serve the Volume as \\flarefs\<name> (default: the volume ID); a second mount of a Volume on one machine needs its own`)
	flags.DurationVar(&c.flags.fileInfoTimeout, "file-info-timeout", 0, "on Windows, how long WinFsp may cache file metadata (default 1s); for tests, which lengthen it to show that change notifications drop what's cached")
	if err := flags.MarkHidden("file-info-timeout"); err != nil {
		return fmt.Errorf("hiding --file-info-timeout: %w", err)
	}
	flags.BoolVar(&c.flags.trace, "trace", false, "export traces over OTLP/HTTP, configured by the standard OTEL_EXPORTER_OTLP_* environment variables")
	flags.StringVar(&c.flags.traceFile, "trace-file", "", `write traces to this file as JSON instead, or to standard output if "-"; implies --trace`)
	flags.BoolVar(&c.flags.traceNames, "trace-names", false, "put file names in traces, logs and error messages, not only their extensions")
	flags.DurationVar(&c.flags.traceMinDuration, "trace-min-duration", tracing.DefaultMinDuration, "drop traces of file system calls that took less than this and made no server call or transfer; 0 keeps them all")
	flags.StringVar(&c.flags.metricsAddr, "metrics-addr", "", "serve Prometheus metrics at this host:port, such as 127.0.0.1:9464, without authentication; a bare :port listens on every interface")
	flags.StringVar(&c.flags.metricsPath, "metrics-path", defaultMetricsPath, "the path --metrics-addr serves metrics at")
	flags.StringVar(&c.flags.exemplarLabel, "metrics-exemplar-label", metrics.DefaultExemplarLabel, "the label exemplars carry their trace ID in, such as traceID for Grafana Cloud's Prometheus data source")
	return nil
}

// Run validates the request, opens the Session and serves the mount until
// it's unmounted.
func (c *mountCommand) Run(ctx context.Context, cd *simplecobra.Commandeer, args []string) (err error) {
	args, launched, err := fromLauncher(args)
	cacheDirGiven := cd.CobraCommand.Flags().Changed("cache-dir")
	if err == nil {
		args, err = applyConfig(args, cd.CobraCommand.Flags(), c.env)
	}
	c.flags.cacheDirFromConfig = !cacheDirGiven && cd.CobraCommand.Flags().Changed("cache-dir")
	var cfg mountConfig
	if err == nil {
		cfg, err = newMountConfig(args, c.flags, c.env)
	}
	if err == nil && launched != nil {
		err = launched.apply(&cfg, c.flags.uncName)
	}
	if err != nil {
		if launched != nil {
			launched.logFailure(err, c.flags, c.env)
		}
		return err
	}
	tracing.SetNames(cfg.names)
	logOut := c.env.stderr
	if cfg.logFile != "" {
		f, err := logfile.Open(cfg.logFile, logfile.DefaultMaxSize)
		if err != nil {
			return err
		}
		defer func() { _ = f.Close() }()
		logOut = f
	}
	var handler slog.Handler = slog.NewTextHandler(logOut, &slog.HandlerOptions{Level: cfg.logLevel})
	if cfg.trace != nil {
		handler = tracing.LogHandler(handler)
	}
	logger := slog.New(handler)
	if cfg.logFile != "" {
		// Standard error may go nowhere, as from the WinFsp Launcher.
		defer func() {
			if err != nil {
				logger.Error("mount failed", slog.Any("err", err))
			}
		}()
	}
	logger.Info("mount requested",
		slog.String("server", cfg.server.String()),
		slog.String("volume", cfg.volume),
		slog.String("mountpoint", cfg.mountpoint),
		slog.String("cache_dir", cfg.cacheDir),
		slog.Int64("cache_size", cfg.cacheSize),
		slog.Duration("reconnect_timeout", cfg.reconnectTimeout),
		slog.Bool("names", cfg.names),
		slog.String("credential", cfg.credentials().kind()),
	)
	if cfg.trace != nil {
		opts := *cfg.trace
		opts.Stdout = c.env.stdout
		opts.Logger = logger
		shutdown, err := tracing.Setup(ctx, opts)
		if err != nil {
			return err
		}
		defer func() {
			// ctx is cancelled by the time the mount ends.
			ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), traceShutdownTimeout)
			defer cancel()
			if err := shutdown(ctx); err != nil {
				logger.Warn("exporting the last spans", slog.Any("err", err))
			}
		}()
		logger.Info("tracing",
			slog.String("trace_file", opts.File),
			slog.Duration("min_duration", opts.MinDuration),
		)
	}
	// A sign-in the server refuses to renew ends the mount, as no call
	// would succeed again.
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	if cfg.signIn != nil {
		cfg.tokens = cfg.signIn.source(logger, func(err error) {
			err = signInAgain(cfg.server, err)
			logger.Error("unmounting: the sign-in has ended", slog.Any("err", err))
			cancel(err)
		})
	}
	// So does a service key the server refuses, as it can't be renewed.
	if cfg.service != nil {
		cfg.keys = &serviceKeySource{key: cfg.service.key, onRefused: func(err error) {
			logger.Error("unmounting: the service key was refused", slog.Any("err", err))
			cancel(err)
		}}
	}
	m := metrics.New(metrics.WithExemplarLabel(cfg.exemplarLabel))
	m.Mount(cfg.volume)
	if cfg.metricsAddr != "" {
		stop, err := serveMetrics(cfg, m, logger)
		if err != nil {
			return err
		}
		defer stop()
	}
	transfer := m.Transfers(c.env.newFetcher(cfg, m.RetryHook()))
	if n, err := removeSharedChunks(cfg.cacheDir); err != nil {
		logger.Warn("removing the chunk cache shared by every Volume", slog.Any("err", err))
	} else if n >= 0 {
		logger.Info("removed the chunk cache shared by every Volume, as each Volume now has its own", slog.Int64("bytes", n))
	}
	// A chunk cache per Volume: a chunk from one Volume says nothing about
	// another, as R2 keeps chunks per Volume (ADR 0018).
	chunks, err := data.OpenStore(ctx, filepath.Join(cfg.cacheDir, "volumes", cfg.volume), cfg.cacheSize, transfer, logger)
	if err != nil {
		return fmt.Errorf("opening the chunk cache: %w", err)
	}
	m.WatchChunks(chunks)
	wd, err := work.OpenDir(filepath.Join(cfg.cacheDir, "work", cfg.volume))
	if err != nil {
		return err
	}
	defer wd.Close()
	m.WatchWork(wd)
	machine := machineName(c.env.hostname)
	// The file system and the Session need each other: the file system makes
	// calls on the Session, and the Session hands it pushes and reconnects.
	caller := &lazyCaller{}
	fsys := volume.New(m.Calls(caller), volume.Options{
		Chunks:   chunks,
		Uploader: transfer,
		Work:     wd,
		Machine:  machine,
		Logger:   logger,
		Observer: m,
		// Asked at each Commit, as each connection's Hello says.
		HoldsCommits: caller.holdsCommits,
	})
	m.WatchMetadata(fsys.Cache)
	m.WatchVolume(fsys)
	// The Device's ID, for the cache key each Hello is answered with (ADR
	// 0024): a service account's, which its key names (ADR 0036), or else
	// the one kept beside the caches.
	deviceID, err := mountDevice(ctx, cfg)
	if err != nil {
		return err
	}
	// Uploads the chunks the Volume has lost that the chunk cache holds,
	// when the server asks (ADR 0030), until the mount ends.
	healer := data.NewHealer(chunks, transfer, logger)
	healCtx, stopHealing := context.WithCancel(ctx)
	defer stopHealing()
	s, err := session.Open(ctx, session.Config{
		Dialer:           c.env.newDialer(cfg),
		Machine:          machine,
		DeviceID:         deviceID,
		ReconnectTimeout: cfg.reconnectTimeout,
		Logger:           logger,
		OnChanges:        fsys.Apply,
		OnLostChunks:     func(hashes [][]byte) { healer.Heal(healCtx, hashes) },
		OnReconnect:      fsys.Reconnected,
	})
	if err != nil {
		if cause := refusedCredentials(ctx); cause != nil {
			return cause
		}
		return fmt.Errorf("opening a session: %w", err)
	}
	defer func() { _ = s.Close() }()
	defer func() {
		stopHealing()
		healer.Wait()
	}()
	// The chunk cache and the Working copies are sealed with the Device's
	// cache key, which only the Hello gives (ADR 0024). Recover opens
	// leftovers only after this.
	if err := chunks.SetKey(s.Info().CacheKey); err != nil {
		return fmt.Errorf("unlocking the chunk cache: %w", err)
	}
	if err := wd.SetKey(s.Info().CacheKey); err != nil {
		return fmt.Errorf("unlocking the Working copies: %w", err)
	}
	caller.s.Store(s)
	m.WatchSession(s)
	if err := fsys.Recover(ctx); err != nil {
		logger.Error("can't look for changes a crash left", slog.Any("err", err))
	}
	if err := c.env.serve(ctx, cfg, fsys, logger, m); err != nil {
		return err
	}
	return refusedCredentials(ctx)
}

// refusedCredentials returns why ctx ended, if it was because the server
// refused to renew the sign-in, or refused the service key.
func refusedCredentials(ctx context.Context) error {
	if cause := context.Cause(ctx); errors.Is(cause, oauth.ErrRefused) || errors.Is(cause, errServiceKeyRefused) {
		return cause
	}
	return nil
}

// mountDevice returns the Device ID the mount's Hello names: the one its
// service key names, or else the one kept in its cache folder, made the
// first time.
func mountDevice(ctx context.Context, cfg mountConfig) (string, error) {
	if cfg.service != nil {
		return cfg.service.device, nil
	}
	// device.ID's errors say what it was doing, as when this was inline.
	return device.ID(ctx, cfg.cacheDir)
}

// credentials returns what the mount calls the server with.
func (cfg mountConfig) credentials() credentials {
	return credentials{service: cfg.service, token: cfg.token, signIn: cfg.signIn}
}

// serveMetrics listens at cfg.metricsAddr, failing if it can't, and serves
// m there until the returned function is called.
func serveMetrics(cfg mountConfig, m *metrics.Metrics, logger *slog.Logger) (stop func(), err error) {
	ln, err := net.Listen("tcp", cfg.metricsAddr)
	if err != nil {
		return nil, fmt.Errorf("listening for metrics scrapes: %w", err)
	}
	// Its own handler: client_golang links expvar, which registers
	// /debug/vars on http.DefaultServeMux.
	mux := http.NewServeMux()
	mux.Handle("GET "+cfg.metricsPath, m.Handler())
	srv := &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	done := make(chan struct{})
	go func() {
		defer close(done)
		if err := srv.Serve(ln); !errors.Is(err, http.ErrServerClosed) {
			logger.Error("serving metrics", slog.Any("err", err))
		}
	}()
	logger.Info("serving metrics", slog.String("addr", ln.Addr().String()), slog.String("metrics_path", cfg.metricsPath))
	return func() {
		ctx, cancel := context.WithTimeout(context.Background(), metricsShutdownTimeout)
		defer cancel()
		_ = srv.Shutdown(ctx)
		<-done
	}, nil
}

// lazyCaller makes calls on a Session set once it's open.
type lazyCaller struct {
	s atomic.Pointer[session.Session]
}

func (l *lazyCaller) Call(ctx context.Context, msg *flarefsv1.ClientMessage) (*flarefsv1.Reply, error) {
	s := l.s.Load()
	if s == nil {
		return nil, errors.New("no session yet")
	}
	return s.Call(ctx, msg)
}

// holdsCommits reports whether the Session's server holds Commits for
// their chunks: not before the Session is open.
func (l *lazyCaller) holdsCommits() bool {
	s := l.s.Load()
	return s != nil && s.Info().HoldsCommits
}

func (l *lazyCaller) Send(ctx context.Context, msg *flarefsv1.ClientMessage) (func(context.Context) (*flarefsv1.Reply, error), error) {
	s := l.s.Load()
	if s == nil {
		return nil, errors.New("no session yet")
	}
	return s.Send(ctx, msg)
}

// machineName is the name sent in Hello: the host name, cut to the 255
// characters the server accepts.
func machineName(hostname func() (string, error)) string {
	name, err := hostname()
	if err != nil || name == "" {
		return "unknown"
	}
	if r := []rune(name); len(r) > 255 {
		return string(r[:255])
	}
	return name
}

// webSocketDialer dials the Session endpoint the configuration names.
func webSocketDialer(cfg mountConfig) session.Dialer {
	if cfg.keys != nil {
		return session.WebSocketDialer{Server: cfg.server, Volume: cfg.volume, Tokens: cfg.keys}
	}
	if cfg.tokens != nil {
		return session.WebSocketDialer{Server: cfg.server, Volume: cfg.volume, Tokens: sessionTokens{cfg.tokens}}
	}
	return session.WebSocketDialer{Server: cfg.server, Volume: cfg.volume, Token: cfg.token}
}

// httpFetcher downloads and uploads chunks at the server the configuration
// names.
func httpFetcher(cfg mountConfig, onRetry func(upload bool)) chunkClient {
	// A transfer is retried for as long as a call waits for the Session to
	// reconnect.
	f := data.HTTPFetcher{Server: cfg.server, Volume: cfg.volume, Token: cfg.token, RetryFor: cfg.reconnectTimeout, OnRetry: onRetry}
	switch {
	case cfg.keys != nil:
		f.Tokens = cfg.keys
	case cfg.tokens != nil:
		f.Tokens = cfg.tokens
	}
	return f
}

// newMountConfig validates the mount command's arguments and flags, and
// reads the token.
func newMountConfig(args []string, flags mountFlags, env environment) (mountConfig, error) {
	if len(args) != 3 {
		return mountConfig{}, fmt.Errorf("want <server-url> <volume-id> <mountpoint>, got %d arguments", len(args))
	}
	server, err := parseServerURL(args[0])
	if err != nil {
		return mountConfig{}, err
	}
	if !volumeID.MatchString(args[1]) {
		return mountConfig{}, fmt.Errorf("volume ID %q must be 1-63 lower-case letters, digits or dashes, starting with a letter or digit", args[1])
	}
	if args[2] == "" {
		return mountConfig{}, errors.New("the mountpoint is empty")
	}
	creds, err := readCredentials(flags.serviceKeyFile, flags.tokenFile, server, env)
	if err != nil {
		return mountConfig{}, err
	}
	cacheDir, err := cacheDirFor(flags.cacheDir, flags.cacheDirFromConfig, creds, env)
	if err != nil {
		return mountConfig{}, err
	}
	cacheSize := flags.cacheSize.Get()
	if cacheSize < minCacheSize {
		return mountConfig{}, fmt.Errorf("cache size %s is below the minimum of 64Mi", flags.cacheSize)
	}
	if cacheSize > math.MaxInt64 {
		return mountConfig{}, fmt.Errorf("cache size %s is too large", flags.cacheSize)
	}
	var level slog.Level
	if err := level.UnmarshalText([]byte(flags.logLevel)); err != nil {
		return mountConfig{}, fmt.Errorf("log level %q must be debug, info, warn or error", flags.logLevel)
	}
	if flags.reconnectTimeout <= 0 {
		return mountConfig{}, fmt.Errorf("reconnect timeout %v must be positive", flags.reconnectTimeout)
	}
	unc := flags.uncName
	if unc == "" {
		unc = args[1]
	}
	if !uncName.MatchString(unc) {
		return mountConfig{}, fmt.Errorf("UNC name %q must be 1-80 letters, digits, dots, dashes or underscores, not starting with a dot", unc)
	}
	trace, err := newTraceOptions(flags)
	if err != nil {
		return mountConfig{}, err
	}
	if flags.metricsAddr != "" {
		if _, _, err := net.SplitHostPort(flags.metricsAddr); err != nil {
			return mountConfig{}, fmt.Errorf("metrics address %q must be host:port, such as 127.0.0.1:9464: %w", flags.metricsAddr, err)
		}
	}
	if !strings.HasPrefix(flags.metricsPath, "/") || strings.ContainsAny(flags.metricsPath, " {}") {
		return mountConfig{}, fmt.Errorf("metrics path %q must start with / and have no spaces or braces", flags.metricsPath)
	}
	if !exemplarLabel.MatchString(flags.exemplarLabel) {
		return mountConfig{}, fmt.Errorf("exemplar label %q must be a Prometheus label name: up to 64 letters, digits or underscores, not starting with a digit or __", flags.exemplarLabel)
	}
	return mountConfig{
		server:           server,
		volume:           args[1],
		mountpoint:       args[2],
		service:          creds.service,
		token:            creds.token,
		signIn:           creds.signIn,
		cacheDir:         cacheDir,
		cacheSize:        int64(cacheSize),
		logLevel:         level,
		logFile:          flags.logFile,
		reconnectTimeout: flags.reconnectTimeout,
		uncName:          unc,
		fileInfoTimeout:  flags.fileInfoTimeout,
		trace:            trace,
		names:            flags.traceNames,
		metricsAddr:      flags.metricsAddr,
		metricsPath:      flags.metricsPath,
		exemplarLabel:    flags.exemplarLabel,
	}, nil
}

// newTraceOptions returns the tracing the flags ask for, or nil for none.
func newTraceOptions(flags mountFlags) (*tracing.Options, error) {
	if flags.traceMinDuration < 0 {
		return nil, fmt.Errorf("trace minimum duration %v must not be negative", flags.traceMinDuration)
	}
	if !flags.trace && flags.traceFile == "" {
		return nil, nil
	}
	return &tracing.Options{
		File:        flags.traceFile,
		MinDuration: flags.traceMinDuration,
	}, nil
}

// parseServerURL accepts an http or https URL of the Worker's root.
func parseServerURL(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return nil, fmt.Errorf("parsing the server URL: %w", err)
	}
	if u.Scheme != "https" && u.Scheme != "http" {
		return nil, fmt.Errorf("server URL %q must start with https:// or http://", raw)
	}
	if u.Host == "" {
		return nil, fmt.Errorf("server URL %q has no host", raw)
	}
	if u.User != nil || (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" {
		return nil, fmt.Errorf("server URL %q must be only a scheme and host, such as https://flarefs.example.com", raw)
	}
	u.Path = ""
	return u, nil
}

// tokenHelp says where the commands that call the server find its token.
const tokenHelp = "A service account's key, from --service-key-file or else the " + serviceKeyEnv + " environment variable, " +
	"comes first, and names the Device the command uses. Without one, the bearer token comes from --token-file, " +
	"or else from the " + tokenEnv + " environment variable, " +
	"or else from the sign-in \"flarefs login\" stored for the server, which is renewed as it expires."

// readToken reads the bearer token for server: from tokenFile if it's given,
// from the environment if it's set, and otherwise as `flarefs login` stored
// it. A stored sign-in is returned as such, rather than as a token.
func readToken(tokenFile string, server *url.URL, env environment) (string, *signIn, error) {
	var token string
	if tokenFile != "" {
		b, err := env.readFile(tokenFile)
		if err != nil {
			return "", nil, fmt.Errorf("reading the token file: %w", err)
		}
		token = strings.TrimSpace(string(b))
		if token == "" {
			return "", nil, fmt.Errorf("the token file %s is empty", tokenFile)
		}
	} else if token = strings.TrimSpace(env.getenv(tokenEnv)); token == "" {
		stored, s, err := storedToken(server, env)
		if err != nil || s != nil {
			return "", s, err
		}
		token = stored
	}
	if strings.HasPrefix(token, serviceKeyPrefix) {
		return "", nil, errKeyAsToken
	}
	if len(token) < minTokenLength {
		return "", nil, fmt.Errorf("the token is shorter than %d characters, so the server can't accept it", minTokenLength)
	}
	return token, nil, nil
}

// storedToken returns what `flarefs login` stored for server: a sign-in,
// or a token it was given as it is.
func storedToken(server *url.URL, env environment) (string, *signIn, error) {
	dir, err := configFolder(env)
	if err != nil {
		return "", nil, fmt.Errorf("no token: set %s or use --token-file (no stored one, %w)", tokenEnv, err)
	}
	store := env.credentials(dir)
	key := credential.Key(server)
	stored, err := store.Get(key)
	if errors.Is(err, credential.ErrNotFound) {
		return "", nil, fmt.Errorf("no token for %s: run \"flarefs login %s\", or set %s or use --token-file", server, server, tokenEnv)
	}
	if err != nil {
		return "", nil, fmt.Errorf("reading the token flarefs login stored: %w", err)
	}
	cred, err := oauth.Decode(stored)
	switch {
	case errors.Is(err, oauth.ErrNotOAuth):
		return strings.TrimSpace(stored), nil, nil
	case err != nil:
		return "", nil, fmt.Errorf("the sign-in stored for %s: %w: run \"flarefs login %s\" again", server, err, server)
	}
	return "", &signIn{cred: cred, store: boundStore{store: store, key: key}}, nil
}

// resolveCacheDir returns dir, or flarefs under the user cache directory if
// dir is empty.
func resolveCacheDir(dir string, env environment) (string, error) {
	if dir != "" {
		return dir, nil
	}
	base, err := env.userCacheDir()
	if err != nil {
		return "", fmt.Errorf("finding the user cache directory (use --cache-dir): %w", err)
	}
	return filepath.Join(base, "flarefs"), nil
}

// removeSharedChunks removes the chunk cache that every Volume shared, in
// chunks/ under the cache directory, before each Volume had its own (#136).
// It returns the bytes it held, or -1 if there was none.
func removeSharedChunks(cacheDir string) (int64, error) {
	dir := filepath.Join(cacheDir, "chunks")
	var n int64
	err := filepath.WalkDir(dir, func(_ string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.Type().IsRegular() {
			if info, err := d.Info(); err == nil {
				n += info.Size()
			}
		}
		return nil
	})
	if errors.Is(err, fs.ErrNotExist) {
		return -1, nil
	}
	if err != nil {
		return 0, fmt.Errorf("measuring %s: %w", dir, err)
	}
	if err := os.RemoveAll(dir); err != nil {
		return 0, fmt.Errorf("removing %s: %w", dir, err)
	}
	return n, nil
}
