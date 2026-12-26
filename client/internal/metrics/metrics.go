// Package metrics is the client's Prometheus metrics (#140). They're always
// collected, and served only when the mount is given an address to serve
// them on.
//
// Counts that a component keeps for itself, such as the chunk cache's hits,
// are read from it when Prometheus scrapes, so the component needn't know
// about Prometheus. Durations are observed as they happen: through
// decorators of the interfaces at the seams (server calls, chunk transfers),
// and through the Observer interfaces the file system adapters and the
// volume define.
package metrics

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/andrewheberle/flarefs/client/internal/buildinfo"
	"github.com/andrewheberle/flarefs/client/internal/data"
	"github.com/andrewheberle/flarefs/client/internal/meta"
	"github.com/andrewheberle/flarefs/client/internal/session"
	"github.com/andrewheberle/flarefs/client/internal/volume"
	"github.com/andrewheberle/flarefs/client/internal/work"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
	"github.com/prometheus/client_golang/prometheus/collectors/version"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	promversion "github.com/prometheus/common/version"
	"go.opentelemetry.io/otel/trace"
)

// namespace prefixes every metric of the client's own.
const namespace = "flarefs"

// DefaultExemplarLabel is the label that carries an exemplar's trace ID,
// unless [WithExemplarLabel] names another.
const DefaultExemplarLabel = "trace_id"

// SpanIDLabel is the label exemplars carry their span's ID in, beside the
// trace ID, as OpenTelemetry's Prometheus bridge reads it.
const SpanIDLabel = "span_id"

// Buckets are the upper bounds of every duration histogram, in seconds:
// fine below 5 ms, where cached calls fall, with the 60-75 ms round trip
// between buckets and room for a slow upload.
var Buckets = []float64{0.001, 0.0025, 0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10, 30}

// Outcomes of a file system operation, a server call or a Commit.
const (
	outcomeOK         = "ok"
	outcomeNotFound   = "not_found"
	outcomeRefused    = "refused"
	outcomeError      = "error"
	outcomeConflicted = "conflicted"
)

// Directions of a chunk transfer.
const (
	download = "download"
	upload   = "upload"
)

// Metrics holds the client's metrics, in a registry of their own.
type Metrics struct {
	reg *prometheus.Registry

	fsOps           *prometheus.HistogramVec
	calls           *prometheus.HistogramVec
	refusals        *prometheus.CounterVec
	transfers       *prometheus.HistogramVec
	transferBytes   *prometheus.CounterVec
	transferRetries *prometheus.CounterVec
	commits         *prometheus.HistogramVec
	chunking        prometheus.Histogram
	// callsInFlight and transfersInFlight count what has started and not
	// yet been counted by calls and transfers.
	callsInFlight, transfersInFlight *inFlight

	// exemplarLabel is the label exemplars carry their trace ID in.
	exemplarLabel string

	// opNames caches each operation name's lower-case form, so observing
	// one doesn't allocate.
	opNames sync.Map // of string to string
}

// Option configures [New].
type Option func(*Metrics)

// WithExemplarLabel names the label exemplars carry their trace ID in, in
// place of [DefaultExemplarLabel], to match what a trace back end's
// exemplar links look for, such as Grafana Cloud's traceID. The caller
// checks it's a valid label name, and not [SpanIDLabel], which carries the
// span's ID.
func WithExemplarLabel(name string) Option {
	return func(m *Metrics) { m.exemplarLabel = name }
}

