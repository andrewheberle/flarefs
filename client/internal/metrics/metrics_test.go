package metrics

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/andrewheberle/flarefs/client/internal/buildinfo"
	"github.com/andrewheberle/flarefs/client/internal/data"
	flarefsv1 "github.com/andrewheberle/flarefs/client/internal/gen/flarefs/v1"
	"github.com/andrewheberle/flarefs/client/internal/meta"
	"github.com/andrewheberle/flarefs/client/internal/session"
	"github.com/andrewheberle/flarefs/client/internal/volume"
	"github.com/andrewheberle/flarefs/client/internal/work"
	"github.com/prometheus/client_golang/prometheus"
	dto "github.com/prometheus/client_model/go"
	"go.opentelemetry.io/otel/trace"
)

// value returns the value of the series name with exactly labels: a
// counter's or gauge's value, or a histogram's count. ok is false if
// there's no such series.
func value(t *testing.T, m *Metrics, name string, labels map[string]string) (v float64, ok bool) {
	t.Helper()
	families, err := m.reg.Gather()
	if err != nil {
		t.Fatalf("Gather: %v", err)
	}
	return valueIn(families, name, labels)
}

// valueIn is value, from what was gathered.
func valueIn(families []*dto.MetricFamily, name string, labels map[string]string) (v float64, ok bool) {
	for _, f := range families {
		if f.GetName() != name {
			continue
		}
	series:
		for _, s := range f.GetMetric() {
			if len(s.GetLabel()) != len(labels) {
				continue
			}
			for _, l := range s.GetLabel() {
				if labels[l.GetName()] != l.GetValue() {
					continue series
				}
			}
			switch {
			case s.GetCounter() != nil:
				return s.GetCounter().GetValue(), true
			case s.GetGauge() != nil:
				return s.GetGauge().GetValue(), true
			case s.GetHistogram() != nil:
				return float64(s.GetHistogram().GetSampleCount()), true
			}
		}
	}
	return 0, false
}

func wantValue(t *testing.T, m *Metrics, name string, labels map[string]string, want float64) {
	t.Helper()
	got, ok := value(t, m, name, labels)
	if !ok {
		t.Errorf("no series %s%v", name, labels)
		return
	}
	if got != want {
		t.Errorf("%s%v = %v, want %v", name, labels, got, want)
	}
}

// fakeCaller answers every call with err: a sent one when it's waited for,
// or, with notSent, when it's sent.
type fakeCaller struct {
	err     error
	notSent bool
}

func (f fakeCaller) Call(context.Context, *flarefsv1.ClientMessage) (*flarefsv1.Reply, error) {
	if f.err != nil {
		return nil, f.err
	}
	return &flarefsv1.Reply{}, nil
}

func (f fakeCaller) Send(ctx context.Context, m *flarefsv1.ClientMessage) (func(context.Context) (*flarefsv1.Reply, error), error) {
	if f.notSent {
		return nil, f.err
	}
	return func(context.Context) (*flarefsv1.Reply, error) { return f.Call(ctx, m) }, nil
}

func TestCalls(t *testing.T) {
	commit := &flarefsv1.ClientMessage{Call: &flarefsv1.ClientMessage_Commit{Commit: &flarefsv1.Commit{}}}
	tests := []struct {
		name        string
		caller      fakeCaller
		wantOutcome string
		wantCode    string
	}{
		{name: "ok", wantOutcome: "ok"},
		{name: "refused", caller: fakeCaller{err: fmt.Errorf("committing: %w", &session.RefusalError{Code: flarefsv1.Code_CODE_STALE_GENERATION})},
			wantOutcome: "refused", wantCode: "CODE_STALE_GENERATION"},
		{name: "failed", caller: fakeCaller{err: session.ErrConnectionLost}, wantOutcome: "error"},
		{name: "not sent", caller: fakeCaller{err: session.ErrDisconnected, notSent: true}, wantOutcome: "error"},
	}
	for _, tt := range tests {
		for _, send := range []bool{false, true} {
			name := tt.name + " by Call"
			if send {
				name = tt.name + " by Send"
			}
			t.Run(name, func(t *testing.T) {
				m := New()
				err := makeCall(t, m, m.Calls(tt.caller), commit, send)
				if !errors.Is(err, tt.caller.err) {
					t.Fatalf("err = %v, want %v", err, tt.caller.err)
				}
				wantValue(t, m, "flarefs_server_call_duration_seconds", map[string]string{"call": "commit", "outcome": tt.wantOutcome}, 1)
				_, refused := value(t, m, "flarefs_server_call_refusals_total", map[string]string{"call": "commit", "code": tt.wantCode})
				if refused != (tt.wantCode != "") {
					t.Errorf("refusal counted %v, want %v", refused, tt.wantCode != "")
				}
			})
		}
	}
}

