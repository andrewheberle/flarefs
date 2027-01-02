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

	"github.com/andrewheberle/flarefs/client/internal/buildinfo"
	"github.com/andrewheberle/flarefs/client/internal/credential"
	"github.com/andrewheberle/flarefs/client/internal/data"
	"github.com/andrewheberle/flarefs/client/internal/filelock"
	flarefsv1 "github.com/andrewheberle/flarefs/client/internal/gen/flarefs/v1"
	"github.com/andrewheberle/flarefs/client/internal/logattr"
	"github.com/andrewheberle/flarefs/client/internal/logfile"
	"github.com/andrewheberle/flarefs/client/internal/logpush"
	"github.com/andrewheberle/flarefs/client/internal/metrics"
	"github.com/andrewheberle/flarefs/client/internal/oauth"
	"github.com/andrewheberle/flarefs/client/internal/printable"
	"github.com/andrewheberle/flarefs/client/internal/session"
	"github.com/andrewheberle/flarefs/client/internal/telemetry"
	"github.com/andrewheberle/flarefs/client/internal/tracing"
	"github.com/andrewheberle/flarefs/client/internal/volume"
	"github.com/andrewheberle/flarefs/client/internal/work"
	"github.com/andrewheberle/iecbyte"
	"github.com/andrewheberle/simplecommand"
	"github.com/bep/simplecobra"
	"github.com/spf13/cobra"
	"go.opentelemetry.io/otel/sdk/resource"
)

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

// metricsPushShutdownTimeout bounds how long an unmount waits to push the
// metrics a last time.
const metricsPushShutdownTimeout = 5 * time.Second

// logsPushShutdownTimeout bounds how long an unmount waits to send the
// log records not yet sent.
const logsPushShutdownTimeout = 5 * time.Second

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
	metrics            bool
	metricsAddr        string
	metricsPath        string
	exemplarLabel      string
	// metricsSet says --metrics was given, on the command line or in the
	// config file, so the Device settings don't turn the push on or off.
	metricsSet bool
	// logs pushes the log over OTLP, and logsSet says --logs was given, on
	// the command line or in the config file, so the Device settings don't
	// turn the push on or off.
	logs    bool
	logsSet bool
	// traceSet and traceMinDurationSet say --trace and --trace-min-duration
	// were given, on the command line or in the config file, so the Device
	// settings don't set them.
	traceSet             bool
	traceMinDurationSet  bool
	ignoreDeviceSettings bool
}

// mountConfig is a validated mount request.
type mountConfig struct {
	server     *url.URL
	volume     string
	mountpoint string
	// service is a service account's key, and keys its source once the
	// mount has made it. Without one, signIn is the stored sign-in, and
	// tokens its Source once the mount has made it.
	service   *serviceKey
	keys      *serviceKeySource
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
	// traceSet says --trace was given, so the Device settings don't turn
	// tracing on or off.
	traceSet bool
	// traceMinDuration is --trace-min-duration, and traceMinDurationSet
	// says it was given, so the Device settings don't set it.
	traceMinDuration    time.Duration
	traceMinDurationSet bool
	// ignoreDeviceSettings applies none of the Device settings a Volume
	// gives at Hello (ADR 0029).
	ignoreDeviceSettings bool
	// names lets file names appear in spans, logs and error text, not only
	// their extensions.
	names bool
	// metrics pushes metrics over OTLP from the mount's start, and
	// metricsSet says --metrics was given, so the Device settings don't turn
	// the push on or off.
	metrics    bool
	metricsSet bool
	// logs pushes the log over OTLP from the mount's start, and logsSet
	// says --logs was given, so the Device settings don't turn the push on
	// or off.
	logs    bool
	logsSet bool
	// metricsAddr is where metrics are served, at metricsPath; "" serves
	// none.
	metricsAddr string
	metricsPath string
	// exemplarLabel is the label exemplars carry their trace ID in.
	exemplarLabel string
	// device is the Device ID the mount's Hello names, and telemetry says
	// where each telemetry setting came from, for the mounted line, once
	// the Session is open.
	device    string
	telemetry []slog.Attr
}

