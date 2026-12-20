package logpush

import (
	"bytes"
	"context"
	"encoding/hex"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/andrewheberle/flarefs/client/internal/logattr"
	"github.com/andrewheberle/flarefs/client/internal/otlptest"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
)

// logsEnv clears the OTEL_* variables a logs push reads, sends it to r, and
// keeps timed exports from running, so records go only at shutdown.
func logsEnv(t *testing.T, r *otlptest.Receiver) {
	t.Helper()
	for _, v := range []string{
		"OTEL_EXPORTER_OTLP_ENDPOINT", "OTEL_EXPORTER_OTLP_HEADERS",
		"OTEL_EXPORTER_OTLP_LOGS_HEADERS", "OTEL_RESOURCE_ATTRIBUTES", "OTEL_SERVICE_NAME",
	} {
		t.Setenv(v, "")
	}
	t.Setenv("OTEL_EXPORTER_OTLP_LOGS_ENDPOINT", r.LogsURL())
	t.Setenv("OTEL_BLRP_SCHEDULE_DELAY", "3600000")
}

// start pushes to the receiver logsEnv set, through a Handler at level, and
// returns the Handler and a function that stops the push.
func start(t *testing.T, level slog.Level, opts Options) (*Handler, func()) {
	t.Helper()
	h, shutdown, err := Push(t.Context(), opts)
	if err != nil {
		t.Fatal(err)
	}
	p := NewHandler(level)
	if !p.Start(h) {
		t.Fatal("Start = false on a new Handler")
	}
	return p, func() {
		if err := shutdown(context.WithoutCancel(t.Context())); err != nil {
			t.Fatal(err)
		}
	}
}

func TestPushLevels(t *testing.T) {
	tests := []struct {
		name  string
		level slog.Level
		want  []string
	}{
		{name: "debug", level: slog.LevelDebug, want: []string{"debug", "info", "warn", "error"}},
		{name: "info", level: slog.LevelInfo, want: []string{"info", "warn", "error"}},
		{name: "warn", level: slog.LevelWarn, want: []string{"warn", "error"}},
		{name: "error", level: slog.LevelError, want: []string{"error"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := otlptest.New(t)
			logsEnv(t, r)
			p, stop := start(t, tt.level, Options{})
			logger := slog.New(p)
			logger.Debug("debug")
			logger.Info("info")
			logger.Warn("warn")
			logger.Error("error")
			stop()
			if got := r.Messages(); !slices.Equal(got, tt.want) {
				t.Errorf("sent %q, want %q", got, tt.want)
			}
		})
	}
}

func TestPushSendsTraceAndSpanIDs(t *testing.T) {
	r := otlptest.New(t)
	logsEnv(t, r)
	p, stop := start(t, slog.LevelInfo, Options{})
	provider := sdktrace.NewTracerProvider()
	t.Cleanup(func() { _ = provider.Shutdown(context.Background()) })
	ctx, span := provider.Tracer("test").Start(t.Context(), "op")
	slog.New(p).InfoContext(ctx, "in a span", slog.String("k", "v"))
	span.End()
	stop()

	records := r.LogRecords()
	if len(records) != 1 {
		t.Fatalf("got %d records, want 1", len(records))
	}
	rec := records[0]
	sc := span.SpanContext()
	if got := hex.EncodeToString(rec.GetTraceId()); got != sc.TraceID().String() {
		t.Errorf("trace ID = %s, want %s", got, sc.TraceID())
	}
	if got := hex.EncodeToString(rec.GetSpanId()); got != sc.SpanID().String() {
		t.Errorf("span ID = %s, want %s", got, sc.SpanID())
	}
	attrs := otlptest.Attributes(rec.GetAttributes())
	if _, ok := attrs["trace_id"]; ok {
		t.Errorf("the trace ID is an attribute too: %v", attrs)
	}
	if _, ok := attrs["span_id"]; ok {
		t.Errorf("the span ID is an attribute too: %v", attrs)
	}
	if attrs["k"] != "v" {
		t.Errorf("attributes = %v, want k=v", attrs)
	}
}

