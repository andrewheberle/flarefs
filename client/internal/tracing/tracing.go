// Package tracing is the client's opt-in OpenTelemetry tracing (#134). Each
// file system callback is a root span, and the work that costs time, such as
// server calls, chunk transfers and chunking, is a child span of it.
//
// With tracing off, Start returns the context it's given and a span that
// records nothing, and the helpers here do nothing, without allocating.
package tracing

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/andrewheberle/flarefs/client/internal/telemetry"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	"go.opentelemetry.io/otel/exporters/stdout/stdouttrace"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/trace"
)

// instrumentation names the tracer.
const instrumentation = "github.com/andrewheberle/flarefs/client"

// DefaultMinDuration is how long a root span with no child spans must last
// to be kept.
const DefaultMinDuration = 5 * time.Millisecond

// Options configures tracing.
type Options struct {
	// File, if set, has spans written to it as JSON, one per line, instead
	// of exported over OTLP; "-" is Stdout. Without it, spans go over
	// OTLP/HTTP, configured by the standard OTEL_EXPORTER_OTLP_* variables.
	File string
	// Stdout is where File "-" writes.
	Stdout io.Writer
	// Endpoint, if set, is the URL spans go to over OTLP/HTTP, with Headers,
	// in place of the endpoint and headers the OTEL_EXPORTER_OTLP_*
	// variables give, as from a Volume's Device settings (ADR 0029). It's
	// ignored with File.
	Endpoint string
	// Headers go only to Endpoint, and are never logged.
	Headers map[string]string
	// HTTPClient, if set, sends spans to Endpoint, in place of the client
	// the OTEL_EXPORTER_OTLP_* variables configure.
	HTTPClient *http.Client
	// MinDuration is how long a root span that started no child span must
	// last to be kept; zero keeps every span.
	MinDuration time.Duration
	// Logger is told of failures to export.
	Logger *slog.Logger
	// Resource describes the mount, as its metrics' does; nil is
	// service.name flarefs alone.
	Resource *resource.Resource
}

// state is tracing's state while it's on.
type state struct {
	tracer trace.Tracer
}

// current is nil while tracing is off.
var current atomic.Pointer[state]

// names is whether spans, logs and error text may carry file names. It's
// set apart from tracing, since logs and errors exist without it.
var names atomic.Bool

// SetNames says whether file names may appear in spans, logs and error
// text. Without it, which is the default, they carry only extensions,
// since traces and logs leave the machine or outlive a person's access
// (ADR 0024).
func SetNames(on bool) { names.Store(on) }

// Names says whether file names may appear in spans, logs and error text.
func Names() bool { return names.Load() }

// noSpan records nothing.
var noSpan = trace.SpanFromContext(context.Background())

// Setup turns tracing on, and returns a function that flushes the spans
// not yet exported and turns it off.
func Setup(ctx context.Context, opts Options) (shutdown func(context.Context) error, err error) {
	exporter, closeFile, err := newExporter(ctx, opts)
	if err != nil {
		return nil, err
	}
	return start(exporter, closeFile, opts), nil
}

// start turns tracing on with exporter, and returns a function that turns
// it off and calls closeFile, if it isn't nil.
func start(exporter sdktrace.SpanExporter, closeFile func() error, opts Options) func(context.Context) error {
	if opts.Logger != nil {
		telemetry.LogErrors(opts.Logger)
	}
	res := opts.Resource
	if res == nil {
		res = resource.NewSchemaless(attribute.String("service.name", "flarefs"))
	}
	provider := sdktrace.NewTracerProvider(
		sdktrace.WithResource(res),
		sdktrace.WithSpanProcessor(newDropProcessor(sdktrace.NewBatchSpanProcessor(exporter), opts.MinDuration)),
	)
	current.Store(&state{tracer: provider.Tracer(instrumentation)})
	return func(ctx context.Context) error {
		current.Store(nil)
		err := provider.Shutdown(ctx)
		if closeFile != nil {
			err = errors.Join(err, closeFile())
		}
		if err != nil {
			return fmt.Errorf("stopping tracing: %w", err)
		}
		return nil
	}
}

