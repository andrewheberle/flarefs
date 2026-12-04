package tracing

import (
	"context"
	"testing"
	"time"

	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"
)

// spanStep starts or ends a span in a dropProcessor test.
type spanStep struct {
	// name names the span.
	name string
	// parent names the span's parent; "" makes a root span.
	parent string
	// last, for a root span, is how long it lasts.
	last time.Duration
	// end ends the span named name instead of starting it.
	end bool
}

func TestDropProcessor(t *testing.T) {
	const min = 5 * time.Millisecond
	tests := []struct {
		name    string
		steps   []spanStep
		want    []string
		dropped map[string]int64
	}{
		{
			name:  "a quick root with no children is dropped",
			steps: []spanStep{{name: "lookup", last: time.Millisecond}, {name: "lookup", end: true}},
		},
		{
			name:  "a slow root with no children is kept",
			steps: []spanStep{{name: "read", last: min}, {name: "read", end: true}},
			want:  []string{"read"},
		},
		{
			name: "a quick root with a child is kept",
			steps: []spanStep{
				{name: "open", last: time.Millisecond},
				{name: "call open", parent: "open"},
				{name: "call open", end: true},
				{name: "open", end: true},
			},
			want: []string{"call open", "open"},
		},
		{
			name: "a child outliving its root keeps it",
			steps: []spanStep{
				{name: "release", last: time.Millisecond},
				{name: "commit", parent: "release"},
				{name: "release", end: true},
				{name: "commit", end: true},
			},
			want: []string{"release", "commit"},
		},
		{
			name: "the next root kept counts those dropped",
			steps: []spanStep{
				{name: "lookup 1", last: time.Millisecond},
				{name: "lookup 1", end: true},
				{name: "lookup 2", last: time.Millisecond},
				{name: "lookup 2", end: true},
				{name: "write", last: 10 * time.Millisecond},
				{name: "write", end: true},
				{name: "flush", last: 10 * time.Millisecond},
				{name: "flush", end: true},
			},
			want:    []string{"write", "flush"},
			dropped: map[string]int64{"write": 2},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := tracetest.NewSpanRecorder()
			p := newDropProcessor(rec, min)
			tracer := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(p)).Tracer("test")
			base := time.Unix(1_000_000, 0)
			spans := map[string]trace.Span{}
			ctxs := map[string]context.Context{}
			lasts := map[string]time.Duration{}
			for _, s := range tt.steps {
				if s.end {
					spans[s.name].End(trace.WithTimestamp(base.Add(lasts[s.name])))
					continue
				}
				ctx := context.Background()
				if s.parent != "" {
					ctx = ctxs[s.parent]
				}
				lasts[s.name] = s.last
				ctxs[s.name], spans[s.name] = tracer.Start(ctx, s.name, trace.WithTimestamp(base))
			}
			ended := rec.Ended()
			var got []string
			for _, s := range ended {
				got = append(got, s.Name())
				n, has := attr(s.Attributes(), "flarefs.dropped_spans")
				if want, ok := tt.dropped[s.Name()]; ok != has || n.AsInt64() != want {
					t.Errorf("%s: flarefs.dropped_spans = %v (present %v), want %d", s.Name(), n.AsInt64(), has, want)
				}
			}
			if len(got) != len(tt.want) {
				t.Fatalf("passed on %q, want %q", got, tt.want)
			}
			for i := range got {
				if got[i] != tt.want[i] {
					t.Fatalf("passed on %q, want %q", got, tt.want)
				}
			}
			if len(p.roots) != 0 {
				t.Errorf("%d root spans still tracked after every span ended", len(p.roots))
			}
		})
	}
}