func newMountCommand(env environment) *mountCommand {
	return &mountCommand{
		Command: simplecommand.New("mount", "Mounts a Volume",
			simplecommand.WithLong("Mounts the Volume <volume-id> served at <server-url> on <mountpoint>. Without <server-url>, "+
				"the server is the one the Volume's section in the config file names, or else the default \"flarefs login\" recorded.\n\n"+
				"Started by the WinFsp Launcher, <volume-id> is the remote name \\flarefs\\<volume-id> and <mountpoint> the drive letter, "+
				"and the log goes to logs\\<volume-id>.log under the cache folder unless --log-file is given.\n\n"+
				"Flags the command line doesn't give come from the Volume's section in the config file, if it sets them.\n\n"+
				credentialHelp),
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
	flags.StringVar(&c.flags.cacheDir, "cache-dir", "", "where to keep cached chunks and Working copies; two mounts of a Volume can't share one (default: the user cache directory, or a folder in it for a service key's Device)")
	c.flags.cacheSize = iecbyte.NewFlag(defaultCacheSize)
	flags.Var(&c.flags.cacheSize, "cache-size", "the most cached file content to keep on disk for each Volume, in bytes or with a Ki, Mi, Gi or Ti suffix")
	flags.StringVar(&c.flags.logLevel, "log-level", "info", "debug, info, warn or error")
	flags.StringVar(&c.flags.logFile, "log-file", "", "append the log to this file instead of standard error, moving it to <file>.1 at 10Mi")
	flags.DurationVar(&c.flags.reconnectTimeout, "reconnect-timeout", defaultReconnectTimeout, "how long calls wait for a dropped connection to come back before failing")
	flags.StringVar(&c.flags.uncName, "unc-name", "", `on Windows, serve the Volume as \\flarefs\<name> (default: the volume ID); a second mount of a Volume on one machine needs its own, and its own --cache-dir`)
	flags.DurationVar(&c.flags.fileInfoTimeout, "file-info-timeout", 0, "on Windows, how long WinFsp may cache file metadata (default 1s); for tests, which lengthen it to show that change notifications drop what's cached")
	if err := flags.MarkHidden("file-info-timeout"); err != nil {
		return fmt.Errorf("hiding --file-info-timeout: %w", err)
	}
	flags.BoolVar(&c.flags.trace, "trace", false, "export traces over OTLP/HTTP, configured by the standard OTEL_EXPORTER_OTLP_* environment variables")
	flags.StringVar(&c.flags.traceFile, "trace-file", "", `write traces to this file as JSON instead, or to standard output if "-"; implies --trace`)
	flags.BoolVar(&c.flags.traceNames, "trace-names", false, "put file names in traces, logs and error messages, not only their extensions")
	flags.DurationVar(&c.flags.traceMinDuration, "trace-min-duration", tracing.DefaultMinDuration, "drop traces of file system calls that took less than this and made no server call or transfer; 0 keeps them all")
	flags.BoolVar(&c.flags.ignoreDeviceSettings, "ignore-device-settings", false, "apply none of the telemetry settings the Volume gives this Device")
	flags.BoolVar(&c.flags.logs, "logs", false, "push the log over OTLP/HTTP as well, configured by the standard OTEL_EXPORTER_OTLP_* environment variables")
	flags.BoolVar(&c.flags.metrics, "metrics", false, "push metrics over OTLP/HTTP, configured by the standard OTEL_EXPORTER_OTLP_* and OTEL_METRIC_EXPORT_INTERVAL environment variables")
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
	// Set by the command line or the config file.
	c.flags.traceSet = cd.CobraCommand.Flags().Changed("trace")
	c.flags.traceMinDurationSet = cd.CobraCommand.Flags().Changed("trace-min-duration")
	c.flags.metricsSet = cd.CobraCommand.Flags().Changed("metrics")
	c.flags.logsSet = cd.CobraCommand.Flags().Changed("logs")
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
	// Device settings can turn tracing on after the first Hello.
	if cfg.trace != nil || !cfg.ignoreDeviceSettings {
		handler = tracing.LogHandler(handler)
	}
	// localLogger writes to the local log only. OpenTelemetry's errors and
	// the exporters' warnings go to it, so a failing push never logs into
	// the queue it can't empty.
	localLogger := slog.New(handler)
	logger := localLogger
	// The log's OTLP side, which drops every record until a push starts:
	// from here with --logs, or after the first Hello if the Device settings
	// say so.
	var otlpLog *logpush.Handler
	if cfg.mayPushLogs() {
		otlpLog = logpush.NewHandler(cfg.logLevel)
		logger = slog.New(logpush.Tee(handler, otlpLog))
	}
	// stopLogs stops the push, whichever started it, sending what it holds.
	// Deferred before the rest, it runs after them, the mount failed line
	// included, so the push sends that line too.
	var stopLogs func()
	defer func() {
		if stopLogs != nil {
			stopLogs()
		}
	}()
	// The Device's ID, for the cache key each Hello is answered with (ADR
	// 0024) and for the telemetry resource: a service account's, which its
	// key names (ADR 0036), or else this machine's. Read
	// before the first line, so a push started here sends it, and returned
	// after it.
	deviceID, deviceErr := mountDevice(ctx, cfg, c.env)
	machine := machineName(c.env.hostname)
	// One resource for traces, metrics and logs, so pushed series from
	// different Devices and mounts don't collide.
	res, resErr := telemetry.Resource(ctx, telemetry.Identity{Device: deviceID, Volume: cfg.volume, Host: machine, Version: buildinfo.Get().Version})
	if cfg.logFile != "" {
		// Standard error may go nowhere, as from the WinFsp Launcher.
		defer func() {
			if err != nil {
				logger.Error("mount failed", slog.Any("err", err))
			}
		}()
	}
	if cfg.logs && deviceErr == nil {
		stop, err := pushLogs(ctx, otlpLog, logpush.Options{Resource: res, Logger: localLogger})
		if err != nil {
			return err
		}
		stopLogs = stop
	}
	logger.Info("mount requested",
		slog.String("server", cfg.server.String()),
		slog.String("volume", cfg.volume),
		logattr.Local("mountpoint", cfg.mountpoint),
		logattr.Local("cache_dir", cfg.cacheDir),
		slog.Int64("cache_size", cfg.cacheSize),
		slog.Duration("reconnect_timeout", cfg.reconnectTimeout),
		slog.Bool("names", cfg.names),
		slog.String("credential", cfg.credentials().kind()),
	)
	cfg.credentials().warnOpenFile(logger)
	if deviceErr != nil {
		return deviceErr
	}
	if resErr != nil {
		logger.Warn("not every telemetry resource attribute could be read", slog.Any("err", resErr))
	}
	if cfg.logs {
		logger.Info("pushing logs", slog.String("source", sourceLocal))
	}
	if cfg.trace != nil {
		opts := *cfg.trace
		opts.Stdout = printable.JSON(c.env.stdout)
		opts.Logger = localLogger
		opts.Resource = res
		shutdown, err := tracing.Setup(ctx, opts)
		if err != nil {
			return err
		}
		defer func() {
			// ctx is cancelled by the time the mount ends.
			ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), traceShutdownTimeout)
			defer cancel()
			if err := shutdown(ctx); err != nil {
				localLogger.Warn("exporting the last spans", slog.Any("err", err))
			}
		}()
		logger.Info("tracing",
			logattr.Local("trace_file", opts.File),
			slog.Duration("min_duration", opts.MinDuration),
		)
	}
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	// The chunk client takes its Chunk pass from the Session too, and the
	// file system makes its calls on it.
	caller := &lazyCaller{}
	sessions := &mountSession{server: cfg.server, log: logger, caller: caller, interval: signInCheckInterval, askInterval: askInterval}
	// A sign-in the server refuses to renew leaves the mount Signed out,
	// until its user signs in again (ADR 0044). One that the server refuses
	// for another reason has No access, until the server lets it in
	// (mountSession.ended).
	if cfg.signIn != nil {
		cfg.tokens = cfg.signIn.source(logger, sessions.refused)
		sessions.tokens = cfg.tokens
	}
	// A service key the server refuses ends the mount, as no person can sign
	// in for it. Files in use can hold up the unmount on Linux, so the mount
	// is shut out first (ADR 0044).
	if cfg.service != nil {
		cfg.keys = &serviceKeySource{key: cfg.service.key, onRefused: func(err error) {
			sessions.keyRefused()
			logger.Error("the service key was refused: unmounting, and refusing every call until then", slog.Any("err", err))
			cancel(err)
		}}
	}
	m := metrics.New(metrics.WithExemplarLabel(cfg.exemplarLabel))
	m.Mount(cfg.volume)
	if cfg.metrics {
		stop, err := pushMetrics(ctx, m, metrics.PushOptions{Resource: res, Logger: localLogger})
		if err != nil {
			return err
		}
		defer stop()
		logger.Info("pushing metrics", slog.String("source", sourceLocal))
	}
	if cfg.metricsAddr != "" {
		stop, err := serveMetrics(cfg, m, logger)
		if err != nil {
			return err
		}
		defer stop()
	}
	transfer := m.Transfers(c.env.newFetcher(cfg, m.RetryHook(), caller, logger))
	// Before anything in the Volume's folders is opened, and released once
	// everything that uses them has stopped.
	unlock, err := lockVolumeCache(cfg.cacheDir, cfg.volume)
	if err != nil {
		return err
	}
	defer unlock()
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
	// Before the lock's release, so no fetch still running touches the
	// folder once another mount can have it.
	defer chunks.Close()
	m.WatchChunks(chunks)
	wd, err := work.OpenDir(filepath.Join(cfg.cacheDir, "work", cfg.volume))
	if err != nil {
		return err
	}
	fsys := volume.NewVolume(m.Calls(caller), volume.Options{
		Chunks:   chunks,
		Uploader: transfer,
		Work:     wd,
		Machine:  machine,
		Logger:   logger,
		Observer: m,
		// Asked at each Commit, as each connection's Hello says.
		HoldsCommits:  caller.holdsCommits,
		AcceptsDeltas: caller.acceptsDeltas,
		CheckSignIn:   sessions.check,
		KeepSignedIn:  caller.keepSignedIn,
		SignInLapsed:  caller.signInLapsed,
		// Beside the chunk cache, as what both say is about this Volume.
		IncarnationFile: filepath.Join(cfg.cacheDir, "volumes", cfg.volume, "incarnation"),
		ListingsFile:    filepath.Join(cfg.cacheDir, "volumes", cfg.volume, "listings"),

		AcceptsCommitAttributes: caller.acceptsCommitAttributes, // as HoldsCommits
	})
	defer fsys.Close()
	m.WatchWork(fsys.WorkingCopies)
	m.WatchMetadata(fsys.MetadataStats)
	m.WatchVolume(fsys)
	// Uploads the chunks the Volume has lost that the chunk cache holds,
	// when the server asks (ADR 0030), until the mount ends.
	healer := data.NewHealer(chunks, transfer, logger)
	healCtx, stopHealing := context.WithCancel(ctx)
	defer stopHealing()
	hello := &firstHello{next: fsys.Hello}
	// A service key has no limit, so that unattended jobs get through an
	// outage.
	var expiredLimit time.Duration
	if cfg.signIn != nil {
		expiredLimit = signInExpiredLimit
	}
	sessions.fsys = fsys
	// One for every Session, as it remembers whether renewing a refused token
	// helped.
	dialer := c.env.newDialer(cfg)
	sessions.open = func(ctx context.Context, opts openOptions) (*session.Session, error) {
		return session.Open(ctx, session.Config{
			Dialer:           dialer,
			Machine:          machine,
			DeviceID:         deviceID,
			ReconnectTimeout: cfg.reconnectTimeout,
			SingleTry:        opts.singleTry,
			Resume:           opts.resume,
			Logger:           logger,
			OnChanges:        fsys.Apply,
			OnCatchUp:        fsys.CatchUp,
			OnFolders:        fsys.Folders,
			OnLostChunks:     func(hashes [][]byte) { healer.Heal(healCtx, hashes) },
			OnUsage:          fsys.SetUsage,
			Handles:          fsys.ResumeHandles,
			OnHello:          hello.hello,
			OnOpen:           sessions.opened,
			OnReconnect:      fsys.Reconnected,
			OnEnd:            sessions.ended,
			Tokens:           sessionTokenSource(cfg),
			ExpiredLimit:     expiredLimit,
			OnRenewed:        fsys.Renewed,
			OnCachesStale:    fsys.Reset,
			Kept:             opts.kept,
			Restore:          opts.restore,
		})
	}
	cfg.device = deviceID
	// With the Device settings applied, or as cfg is until there's been a
	// Session.
	applied := cfg
	// served says the mount is up, so its mounted line has been logged.
	var served bool
	// stopTelemetry stops what the Device settings started.
	stopTelemetry := func() {}
	sessions.setUp = func(s *session.Session) error {
		// The chunk cache and the Working copies are sealed with the
		// Device's cache key, which only the Hello gives (ADR 0024).
		// Recover opens leftovers only after this.
		if err := chunks.SetKey(s.Info().CacheKey); err != nil {
			return fmt.Errorf("unlocking the chunk cache: %w", err)
		}
		if err := wd.SetKey(s.Info().CacheKey); err != nil {
			return fmt.Errorf("unlocking the Working copies: %w", err)
		}
		stopTracing := c.applyDeviceTracing(ctx, &applied, hello.deviceSettings(), res, logger, localLogger)
		stopMetrics := c.applyDeviceMetrics(ctx, &applied, hello.deviceSettings(), m, res, logger, localLogger)
		stopTelemetry = func() {
			stopMetrics()
			stopTracing()
		}
		if stop := c.applyDeviceLogs(ctx, &applied, hello.deviceSettings(), otlpLog, res, logger, localLogger); stop != nil {
			stopLogs = stop
		}
		if served {
			logger.Info("applied the Device settings", applied.deviceAttrs()...)
		}
		return nil
	}
	// unmounted says the mount ended with a clean unmount, so the folder
	// listings are kept for the next (ADR 0048), once the Session is
	// closed and the last call has ended. Without a Session, those kept
	// before stay.
	var unmounted bool
	defer func() {
		s := sessions.close()
		stopTelemetry()
		if s != nil && unmounted {
			keepListings(s, fsys, logger)
		}
	}()
	defer func() {
		stopHealing()
		healer.Wait()
	}()
	err = sessions.start(ctx)
	// Even if a Session was opened, the service key may have been refused
	// since, and then there's no use in mounting.
	if refused := cfg.keys.err(); refused != nil {
		return refused
	}
	if err != nil {
		return err
	}
	m.WatchSession(sessions.stats)
	cfg, served = applied, true
	if err := c.env.serve(ctx, cfg, fsys, logger, warnLocalDiskFull(m, cfg.cacheDir, logger)); err != nil {
		return err
	}
	unmounted = true
	// Not from ctx's cause, as the mount may have been stopped before the key
	// was refused, with files in use holding up the unmount.
	return cfg.keys.err()
}