func TestPushFlushesOnShutdown(t *testing.T) {
	r := otlptest.New(t)
	logsEnv(t, r)
	p, stop := start(t, slog.LevelInfo, Options{})
	slog.New(p).Info("last words")
	if n := len(r.LogRequests()); n != 0 {
		t.Fatalf("%d exports before shutdown, want none", n)
	}
	stop()
	if got := r.Messages(); !slices.Equal(got, []string{"last words"}) {
		t.Errorf("sent %q at shutdown, want the record", got)
	}
}

func TestPushResource(t *testing.T) {
	r := otlptest.New(t)
	logsEnv(t, r)
	res := resource.NewSchemaless(attribute.String("service.name", "flarefs"), attribute.String("service.instance.id", "d1/home"))
	p, stop := start(t, slog.LevelInfo, Options{Resource: res})
	slog.New(p).Info("hello")
	stop()
	got := r.LogResource()
	if got["service.name"] != "flarefs" || got["service.instance.id"] != "d1/home" {
		t.Errorf("resource = %v, want the one given", got)
	}
}

func TestPushEndpointAndHeaders(t *testing.T) {
	local := otlptest.New(t)
	logsEnv(t, local)
	remote := otlptest.New(t)
	p, stop := start(t, slog.LevelInfo, Options{Endpoint: remote.LogsURL(), Headers: map[string]string{"Authorization": "Bearer x"}})
	slog.New(p).Info("hello")
	stop()
	if n := len(local.LogRequests()); n != 0 {
		t.Errorf("the variables' endpoint got %d exports, want none", n)
	}
	h := remote.LogHeaders()
	if len(h) != 1 || h[0].Get("Authorization") != "Bearer x" {
		t.Errorf("the given endpoint got headers %v, want the given Authorization", h)
	}
}

// TestPushErrorsGoToTheLocalLogOnly has the receiver refuse an export, and
// checks the failure reaches the local log, and never the push.
func TestPushErrorsGoToTheLocalLogOnly(t *testing.T) {
	r := otlptest.New(t)
	logsEnv(t, r)
	t.Setenv("OTEL_BLRP_SCHEDULE_DELAY", "20")
	r.FailLogs(1)
	var buf syncBuffer
	local := slog.NewTextHandler(&buf, nil)
	p, stop := start(t, slog.LevelInfo, Options{Logger: slog.New(local)})
	logger := slog.New(Tee(local, p))
	logger.Info("refused")
	deadline := time.Now().Add(10 * time.Second)
	for r.LogsFailed() == 0 || !strings.Contains(buf.String(), "exporting telemetry") {
		if time.Now().After(deadline) {
			t.Fatalf("no refused export in the local log:\n%s", buf.String())
		}
		time.Sleep(5 * time.Millisecond)
	}
	logger.Info("sent")
	stop()
	got := r.Messages()
	if !slices.Equal(got, []string{"sent"}) {
		t.Errorf("sent %q, want only the record after the refused export", got)
	}
}

// TestPushRedact checks a push with Redact sends logattr.Redacted for a
// value marked logattr.Local, as for a push the Device settings started,
// and one without it sends the value.
func TestPushRedact(t *testing.T) {
	for _, redact := range []bool{true, false} {
		t.Run(map[bool]string{true: "redacted", false: "as it is"}[redact], func(t *testing.T) {
			r := otlptest.New(t)
			logsEnv(t, r)
			p, stop := start(t, slog.LevelInfo, Options{Redact: redact})
			slog.New(p).With(logattr.Local("cache_dir", "/home/alice/.cache")).Info("mounted", logattr.Local("mountpoint", "/home/alice/FlareFS"), slog.String("volume", "home"))
			stop()
			records := r.LogRecords()
			if len(records) != 1 {
				t.Fatalf("%d records, want 1", len(records))
			}
			got := otlptest.Attributes(records[0].GetAttributes())
			want := map[string]string{"cache_dir": "/home/alice/.cache", "mountpoint": "/home/alice/FlareFS", "volume": "home"}
			if redact {
				want["cache_dir"], want["mountpoint"] = logattr.Redacted, logattr.Redacted
			}
			for k, v := range want {
				if got[k] != v {
					t.Errorf("%s = %q, want %q", k, got[k], v)
				}
			}
		})
	}
}

