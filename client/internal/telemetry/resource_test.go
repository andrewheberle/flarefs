package telemetry

import (
	"bytes"
	"errors"
	"log/slog"
	"maps"
	"strings"
	"testing"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/sdk/resource"
)

func TestResource(t *testing.T) {
	id := Identity{Device: "d1", Volume: "home", Host: "pc1", Version: "v1.2.3"}
	defaults := map[string]string{
		"service.name":        "flarefs",
		"service.instance.id": "d1/home",
		"host.name":           "pc1",
		"service.version":     "v1.2.3",
	}
	with := func(changes map[string]string) map[string]string {
		m := maps.Clone(defaults)
		maps.Copy(m, changes)
		return m
	}
	tests := []struct {
		name    string
		env     map[string]string
		want    map[string]string
		wantErr bool
	}{
		{name: "the mount's", want: defaults},
		{
			name: "OTEL_RESOURCE_ATTRIBUTES wins",
			env:  map[string]string{"OTEL_RESOURCE_ATTRIBUTES": "service.instance.id=bench-a,deployment.environment=test"},
			want: with(map[string]string{"service.instance.id": "bench-a", "deployment.environment": "test"}),
		},
		{
			name: "OTEL_SERVICE_NAME wins",
			env:  map[string]string{"OTEL_SERVICE_NAME": "flarefs-bench"},
			want: with(map[string]string{"service.name": "flarefs-bench"}),
		},
		{
			// A pair without a value is an error, but the rest still
			// describe the mount.
			name:    "OTEL_RESOURCE_ATTRIBUTES that can't all be read",
			env:     map[string]string{"OTEL_RESOURCE_ATTRIBUTES": "broken"},
			want:    defaults,
			wantErr: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("OTEL_RESOURCE_ATTRIBUTES", "")
			t.Setenv("OTEL_SERVICE_NAME", "")
			for k, v := range tt.env {
				t.Setenv(k, v)
			}
			r, err := Resource(t.Context(), id)
			if (err != nil) != tt.wantErr {
				t.Fatalf("err = %v, want an error: %t", err, tt.wantErr)
			}
			if got := attributes(r); !maps.Equal(got, tt.want) {
				t.Errorf("attributes = %v, want %v", got, tt.want)
			}
		})
	}
}

// attributes returns r's attributes as strings, by key.
func attributes(r *resource.Resource) map[string]string {
	got := map[string]string{}
	for _, kv := range r.Attributes() {
		got[string(kv.Key)] = kv.Value.String()
	}
	return got
}

func TestLogErrors(t *testing.T) {
	var buf bytes.Buffer
	LogErrors(slog.New(slog.NewTextHandler(&buf, nil)))
	otel.Handle(errors.New("failed to upload metrics"))
	if out := buf.String(); !strings.Contains(out, "level=WARN") || !strings.Contains(out, "failed to upload metrics") {
		t.Errorf("log = %q, want a warning with the error", out)
	}
}
