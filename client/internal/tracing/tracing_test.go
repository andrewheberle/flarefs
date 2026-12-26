package tracing

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/sdk/resource"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"
)

// keptExporter keeps its spans through Shutdown, which an
// InMemoryExporter forgets them at.
type keptExporter struct{ *tracetest.InMemoryExporter }

func (keptExporter) Shutdown(context.Context) error { return nil }

// traced turns tracing on with opts for as long as do runs, and returns the
// spans it exported.
func traced(t *testing.T, opts Options, do func()) tracetest.SpanStubs {
	t.Helper()
	exp := keptExporter{tracetest.NewInMemoryExporter()}
	shutdown := start(exp, nil, opts)
	do()
	if err := shutdown(context.Background()); err != nil {
		t.Fatalf("shutdown: %v", err)
	}
	return exp.GetSpans()
}

// withNames sets SetNames to on for the rest of the test.
func withNames(t *testing.T, on bool) {
	t.Helper()
	was := Names()
	SetNames(on)
	t.Cleanup(func() { SetNames(was) })
}

// attr returns the value of the attribute key, and whether it's there.
func attr(attrs []attribute.KeyValue, key attribute.Key) (attribute.Value, bool) {
	for _, a := range attrs {
		if a.Key == key {
			return a.Value, true
		}
	}
	return attribute.Value{}, false
}

func byName(t *testing.T, spans tracetest.SpanStubs, name string) tracetest.SpanStub {
	t.Helper()
	for _, s := range spans {
		if s.Name == name {
			return s
		}
	}
	t.Fatalf("no span named %q in %d spans", name, len(spans))
	return tracetest.SpanStub{}
}

func TestOffDoesNothingAndAllocatesNothing(t *testing.T) {
	if Enabled() {
		t.Fatal("tracing is on before Setup")
	}
	ctx := context.Background()
	err := errors.New("boom")
	header := http.Header{}
	allocs := testing.AllocsPerRun(100, func() {
		c, span := Start(ctx, "Write")
		if c != ctx {
			t.Fatal("Start changed the context with tracing off")
		}
		SetName(span, `dir\report.docx`)
		SetTarget(span, "report.tmp")
		SetID(span, 42)
		Inject(c, header)
		Record(span, err)
		End(span, &err)
	})
	if len(header) != 0 {
		t.Errorf("Inject added %v with tracing off", header)
	}
	if allocs != 0 {
		t.Errorf("%v allocations a call with tracing off, want 0", allocs)
	}
}

func TestInject(t *testing.T) {
	state, err := trace.ParseTraceState("vendor=value")
	if err != nil {
		t.Fatal(err)
	}
	sc := trace.SpanContextConfig{
		TraceID:    trace.TraceID{0x4b, 0xf9, 0x2f, 0x35, 0x77, 0xb3, 0x4d, 0xa6, 0xa3, 0xce, 0x92, 0x9d, 0x0e, 0x0e, 0x47, 0x36},
		SpanID:     trace.SpanID{0x00, 0xf0, 0x67, 0xaa, 0x0b, 0xa9, 0x02, 0xb7},
		TraceFlags: trace.FlagsSampled,
	}
	withState := sc
	withState.TraceState = state
	const parent = "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01"
	tests := []struct {
		name                  string
		sc                    trace.SpanContextConfig
		wantParent, wantState string
	}{
		{"no span", trace.SpanContextConfig{}, "", ""},
		{"a span", sc, parent, ""},
		{"a span with trace state", withState, parent, "vendor=value"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := http.Header{}
			traced(t, Options{}, func() {
				Inject(trace.ContextWithSpanContext(t.Context(), trace.NewSpanContext(tt.sc)), h)
			})
			if got := h.Get("traceparent"); got != tt.wantParent {
				t.Errorf("traceparent = %q, want %q", got, tt.wantParent)
			}
			if got := h.Get("tracestate"); got != tt.wantState {
				t.Errorf("tracestate = %q, want %q", got, tt.wantState)
			}
		})
	}
}

// A chunk transfer can outlast tracing, as tracing a Volume's Device settings
// turned on stops before an unmount has waited for them all.
func TestInjectAddsNothingOnceTracingStops(t *testing.T) {
	var ctx context.Context
	traced(t, Options{}, func() { ctx, _ = Start(t.Context(), "chunk PUT") })
	h := http.Header{}
	Inject(ctx, h)
	if len(h) != 0 {
		t.Errorf("Inject added %v after tracing stopped", h)
	}
}

func TestQuote(t *testing.T) {
	tests := []struct {
		name  string
		in    string
		names bool
		want  string
	}{
		{name: "a name, without names", in: "Report.DOCX", want: `"*.docx"`},
		{name: "a Windows path, without names", in: `docs\Q3\Report.docx`, want: `"*.docx"`},
		{name: "a POSIX path, without names", in: "docs/notes.txt", want: `"*.txt"`},
		{name: "no extension, without names", in: `docs\Makefile`, want: `"*"`},
		{name: "a dot name, without names", in: ".profile", want: `"*"`},
		{name: "a dot in a folder only, without names", in: `v1.2\README`, want: `"*"`},
		{name: "a name, with names", in: "Report.DOCX", names: true, want: `"Report.DOCX"`},
		{name: "a path with a quote, with names", in: `docs\"x".txt`, names: true, want: `"docs\\\"x\".txt"`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			withNames(t, tt.names)
			if got := Quote(tt.in); got != tt.want {
				t.Errorf("Quote(%q) = %s, want %s", tt.in, got, tt.want)
			}
		})
	}
}