// New returns the client's metrics, with the Go runtime's, the process's
// and the build's.
func New(opts ...Option) *Metrics {
	setVersion()
	m := &Metrics{
		reg:           prometheus.NewRegistry(),
		exemplarLabel: DefaultExemplarLabel,
		fsOps: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Namespace: namespace, Name: "fs_operation_duration_seconds",
			Help:    "How long the file system took to answer an operation, by the operation's name on this platform and its outcome.",
			Buckets: Buckets,
		}, []string{"op", "outcome"}),
		calls: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Namespace: namespace, Name: "server_call_duration_seconds",
			Help:    "How long calls on the Session took, by kind of call and outcome, including any wait for a reconnect.",
			Buckets: Buckets,
		}, []string{"call", "outcome"}),
		refusals: prometheus.NewCounterVec(prometheus.CounterOpts{
			Namespace: namespace, Name: "server_call_refusals_total",
			Help: "Calls the server refused, by kind of call and refusal code.",
		}, []string{"call", "code"}),
		transfers: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Namespace: namespace, Name: "chunk_transfer_duration_seconds",
			Help:    "How long chunk downloads and uploads took, retries included.",
			Buckets: Buckets,
		}, []string{"direction"}),
		transferBytes: prometheus.NewCounterVec(prometheus.CounterOpts{
			Namespace: namespace, Name: "chunk_transfer_bytes_total",
			Help: "Bytes of chunks downloaded and uploaded.",
		}, []string{"direction"}),
		transferRetries: prometheus.NewCounterVec(prometheus.CounterOpts{
			Namespace: namespace, Name: "chunk_transfer_retries_total",
			Help: "Chunk requests tried again after a network failure, a stall, a redirect, a 429 or a 5xx. One that Go's HTTP client sends again itself, as a reused connection had closed, isn't counted.",
		}, []string{"direction"}),
		commits: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Namespace: namespace, Name: "commit_duration_seconds",
			Help:    "How long Commits took, from chunking to the server's answer, by outcome.",
			Buckets: Buckets,
		}, []string{"outcome"}),
		chunking: prometheus.NewHistogram(prometheus.HistogramOpts{
			Namespace: namespace, Name: "commit_chunking_duration_seconds",
			Help:    "How long cutting a file into chunks took, for a Commit or a Recovered copy: a read, decrypt and hash of the whole file.",
			Buckets: Buckets,
		}),
	}
	m.callsInFlight = newInFlight("server_calls_in_flight",
		"Calls on the Session made and not yet answered, including any waiting for a reconnect.", "", []string{""}, m.calls)
	m.transfersInFlight = newInFlight("chunk_transfers_in_flight",
		"Chunk downloads and uploads that haven't finished, retries included.", "direction", []string{download, upload}, m.transfers)
	for _, opt := range opts {
		opt(m)
	}
	m.reg.MustRegister(
		collectors.NewGoCollector(),
		collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}),
		version.NewCollector(namespace),
		m.fsOps, m.callsInFlight, m.refusals, m.transfersInFlight, m.transferBytes, m.transferRetries, m.commits, m.chunking,
	)
	for _, d := range []string{download, upload} {
		m.transfers.WithLabelValues(d)
		m.transferBytes.WithLabelValues(d)
		m.transferRetries.WithLabelValues(d)
	}
	for _, o := range []string{outcomeOK, outcomeConflicted, outcomeError} {
		m.commits.WithLabelValues(o)
	}
	return m
}

// inFlight is a gauge of what's in progress, collected together with the
// metric that counts it once it ends. The gauge is read first, so a scrape
// made as something ends shows it in progress or counted, never neither.
// Collectors of their own would be read in any order.
type inFlight struct {
	desc    *prometheus.Desc
	counted prometheus.Collector
	// n is what's in progress, by the value of the gauge's label. The map
	// doesn't change once made.
	n map[string]*atomic.Int64
	// labelled is whether the gauge has a label. Without one, n's only key
	// is "".
	labelled bool
}

func newInFlight(name, help, label string, values []string, counted prometheus.Collector) *inFlight {
	g := &inFlight{counted: counted, n: map[string]*atomic.Int64{}, labelled: label != ""}
	var labels []string
	if g.labelled {
		labels = []string{label}
	}
	g.desc = prometheus.NewDesc(prometheus.BuildFQName(namespace, "", name), help, labels, nil)
	for _, v := range values {
		g.n[v] = new(atomic.Int64)
	}
	return g
}

// begin notes that something with the label's value has started. Call end
// once it has ended and been counted.
func (g *inFlight) begin(value string) (end func()) {
	n := g.n[value]
	n.Add(1)
	return func() { n.Add(-1) }
}

// Describe implements prometheus.Collector.
func (g *inFlight) Describe(ch chan<- *prometheus.Desc) {
	ch <- g.desc
	g.counted.Describe(ch)
}

// Collect implements prometheus.Collector.
func (g *inFlight) Collect(ch chan<- prometheus.Metric) {
	for value, n := range g.n {
		var labels []string
		if g.labelled {
			labels = []string{value}
		}
		ch <- prometheus.MustNewConstMetric(g.desc, prometheus.GaugeValue, float64(n.Load()), labels...)
	}
	g.counted.Collect(ch)
}

// setOnce guards setVersion.
var setOnce sync.Once

// setVersion fills in flarefs_build_info from the build's description.
func setVersion() {
	setOnce.Do(func() {
		i := buildinfo.Get()
		promversion.Version = i.Version
		promversion.Revision = i.Commit
		promversion.BuildDate = i.Date
	})
}

// Handler serves the metrics, in the OpenMetrics format to a scraper that
// asks for it, which carries exemplars.
func (m *Metrics) Handler() http.Handler {
	return promhttp.HandlerFor(m.reg, promhttp.HandlerOpts{EnableOpenMetrics: true})
}

