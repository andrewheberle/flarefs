// Package otlptest is an OTLP/HTTP metrics receiver for tests, on
// [httptest], so tests of the metrics push stay off the network.
package otlptest

import (
	"compress/gzip"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
	"testing"

	colmetricspb "go.opentelemetry.io/proto/otlp/collector/metrics/v1"
	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	metricspb "go.opentelemetry.io/proto/otlp/metrics/v1"
	"google.golang.org/protobuf/proto"
)

// Receiver takes OTLP/HTTP metrics exports, in protobuf, at /v1/metrics.
type Receiver struct {
	// Server is the receiver's server; its URL with /v1/metrics is the
	// endpoint.
	Server *httptest.Server

	mu       sync.Mutex
	requests []*colmetricspb.ExportMetricsServiceRequest
	headers  []http.Header
}

// New starts a receiver over plain HTTP, closed when t ends.
func New(t testing.TB) *Receiver {
	r := &Receiver{}
	r.Server = httptest.NewServer(r)
	t.Cleanup(r.Server.Close)
	return r
}

// NewTLS starts a receiver over HTTPS, with httptest's certificate,
// closed when t ends.
func NewTLS(t testing.TB) *Receiver {
	r := &Receiver{}
	r.Server = httptest.NewTLSServer(r)
	t.Cleanup(r.Server.Close)
	return r
}

// URL is the receiver's metrics endpoint.
func (r *Receiver) URL() string { return r.Server.URL + "/v1/metrics" }

// ServeHTTP implements [http.Handler].
func (r *Receiver) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	if req.Method != http.MethodPost || req.URL.Path != "/v1/metrics" {
		http.NotFound(w, req)
		return
	}
	var body io.Reader = req.Body
	if req.Header.Get("Content-Encoding") == "gzip" {
		z, err := gzip.NewReader(req.Body)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		body = z
	}
	b, err := io.ReadAll(body)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	var msg colmetricspb.ExportMetricsServiceRequest
	if err := proto.Unmarshal(b, &msg); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	r.mu.Lock()
	r.requests = append(r.requests, &msg)
	r.headers = append(r.headers, req.Header.Clone())
	r.mu.Unlock()
	out, err := proto.Marshal(&colmetricspb.ExportMetricsServiceResponse{})
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/x-protobuf")
	_, _ = w.Write(out)
}

// Requests returns the exports received so far.
func (r *Receiver) Requests() []*colmetricspb.ExportMetricsServiceRequest {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.requests)
}

// Headers returns the headers of each export received so far.
func (r *Receiver) Headers() []http.Header {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.headers)
}

// Metrics returns the metrics of the last export received, by name, or
// nil if none has been.
func (r *Receiver) Metrics() map[string]*metricspb.Metric {
	reqs := r.Requests()
	if len(reqs) == 0 {
		return nil
	}
	out := map[string]*metricspb.Metric{}
	for _, rm := range reqs[len(reqs)-1].GetResourceMetrics() {
		for _, sm := range rm.GetScopeMetrics() {
			for _, m := range sm.GetMetrics() {
				out[m.GetName()] = m
			}
		}
	}
	return out
}

// Resource returns the resource attributes of the last export received,
// as strings, or nil if none has been.
func (r *Receiver) Resource() map[string]string {
	reqs := r.Requests()
	if len(reqs) == 0 {
		return nil
	}
	out := map[string]string{}
	for _, rm := range reqs[len(reqs)-1].GetResourceMetrics() {
		for _, kv := range rm.GetResource().GetAttributes() {
			out[kv.GetKey()] = stringValue(kv.GetValue())
		}
	}
	return out
}

// Attributes returns attrs as strings.
func Attributes(attrs []*commonpb.KeyValue) map[string]string {
	out := map[string]string{}
	for _, kv := range attrs {
		out[kv.GetKey()] = stringValue(kv.GetValue())
	}
	return out
}

func stringValue(v *commonpb.AnyValue) string {
	return v.GetStringValue()
}