func TestSpans(t *testing.T) {
	tests := []struct {
		name      string
		names     bool
		wantName  bool
		wantTName bool
	}{
		{name: "extensions only", names: false},
		{name: "with names", names: true, wantName: true, wantTName: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			commitErr := errors.New("server unreachable")
			withNames(t, tt.names)
			spans := traced(t, Options{}, func() {
				ctx, root := Start(context.Background(), "Rename")
				SetName(root, `docs\Report.DOCX`)
				SetTarget(root, "docs/ab12.tmp")
				SetID(root, 7)
				_, child := Start(ctx, "call rename")
				err := commitErr
				End(child, &err)
				root.End()
			})
			if len(spans) != 2 {
				t.Fatalf("got %d spans, want 2", len(spans))
			}
			root, child := byName(t, spans, "Rename"), byName(t, spans, "call rename")
			if child.Parent.SpanID() != root.SpanContext.SpanID() {
				t.Error("the call isn't a child of the callback")
			}
			if child.Status.Code != codes.Error || len(child.Events) != 1 {
				t.Errorf("the call's status = %v with %d events, want an error recorded", child.Status, len(child.Events))
			}
			if root.Status.Code != codes.Unset {
				t.Errorf("the callback's status = %v, want unset", root.Status)
			}
			for key, want := range map[attribute.Key]string{"flarefs.ext": ".docx", "flarefs.target_ext": ".tmp"} {
				if v, _ := attr(root.Attributes, key); v.AsString() != want {
					t.Errorf("%s = %q, want %q", key, v.AsString(), want)
				}
			}
			if v, _ := attr(root.Attributes, "flarefs.id"); v.AsInt64() != 7 {
				t.Errorf("flarefs.id = %v, want 7", v.AsInt64())
			}
			if v, ok := attr(root.Attributes, "flarefs.name"); ok != tt.wantName || (ok && v.AsString() != `docs\Report.DOCX`) {
				t.Errorf("flarefs.name = %q (present %v), want present %v", v.AsString(), ok, tt.wantName)
			}
			if _, ok := attr(root.Attributes, "flarefs.target_name"); ok != tt.wantTName {
				t.Errorf("flarefs.target_name present %v, want %v", ok, tt.wantTName)
			}
			for _, r := range spans[0].Resource.Attributes() {
				if r.Key == "service.name" && r.Value.AsString() != "flarefs" {
					t.Errorf("service.name = %q", r.Value.AsString())
				}
			}
		})
	}
}

func TestSpansCarryTheMountsResource(t *testing.T) {
	res := resource.NewSchemaless(attribute.String("service.name", "flarefs"), attribute.String("service.instance.id", "d1/home"))
	spans := traced(t, Options{Resource: res}, func() {
		_, span := Start(context.Background(), "op")
		span.End()
	})
	if len(spans) != 1 {
		t.Fatalf("%d spans, want 1", len(spans))
	}
	if v, ok := attr(spans[0].Resource.Attributes(), "service.instance.id"); !ok || v.AsString() != "d1/home" {
		t.Errorf("service.instance.id = %v, want d1/home", v)
	}
}

func TestRecord(t *testing.T) {
	tests := []struct {
		name         string
		err          error
		wantError    bool
		wantNotFound bool
	}{
		{name: "nil"},
		{name: "end of file", err: fmt.Errorf("reading: %w", io.EOF)},
		{name: "not found", err: fmt.Errorf("looking up: %w", fs.ErrNotExist), wantNotFound: true},
		{name: "other", err: errors.New("boom"), wantError: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			spans := traced(t, Options{}, func() {
				_, span := Start(context.Background(), "Open")
				Record(span, tt.err)
				span.End()
			})
			s := byName(t, spans, "Open")
			if got := s.Status.Code == codes.Error; got != tt.wantError {
				t.Errorf("error status %v, want %v", got, tt.wantError)
			}
			if _, got := attr(s.Attributes, "flarefs.not_found"); got != tt.wantNotFound {
				t.Errorf("flarefs.not_found present %v, want %v", got, tt.wantNotFound)
			}
		})
	}
}

