package metrics

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	"github.com/andrewheberle/flarefs/client/internal/otlptest"
	"github.com/andrewheberle/flarefs/client/internal/telemetry"
	"go.opentelemetry.io/otel/trace"
)

// noTimedExports keeps the push from sending before it's stopped, so the
// only export a test sees is the last, on shutdown.
func noTimedExports(t *testing.T) {
	t.Setenv("OTEL_METRIC_EXPORT_INTERVAL", "3600000")
}

// push pushes m to r until the test calls the returned function.
func push(t *testing.T, m *Metrics, r *otlptest.Receiver, opts PushOptions) func() {
	t.Helper()
	opts.Endpoint = r.URL()
	shutdown, err := m.Push(t.Context(), opts)
	if err != nil {
		t.Fatal(err)
	}
	return func() {
		t.Helper()
		if err := shutdown(context.WithoutCancel(t.Context())); err != nil {
			t.Fatal(err)
		}
	}
}

func TestPushSendsWhatTheEndpointServes(t *testing.T) {
	noTimedExports(t)
	r := otlptest.New(t)
	m := New()
	m.Mount("home")
	m.ObserveOp(t.Context(), "GetSecurityByName", time.Millisecond, nil)
	stop := push(t, m, r, PushOptions{Headers: map[string]string{"X-Key": "k"}})
	if n := len(r.Requests()); n != 0 {
		t.Fatalf("%d exports before the push stopped, want none", n)
	}
	stop()
	// One last export, on shutdown.
	if n := len(r.Requests()); n != 1 {
		t.Fatalf("%d exports on shutdown, want 1", n)
	}
	if got := r.Headers()[0].Get("X-Key"); got != "k" {
		t.Errorf("header X-Key = %q, want k", got)
	}
	got := r.Metrics()
	families, err := m.reg.Gather()
	if err != nil {
		t.Fatal(err)
	}
	// Every series the endpoint serves, under its Prometheus name.
	for _, f := range families {
		if got[f.GetName()] == nil {
			t.Errorf("%s wasn't pushed", f.GetName())
		}
	}
	if len(got) != len(families) {
		t.Errorf("%d metrics pushed, want the %d the endpoint serves", len(got), len(families))
	}
	for _, want := range []string{"flarefs_mount_info", "flarefs_build_info", "go_goroutines", "process_start_time_seconds", "flarefs_chunk_transfer_bytes_total"} {
		if got[want] == nil {
			t.Errorf("%s wasn't pushed", want)
		}
	}
	ops := got["flarefs_fs_operation_duration_seconds"].GetHistogram()
	if ops == nil {
		t.Fatal("flarefs_fs_operation_duration_seconds wasn't pushed as a histogram")
	}
	if ops.GetAggregationTemporality().String() != "AGGREGATION_TEMPORALITY_CUMULATIVE" {
		t.Errorf("temporality = %v, want cumulative", ops.GetAggregationTemporality())
	}
	var found bool
	for _, dp := range ops.GetDataPoints() {
		a := otlptest.Attributes(dp.GetAttributes())
		if a["op"] == "getsecuritybyname" && a["outcome"] == "ok" && dp.GetCount() == 1 {
			found = true
		}
	}
	if !found {
		t.Errorf("no data point for getsecuritybyname with its labels: %v", ops.GetDataPoints())
	}
	if got := otlptest.Attributes(got["flarefs_mount_info"].GetGauge().GetDataPoints()[0].GetAttributes()); got["volume"] != "home" {
		t.Errorf("flarefs_mount_info labels = %v, want volume home", got)
	}
}

func TestPushExemplars(t *testing.T) {
	traceID, spanID := trace.TraceID{0xab, 1, 2, 3}, trace.SpanID{0xcd, 4}
	sampled := trace.ContextWithSpanContext(context.Background(), trace.NewSpanContext(trace.SpanContextConfig{
		TraceID: traceID, SpanID: spanID, TraceFlags: trace.FlagsSampled,
	}))
	for _, label := range []string{DefaultExemplarLabel, "traceID"} {
		t.Run(label, func(t *testing.T) {
			noTimedExports(t)
			r := otlptest.New(t)
			m := New(WithExemplarLabel(label))
			m.ObserveCommit(sampled, 30*time.Millisecond, nil)
			push(t, m, r, PushOptions{})()
			var exemplars int
			for _, dp := range r.Metrics()["flarefs_commit_duration_seconds"].GetHistogram().GetDataPoints() {
				for _, x := range dp.GetExemplars() {
					exemplars++
					if !bytes.Equal(x.GetTraceId(), traceID[:]) || !bytes.Equal(x.GetSpanId(), spanID[:]) {
						t.Errorf("exemplar trace %x span %x, want %s %s", x.GetTraceId(), x.GetSpanId(), traceID, spanID)
					}
					if a := otlptest.Attributes(x.GetFilteredAttributes()); len(a) != 0 {
						t.Errorf("exemplar attributes = %v, want none", a)
					}
				}
			}
			if exemplars != 1 {
				t.Errorf("%d exemplars pushed, want 1", exemplars)
			}
			// The scrape still has the label it's given.
			out := scrape(t, m, "application/openmetrics-text; version=1.0.0")
			if !strings.Contains(out, label+`="`+traceID.String()+`"`) {
				t.Errorf("after a push, the scrape's exemplar lost its %s label:\n%s", label, out)
			}
		})
	}
}

func TestPushResource(t *testing.T) {
	id := telemetry.Identity{Device: "d1", Volume: "home", Host: "laptop", Version: "1.2.3"}
	tests := []struct {
		name string
		env  map[string]string
		want map[string]string
	}{
		{
			name: "the mount's",
			want: map[string]string{"service.name": "flarefs", "service.instance.id": "d1/home", "host.name": "laptop", "service.version": "1.2.3"},
		},
		{
			name: "the environment's win",
			env:  map[string]string{"OTEL_RESOURCE_ATTRIBUTES": "service.instance.id=bench-a,deployment.environment=test", "OTEL_SERVICE_NAME": "flarefs-bench"},
			want: map[string]string{"service.name": "flarefs-bench", "service.instance.id": "bench-a", "host.name": "laptop", "service.version": "1.2.3",
				"deployment.environment": "test"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			noTimedExports(t)
			t.Setenv("OTEL_RESOURCE_ATTRIBUTES", "")
			t.Setenv("OTEL_SERVICE_NAME", "")
			for k, v := range tt.env {
				t.Setenv(k, v)
			}
			res, err := telemetry.Resource(t.Context(), id)
			if err != nil {
				t.Fatal(err)
			}
			r := otlptest.New(t)
			push(t, New(), r, PushOptions{Resource: res})()
			got := r.Resource()
			for k, v := range tt.want {
				if got[k] != v {
					t.Errorf("resource %s = %q, want %q", k, got[k], v)
				}
			}
			for k := range got {
				if _, ok := tt.want[k]; !ok {
					t.Errorf("resource has %s=%q, which nothing set", k, got[k])
				}
			}
		})
	}
}