func TestHandlerBeforeStart(t *testing.T) {
	r := otlptest.New(t)
	logsEnv(t, r)
	h, shutdown, err := Push(t.Context(), Options{})
	if err != nil {
		t.Fatal(err)
	}
	p := NewHandler(slog.LevelInfo)
	if p.Enabled(t.Context(), slog.LevelError) {
		t.Error("enabled before Start")
	}
	// Loggers made before the push starts keep their attributes and groups
	// once it has.
	logger := slog.New(p).With(slog.String("component", "volume")).WithGroup("g").With(slog.Int("n", 1))
	logger.Info("dropped")
	if !p.Start(h) {
		t.Fatal("Start = false on a new Handler")
	}
	if p.Start(h) {
		t.Error("Start = true a second time")
	}
	logger.Info("kept", slog.String("k", "v"))
	if err := shutdown(t.Context()); err != nil {
		t.Fatal(err)
	}
	records := r.LogRecords()
	if len(records) != 1 || records[0].GetBody().GetStringValue() != "kept" {
		t.Fatalf("sent %q, want only the record after Start", r.Messages())
	}
	attrs := records[0].GetAttributes()
	var keys []string
	for _, kv := range attrs {
		keys = append(keys, kv.GetKey())
	}
	if !slices.Contains(keys, "component") || !slices.Contains(keys, "g") {
		t.Errorf("attributes %v, want component and the group g", keys)
	}
}

// TestTeeLeavesTheLocalLogUnchanged writes the same records to a local
// handler alone and through Tee, before and after the push starts, and
// wants the same bytes.
func TestTeeLeavesTheLocalLogUnchanged(t *testing.T) {
	r := otlptest.New(t)
	logsEnv(t, r)
	noTime := &slog.HandlerOptions{Level: slog.LevelInfo, ReplaceAttr: func(groups []string, a slog.Attr) slog.Attr {
		if len(groups) == 0 && a.Key == slog.TimeKey {
			return slog.Attr{}
		}
		return a
	}}
	write := func(logger *slog.Logger) {
		logger.Debug("below the level")
		logger.Info("plain", slog.String("k", "v"), slog.Duration("d", time.Second))
		logger.With(slog.String("component", "volume")).WithGroup("g").Warn("grouped", slog.Int("n", 2))
		logger.Error("failed", slog.Any("err", context.Canceled))
	}
	tests := []struct {
		name    string
		started bool
	}{
		{name: "before the push starts"},
		{name: "once it has", started: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var alone, teed bytes.Buffer
			write(slog.New(slog.NewTextHandler(&alone, noTime)))
			p := NewHandler(slog.LevelInfo)
			if tt.started {
				h, shutdown, err := Push(t.Context(), Options{})
				if err != nil {
					t.Fatal(err)
				}
				defer func() { _ = shutdown(context.WithoutCancel(t.Context())) }()
				p.Start(h)
			}
			write(slog.New(Tee(slog.NewTextHandler(&teed, noTime), p)))
			if alone.String() != teed.String() {
				t.Errorf("the local log changed:\nalone:\n%s\nteed:\n%s", alone.String(), teed.String())
			}
		})
	}
}

// syncBuffer is a [bytes.Buffer] the exporter's goroutine and the test's
// can share.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}