// extTests is the table of names and what they give, which the server's
// loggedExtension test in server/test/logged-extension.test.ts repeats.
var extTests = []struct{ path, want string }{
	{"report.docx", ".docx"},
	{"Report.DOCX", ".docx"},
	{`dir.d\report`, ""},
	{"dir.d/report", ""},
	{"a/b/archive.tar.gz", ".gz"},
	{"~$Report.docx", ".docx"},
	{"Report.docx~RF1a2b3c.TMP", ".tmp"},
	{"Dr. Smith payroll", ""},
	{"Makefile (pc.corp.example's conflicted copy 2026-12-03 090507)", ""},
	// A short part of a name can't be told from an extension.
	{"payroll.smith", ".smith"},
	{"payroll.abcdefghij", ".abcdefghij"},
	{"payroll.abcdefghijk", ""},
	{"trailing.", ""},
	{".profile", ""},
	{"", ""},
	{"payroll.müller", ""},
	{"Отчёт.Иванов", ""},
	// The Kelvin sign lower-cases to an ASCII k.
	{"photo.\u212Adc", ""},
	{"app.vbox-extpac\u212A", ""},
	{"x.appinstaller", ".appinstaller"},
	{"x.application", ".application"},
	{"x.atomdeleted", ".atomdeleted"},
	{"x.c++", ".c++"},
	{"x.code-workspace", ".code-workspace"},
	{"x.disposition-notification", ".disposition-notification"},
	{"x.fe_launch", ".fe_launch"},
	{"x.flatpakrepo", ".flatpakrepo"},
	{"x.H++", ".h++"},
	{"x.json-patch", ".json-patch"},
	{"x.mp+", ".mp+"},
	{"x.n-gage", ".n-gage"},
	{"x.raw-disk-image", ".raw-disk-image"},
	{"x.sfd-hdstx", ".sfd-hdstx"},
	{"x.vbox-extpack", ".vbox-extpack"},
	{"x.WebManifest", ".webmanifest"},
	{"x.x_b", ".x_b"},
	{"x.x_t", ".x_t"},
	{"app.sqlite-wal", ".sqlite-wal"},
	{"app.db-SHM", ".db-shm"},
	{"app.db-journal", ".db-journal"},
	{"Report.docx~", ".docx~"},
	{".~lock.Report.docx#", ".docx#"},
	{"payroll.smith-wal", ".smith-wal"},
	// A suffix after an ending that fails the first rule.
	{"payroll.abcdefghijk-wal", ""},
	{"Dr. Smith payroll~", ""},
	{"x.-journal", ""},
	{"x.~", ""},
	{"x.webmanifest~", ""},
	// Two suffixes together.
	{"app.db-wal~", ""},
	{"Report.docx~#", ""},
	{"app.db-wal-shm", ""},
	{"Report.docx~~", ""},
}

func TestExt(t *testing.T) {
	tests := extTests
	for _, tt := range tests {
		t.Run(tt.path, func(t *testing.T) {
			if got := ext(tt.path); got != tt.want {
				t.Errorf("ext(%q) = %q, want %q", tt.path, got, tt.want)
			}
		})
	}
}

func TestLogHandler(t *testing.T) {
	sc := trace.NewSpanContext(trace.SpanContextConfig{
		TraceID: trace.TraceID{1, 2, 3},
		SpanID:  trace.SpanID{4, 5, 6},
	})
	tests := []struct {
		name string
		ctx  context.Context
		want []string
		not  []string
	}{
		{
			name: "in a span",
			ctx:  trace.ContextWithSpanContext(context.Background(), sc),
			want: []string{"trace_id=" + sc.TraceID().String(), "span_id=" + sc.SpanID().String(), "conn=1"},
		},
		{
			name: "outside a span",
			ctx:  context.Background(),
			want: []string{"conn=1"},
			not:  []string{"trace_id", "span_id"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var buf bytes.Buffer
			logger := slog.New(LogHandler(slog.NewTextHandler(&buf, nil))).With(slog.Int("conn", 1))
			logger.InfoContext(tt.ctx, "hello")
			for _, w := range tt.want {
				if !strings.Contains(buf.String(), w) {
					t.Errorf("log line %q lacks %q", buf.String(), w)
				}
			}
			for _, n := range tt.not {
				if strings.Contains(buf.String(), n) {
					t.Errorf("log line %q has %q", buf.String(), n)
				}
			}
		})
	}
}

func TestTraceFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "trace.json")
	for _, name := range []string{"first", "second"} {
		shutdown, err := Setup(context.Background(), Options{File: path})
		if err != nil {
			t.Fatalf("Setup: %v", err)
		}
		_, span := Start(context.Background(), name)
		span.End()
		if err := shutdown(context.Background()); err != nil {
			t.Fatalf("shutdown: %v", err)
		}
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(b)), "\n")
	if len(lines) != 2 || !strings.Contains(lines[0], `"Name":"first"`) || !strings.Contains(lines[1], `"Name":"second"`) {
		t.Errorf("the trace file holds %q, want one line for each mount, appended", b)
	}
	if Enabled() {
		t.Error("tracing is still on after shutdown")
	}
}

func TestTraceFileUnopenable(t *testing.T) {
	_, err := Setup(context.Background(), Options{File: filepath.Join(t.TempDir(), "missing", "trace.json")})
	if err == nil || !strings.Contains(err.Error(), "opening the trace file") {
		t.Fatalf("err = %v, want one opening the trace file", err)
	}
	if Enabled() {
		t.Error("tracing is on after a failed Setup")
	}
}