// keepListings keeps the folder listings for the next mount (ADR 0048).
// Call it once s is closed. The cursor is taken before the listings, so no
// push can move it past them.
func keepListings(s *session.Session, fsys *volume.Volume, logger *slog.Logger) {
	if err := fsys.KeepListings(s.Cursor(), s.Info().CacheKey); err != nil {
		// Its text may hold the cache folder's path.
		logger.Warn("can't keep the folder listings for the next mount", logattr.Local("err", err))
	}
}

// applyDeviceTracing starts the tracing the first Hello's Device settings
// turn on, if any, and records in cfg where each telemetry setting came
// from. It returns a function that stops it. Settings that can't be
// applied are logged, and the mount goes on without them.
//
// local is the local log's logger, which export failures go to.
func (c *mountCommand) applyDeviceTracing(ctx context.Context, cfg *mountConfig, settings *flarefsv1.DeviceSettings, res *resource.Resource, logger, local *slog.Logger) (stop func()) {
	opts, attrs, err := deviceTracing(*cfg, settings, c.env.getenv)
	cfg.telemetry = append(cfg.telemetry, attrs...)
	if err != nil {
		logger.Warn("not tracing as the Device settings say", slog.Any("err", err))
	}
	if opts == nil {
		return func() {}
	}
	opts.Stdout = c.env.stdout
	opts.Logger = local
	opts.Resource = res
	if opts.Endpoint != "" {
		client, err := telemetry.HTTPClient(c.env.getenv, telemetry.Traces)
		if err != nil {
			logger.Warn("not tracing as the Device settings say", slog.Any("err", err))
			return func() {}
		}
		opts.HTTPClient = client
	}
	shutdown, err := tracing.Setup(ctx, *opts)
	if err != nil {
		logger.Warn("not tracing as the Device settings say", slog.Any("err", err))
		return func() {}
	}
	logger.Info("tracing",
		slog.String("source", sourceSettings),
		slog.Duration("min_duration", opts.MinDuration),
	)
	return func() {
		// ctx is cancelled by the time the mount ends.
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), traceShutdownTimeout)
		defer cancel()
		if err := shutdown(ctx); err != nil {
			local.Warn("exporting the last spans", slog.Any("err", err))
		}
	}
}

