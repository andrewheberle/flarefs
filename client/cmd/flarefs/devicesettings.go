package main

import (
	"errors"
	"log/slog"
	"sync"
	"time"

	flarefsv1 "github.com/andrewheberle/flarefs/client/internal/gen/flarefs/v1"
	"github.com/andrewheberle/flarefs/client/internal/logpush"
	"github.com/andrewheberle/flarefs/client/internal/metrics"
	"github.com/andrewheberle/flarefs/client/internal/session"
	"github.com/andrewheberle/flarefs/client/internal/telemetry"
	"github.com/andrewheberle/flarefs/client/internal/tracing"
)

// Where a telemetry setting came from, as the mounted line gives it (ADR
// 0029).
const (
	// sourceLocal is a flag, a config file key or an OTEL_* variable on the
	// machine, or the client's default when neither it nor the Device
	// settings set it.
	sourceLocal = "local"
	// sourceSettings is the Device settings the Volume gave at the mount's
	// first Hello.
	sourceSettings = "device settings"
	// sourceOff is a switch nothing turned on.
	sourceOff = "off"
)

// deviceAttrs are the mounted line's attributes for the Device: its ID, and
// where each telemetry setting came from.
func (cfg mountConfig) deviceAttrs() []any {
	attrs := []any{slog.String("device", cfg.device)}
	for _, a := range cfg.telemetry {
		attrs = append(attrs, a)
	}
	return attrs
}

// firstHello keeps the Device settings of a mount's first Hello, as they
// apply once per mount (ADR 0029), and hands every Hello on to next.
type firstHello struct {
	next func(session.Info)

	mu       sync.Mutex
	seen     bool
	settings *flarefsv1.DeviceSettings
}

// hello is for the Session's OnHello.
func (f *firstHello) hello(info session.Info) {
	f.mu.Lock()
	if !f.seen {
		f.seen = true
		f.settings = info.DeviceSettings
	}
	f.mu.Unlock()
	if f.next != nil {
		f.next(info)
	}
}

// deviceSettings returns the first Hello's Device settings, or nil if it
// gave none, or there's been no Hello.
func (f *firstHello) deviceSettings() *flarefsv1.DeviceSettings {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.settings
}

// deviceTracing returns the tracing to start once the mount's first Hello
// has given its Device settings, or nil for none, and for the mounted line,
// where each tracing setting came from.
//
// Local settings come first, setting by setting. Tracing started locally,
// before the Hello, is left as it is, as is tracing turned off locally. The
// endpoint and headers come from the settings as one pair, and only if the
// machine sets neither (telemetry.Pair). A mount with --trace-names starts
// no tracing from the settings, as file names would then leave the machine
// for an endpoint it didn't choose. An error says why the settings start
// no tracing: --trace-names, or an endpoint or headers that aren't valid;
// it never holds a header value.
func deviceTracing(cfg mountConfig, settings *flarefsv1.DeviceSettings, getenv func(string) string) (*tracing.Options, []slog.Attr, error) {
	var attrs []slog.Attr
	t := settings.GetTelemetry()
	if cfg.ignoreDeviceSettings {
		attrs = append(attrs, slog.String("device_settings", "ignored"))
		t = nil
	}
	switch {
	case cfg.trace != nil:
		return nil, append(attrs,
			slog.String("traces", sourceLocal),
			slog.String("trace_min_duration", sourceLocal),
			slog.String("trace_endpoint", sourceLocal),
		), nil
	case cfg.traceSet:
		// Turned off on the machine.
		return nil, append(attrs, slog.String("traces", sourceLocal)), nil
	case !t.GetTraces():
		return nil, append(attrs, slog.String("traces", sourceOff)), nil
	case cfg.names:
		return nil, append(attrs, slog.String("traces", sourceOff)),
			errors.New("--trace-names is on, so traces don't follow the Device settings, which would send file names off the machine: use --trace to send them")
	}
	dest, err := telemetry.Pair(getenv, telemetry.Traces, t)
	if err != nil {
		return nil, append(attrs, slog.String("traces", sourceOff)), err
	}
	opts := &tracing.Options{MinDuration: cfg.traceMinDuration}
	attrs = append(attrs, slog.String("traces", sourceSettings))
	if !cfg.traceMinDurationSet && t.TraceMinDurationMs != nil {
		opts.MinDuration = time.Duration(t.GetTraceMinDurationMs()) * time.Millisecond
		attrs = append(attrs, slog.String("trace_min_duration", sourceSettings))
	} else {
		attrs = append(attrs, slog.String("trace_min_duration", sourceLocal))
	}
	if dest != nil {
		opts.Endpoint, opts.Headers = dest.URL, dest.Headers
		attrs = append(attrs, slog.String("trace_endpoint", sourceSettings))
	} else {
		attrs = append(attrs, slog.String("trace_endpoint", sourceLocal))
	}
	return opts, attrs, nil
}