// makeCall makes msg through c, by Call or by Send. A sent call mustn't be
// recorded before its reply is waited for.
func makeCall(t *testing.T, m *Metrics, c Caller, msg *flarefsv1.ClientMessage, send bool) error {
	t.Helper()
	if !send {
		_, err := c.Call(t.Context(), msg)
		return err
	}
	wait, err := c.Send(t.Context(), msg)
	if err != nil {
		return err
	}
	for _, outcome := range []string{"ok", "refused", "error"} {
		if n, ok := value(t, m, "flarefs_server_call_duration_seconds", map[string]string{"call": "commit", "outcome": outcome}); ok && n != 0 {
			t.Errorf("a sent call recorded as %s before its reply", outcome)
		}
	}
	_, err = wait(t.Context())
	return err
}

// fakeTransferer downloads 10 bytes, or fails with err.
type fakeTransferer struct{ err error }

func (f fakeTransferer) Fetch(context.Context, [32]byte) ([]byte, error) {
	if f.err != nil {
		return nil, f.err
	}
	return make([]byte, 10), nil
}

func (f fakeTransferer) Upload(context.Context, [32]byte, []byte) error { return f.err }

func TestTransfers(t *testing.T) {
	m := New()
	ctx := t.Context()
	ok, failing := m.Transfers(fakeTransferer{}), m.Transfers(fakeTransferer{errors.New("boom")})
	_, _ = ok.Fetch(ctx, [32]byte{})
	_ = ok.Upload(ctx, [32]byte{}, make([]byte, 5))
	_, _ = failing.Fetch(ctx, [32]byte{})
	m.RetryHook()(true)

	down, up := map[string]string{"direction": "download"}, map[string]string{"direction": "upload"}
	wantValue(t, m, "flarefs_chunk_transfer_duration_seconds", down, 2)
	wantValue(t, m, "flarefs_chunk_transfer_duration_seconds", up, 1)
	wantValue(t, m, "flarefs_chunk_transfer_bytes_total", down, 10)
	wantValue(t, m, "flarefs_chunk_transfer_bytes_total", up, 5)
	wantValue(t, m, "flarefs_chunk_transfer_retries_total", down, 0)
	wantValue(t, m, "flarefs_chunk_transfer_retries_total", up, 1)
}

// held is a caller and a transferer whose calls and transfers end when their
// context does, or with the error sent on end.
type held struct{ end chan error }