// applyDeviceMetrics starts the metrics push the first Hello's Device
// settings turn on, if any, and records in cfg where the metrics settings
// came from. It returns a function that stops it. Settings that can't be
// applied are logged, and the mount goes on without them.
//
// local is the local log's logger, which export failures go to.
func (c *mountCommand) applyDeviceMetrics(ctx context.Context, cfg *mountConfig, settings *flarefsv1.DeviceSettings, m *metrics.Metrics, res *resource.Resource, logger, local *slog.Logger) (stop func()) {
	opts, attrs, err := deviceMetrics(*cfg, settings, c.env.getenv)
	cfg.telemetry = append(cfg.telemetry, attrs...)
	if err != nil {
		logger.Warn("not pushing metrics as the Device settings say", slog.Any("err", err))
	}
	if opts == nil {
		return func() {}
	}
	opts.Resource = res
	opts.Logger = local
	if opts.Endpoint != "" {
		client, err := telemetry.HTTPClient(c.env.getenv, telemetry.Metrics)
		if err != nil {
			logger.Warn("not pushing metrics as the Device settings say", slog.Any("err", err))
			return func() {}
		}
		opts.HTTPClient = client
	}
	stop, err = pushMetrics(ctx, m, *opts)
	if err != nil {
		logger.Warn("not pushing metrics as the Device settings say", slog.Any("err", err))
		return func() {}
	}
	logger.Info("pushing metrics", slog.String("source", sourceSettings))
	return stop
}

