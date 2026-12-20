// Package telemetry applies a Volume's Device settings (ADR 0029) to where
// a mount sends each OTLP signal, beside what the machine sets.
//
// A signal's endpoint and headers are one pair: a machine that sets either
// half for a signal, in the standard OTEL_EXPORTER_OTLP_* variables, uses
// neither half of the settings for it. So a Volume's credentials never go
// to a URL the machine chose, nor the machine's to one the server chose.
package telemetry

import (
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net/url"
	"slices"
	"strings"

	flarefsv1 "github.com/andrewheberle/flarefs/client/internal/gen/flarefs/v1"
)

// Signal is an OTLP signal.
type Signal int

// The OTLP signals.
const (
	Traces Signal = iota
	Metrics
	Logs
)

// name is the signal's name as the OTEL_EXPORTER_OTLP_<NAME>_* variables
// and the OTLP/HTTP paths give it, in lower case.
func (s Signal) name() string {
	switch s {
	case Traces:
		return "traces"
	case Metrics:
		return "metrics"
	case Logs:
		return "logs"
	}
	panic(fmt.Sprintf("telemetry: unknown signal %d", int(s)))
}

// String implements [fmt.Stringer].
func (s Signal) String() string { return s.name() }

// pairVars returns the variables that set either half of the signal's
// endpoint-and-headers pair on the machine.
func (s Signal) pairVars() []string {
	upper := strings.ToUpper(s.name())
	return []string{
		"OTEL_EXPORTER_OTLP_ENDPOINT",
		"OTEL_EXPORTER_OTLP_HEADERS",
		"OTEL_EXPORTER_OTLP_" + upper + "_ENDPOINT",
		"OTEL_EXPORTER_OTLP_" + upper + "_HEADERS",
	}
}

// MachineSetsPair reports whether the machine sets either half of signal's
// endpoint and headers, in the variables getenv reads.
func MachineSetsPair(getenv func(string) string, signal Signal) bool {
	for _, v := range signal.pairVars() {
		if strings.TrimSpace(getenv(v)) != "" {
			return true
		}
	}
	return false
}

// Destination is where a signal goes when the Device settings give its
// endpoint and headers.
type Destination struct {
	// URL is the signal's: the settings' endpoint with the signal's path,
	// such as v1/traces, added, as for OTEL_EXPORTER_OTLP_ENDPOINT.
	URL string
	// Headers go only to URL, and are never logged.
	Headers map[string]string
}

// LogValue implements [slog.LogValuer], giving the headers' names but
// never their values.
func (d Destination) LogValue() slog.Value {
	return slog.GroupValue(
		slog.String("url", d.URL),
		slog.Any("headers", slices.Sorted(maps.Keys(d.Headers))),
	)
}

// Pair returns where signal goes by the settings t: nil if the machine, as
// getenv reads it, sets either half of the signal's endpoint and headers,
// as then both are the machine's, or if t gives no endpoint. It returns an
// error if t's endpoint or headers aren't valid, as the settings cross a
// trust boundary; the error never holds a header value.
func Pair(getenv func(string) string, signal Signal, t *flarefsv1.TelemetrySettings) (*Destination, error) {
	if MachineSetsPair(getenv, signal) || t == nil || t.Endpoint == nil {
		return nil, nil
	}
	u, err := endpointURL(t.GetEndpoint())
	if err != nil {
		return nil, err
	}
	headers := make(map[string]string, len(t.GetHeaders()))
	for name, value := range t.GetHeaders() {
		if !isToken(name) {
			return nil, errors.New("the Device settings' endpoint has a header whose name isn't an HTTP token")
		}
		if !isHeaderValue(value) {
			// The name, but never the value.
			return nil, fmt.Errorf("the Device settings' header %q has a value that isn't visible ASCII", name)
		}
		headers[name] = value
	}
	return &Destination{URL: u.JoinPath("v1", signal.name()).String(), Headers: headers}, nil
}

// endpointURL parses an endpoint from the settings: an https URL with a
// host and no credentials, as the server checks it too.
func endpointURL(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil {
		// url's error quotes the URL, which isn't secret, as the server
		// keeps credentials out of it.
		return nil, fmt.Errorf("the Device settings' endpoint: %w", err)
	}
	if u.Scheme != "https" || u.Host == "" {
		return nil, errors.New("the Device settings' endpoint isn't an https URL")
	}
	if u.User != nil {
		return nil, errors.New("the Device settings' endpoint holds credentials")
	}
	return u, nil
}

// isToken says whether s is an HTTP token (RFC 9110), as a header's name
// must be.
func isToken(s string) bool {
	if s == "" {
		return false
	}
	for _, c := range []byte(s) {
		switch {
		case c >= '0' && c <= '9', c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z':
		case strings.IndexByte("!#$%&'*+-.^_`|~", c) >= 0:
		default:
			return false
		}
	}
	return true
}

// isHeaderValue says whether s is a header value the server accepts:
// visible ASCII and spaces, starting and ending with a visible character.
func isHeaderValue(s string) bool {
	if s == "" || s[0] == ' ' || s[len(s)-1] == ' ' {
		return false
	}
	for _, c := range []byte(s) {
		if c < 0x20 || c > 0x7e {
			return false
		}
	}
	return true
}