func (h held) wait(ctx context.Context) error {
	select {
	case err := <-h.end:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (h held) Call(ctx context.Context, _ *flarefsv1.ClientMessage) (*flarefsv1.Reply, error) {
	return &flarefsv1.Reply{}, h.wait(ctx)
}

func (h held) Send(context.Context, *flarefsv1.ClientMessage) (func(context.Context) (*flarefsv1.Reply, error), error) {
	return func(ctx context.Context) (*flarefsv1.Reply, error) { return &flarefsv1.Reply{}, h.wait(ctx) }, nil
}

func (h held) Fetch(ctx context.Context, _ [32]byte) ([]byte, error)  { return nil, h.wait(ctx) }
func (h held) Upload(ctx context.Context, _ [32]byte, _ []byte) error { return h.wait(ctx) }

func TestInFlight(t *testing.T) {
	const calls, transfers = "flarefs_server_calls_in_flight", "flarefs_chunk_transfers_in_flight"
	down, up := map[string]string{"direction": "download"}, map[string]string{"direction": "upload"}
	release := &flarefsv1.ClientMessage{Call: &flarefsv1.ClientMessage_Release{Release: &flarefsv1.Release{}}}
	kinds := []struct {
		name   string
		series string
		labels map[string]string
		do     func(ctx context.Context, t *testing.T, m *Metrics, h held) error
	}{
		{"Call", calls, nil, func(ctx context.Context, t *testing.T, m *Metrics, h held) error {
			_, err := m.Calls(h).Call(ctx, release)
			return err
		}},
		{"Send", calls, nil, func(ctx context.Context, t *testing.T, m *Metrics, h held) error {
			wait, err := m.Calls(h).Send(ctx, release)
			if err != nil {
				return err
			}
			// From when it's sent, not from when it's waited for.
			wantValue(t, m, calls, nil, 1)
			_, err = wait(ctx)
			return err
		}},
		{"Fetch", transfers, down, func(ctx context.Context, t *testing.T, m *Metrics, h held) error {
			_, err := m.Transfers(h).Fetch(ctx, [32]byte{})
			return err
		}},
		{"Upload", transfers, up, func(ctx context.Context, t *testing.T, m *Metrics, h held) error {
			return m.Transfers(h).Upload(ctx, [32]byte{}, nil)
		}},
	}
	ends := []struct {
		name string
		err  error
	}{
		{"answered", nil},
		{"failed", errors.New("boom")},
		{"refused", &session.RefusalError{Code: flarefsv1.Code_CODE_STALE_GENERATION}},
		{"connection lost", session.ErrConnectionLost},
		{"cancelled", context.Canceled},
	}
	all := []struct {
		series string
		labels map[string]string
	}{{calls, nil}, {transfers, down}, {transfers, up}}
	for _, k := range kinds {
		for _, e := range ends {
			t.Run(k.name+" "+e.name, func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					m, h := New(), held{end: make(chan error)}
					ctx, cancel := context.WithCancel(t.Context())
					defer cancel()
					done := make(chan error, 1)
					go func() { done <- k.do(ctx, t, m, h) }()
					synctest.Wait()
					for _, s := range all {
						want := 0.0
						if s.series == k.series && maps.Equal(s.labels, k.labels) {
							want = 1
						}
						wantValue(t, m, s.series, s.labels, want)
					}
					if errors.Is(e.err, context.Canceled) {
						cancel()
					} else {
						h.end <- e.err
					}
					if err := <-done; !errors.Is(err, e.err) {
						t.Errorf("err = %v, want %v", err, e.err)
					}
					for _, s := range all {
						wantValue(t, m, s.series, s.labels, 0)
					}
				})
			})
		}
	}
	t.Run("Send not sent", func(t *testing.T) {
		m := New()
		if _, err := m.Calls(fakeCaller{err: session.ErrDisconnected, notSent: true}).Send(t.Context(), release); err == nil {
			t.Fatal("Send succeeded")
		}
		wantValue(t, m, calls, nil, 0)
	})
}

// TestInFlightOrCounted checks that a scrape made as a call or transfer ends
// shows it in progress or counted, never neither. It ends each between the
// first series the scrape reads and the rest.
func TestInFlightOrCounted(t *testing.T) {
	release := &flarefsv1.ClientMessage{Call: &flarefsv1.ClientMessage_Release{Release: &flarefsv1.Release{}}}
	m, h := New(), held{end: make(chan error)}
	tests := []struct {
		name      string
		do        func()
		collector prometheus.Collector
	}{
		{"call", func() { _, _ = m.Calls(h).Call(t.Context(), release) }, m.callsInFlight},
		{"upload", func() { _ = m.Transfers(h).Upload(t.Context(), [32]byte{}, nil) }, m.transfersInFlight},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// The first only makes the series.
			for round := range 50 {
				done := make(chan struct{})
				go func() { defer close(done); tt.do() }()
				if round == 0 {
					h.end <- nil
					<-done
					continue
				}
				for !inProgress(tt.collector) {
					runtime.Gosched()
				}
				// Unbuffered, so the collector is held at each series.
				ch := make(chan prometheus.Metric)
				go func() { defer close(ch); tt.collector.Collect(ch) }()
				seen := 0.0
				for metric := range ch {
					var out dto.Metric
					if err := metric.Write(&out); err != nil {
						t.Fatal(err)
					}
					seen += out.GetGauge().GetValue() + float64(out.GetHistogram().GetSampleCount())
					select {
					case <-done:
					case h.end <- nil:
						<-done
					}
				}
				if want := float64(round + 1); seen < want {
					t.Fatalf("round %d: %v in progress or counted, want at least %v", round, seen, want)
				}
			}
		})
	}
}