// applyDeviceLogs starts the logs push the first Hello's Device settings
// turn on, if any, sending to otlpLog, and records in cfg where the logs
// settings came from. It returns a function that stops it, or nil if it
// started none. Settings that can't be applied are logged, and the mount
// goes on without them. local is the local log's logger, which export
// failures go to.
func (c *mountCommand) applyDeviceLogs(ctx context.Context, cfg *mountConfig, settings *flarefsv1.DeviceSettings, otlpLog *logpush.Handler, res *resource.Resource, logger, local *slog.Logger) (stop func()) {
	opts, attrs, err := deviceLogs(*cfg, settings, c.env.getenv)
	cfg.telemetry = append(cfg.telemetry, attrs...)
	if err != nil {
		logger.Warn("not pushing logs as the Device settings say", slog.Any("err", err))
	}
	if opts == nil || otlpLog == nil {
		return nil
	}
	opts.Resource = res
	opts.Logger = local
	// The settings started this push, not the machine, so values only for
	// the machine stay on it.
	opts.Redact = true
	if opts.Endpoint != "" {
		client, err := telemetry.HTTPClient(c.env.getenv, telemetry.Logs)
		if err != nil {
			logger.Warn("not pushing logs as the Device settings say", slog.Any("err", err))
			return nil
		}
		opts.HTTPClient = client
	}
	stop, err = pushLogs(ctx, otlpLog, *opts)
	if err != nil {
		logger.Warn("not pushing logs as the Device settings say", slog.Any("err", err))
		return nil
	}
	logger.Info("pushing logs", slog.String("source", sourceSettings))
	return stop
}