// newExporter returns the exporter opts asks for, and a function that
// closes the file it writes to, if any.
func newExporter(ctx context.Context, opts Options) (sdktrace.SpanExporter, func() error, error) {
	switch opts.File {
	case "":
		var options []otlptracehttp.Option
		if opts.Endpoint != "" {
			options = append(options, otlptracehttp.WithEndpointURL(opts.Endpoint), otlptracehttp.WithHeaders(opts.Headers))
			if opts.HTTPClient != nil {
				options = append(options, otlptracehttp.WithHTTPClient(opts.HTTPClient))
			}
		}
		e, err := otlptracehttp.New(ctx, options...)
		if err != nil {
			return nil, nil, fmt.Errorf("creating the OTLP trace exporter: %w", err)
		}
		return e, nil, nil
	case "-":
		e, err := stdouttrace.New(stdouttrace.WithWriter(opts.Stdout))
		if err != nil {
			return nil, nil, fmt.Errorf("creating the trace exporter: %w", err)
		}
		return e, nil, nil
	}
	f, err := os.OpenFile(opts.File, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return nil, nil, fmt.Errorf("opening the trace file: %w", err)
	}
	e, err := stdouttrace.New(stdouttrace.WithWriter(f))
	if err != nil {
		_ = f.Close()
		return nil, nil, fmt.Errorf("creating the trace exporter: %w", err)
	}
	return e, f.Close, nil
}

// Enabled says whether tracing is on.
func Enabled() bool { return current.Load() != nil }

// Start starts a span named name, a child of any span in ctx. With tracing
// off it returns ctx and a span that records nothing.
func Start(ctx context.Context, name string) (context.Context, trace.Span) {
	s := current.Load()
	if s == nil {
		return ctx, noSpan
	}
	return s.tracer.Start(ctx, name)
}

// Inject adds the trace context of ctx's span to a request's headers, as W3C
// Trace Context: traceparent, and tracestate if it's set. Without a span in
// ctx it adds nothing, and nor does it with tracing off, even if ctx has a
// span from before it stopped.
func Inject(ctx context.Context, h http.Header) {
	if !Enabled() {
		return
	}
	propagation.TraceContext{}.Inject(ctx, propagation.HeaderCarrier(h))
}

// End ends span, recording *err as Record does. Defer it with a pointer to
// the function's named error.
func End(span trace.Span, err *error) {
	if err != nil {
		Record(span, *err)
	}
	span.End()
}

// Record records err on span if it isn't nil. "Not found" and the end of a
// file aren't recorded as errors: lookups and reads meet them as a matter
// of course.
func Record(span trace.Span, err error) {
	if err == nil || !span.IsRecording() {
		return
	}
	switch {
	case errors.Is(err, io.EOF):
	case errors.Is(err, fs.ErrNotExist):
		span.SetAttributes(attribute.Bool("flarefs.not_found", true))
	default:
		span.RecordError(err)
		span.SetStatus(codes.Error, err.Error())
	}
}

// SetName describes the file or folder a span is about: its extension,
// and its name only if SetNames allowed names. name may be a path, with /
// or \ between its names.
func SetName(span trace.Span, name string) {
	setName(span, "flarefs.name", "flarefs.ext", name)
}

// SetTarget describes where a rename moves a file or folder, as SetName
// does.
func SetTarget(span trace.Span, name string) {
	setName(span, "flarefs.target_name", "flarefs.target_ext", name)
}

func setName(span trace.Span, nameKey, extKey, name string) {
	if !span.IsRecording() {
		return
	}
	span.SetAttributes(attribute.String(extKey, ext(name)))
	if names.Load() {
		span.SetAttributes(attribute.String(nameKey, name))
	}
}

// Quote formats a file's name or path for error text: quoted, as %q
// would, if SetNames allowed names, and otherwise only its extension, as
// "*.docx", or "*" for a name without one. Only what ext accepts as an
// extension counts, so "Dr. Smith payroll" is "*". name may be a path,
// with / or \ between its names.
func Quote(name string) string {
	if names.Load() {
		return strconv.Quote(name)
	}
	return strconv.Quote("*" + ext(name))
}

// LogName is a log attribute for a file's name or path, under key: the
// name if SetNames allowed names, and otherwise only its extension, as
// "*.docx", or "*" for a name without one, as Quote writes them but
// without the quotes. Only what ext accepts as an extension counts. name
// may be a path, with / or \ between its names. The value is worked out
// only when the line is written, so a line below the logger's level costs
// nothing. Log attributes that are names or paths go through LogName or
// LogPath, which a test of this module checks.
func LogName(key, name string) slog.Attr {
	return slog.Any(key, logName(name))
}

// LogPath is LogName for a path given as its names, from the root.
func LogPath(key string, path []string) slog.Attr {
	return slog.Any(key, logName(strings.Join(path, "/")))
}

// logName is a name or path for a log line, as LogName describes.
type logName string

// LogValue implements [slog.LogValuer].
func (n logName) LogValue() slog.Value {
	if names.Load() {
		return slog.StringValue(string(n))
	}
	return slog.StringValue("*" + ext(string(n)))
}

