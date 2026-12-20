package telemetry

import (
	"maps"
	"strings"
	"testing"

	flarefsv1 "github.com/andrewheberle/flarefs/client/internal/gen/flarefs/v1"
	"google.golang.org/protobuf/proto"
)

// secret is a header value, which no error may hold.
const secret = "Bearer s3cret-value"

func TestPair(t *testing.T) {
	withEndpoint := func(endpoint string, headers map[string]string) *flarefsv1.TelemetrySettings {
		return &flarefsv1.TelemetrySettings{Endpoint: proto.String(endpoint), Headers: headers}
	}
	auth := map[string]string{"Authorization": secret}
	tests := []struct {
		name     string
		env      map[string]string
		signal   Signal
		settings *flarefsv1.TelemetrySettings
		want     *Destination
		wantErr  string
	}{
		{
			name:     "the settings' endpoint and headers",
			signal:   Traces,
			settings: withEndpoint("https://otel.example.com", auth),
			want:     &Destination{URL: "https://otel.example.com/v1/traces", Headers: auth},
		},
		{
			name:     "an endpoint with a path",
			signal:   Traces,
			settings: withEndpoint("https://otel.example.com/otlp", nil),
			want:     &Destination{URL: "https://otel.example.com/otlp/v1/traces", Headers: map[string]string{}},
		},
		{
			name:     "an endpoint ending in a slash",
			signal:   Metrics,
			settings: withEndpoint("https://otel.example.com/otlp/", nil),
			want:     &Destination{URL: "https://otel.example.com/otlp/v1/metrics", Headers: map[string]string{}},
		},
		{
			name:     "no settings",
			signal:   Traces,
			settings: nil,
		},
		{
			name:     "settings with no endpoint",
			signal:   Traces,
			settings: &flarefsv1.TelemetrySettings{Traces: proto.Bool(true)},
		},
		{
			name:     "a local endpoint sends none of the settings' headers",
			env:      map[string]string{"OTEL_EXPORTER_OTLP_ENDPOINT": "https://local.example.com"},
			signal:   Traces,
			settings: withEndpoint("https://otel.example.com", auth),
		},
		{
			name:     "local headers use neither the settings' endpoint nor headers",
			env:      map[string]string{"OTEL_EXPORTER_OTLP_HEADERS": "x-key=local"},
			signal:   Traces,
			settings: withEndpoint("https://otel.example.com", auth),
		},
		{
			name:     "a local endpoint for traces",
			env:      map[string]string{"OTEL_EXPORTER_OTLP_TRACES_ENDPOINT": "https://local.example.com/v1/traces"},
			signal:   Traces,
			settings: withEndpoint("https://otel.example.com", auth),
		},
		{
			name:     "local headers for traces",
			env:      map[string]string{"OTEL_EXPORTER_OTLP_TRACES_HEADERS": "x-key=local"},
			signal:   Traces,
			settings: withEndpoint("https://otel.example.com", auth),
		},
		{
			name:     "a local endpoint for another signal",
			env:      map[string]string{"OTEL_EXPORTER_OTLP_METRICS_ENDPOINT": "https://local.example.com/v1/metrics"},
			signal:   Traces,
			settings: withEndpoint("https://otel.example.com", auth),
			want:     &Destination{URL: "https://otel.example.com/v1/traces", Headers: auth},
		},
		{
			name:     "a local endpoint for this other signal",
			env:      map[string]string{"OTEL_EXPORTER_OTLP_LOGS_ENDPOINT": "https://local.example.com/v1/logs"},
			signal:   Logs,
			settings: withEndpoint("https://otel.example.com", auth),
		},
		{
			name:     "a blank variable isn't set",
			env:      map[string]string{"OTEL_EXPORTER_OTLP_ENDPOINT": " "},
			signal:   Traces,
			settings: withEndpoint("https://otel.example.com", auth),
			want:     &Destination{URL: "https://otel.example.com/v1/traces", Headers: auth},
		},
		{
			name:     "an http endpoint",
			signal:   Traces,
			settings: withEndpoint("http://otel.example.com", auth),
			wantErr:  "isn't an https URL",
		},
		{
			name:     "an endpoint with credentials",
			signal:   Traces,
			settings: withEndpoint("https://user:pass@otel.example.com", nil),
			wantErr:  "holds credentials",
		},
		{
			name:     "a header name that isn't a token",
			signal:   Traces,
			settings: withEndpoint("https://otel.example.com", map[string]string{"bad name": secret}),
			wantErr:  "isn't an HTTP token",
		},
		{
			name:     "a header value with a line break",
			signal:   Traces,
			settings: withEndpoint("https://otel.example.com", map[string]string{"Authorization": secret + "\r\nX-Other: 1"}),
			wantErr:  "Authorization",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Pair(func(k string) string { return tt.env[k] }, tt.signal, tt.settings)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("err = %v, want one containing %q", err, tt.wantErr)
				}
				if strings.Contains(err.Error(), "s3cret") {
					t.Errorf("the error holds a header value: %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			switch {
			case tt.want == nil && got != nil:
				t.Fatalf("Pair = %+v, want nil", got.LogValue())
			case tt.want != nil && got == nil:
				t.Fatalf("Pair = nil, want %+v", tt.want.LogValue())
			case tt.want != nil && (got.URL != tt.want.URL || !maps.Equal(got.Headers, tt.want.Headers)):
				t.Fatalf("Pair = %v, want %v", got.LogValue(), tt.want.LogValue())
			}
		})
	}
}

func TestDestinationLogValueHidesHeaderValues(t *testing.T) {
	d := Destination{URL: "https://otel.example.com/v1/traces", Headers: map[string]string{"Authorization": secret}}
	got := d.LogValue().String()
	if strings.Contains(got, "s3cret") {
		t.Errorf("LogValue = %s, which holds a header value", got)
	}
	if !strings.Contains(got, "Authorization") {
		t.Errorf("LogValue = %s, without the header's name", got)
	}
}
