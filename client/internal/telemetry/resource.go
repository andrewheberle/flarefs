package telemetry

import (
	"context"
	"fmt"
	"log/slog"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/sdk/resource"
)

// Identity says which mount telemetry comes from.
type Identity struct {
	// Device is the Device ID the mount's Hello names.
	Device string
	// Volume is the mounted Volume's ID.
	Volume string
	// Host is the machine's name.
	Host string
	// Version is the client's.
	Version string
}

// Resource returns the resource a mount's traces and metrics share:
// service.name flarefs, service.instance.id <Device ID>/<volume>, so two
// mounts of one Volume on one machine stay apart, host.name and
// service.version. OTEL_SERVICE_NAME and OTEL_RESOURCE_ATTRIBUTES, as the
// SDK reads them, win over these. An error says the variables couldn't all
// be read; the resource it comes with still holds the rest.
func Resource(ctx context.Context, id Identity) (*resource.Resource, error) {
	r, err := resource.New(ctx,
		resource.WithAttributes(
			attribute.String("service.name", "flarefs"),
			attribute.String("service.instance.id", id.Device+"/"+id.Volume),
			attribute.String("host.name", id.Host),
			attribute.String("service.version", id.Version),
		),
		// Last, so the environment wins.
		resource.WithFromEnv(),
	)
	if err != nil {
		return r, fmt.Errorf("reading the telemetry resource: %w", err)
	}
	return r, nil
}

// LogErrors sends the errors OpenTelemetry reports, such as a failed
// export of spans or metrics, to logger.
func LogErrors(logger *slog.Logger) {
	otel.SetErrorHandler(otel.ErrorHandlerFunc(func(err error) {
		logger.Warn("exporting telemetry", slog.Any("err", err))
	}))
}