// inProgress reports whether any gauge of c's is above 0.
func inProgress(c prometheus.Collector) bool {
	ch := make(chan prometheus.Metric)
	go func() { defer close(ch); c.Collect(ch) }()
	found := false
	for metric := range ch {
		var out dto.Metric
		found = metric.Write(&out) == nil && out.GetGauge().GetValue() > 0 || found
	}
	return found
}

func TestObserveOp(t *testing.T) {
	tests := []struct {
		op, wantOp  string
		err         error
		wantOutcome string
	}{
		{"GetSecurityByName", "getsecuritybyname", nil, "ok"},
		{"lookup", "lookup", fmt.Errorf("x: %w", fs.ErrNotExist), "not_found"},
		{"read", "read", io.EOF, "ok"},
		{"write", "write", errors.New("disk full"), "error"},
	}
	for _, tt := range tests {
		t.Run(tt.op, func(t *testing.T) {
			m := New()
			m.ObserveOp(t.Context(), tt.op, time.Millisecond, tt.err)
			m.ObserveOp(t.Context(), tt.op, time.Millisecond, tt.err) // from the name cache
			wantValue(t, m, "flarefs_fs_operation_duration_seconds", map[string]string{"op": tt.wantOp, "outcome": tt.wantOutcome}, 2)
		})
	}
}

func TestObserveCommit(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want string
	}{
		{"saved", nil, "ok"},
		{"conflicted", fmt.Errorf("committed as a Conflicted copy: %w", work.ErrSavedElsewhere), "conflicted"},
		{"failed", errors.New("boom"), "error"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := New()
			m.ObserveCommit(t.Context(), time.Second, tt.err)
			wantValue(t, m, "flarefs_commit_duration_seconds", map[string]string{"outcome": tt.want}, 1)
		})
	}
}

func TestObserveChunking(t *testing.T) {
	m := New()
	m.ObserveChunking(t.Context(), time.Second)
	m.ObserveChunking(t.Context(), 2*time.Second)
	wantValue(t, m, "flarefs_commit_chunking_duration_seconds", map[string]string{}, 2)
}