// pushLogs starts pushing the log over OTLP, through to, and returns a
// function that sends the records not yet sent and stops, logging a
// failure to opts.Logger.
func pushLogs(ctx context.Context, to *logpush.Handler, opts logpush.Options) (stop func(), err error) {
	h, shutdown, err := logpush.Push(ctx, opts)
	if err != nil {
		return nil, err
	}
	to.Start(h)
	return func() {
		// ctx is cancelled by the time the mount ends.
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), logsPushShutdownTimeout)
		defer cancel()
		if err := shutdown(ctx); err != nil && opts.Logger != nil {
			opts.Logger.Warn("pushing the last logs", slog.Any("err", err))
		}
	}, nil
}

// pushMetrics starts pushing m over OTLP, and returns a function that
// pushes them a last time and stops, logging a failure to.
func pushMetrics(ctx context.Context, m *metrics.Metrics, opts metrics.PushOptions) (stop func(), err error) {
	shutdown, err := m.Push(ctx, opts)
	if err != nil {
		return nil, err
	}
	return func() {
		// ctx is cancelled by the time the mount ends.
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), metricsPushShutdownTimeout)
		defer cancel()
		if err := shutdown(ctx); err != nil && opts.Logger != nil {
			opts.Logger.Warn("pushing the last metrics", slog.Any("err", err))
		}
	}, nil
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
// service key names, or else this machine's.
func mountDevice(ctx context.Context, cfg mountConfig, env environment) (string, error) {
	if cfg.service != nil {
		return cfg.service.device, nil
	}
	return machineDevice(ctx, env)
}