// Mount describes the mount, as flarefs_mount_info.
func (m *Metrics) Mount(volumeID string) {
	g := prometheus.NewGauge(prometheus.GaugeOpts{
		Namespace: namespace, Name: "mount_info",
		Help:        "The mounted Volume, always 1.",
		ConstLabels: prometheus.Labels{"volume": volumeID},
	})
	g.Set(1)
	m.reg.MustRegister(g)
}

// WatchChunks reads the chunk cache's counts at each scrape.
func (m *Metrics) WatchChunks(s *data.Store) {
	m.reg.MustRegister(
		counterFunc("chunk_cache_requests_total", "Reads of chunks, by whether the chunk was on disk or in memory, or had to be downloaded.",
			prometheus.Labels{"result": "hit"}, func() uint64 { return s.Stats().Hits }),
		counterFunc("chunk_cache_requests_total", "Reads of chunks, by whether the chunk was on disk or in memory, or had to be downloaded.",
			prometheus.Labels{"result": "miss"}, func() uint64 { return s.Stats().Misses }),
		counterFunc("chunk_cache_evictions_total", "Chunks dropped from the cache to keep it within its size, or to make room on a full disk.",
			nil, func() uint64 { return s.Stats().Evictions }),
		counterFunc("chunk_cache_dropped_total", "Cached chunks dropped because something other than the client damaged or removed their files.",
			prometheus.Labels{"reason": "damaged"}, func() uint64 { return s.Stats().Damaged }),
		counterFunc("chunk_cache_dropped_total", "Cached chunks dropped because something other than the client damaged or removed their files.",
			prometheus.Labels{"reason": "missing"}, func() uint64 { return s.Stats().Missing }),
		counterFunc("chunk_readahead_downloads_total", "Chunks downloaded because readahead asked for them, before any read did.",
			nil, func() uint64 { return s.Stats().Readaheads }),
		gaugeFunc("chunk_cache_bytes", "Bytes of chunks in the cache.", func() float64 { return float64(s.Stats().Used) }),
		gaugeFunc("chunk_cache_limit_bytes", "The most bytes of chunks the cache keeps.", func() float64 { return float64(s.Stats().Limit) }),
	)
}

// WatchMetadata reads the metadata cache's counts, which stats returns, at
// each scrape.
func (m *Metrics) WatchMetadata(stats func() meta.Stats) {
	const help = "Lookups, listings and attribute reads, by whether the cache answered them, found or not found, or the server was asked."
	m.reg.MustRegister(
		counterFunc("metadata_cache_requests_total", help, prometheus.Labels{"result": "hit"}, func() uint64 { return stats().Hits }),
		counterFunc("metadata_cache_requests_total", help, prometheus.Labels{"result": "not_found"}, func() uint64 { return stats().NotFound }),
		counterFunc("metadata_cache_requests_total", help, prometheus.Labels{"result": "miss"}, func() uint64 { return stats().Misses }),
	)
}

// WatchSession reads the state of the mount's Session, which stats returns,
// at each scrape.
func (m *Metrics) WatchSession(stats func() session.Stats) {
	m.reg.MustRegister(
		gaugeFunc("session_connected", "1 while the Session is connected, 0 while it's reconnecting.", func() float64 {
			if stats().Connected {
				return 1
			}
			return 0
		}),
		counterFunc("session_reconnects_total", "Times the Session connected again after a drop.", nil, func() uint64 { return stats().Reconnects }),
		counterFunc("session_changes_applied_total", "Changes by other Sessions pushed to this one.", nil, func() uint64 { return stats().Changes }),
	)
	const renewals = "Renewals of the Session's sign-in in place (ADR 0041), by outcome: ok, refused, or expired (a call refused because the sign-in had expired, then renewed and sent again)."
	m.reg.MustRegister(
		counterFunc("session_renewals_total", renewals, prometheus.Labels{"result": "ok"}, func() uint64 { return stats().Renewals.OK }),
		counterFunc("session_renewals_total", renewals, prometheus.Labels{"result": "refused"}, func() uint64 { return stats().Renewals.Refused }),
		counterFunc("session_renewals_total", renewals, prometheus.Labels{"result": "expired"}, func() uint64 { return stats().Renewals.Expired }),
	)
}

// WatchWork reads the Working copies' count, which open returns, at each
// scrape.
func (m *Metrics) WatchWork(open func() int) {
	m.reg.MustRegister(gaugeFunc("working_copies_open", "Working copies held: open, or waiting to be committed.", func() float64 { return float64(open()) }))
}