func TestWatch(t *testing.T) {
	m := New()
	m.Mount("home")
	store, err := data.OpenStore(t.Context(), t.TempDir(), 1<<20, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SetKey(make([]byte, data.KeyLength)); err != nil {
		t.Fatal(err)
	}
	m.WatchChunks(store)
	wd, err := work.OpenDir(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := wd.SetKey(make([]byte, work.KeyLength)); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(wd.Close)
	c := wd.Acquire(1)
	defer wd.Release(c)
	if err := c.Fill(work.State{}, nil); err != nil {
		t.Fatal(err)
	}
	m.WatchWork(wd.Len)
	m.WatchMetadata(meta.New(fakeCaller{}).Stats)
	m.WatchVolume(volume.NewVolume(fakeCaller{}, volume.Options{}))
	m.WatchReplacedFiles(func() uint64 { return 3 })
	m.WatchOlderViews(func() uint64 { return 4 })

	wantValue(t, m, "flarefs_replaced_file_refusals_total", nil, 3)
	wantValue(t, m, "flarefs_older_view_refusals_total", nil, 4)
	wantValue(t, m, "flarefs_mount_info", map[string]string{"volume": "home"}, 1)
	wantValue(t, m, "flarefs_chunk_cache_limit_bytes", nil, 1<<20)
	wantValue(t, m, "flarefs_chunk_cache_bytes", nil, 0)
	wantValue(t, m, "flarefs_chunk_cache_requests_total", map[string]string{"result": "hit"}, 0)
	wantValue(t, m, "flarefs_chunk_cache_requests_total", map[string]string{"result": "miss"}, 0)
	wantValue(t, m, "flarefs_chunk_cache_evictions_total", nil, 0)
	wantValue(t, m, "flarefs_chunk_cache_dropped_total", map[string]string{"reason": "damaged"}, 0)
	wantValue(t, m, "flarefs_chunk_cache_dropped_total", map[string]string{"reason": "missing"}, 0)
	wantValue(t, m, "flarefs_chunk_readahead_downloads_total", nil, 0)
	wantValue(t, m, "flarefs_working_copies_open", nil, 1)
	wantValue(t, m, "flarefs_metadata_cache_requests_total", map[string]string{"result": "not_found"}, 0)
	wantValue(t, m, "flarefs_commit_chunks_total", map[string]string{"result": "reused"}, 0)
	wantValue(t, m, "flarefs_recovered_copies_total", nil, 0)
}

// scrape returns what m's handler serves, in the format accept asks for.
func scrape(t *testing.T, m *Metrics, accept string) string {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/metrics", nil)
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	rec := httptest.NewRecorder()
	m.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("scrape: %d", rec.Code)
	}
	return rec.Body.String()
}

func TestExemplars(t *testing.T) {
	traceID, spanID := trace.TraceID{0xab, 1, 2, 3}, trace.SpanID{1}
	sampled := trace.ContextWithSpanContext(context.Background(), trace.NewSpanContext(trace.SpanContextConfig{
		TraceID: traceID, SpanID: spanID, TraceFlags: trace.FlagsSampled,
	}))
	tests := []struct {
		name  string
		ctx   context.Context
		opts  []Option
		label string
		want  bool
	}{
		{name: "in a sampled trace", ctx: sampled, label: "trace_id", want: true},
		{name: "without tracing", ctx: context.Background(), label: "trace_id"},
		{name: "under another label", ctx: sampled, opts: []Option{WithExemplarLabel("traceID")}, label: "traceID", want: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := New(tt.opts...)
			m.ObserveCommit(tt.ctx, 30*time.Millisecond, nil)
			out := scrape(t, m, "application/openmetrics-text; version=1.0.0")
			// The exemplar's labels, as the scrape gives them.
			var exemplar string
			for l := range strings.Lines(out) {
				if _, after, ok := strings.Cut(l, " # {"); ok {
					exemplar, _, _ = strings.Cut(after, "}")
				}
			}
			got := strings.Contains(exemplar, tt.label+`="`+traceID.String()+`"`)
			if got != tt.want {
				t.Errorf("exemplar under %s present %v, want %v:\n%s", tt.label, got, tt.want, out)
			}
			// The span beside the trace, and nothing else.
			if tt.want && exemplar != tt.label+`="`+traceID.String()+`",span_id="`+spanID.String()+`"` &&
				exemplar != `span_id="`+spanID.String()+`",`+tt.label+`="`+traceID.String()+`"` {
				t.Errorf("exemplar labels = {%s}, want the trace ID under %s and span_id %s", exemplar, tt.label, spanID)
			}
		})
	}
}

func TestStandardCollectors(t *testing.T) {
	out := scrape(t, New(), "")
	// flarefs_build_info carries the version flarefs version prints.
	version := `version="` + buildinfo.Get().Version + `"`
	for _, want := range []string{"flarefs_build_info{", `goversion="go`, version, "go_goroutines ", "process_start_time_seconds "} {
		if !strings.Contains(out, want) {
			t.Errorf("the scrape lacks %q", want)
		}
	}
	if strings.Contains(out, "flarefs_fs_operation_duration_seconds_bucket{le=") {
		t.Error("a histogram without labels was served")
	}
}