// credentials returns what the mount calls the server with.
func (cfg mountConfig) credentials() credentials {
	return credentials{service: cfg.service, signIn: cfg.signIn}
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

// ChunkPass returns the Session's Chunk pass: none before it's open.
func (l *lazyCaller) ChunkPass() string {
	if s := l.s.Load(); s != nil {
		return s.ChunkPass()
	}
	return ""
}

// keepSignedIn has the Session's sign-in renewed if it has expired, and does
// nothing before it's open.
func (l *lazyCaller) keepSignedIn(ctx context.Context) error {
	if s := l.s.Load(); s != nil {
		return s.KeepSignedIn(ctx)
	}
	return nil
}

// signInLapsed reports whether the Session's sign-in expired
// signInExpiredLimit ago, without being renewed since.
func (l *lazyCaller) signInLapsed() bool {
	s := l.s.Load()
	return s != nil && s.Lapsed()
}

// holdsCommits reports whether the Session's server holds Commits for
// their chunks: not before the Session is open.
func (l *lazyCaller) holdsCommits() bool {
	s := l.s.Load()
	return s != nil && s.Info().HoldsCommits
}

// acceptsDeltas reports whether the Session's server takes Commits that
// carry only what changed: not before the Session is open.
func (l *lazyCaller) acceptsDeltas() bool {
	s := l.s.Load()
	return s != nil && s.Info().AcceptsDeltas
}

// acceptsCommitAttributes reports whether the Session's server applies a
// Commit's attributes: not before the Session is open.
func (l *lazyCaller) acceptsCommitAttributes() bool {
	s := l.s.Load()
	return s != nil && s.Info().AcceptsCommitAttributes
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
	return &session.WebSocketDialer{Server: cfg.server, Volume: cfg.volume, Tokens: sessionTokenSource(cfg)}
}

// sessionTokenSource returns where the Session's credential comes from: the
// service key or the sign-in, or nil for neither. The Dialer and the
// Session share it, so the Session renews in place (ADR 0041) with what
// the Dialer would use.
func sessionTokenSource(cfg mountConfig) session.TokenSource {
	switch {
	case cfg.keys != nil:
		return cfg.keys
	case cfg.tokens != nil:
		return sessionTokens{cfg.tokens}
	}
	return nil
}

// httpFetcher downloads and uploads chunks at the server the configuration
// names.
func httpFetcher(cfg mountConfig, onRetry func(upload bool), passes data.PassSource, logger *slog.Logger) chunkClient {
	// A transfer is retried for as long as a call waits for the Session to
	// reconnect.
	f := data.HTTPFetcher{Server: cfg.server, Volume: cfg.volume, RetryFor: cfg.reconnectTimeout, OnRetry: onRetry, Passes: passes, Logger: logger}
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
	creds, err := readCredentials(flags.serviceKeyFile, server, env)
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
	if flags.exemplarLabel == metrics.SpanIDLabel {
		return mountConfig{}, fmt.Errorf("exemplar label %q carries the span's ID beside the trace ID: name another", flags.exemplarLabel)
	}
	return mountConfig{
		server:               server,
		volume:               args[1],
		mountpoint:           args[2],
		service:              creds.service,
		signIn:               creds.signIn,
		cacheDir:             cacheDir,
		cacheSize:            int64(cacheSize),
		logLevel:             level,
		logFile:              flags.logFile,
		reconnectTimeout:     flags.reconnectTimeout,
		uncName:              unc,
		fileInfoTimeout:      flags.fileInfoTimeout,
		trace:                trace,
		traceSet:             flags.traceSet,
		traceMinDuration:     flags.traceMinDuration,
		traceMinDurationSet:  flags.traceMinDurationSet,
		ignoreDeviceSettings: flags.ignoreDeviceSettings,
		names:                flags.traceNames,
		metrics:              flags.metrics,
		metricsSet:           flags.metricsSet,
		logs:                 flags.logs,
		logsSet:              flags.logsSet,
		metricsAddr:          flags.metricsAddr,
		metricsPath:          flags.metricsPath,
		exemplarLabel:        flags.exemplarLabel,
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

// serverURLError is a server URL the client refuses. The process exits with
// exitBadServer for one, as running the command again can't help.
type serverURLError struct{ error }

func (e serverURLError) Unwrap() error { return e.error }

// parseServerURL accepts an https URL of the Worker's root, or an http one on
// this machine, such as a local `wrangler dev`. Every request carries a
// credential, which anyone on the way to another machine could read over
// http, so nothing overrides that (#499).
func parseServerURL(raw string) (*url.URL, error) {
	u, err := parseAnyServerURL(raw)
	if err != nil {
		return nil, err
	}
	if !encryptedOrLocal(u) {
		return nil, serverURLError{fmt.Errorf("server URL %q must start with https://, as http:// would send your credentials and files unencrypted: only a server on this machine can use it", raw)}
	}
	return u, nil
}

// parseAnyServerURL is parseServerURL for a URL nothing is sent to, so it
// takes an http one on any machine.
func parseAnyServerURL(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return nil, serverURLError{fmt.Errorf("parsing the server URL: %w", err)}
	}
	if u.Scheme != "https" && u.Scheme != "http" {
		return nil, serverURLError{fmt.Errorf("server URL %q must start with https://", raw)}
	}
	if u.Host == "" {
		return nil, serverURLError{fmt.Errorf("server URL %q has no host", raw)}
	}
	if u.User != nil || (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" {
		return nil, serverURLError{fmt.Errorf("server URL %q must be only a scheme and host, such as https://flarefs.example.com", raw)}
	}
	u.Path = ""
	return u, nil
}

// encryptedOrLocal reports whether what's sent to server can't be read on the
// way: it goes over https, or doesn't leave this machine.
func encryptedOrLocal(server *url.URL) bool {
	return server.Scheme == "https" || isLoopback(server.Hostname())
}

// isLoopback reports whether host is this machine.
func isLoopback(host string) bool {
	return host == "localhost" || net.ParseIP(host).IsLoopback()
}

// credentialHelp says where the commands that call the server find their credential.
const credentialHelp = "A service account's key, from --service-key-file or else the " + serviceKeyEnv + " environment variable, " +
	"comes first, and names the Device the command uses. Without one, the command uses the sign-in \"flarefs login\" stored for the server, " +
	"which is renewed as it expires."

// retiredTokenEnv names the environment variable that once held the
// clients' shared token, which the server no longer takes (#338). It's
// read only to say so.
const retiredTokenEnv = "FLAREFS_TOKEN"

// loadSignIn returns the sign-in `flarefs login` stored for server.
func loadSignIn(server *url.URL, env environment) (*signIn, error) {
	dir, err := configFolder(env)
	if err != nil {
		return nil, fmt.Errorf("no sign-in: %w%s", err, retiredTokenHint(env))
	}
	store := env.credentials(dir)
	key := credential.Key(server)
	stored, err := store.Get(key)
	if errors.Is(err, credential.ErrNotFound) {
		return nil, fmt.Errorf("no sign-in for %s: run \"flarefs login %s\", or give a service key%s", server, server, retiredTokenHint(env))
	}
	if err != nil {
		return nil, fmt.Errorf("reading the sign-in flarefs login stored: %w", err)
	}
	cred, err := oauth.Decode(stored)
	switch {
	case errors.Is(err, oauth.ErrNotOAuth):
		return nil, fmt.Errorf("what's stored for %s is a shared token, which the server no longer takes: run \"flarefs login %s\" to sign in instead", server, server)
	case err != nil:
		return nil, fmt.Errorf("the sign-in stored for %s: %w: run \"flarefs login %s\" again", server, err, server)
	}
	return &signIn{cred: cred, store: boundStore{store: store, key: key}}, nil
}

// retiredTokenHint says, if `retiredTokenEnv` is set, that it's no longer
// read, so a script that sets it learns why it's ignored.
func retiredTokenHint(env environment) string {
	if strings.TrimSpace(env.getenv(retiredTokenEnv)) == "" {
		return ""
	}
	return " (" + retiredTokenEnv + " is set, but the shared token is no longer taken)"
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

// volumeLockFile is locked by a Volume's mount, in the Volume's folder under
// volumes/ in the cache folder. It stays, as removing it would let two
// mounts each hold a lock on a file of that name.
const volumeLockFile = "lock"

// lockVolumeCache keeps the Volume's folders in cacheDir, its chunk cache
// and its Working copies, to one mount (#570): a second would take the
// first's open Working copies for a crash's leftovers, and delete them. It
// fails at once if another mount holds them. The system releases the lock if
// the process ends without calling unlock.
func lockVolumeCache(cacheDir, volume string) (unlock func(), err error) {
	dir := filepath.Join(cacheDir, "volumes", volume)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("making the Volume's cache folder: %w", err)
	}
	f, err := os.OpenFile(filepath.Join(dir, volumeLockFile), os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, fmt.Errorf("opening the lock on the Volume's cache folder: %w", err)
	}
	if err := filelock.TryLock(f); err != nil {
		_ = f.Close()
		if errors.Is(err, filelock.ErrLocked) {
			return nil, fmt.Errorf("another mount of the Volume %q is using the cache folder %s: unmount it, or give this mount a cache folder of its own with --cache-dir", volume, cacheDir)
		}
		return nil, fmt.Errorf("locking the Volume's cache folder: %w", err)
	}
	return func() { _ = f.Close() }, nil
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