// deviceMetrics returns the metrics push to start once the mount's first
// Hello has given its Device settings, or nil for none, and for the mounted
// line, where the metrics switch and endpoint came from.
//
// A push started locally, before the Hello, is left as it is, as is one
// turned off locally. The endpoint and headers come from the settings as
// one pair, and only if the machine sets neither for metrics
// (telemetry.Pair). --trace-names has no bearing, as metrics carry no file
// names. An error says why the settings start no push: an endpoint or
// headers that aren't valid; it never holds a header value.
func deviceMetrics(cfg mountConfig, settings *flarefsv1.DeviceSettings, getenv func(string) string) (*metrics.PushOptions, []slog.Attr, error) {
	t := settings.GetTelemetry()
	if cfg.ignoreDeviceSettings {
		t = nil
	}
	switch {
	case cfg.metrics:
		return nil, []slog.Attr{slog.String("metrics", sourceLocal), slog.String("metrics_endpoint", sourceLocal)}, nil
	case cfg.metricsSet:
		// Turned off on the machine.
		return nil, []slog.Attr{slog.String("metrics", sourceLocal)}, nil
	case !t.GetMetrics():
		return nil, []slog.Attr{slog.String("metrics", sourceOff)}, nil
	}
	dest, err := telemetry.Pair(getenv, telemetry.Metrics, t)
	if err != nil {
		return nil, []slog.Attr{slog.String("metrics", sourceOff)}, err
	}
	attrs := []slog.Attr{slog.String("metrics", sourceSettings)}
	opts := &metrics.PushOptions{}
	if dest != nil {
		opts.Endpoint, opts.Headers = dest.URL, dest.Headers
		attrs = append(attrs, slog.String("metrics_endpoint", sourceSettings))
	} else {
		attrs = append(attrs, slog.String("metrics_endpoint", sourceLocal))
	}
	return opts, attrs, nil
}

// errLogsNames says why a mount with --trace-names takes no logs push from
// the Device settings.
var errLogsNames = errors.New("--trace-names is on, so logs don't follow the Device settings, which would send file names off the machine: use --logs to send them")

// mayPushLogs says whether the mount may push its log over OTLP: with
// --logs, or if the Device settings could turn the push on after the
// first Hello.
func (cfg mountConfig) mayPushLogs() bool {
	return cfg.logs || (!cfg.logsSet && !cfg.ignoreDeviceSettings && !cfg.names)
}

// deviceLogs returns the logs push to start once the mount's first Hello
// has given its Device settings, or nil for none, and for the mounted line,
// where the logs switch and endpoint came from.
//
// A push started locally, before the Hello, is left as it is, as is one
// turned off locally. The endpoint and headers come from the settings as
// one pair, and only if the machine sets neither for logs
// (telemetry.Pair). A mount with --trace-names starts no push from the
// settings, as log lines then name files, which would leave the machine
// for an endpoint it didn't choose. An error says why the settings start
// no push: --trace-names, or an endpoint or headers that aren't valid; it
// never holds a header value.
func deviceLogs(cfg mountConfig, settings *flarefsv1.DeviceSettings, getenv func(string) string) (*logpush.Options, []slog.Attr, error) {
	t := settings.GetTelemetry()
	if cfg.ignoreDeviceSettings {
		t = nil
	}
	switch {
	case cfg.logs:
		return nil, []slog.Attr{slog.String("logs", sourceLocal), slog.String("logs_endpoint", sourceLocal)}, nil
	case cfg.logsSet:
		// Turned off on the machine.
		return nil, []slog.Attr{slog.String("logs", sourceLocal)}, nil
	case !t.GetLogs():
		return nil, []slog.Attr{slog.String("logs", sourceOff)}, nil
	case cfg.names:
		return nil, []slog.Attr{slog.String("logs", sourceOff)}, errLogsNames
	}
	dest, err := telemetry.Pair(getenv, telemetry.Logs, t)
	if err != nil {
		return nil, []slog.Attr{slog.String("logs", sourceOff)}, err
	}
	attrs := []slog.Attr{slog.String("logs", sourceSettings)}
	opts := &logpush.Options{}
	if dest != nil {
		opts.Endpoint, opts.Headers = dest.URL, dest.Headers
		attrs = append(attrs, slog.String("logs_endpoint", sourceSettings))
	} else {
		attrs = append(attrs, slog.String("logs_endpoint", sourceLocal))
	}
	return opts, attrs, nil
}
