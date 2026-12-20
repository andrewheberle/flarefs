// Package otlptest is an OTLP/HTTP receiver for tests, on [httptest], so
// tests of the traces, metrics and logs pushes stay off the network.
package otlptest

import (
	"compress/gzip"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
	"testing"

	collogspb "go.opentelemetry.io/proto/otlp/collector/logs/v1"
	colmetricspb "go.opentelemetry.io/proto/otlp/collector/metrics/v1"
	coltracepb "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	logspb "go.opentelemetry.io/proto/otlp/logs/v1"
	metricspb "go.opentelemetry.io/proto/otlp/metrics/v1"
	resourcepb "go.opentelemetry.io/proto/otlp/resource/v1"
	"google.golang.org/protobuf/proto"
)

// Receiver takes OTLP/HTTP exports, in protobuf: metrics at /v1/metrics,
// logs at /v1/logs and traces at /v1/traces.
type Receiver struct {
	// Server is the receiver's server; its URL with /v1/metrics, /v1/logs
	// or /v1/traces is a signal's endpoint.
	Server *httptest.Server

	mu         sync.Mutex
	requests   []*colmetricspb.ExportMetricsServiceRequest
	headers    []http.Header
	logs       []*collogspb.ExportLogsServiceRequest
	logHeaders []http.Header
	traces     []*coltracepb.ExportTraceServiceRequest
	// failLogs is how many more log exports to refuse.
	failLogs   int
	logsFailed int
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

// LogsURL is the receiver's logs endpoint.
func (r *Receiver) LogsURL() string { return r.Server.URL + "/v1/logs" }

// TracesURL is the receiver's traces endpoint.
func (r *Receiver) TracesURL() string { return r.Server.URL + "/v1/traces" }

// FailLogs has the receiver refuse the next n log exports, with 400 Bad
// Request, which an exporter doesn't try again.
func (r *Receiver) FailLogs(n int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.failLogs = n
}

// LogsFailed returns how many log exports the receiver has refused.
func (r *Receiver) LogsFailed() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.logsFailed
}

// ServeHTTP implements [http.Handler].
func (r *Receiver) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	if req.Method != http.MethodPost {
		http.NotFound(w, req)
		return
	}
	var msg, reply proto.Message
	switch req.URL.Path {
	case "/v1/metrics":
		msg, reply = &colmetricspb.ExportMetricsServiceRequest{}, &colmetricspb.ExportMetricsServiceResponse{}
	case "/v1/logs":
		msg, reply = &collogspb.ExportLogsServiceRequest{}, &collogspb.ExportLogsServiceResponse{}
	case "/v1/traces":
		msg, reply = &coltracepb.ExportTraceServiceRequest{}, &coltracepb.ExportTraceServiceResponse{}
	default:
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
	if err := proto.Unmarshal(b, msg); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	r.mu.Lock()
	switch m := msg.(type) {
	case *colmetricspb.ExportMetricsServiceRequest:
		r.requests = append(r.requests, m)
		r.headers = append(r.headers, req.Header.Clone())
	case *collogspb.ExportLogsServiceRequest:
		if r.failLogs > 0 {
			r.failLogs--
			r.logsFailed++
			r.mu.Unlock()
			http.Error(w, "refused", http.StatusBadRequest)
			return
		}
		r.logs = append(r.logs, m)
		r.logHeaders = append(r.logHeaders, req.Header.Clone())
	case *coltracepb.ExportTraceServiceRequest:
		r.traces = append(r.traces, m)
	}
	r.mu.Unlock()
	out, err := proto.Marshal(reply)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/x-protobuf")
	_, _ = w.Write(out)
}

// Requests returns the metrics exports received so far.
func (r *Receiver) Requests() []*colmetricspb.ExportMetricsServiceRequest {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.requests)
}

// Headers returns the headers of each metrics export received so far.
func (r *Receiver) Headers() []http.Header {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.headers)
}

// LogRequests returns the log exports received so far.
func (r *Receiver) LogRequests() []*collogspb.ExportLogsServiceRequest {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.logs)
}

// LogHeaders returns the headers of each log export received so far.
func (r *Receiver) LogHeaders() []http.Header {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.logHeaders)
}

// TraceRequests returns the trace exports received so far.
func (r *Receiver) TraceRequests() []*coltracepb.ExportTraceServiceRequest {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.traces)
}

// LogRecords returns every log record received so far, in order.
func (r *Receiver) LogRecords() []*logspb.LogRecord {
	var out []*logspb.LogRecord
	for _, req := range r.LogRequests() {
		for _, rl := range req.GetResourceLogs() {
			for _, sl := range rl.GetScopeLogs() {
				out = append(out, sl.GetLogRecords()...)
			}
		}
	}
	return out
}

// Messages returns the body of every log record received so far, in
// order.
func (r *Receiver) Messages() []string {
	var out []string
	for _, rec := range r.LogRecords() {
		out = append(out, rec.GetBody().GetStringValue())
	}
	return out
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

// Resource returns the resource attributes of the last metrics export
// received, as strings, or nil if none has been.
func (r *Receiver) Resource() map[string]string {
	reqs := r.Requests()
	if len(reqs) == 0 {
		return nil
	}
	var res []*resourcepb.Resource
	for _, rm := range reqs[len(reqs)-1].GetResourceMetrics() {
		res = append(res, rm.GetResource())
	}
	return resourceAttributes(res)
}

// LogResource returns the resource attributes of the last log export
// received, as strings, or nil if none has been.
func (r *Receiver) LogResource() map[string]string {
	reqs := r.LogRequests()
	if len(reqs) == 0 {
		return nil
	}
	var res []*resourcepb.Resource
	for _, rl := range reqs[len(reqs)-1].GetResourceLogs() {
		res = append(res, rl.GetResource())
	}
	return resourceAttributes(res)
}

// TraceResource returns the resource attributes of the last trace export
// received, as strings, or nil if none has been.
func (r *Receiver) TraceResource() map[string]string {
	reqs := r.TraceRequests()
	if len(reqs) == 0 {
		return nil
	}
	var res []*resourcepb.Resource
	for _, rs := range reqs[len(reqs)-1].GetResourceSpans() {
		res = append(res, rs.GetResource())
	}
	return resourceAttributes(res)
}

func resourceAttributes(res []*resourcepb.Resource) map[string]string {
	out := map[string]string{}
	for _, r := range res {
		for _, kv := range r.GetAttributes() {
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