// WatchVolume reads the volume's Commit counts at each scrape.
func (m *Metrics) WatchVolume(f *volume.Volume) {
	const help = "Chunks of committed content, by whether they were uploaded or the server already had them."
	m.reg.MustRegister(
		counterFunc("commit_chunks_total", help, prometheus.Labels{"result": "uploaded"}, func() uint64 { return f.CommitStats().Uploaded }),
		counterFunc("commit_chunks_total", help, prometheus.Labels{"result": "reused"}, func() uint64 { return f.CommitStats().Reused }),
		counterFunc("recovered_copies_total", "Recovered copies saved, of changes a crash left.", nil, func() uint64 { return f.CommitStats().Recovered }),
	)
}

// WatchReplacedFiles reads the count of opens refused because this machine
// still had the file last at their name open, which refusals returns, at
// each scrape. Only the Windows client refuses them (ADR 0006).
func (m *Metrics) WatchReplacedFiles(refusals func() uint64) {
	m.reg.MustRegister(counterFunc("replaced_file_refusals_total",
		"Opens refused with a Sharing violation because this machine still had the file another machine replaced or moved away open or mapped.", nil, refusals))
}

// WatchOlderViews reads the count of opens refused because this machine
// might still have had an older version of their file mapped, which refusals
// returns, at each scrape. Only the Windows client refuses them (ADR 0006).
func (m *Metrics) WatchOlderViews(refusals func() uint64) {
	m.reg.MustRegister(counterFunc("older_view_refusals_total",
		"Opens refused with a Sharing violation because this machine might still have had a version of the file mapped from before another machine saved it.", nil, refusals))
}

func counterFunc(name, help string, labels prometheus.Labels, f func() uint64) prometheus.Collector {
	return prometheus.NewCounterFunc(prometheus.CounterOpts{Namespace: namespace, Name: name, Help: help, ConstLabels: labels},
		func() float64 { return float64(f()) })
}

func gaugeFunc(name, help string, f func() float64) prometheus.Collector {
	return prometheus.NewGaugeFunc(prometheus.GaugeOpts{Namespace: namespace, Name: name, Help: help}, f)
}

// ObserveOp records a file system operation. It implements the adapters'
// Observer interfaces.
func (m *Metrics) ObserveOp(ctx context.Context, op string, d time.Duration, err error) {
	m.observe(ctx, m.fsOps.WithLabelValues(m.opName(op), fsOutcome(err)), d)
}

// ObserveCommit records a Commit. It implements volume.Observer.
func (m *Metrics) ObserveCommit(ctx context.Context, d time.Duration, err error) {
	outcome := outcomeOK
	switch {
	case errors.Is(err, work.ErrSavedElsewhere):
		outcome = outcomeConflicted
	case err != nil:
		outcome = outcomeError
	}
	m.observe(ctx, m.commits.WithLabelValues(outcome), d)
}

// ObserveChunking records how long a file took to cut into chunks. It
// implements volume.Observer.
func (m *Metrics) ObserveChunking(ctx context.Context, d time.Duration) {
	m.observe(ctx, m.chunking, d)
}

// RetryHook returns a function that counts a chunk request tried again,
// for data.HTTPFetcher's OnRetry.
func (m *Metrics) RetryHook() func(upload bool) {
	down, up := m.transferRetries.WithLabelValues(download), m.transferRetries.WithLabelValues(upload)
	return func(isUpload bool) {
		if isUpload {
			up.Inc()
		} else {
			down.Inc()
		}
	}
}

// opName returns op in lower case, as WinFsp's operations are named in
// mixed case.
func (m *Metrics) opName(op string) string {
	if v, ok := m.opNames.Load(op); ok {
		return v.(string) // only strings are stored
	}
	lower := strings.ToLower(op)
	m.opNames.Store(op, lower)
	return lower
}

// fsOutcome classifies a file system operation's error. The end of a file
// isn't a failure, and "not found" is told apart, as lookups meet it as a
// matter of course.
func fsOutcome(err error) string {
	switch {
	case err == nil, errors.Is(err, io.EOF):
		return outcomeOK
	case errors.Is(err, fs.ErrNotExist):
		return outcomeNotFound
	}
	return outcomeError
}

// observe records d, with the trace and span it was part of as an
// exemplar if tracing is on. The labels' names and values stay within
// OpenMetrics' 128 characters: a label name of at most 64, a trace ID of
// 32, and span_id with its 16.
func (m *Metrics) observe(ctx context.Context, o prometheus.Observer, d time.Duration) {
	if sc := trace.SpanContextFromContext(ctx); sc.IsSampled() {
		if eo, ok := o.(prometheus.ExemplarObserver); ok {
			eo.ObserveWithExemplar(d.Seconds(), prometheus.Labels{m.exemplarLabel: sc.TraceID().String(), SpanIDLabel: sc.SpanID().String()})
			return
		}
	}
	o.Observe(d.Seconds())
}
