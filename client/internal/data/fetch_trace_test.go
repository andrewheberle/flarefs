package data

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/andrewheberle/flarefs/client/internal/tracing"
	"go.opentelemetry.io/otel/trace"
)

func TestChunkSpansRecordTheConnectionAndRayID(t *testing.T) {
	chunk := []byte("chunk content")
	hash := sha256.Sum256(chunk)
	// Each step is one request, in order, over one client, so the first
	// opens a connection and the rest reuse it.
	steps := []struct {
		name   string
		upload bool
		ray    string // the reply's CF-Ray header, if any
		// wantRay and wantColo are "" when the span shouldn't have them.
		wantReused        bool
		wantRay, wantColo string
	}{
		{"the first upload opens a connection", true, "8f2a6b1c3d4e5f60-PER", false, "8f2a6b1c3d4e5f60-PER", "PER"},
		{"a download reuses it", false, "8f2a6b1c3d4e5f61-SYD", true, "8f2a6b1c3d4e5f61-SYD", "SYD"},
		{"a reply without a Ray ID, as from wrangler dev", true, "", true, "", ""},
		{"a Ray ID without a colo", false, "8f2a6b1c3d4e5f62", true, "8f2a6b1c3d4e5f62", ""},
	}

	var mu sync.Mutex
	var ray string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		mu.Lock()
		if ray != "" {
			w.Header().Set("CF-Ray", ray)
		}
		mu.Unlock()
		if r.Method == http.MethodPut {
			w.WriteHeader(http.StatusCreated)
			return
		}
		_, _ = w.Write(chunk)
	}))
	t.Cleanup(srv.Close)
	u, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}

	var out bytes.Buffer
	shutdown, err := tracing.Setup(t.Context(), tracing.Options{File: "-", Stdout: &out})
	if err != nil {
		t.Fatal(err)
	}
	f := HTTPFetcher{Server: u, Volume: "vol", Tokens: staticTokens("secret")}
	for _, st := range steps {
		mu.Lock()
		ray = st.ray
		mu.Unlock()
		if st.upload {
			err = f.Upload(t.Context(), hash, chunk)
		} else {
			_, err = f.Fetch(t.Context(), hash)
		}
		if err != nil {
			t.Fatalf("%s: %v", st.name, err)
		}
	}
	if err := shutdown(t.Context()); err != nil {
		t.Fatal(err)
	}

	// span is the part of the exporter's JSON this test reads.
	type span struct {
		Name       string
		Attributes []map[string]any
	}
	var spans []span
	for line := range strings.Lines(out.String()) {
		var sp span
		if err := json.Unmarshal([]byte(line), &sp); err != nil {
			t.Fatalf("decoding %q: %v", line, err)
		}
		spans = append(spans, sp)
	}
	if len(spans) != len(steps) {
		t.Fatalf("%d spans, want %d:\n%s", len(spans), len(steps), out.String())
	}
	for i, st := range steps {
		t.Run(st.name, func(t *testing.T) {
			sp := spans[i]
			attrs := map[string]any{}
			for _, a := range sp.Attributes {
				for k, v := range a {
					attrs[k] = v
				}
			}
			if want := map[bool]string{true: "chunk PUT", false: "chunk GET"}[st.upload]; sp.Name != want {
				t.Fatalf("span %q, want %q", sp.Name, want)
			}
			if got, ok := attrs["flarefs.conn_reused"]; !ok || got != st.wantReused {
				t.Errorf("flarefs.conn_reused = %v (present %v), want %v", got, ok, st.wantReused)
			}
			got, ok := attrs["http.response.header.cf-ray"]
			switch {
			case st.wantRay == "" && ok:
				t.Errorf("http.response.header.cf-ray = %v, want none", got)
			case st.wantRay != "":
				values, _ := got.([]any)
				if !slices.Equal(values, []any{st.wantRay}) {
					t.Errorf("http.response.header.cf-ray = %v, want [%s]", got, st.wantRay)
				}
			}
			colo, ok := attrs["flarefs.colo"]
			if (st.wantColo == "") == ok || (ok && colo != st.wantColo) {
				t.Errorf("flarefs.colo = %v (present %v), want %q", colo, ok, st.wantColo)
			}
		})
	}
}

// sendTwice uploads or downloads a chunk through a server that fails the
// first request, and returns the headers of both requests.
func sendTwice(ctx context.Context, t *testing.T, method string) []http.Header {
	t.Helper()
	chunk := []byte("chunk content")
	hash := sha256.Sum256(chunk)
	var mu sync.Mutex
	var got []http.Header
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		mu.Lock()
		got = append(got, r.Header.Clone())
		first := len(got) == 1
		mu.Unlock()
		if first {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		_, _ = w.Write(chunk)
	}))
	defer srv.Close()
	u, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	f := HTTPFetcher{Server: u, Volume: "vol", Tokens: staticTokens("secret"), RetryFor: time.Minute, backoff: time.Millisecond}
	if method == http.MethodPut {
		err = f.Upload(ctx, hash, chunk)
	} else {
		_, err = f.Fetch(ctx, hash)
	}
	if err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(got) != 2 {
		t.Fatalf("%d requests, want 2", len(got))
	}
	return got
}

func TestChunkRequestsCarryTheirSpansTraceContext(t *testing.T) {
	for _, method := range []string{http.MethodGet, http.MethodPut} {
		t.Run(method, func(t *testing.T) {
			var out bytes.Buffer
			shutdown, err := tracing.Setup(t.Context(), tracing.Options{File: "-", Stdout: &out})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = shutdown(context.Background()) })
			// The chunk span takes its trace state from its parent.
			state, err := trace.ParseTraceState("vendor=value")
			if err != nil {
				t.Fatal(err)
			}
			parent := trace.NewSpanContext(trace.SpanContextConfig{
				TraceID:    trace.TraceID{1},
				SpanID:     trace.SpanID{1},
				TraceFlags: trace.FlagsSampled,
				TraceState: state,
			})
			headers := sendTwice(trace.ContextWithSpanContext(t.Context(), parent), t, method)
			if err := shutdown(t.Context()); err != nil {
				t.Fatal(err)
			}

			var span struct {
				Name        string
				SpanContext struct{ TraceID, SpanID string }
			}
			if err := json.Unmarshal(out.Bytes(), &span); err != nil {
				t.Fatalf("decoding the one span in %q: %v", out.String(), err)
			}
			if want := "chunk " + method; span.Name != want {
				t.Fatalf("span %q, want %q", span.Name, want)
			}
			// Version 00, and flags 01 for sampled.
			want := []string{"00-" + span.SpanContext.TraceID + "-" + span.SpanContext.SpanID + "-01"}
			for i, h := range headers {
				if got := h.Values("traceparent"); !slices.Equal(got, want) {
					t.Errorf("try %d: traceparent = %q, want %q", i+1, got, want)
				}
				if got := h.Values("tracestate"); !slices.Equal(got, []string{"vendor=value"}) {
					t.Errorf("try %d: tracestate = %q, want [vendor=value]", i+1, got)
				}
			}
		})
	}
}

func TestChunkRequestsCarryNoTraceContextWithTracingOff(t *testing.T) {
	for _, method := range []string{http.MethodGet, http.MethodPut} {
		t.Run(method, func(t *testing.T) {
			for i, h := range sendTwice(t.Context(), t, method) {
				for _, name := range []string{"traceparent", "tracestate"} {
					if got := h.Values(name); len(got) != 0 {
						t.Errorf("try %d: %s = %q, want none", i+1, name, got)
					}
				}
			}
		})
	}
}