// ext returns the extension of the last name in path, in lower case, with
// its dot, or "" if it has none. Only an ending that's clearly an extension
// counts, so that the rest of an ordinary name, as in "Dr. Smith payroll",
// stays out of spans, logs and error text. What follows the last dot, where
// that isn't the name's first character, as in ".profile", is an extension
// if it's all ASCII and, ignoring case:
//
//  1. 1 to 10 letters and digits, as "docx" or "gz"
//  2. in namedExtensions, as "webmanifest" or "c++"
//  3. one that passes 1, then "-wal", "-shm" or "-journal", SQLite's
//     working files, as "sqlite-wal"
//  4. one that passes 1, then a single "~" or "#", editors' backups and
//     LibreOffice's lock file, as "docx~"
//
// A short part of a name, as in "payroll.smith", still passes. The server's
// loggedExtension, in server/src/volume/logged-name.ts, keeps the same rule, so
// change both together.
func ext(path string) string {
	name := path[strings.LastIndexAny(path, `/\`)+1:]
	i := strings.LastIndexByte(name, '.')
	if i <= 0 {
		return "" // none, or a name such as .profile
	}
	ending := name[i+1:]
	// Checked before lower-casing, which would turn the Kelvin sign into
	// an ASCII k.
	for j := 0; j < len(ending); j++ {
		if ending[j] >= utf8.RuneSelf {
			return ""
		}
	}
	ending = strings.ToLower(ending)
	if !isExtension(ending) {
		return ""
	}
	return "." + ending
}

// namedExtensions are real extensions, in lower case and without their
// dot, that the first of ext's rules hides: those in mime-db 1.54.0 and
// shared-mime-info 2.4, and VS Code's code-workspace. The server's
// NAMED_EXTENSIONS, in server/src/volume/logged-name.ts, is the same list, so
// change both together.
var namedExtensions = map[string]bool{
	"appinstaller":             true,
	"application":              true,
	"atomdeleted":              true,
	"c++":                      true,
	"code-workspace":           true,
	"disposition-notification": true,
	"fe_launch":                true,
	"flatpakrepo":              true,
	"h++":                      true,
	"json-patch":               true,
	"mp+":                      true,
	"n-gage":                   true,
	"raw-disk-image":           true,
	"sfd-hdstx":                true,
	"vbox-extpack":             true,
	"webmanifest":              true,
	"x_b":                      true,
	"x_t":                      true,
}

// extensionSuffixes may follow an extension that passes ext's first rule:
// SQLite's working files, editors' backups and LibreOffice's lock file.
// The server's EXTENSION_SUFFIXES is the same list.
var extensionSuffixes = []string{"-wal", "-shm", "-journal", "~", "#"}

// isExtension says whether ending, in ASCII lower case and without its dot,
// is an extension by ext's rules.
func isExtension(ending string) bool {
	if plainExtension(ending) || namedExtensions[ending] {
		return true
	}
	for _, suffix := range extensionSuffixes {
		if rest, ok := strings.CutSuffix(ending, suffix); ok && plainExtension(rest) {
			return true
		}
	}
	return false
}

// plainExtension says whether ending is 1 to 10 ASCII lower-case letters
// and digits.
func plainExtension(ending string) bool {
	if len(ending) == 0 || len(ending) > 10 {
		return false
	}
	for j := 0; j < len(ending); j++ {
		if c := ending[j]; (c < 'a' || c > 'z') && (c < '0' || c > '9') {
			return false
		}
	}
	return true
}

// SetID records the ID of the file or folder a span is about.
func SetID(span trace.Span, id uint64) {
	if span.IsRecording() {
		span.SetAttributes(attribute.Int64("flarefs.id", int64(id)))
	}
}

// LogHandler returns h, with a record made in a context that has a span
// given that span's trace_id and span_id, so a log line leads to its trace.
func LogHandler(h slog.Handler) slog.Handler { return logHandler{h} }

type logHandler struct{ slog.Handler }

func (l logHandler) Handle(ctx context.Context, r slog.Record) error {
	if sc := trace.SpanContextFromContext(ctx); sc.IsValid() {
		r.AddAttrs(slog.String("trace_id", sc.TraceID().String()), slog.String("span_id", sc.SpanID().String()))
	}
	return l.Handler.Handle(ctx, r)
}

func (l logHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return logHandler{l.Handler.WithAttrs(attrs)}
}

func (l logHandler) WithGroup(name string) slog.Handler {
	return logHandler{l.Handler.WithGroup(name)}
}
