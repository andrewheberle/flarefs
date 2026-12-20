// Package logpush pushes the client's log over OTLP/HTTP (#233), as a
// second output beside the local log, which stays the complete record.
//
// A push can start after the logger it feeds is made, as when a Volume's
// Device settings turn it on at the mount's first Hello (ADR 0029). So the
// logger's OTLP side is a [Handler] that drops every record until [Handler.Start]
// gives it the push's handler.
package logpush

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"sync"
	"sync/atomic"

	"github.com/andrewheberle/flarefs/client/internal/logattr"
	"github.com/andrewheberle/flarefs/client/internal/telemetry"
	"go.opentelemetry.io/contrib/bridges/otelslog"
	"go.opentelemetry.io/otel/exporters/otlp/otlplog/otlploghttp"
	sdklog "go.opentelemetry.io/otel/sdk/log"
	"go.opentelemetry.io/otel/sdk/resource"
)

// instrumentation names the logger records are sent under.
const instrumentation = "github.com/andrewheberle/flarefs/client"

// Options configures [Push].
type Options struct {
	// Endpoint, if set, is the URL logs go to over OTLP/HTTP, with Headers,
	// in place of the endpoint and headers the OTEL_EXPORTER_OTLP_*
	// variables give, as from a Volume's Device settings (ADR 0029).
	Endpoint string
	// Headers go only to Endpoint, and are never logged.
	Headers map[string]string
	// HTTPClient, if set, sends logs to Endpoint, in place of the client
	// the OTEL_EXPORTER_OTLP_* variables configure.
	HTTPClient *http.Client
	// Resource describes the mount, as its traces' and metrics' do; nil is
	// the SDK's default.
	Resource *resource.Resource
	// Logger, if set, is told of failures to export. It must write to the
	// local log only, never to the push, which couldn't send a failure to
	// send.
	Logger *slog.Logger
	// Redact replaces every value marked with [logattr.Local], such as a
	// local path, with [logattr.Redacted], for a push the Device settings
	// started rather than the machine.
	Redact bool
}

// Push starts pushing log records over OTLP/HTTP, configured by the
// OTEL_EXPORTER_OTLP_* variables, and returns the handler that takes them,
// and a function that sends those not yet sent and stops. Records are
// batched and sent each second, and dropped once 2,048 wait, the SDK's
// defaults, which the OTEL_BLRP_* variables change. The handler takes
// every level: [Handler] filters them. A record made in a context with a
// span carries its trace and span IDs in its own fields.
func Push(ctx context.Context, opts Options) (h slog.Handler, shutdown func(context.Context) error, err error) {
	var options []otlploghttp.Option
	if opts.Endpoint != "" {
		options = append(options, otlploghttp.WithEndpointURL(opts.Endpoint), otlploghttp.WithHeaders(opts.Headers))
		if opts.HTTPClient != nil {
			options = append(options, otlploghttp.WithHTTPClient(opts.HTTPClient))
		}
	}
	exporter, err := otlploghttp.New(ctx, options...)
	if err != nil {
		return nil, nil, fmt.Errorf("creating the OTLP log exporter: %w", err)
	}
	if opts.Logger != nil {
		telemetry.LogErrors(opts.Logger)
	}
	providerOpts := []sdklog.LoggerProviderOption{sdklog.WithProcessor(sdklog.NewBatchProcessor(exporter))}
	if opts.Resource != nil {
		providerOpts = append(providerOpts, sdklog.WithResource(opts.Resource))
	}
	provider := sdklog.NewLoggerProvider(providerOpts...)
	var handler slog.Handler = otelslog.NewHandler(instrumentation, otelslog.WithLoggerProvider(provider))
	if opts.Redact {
		handler = logattr.Redacting(handler)
	}
	return handler, func(ctx context.Context) error {
		// The batch processor sends what it holds as it stops.
		if err := provider.Shutdown(ctx); err != nil {
			return fmt.Errorf("stopping the logs push: %w", err)
		}
		return nil
	}, nil
}

// Tee returns a handler that writes each record to local, unchanged, and
// to push once it has started.
func Tee(local slog.Handler, push *Handler) slog.Handler {
	return slog.NewMultiHandler(local, push)
}

// Handler is the OTLP side of a logger whose push can start after it's
// made. Until [Handler.Start], it's disabled, and records are dropped.
// Records below its level are dropped too, as the local log drops them.
type Handler struct {
	level slog.Leveler
	root  *atomic.Pointer[slog.Handler]
	// ops are the WithAttrs and WithGroup calls made on the logger, in
	// order, to make of the push's handler once it starts.
	ops []func(slog.Handler) slog.Handler

	// built is root's handler with ops applied, made once root is set.
	once  *sync.Once
	built *slog.Handler
}

// NewHandler returns a Handler that hasn't started, which takes records at
// level and above once it has.
func NewHandler(level slog.Leveler) *Handler {
	return &Handler{level: level, root: new(atomic.Pointer[slog.Handler]), once: new(sync.Once), built: new(slog.Handler)}
}

// Start sends records from now on to h, the handler [Push] returned, and
// returns false, doing nothing, if the Handler has already started.
func (p *Handler) Start(h slog.Handler) bool {
	return p.root.CompareAndSwap(nil, &h)
}

// handler returns the push's handler with the logger's attributes and
// groups, or nil before Start.
func (p *Handler) handler() slog.Handler {
	root := p.root.Load()
	if root == nil {
		return nil
	}
	p.once.Do(func() {
		h := *root
		for _, op := range p.ops {
			h = op(h)
		}
		*p.built = h
	})
	return *p.built
}

// Enabled implements [slog.Handler].
func (p *Handler) Enabled(_ context.Context, l slog.Level) bool {
	return p.root.Load() != nil && l >= p.level.Level()
}

// Handle implements [slog.Handler].
func (p *Handler) Handle(ctx context.Context, r slog.Record) error {
	h := p.handler()
	if h == nil || r.Level < p.level.Level() {
		return nil
	}
	return h.Handle(ctx, r)
}

// WithAttrs implements [slog.Handler].
func (p *Handler) WithAttrs(attrs []slog.Attr) slog.Handler {
	if len(attrs) == 0 {
		return p
	}
	return p.with(func(h slog.Handler) slog.Handler { return h.WithAttrs(attrs) })
}

// WithGroup implements [slog.Handler].
func (p *Handler) WithGroup(name string) slog.Handler {
	if name == "" {
		return p
	}
	return p.with(func(h slog.Handler) slog.Handler { return h.WithGroup(name) })
}

func (p *Handler) with(op func(slog.Handler) slog.Handler) *Handler {
	ops := make([]func(slog.Handler) slog.Handler, len(p.ops), len(p.ops)+1)
	copy(ops, p.ops)
	return &Handler{level: p.level, root: p.root, ops: append(ops, op), once: new(sync.Once), built: new(slog.Handler)}
}
