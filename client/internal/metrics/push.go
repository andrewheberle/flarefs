package metrics

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"

	"github.com/andrewheberle/flarefs/client/internal/telemetry"
	"github.com/prometheus/client_golang/prometheus"
	dto "github.com/prometheus/client_model/go"
	otelprom "go.opentelemetry.io/contrib/bridges/prometheus"
	"go.opentelemetry.io/otel/exporters/otlp/otlpmetric/otlpmetrichttp"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/resource"
	"google.golang.org/protobuf/proto"
)

// otlpTraceIDLabel is the exemplar label OpenTelemetry's Prometheus bridge
// reads a trace ID from.
const otlpTraceIDLabel = "trace_id"

// PushOptions configures [Metrics.Push].
type PushOptions struct {
	// Endpoint, if set, is the URL metrics go to over OTLP/HTTP, with
	// Headers, in place of the endpoint and headers the OTEL_EXPORTER_OTLP_*
	// variables give, as from a Volume's Device settings (ADR 0029).
	Endpoint string
	// Headers go only to Endpoint, and are never logged.
	Headers map[string]string
	// HTTPClient, if set, sends metrics to Endpoint, in place of the client
	// the OTEL_EXPORTER_OTLP_* variables configure.
	HTTPClient *http.Client
	// Resource describes the mount, as its traces' does; nil is the SDK's
	// default.
	Resource *resource.Resource
	// Logger, if set, is told of failures to export.
	Logger *slog.Logger
}

// Push pushes the metrics over OTLP/HTTP, from the same registry the
// Prometheus endpoint serves, so every series keeps its name and labels.
// The OTEL_EXPORTER_OTLP_* variables configure the exporter, and
// OTEL_METRIC_EXPORT_INTERVAL how often it sends, 60 s by default.
// Counters and histograms are sent as running totals since the mount
// started. It returns a function that sends the metrics a last time and
// stops.
func (m *Metrics) Push(ctx context.Context, opts PushOptions) (shutdown func(context.Context) error, err error) {
	var options []otlpmetrichttp.Option
	if opts.Endpoint != "" {
		options = append(options, otlpmetrichttp.WithEndpointURL(opts.Endpoint), otlpmetrichttp.WithHeaders(opts.Headers))
		if opts.HTTPClient != nil {
			options = append(options, otlpmetrichttp.WithHTTPClient(opts.HTTPClient))
		}
	}
	exporter, err := otlpmetrichttp.New(ctx, options...)
	if err != nil {
		return nil, fmt.Errorf("creating the OTLP metric exporter: %w", err)
	}
	if opts.Logger != nil {
		telemetry.LogErrors(opts.Logger)
	}
	producer := otelprom.NewMetricProducer(otelprom.WithGatherer(exemplarGatherer{g: m.reg, label: m.exemplarLabel}))
	providerOpts := []sdkmetric.Option{
		sdkmetric.WithReader(sdkmetric.NewPeriodicReader(exporter, sdkmetric.WithProducer(producer))),
	}
	if opts.Resource != nil {
		providerOpts = append(providerOpts, sdkmetric.WithResource(opts.Resource))
	}
	provider := sdkmetric.NewMeterProvider(providerOpts...)
	return func(ctx context.Context) error {
		// The periodic reader sends what it has a last time as it stops.
		if err := provider.Shutdown(ctx); err != nil {
			return fmt.Errorf("stopping the metrics push: %w", err)
		}
		return nil
	}, nil
}

// exemplarGatherer gathers from g, with each exemplar's trace ID moved from
// label to the label the Prometheus bridge reads, so OTLP exemplars carry
// real trace IDs whatever --metrics-exemplar-label names.
type exemplarGatherer struct {
	g     prometheus.Gatherer
	label string
}

// Gather implements [prometheus.Gatherer].
func (e exemplarGatherer) Gather() ([]*dto.MetricFamily, error) {
	families, err := e.g.Gather()
	if e.label == otlpTraceIDLabel {
		return families, err
	}
	for _, f := range families {
		for _, s := range f.GetMetric() {
			if c := s.GetCounter(); c != nil && c.Exemplar != nil {
				c.Exemplar = e.rename(c.Exemplar)
			}
			h := s.GetHistogram()
			if h == nil {
				continue
			}
			for _, b := range h.GetBucket() {
				if b.Exemplar != nil {
					b.Exemplar = e.rename(b.Exemplar)
				}
			}
			if len(h.Exemplars) > 0 {
				renamed := make([]*dto.Exemplar, len(h.Exemplars))
				for i, x := range h.Exemplars {
					renamed[i] = e.rename(x)
				}
				h.Exemplars = renamed
			}
		}
	}
	return families, err
}

// rename returns a copy of x with its trace ID under the label the bridge
// reads. It copies, as the registry may hand out the exemplars it keeps.
func (e exemplarGatherer) rename(x *dto.Exemplar) *dto.Exemplar {
	c, ok := proto.Clone(x).(*dto.Exemplar)
	if !ok {
		return x
	}
	for _, l := range c.GetLabel() {
		if l.GetName() == e.label {
			l.Name = proto.String(otlpTraceIDLabel)
		}
	}
	return c
}
