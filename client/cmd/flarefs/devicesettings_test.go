package main

import (
	"bytes"
	"context"
	"encoding/pem"
	"errors"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	flarefsv1 "github.com/andrewheberle/flarefs/client/internal/gen/flarefs/v1"
	"github.com/andrewheberle/flarefs/client/internal/metrics"
	"github.com/andrewheberle/flarefs/client/internal/otlptest"
	"github.com/andrewheberle/flarefs/client/internal/session"
	"github.com/andrewheberle/flarefs/client/internal/tracing"
	"github.com/andrewheberle/flarefs/client/internal/volume"
	"google.golang.org/protobuf/proto"
)

// headerSecret is a header value in Device settings, which no log line may
// hold.
const headerSecret = "Bearer s3cret-in-settings"

// telemetrySettings returns Device settings with t as their telemetry.
func telemetrySettings(t *flarefsv1.TelemetrySettings) *flarefsv1.DeviceSettings {
	return &flarefsv1.DeviceSettings{Telemetry: t}
}

func TestDeviceTracing(t *testing.T) {
	local := &tracing.Options{MinDuration: tracing.DefaultMinDuration}
	everything := telemetrySettings(&flarefsv1.TelemetrySettings{
		Traces:             proto.Bool(true),
		Endpoint:           proto.String("https://otel.example.com"),
		Headers:            map[string]string{"Authorization": headerSecret},
		TraceMinDurationMs: proto.Uint32(50),
	})
	tests := []struct {
		name     string
		cfg      mountConfig
		env      map[string]string
		settings *flarefsv1.DeviceSettings
		// want is the tracing to start after Hello, or nil for none.
		want      *tracing.Options
		wantAttrs map[string]string
		wantErr   string
	}{
		{
			name:      "no settings and no local tracing",
			cfg:       mountConfig{traceMinDuration: tracing.DefaultMinDuration},
			wantAttrs: map[string]string{"traces": "off"},
		},
		{
			name:      "settings that turn tracing off",
			cfg:       mountConfig{traceMinDuration: tracing.DefaultMinDuration},
			settings:  telemetrySettings(&flarefsv1.TelemetrySettings{Traces: proto.Bool(false), Endpoint: proto.String("https://otel.example.com")}),
			wantAttrs: map[string]string{"traces": "off"},
		},
		{
			name:     "everything from the settings",
			cfg:      mountConfig{traceMinDuration: tracing.DefaultMinDuration},
			settings: everything,
			want: &tracing.Options{MinDuration: 50 * time.Millisecond, Endpoint: "https://otel.example.com/v1/traces",
				Headers: map[string]string{"Authorization": headerSecret}},
			wantAttrs: map[string]string{"traces": "device settings", "trace_min_duration": "device settings", "trace_endpoint": "device settings"},
		},
		{
			name:      "tracing started locally is left as it is",
			cfg:       mountConfig{trace: local, traceSet: true, traceMinDuration: tracing.DefaultMinDuration},
			settings:  everything,
			wantAttrs: map[string]string{"traces": "local", "trace_min_duration": "local", "trace_endpoint": "local"},
		},
		{
			name:      "a local trace file is left as it is",
			cfg:       mountConfig{trace: &tracing.Options{File: "-"}, traceMinDuration: tracing.DefaultMinDuration},
			settings:  everything,
			wantAttrs: map[string]string{"traces": "local", "trace_min_duration": "local", "trace_endpoint": "local"},
		},
		{
			name:      "tracing turned off locally",
			cfg:       mountConfig{traceSet: true, traceMinDuration: tracing.DefaultMinDuration},
			settings:  everything,
			wantAttrs: map[string]string{"traces": "local"},
		},
		{
			name:     "a local minimum duration",
			cfg:      mountConfig{traceMinDuration: time.Second, traceMinDurationSet: true},
			settings: everything,
			want: &tracing.Options{MinDuration: time.Second, Endpoint: "https://otel.example.com/v1/traces",
				Headers: map[string]string{"Authorization": headerSecret}},
			wantAttrs: map[string]string{"traces": "device settings", "trace_min_duration": "local", "trace_endpoint": "device settings"},
		},
		{
			name:      "settings with only the switch",
			cfg:       mountConfig{traceMinDuration: tracing.DefaultMinDuration},
			settings:  telemetrySettings(&flarefsv1.TelemetrySettings{Traces: proto.Bool(true)}),
			want:      &tracing.Options{MinDuration: tracing.DefaultMinDuration},
			wantAttrs: map[string]string{"traces": "device settings", "trace_min_duration": "local", "trace_endpoint": "local"},
		},
		{
			name:      "a local endpoint sends none of the settings' headers",
			cfg:       mountConfig{traceMinDuration: tracing.DefaultMinDuration},
			env:       map[string]string{"OTEL_EXPORTER_OTLP_ENDPOINT": "https://local.example.com"},
			settings:  everything,
			want:      &tracing.Options{MinDuration: 50 * time.Millisecond},
			wantAttrs: map[string]string{"traces": "device settings", "trace_min_duration": "device settings", "trace_endpoint": "local"},
		},
		{
			name:      "local headers use neither the settings' endpoint nor headers",
			cfg:       mountConfig{traceMinDuration: tracing.DefaultMinDuration},
			env:       map[string]string{"OTEL_EXPORTER_OTLP_TRACES_HEADERS": "x-key=local"},
			settings:  everything,
			want:      &tracing.Options{MinDuration: 50 * time.Millisecond},
			wantAttrs: map[string]string{"traces": "device settings", "trace_min_duration": "device settings", "trace_endpoint": "local"},
		},
		{
			name:      "ignored",
			cfg:       mountConfig{traceMinDuration: tracing.DefaultMinDuration, ignoreDeviceSettings: true},
			settings:  everything,
			wantAttrs: map[string]string{"device_settings": "ignored", "traces": "off"},
		},
		{
			name:      "ignored, with local tracing",
			cfg:       mountConfig{trace: local, traceSet: true, traceMinDuration: tracing.DefaultMinDuration, ignoreDeviceSettings: true},
			settings:  everything,
			wantAttrs: map[string]string{"device_settings": "ignored", "traces": "local", "trace_min_duration": "local", "trace_endpoint": "local"},
		},
		{
			name:      "trace-names starts no tracing from the settings",
			cfg:       mountConfig{traceMinDuration: tracing.DefaultMinDuration, names: true},
			settings:  everything,
			wantAttrs: map[string]string{"traces": "off"},
			wantErr:   "--trace-names",
		},
		{
			name:      "trace-names, with settings that don't turn tracing on",
			cfg:       mountConfig{traceMinDuration: tracing.DefaultMinDuration, names: true},
			settings:  telemetrySettings(&flarefsv1.TelemetrySettings{Metrics: proto.Bool(true)}),
			wantAttrs: map[string]string{"traces": "off"},
		},
		{
			name:      "trace-names, with tracing started locally",
			cfg:       mountConfig{trace: local, traceSet: true, traceMinDuration: tracing.DefaultMinDuration, names: true},
			settings:  everything,
			wantAttrs: map[string]string{"traces": "local", "trace_min_duration": "local", "trace_endpoint": "local"},
		},
		{
			name: "an endpoint that isn't valid",
			cfg:  mountConfig{traceMinDuration: tracing.DefaultMinDuration},
			settings: telemetrySettings(&flarefsv1.TelemetrySettings{Traces: proto.Bool(true), Endpoint: proto.String("http://otel.example.com"),
				Headers: map[string]string{"Authorization": headerSecret}}),
			wantAttrs: map[string]string{"traces": "off"},
			wantErr:   "https",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, attrs, err := deviceTracing(tt.cfg, tt.settings, func(k string) string { return tt.env[k] })
			if tt.wantErr == "" && err != nil {
				t.Fatal(err)
			}
			if tt.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tt.wantErr)) {
				t.Fatalf("err = %v, want one containing %q", err, tt.wantErr)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("tracing = %+v, want %+v", got, tt.want)
			}
			gotAttrs := map[string]string{}
			for _, a := range attrs {
				gotAttrs[a.Key] = a.Value.String()
			}
			if !maps.Equal(gotAttrs, tt.wantAttrs) {
				t.Errorf("attributes = %v, want %v", gotAttrs, tt.wantAttrs)
			}
		})
	}
}

func TestFirstHelloKeepsTheFirstSettings(t *testing.T) {
	first := telemetrySettings(&flarefsv1.TelemetrySettings{Traces: proto.Bool(true)})
	later := telemetrySettings(&flarefsv1.TelemetrySettings{Traces: proto.Bool(false)})
	tests := []struct {
		name   string
		hellos []session.Info
		want   *flarefsv1.DeviceSettings
	}{
		{name: "no Hello", want: nil},
		{name: "one Hello", hellos: []session.Info{{DeviceSettings: first}}, want: first},
		{name: "a reconnect's settings are ignored", hellos: []session.Info{{DeviceSettings: first}, {DeviceSettings: later}}, want: first},
		{name: "a resumed Session's settings are ignored", hellos: []session.Info{{DeviceSettings: first}, {DeviceSettings: later, Resumed: true}}, want: first},
		{name: "a first Hello without settings", hellos: []session.Info{{}, {DeviceSettings: later}}, want: nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var passed int
			f := &firstHello{next: func(session.Info) { passed++ }}
			for _, h := range tt.hellos {
				f.hello(h)
			}
			if got := f.deviceSettings(); got != tt.want {
				t.Errorf("settings = %v, want %v", got, tt.want)
			}
			if passed != len(tt.hellos) {
				t.Errorf("%d Hellos passed on, want %d", passed, len(tt.hellos))
			}
		})
	}
}

func TestRunMountAppliesDeviceSettings(t *testing.T) {
	settings := telemetrySettings(&flarefsv1.TelemetrySettings{
		Traces: proto.Bool(true),
		// Nothing listens there, and nothing is sent, as the mount makes
		// no span.
		Endpoint:           proto.String("https://127.0.0.1:9"),
		Headers:            map[string]string{"Authorization": headerSecret},
		TraceMinDurationMs: proto.Uint32(0),
	})
	tests := []struct {
		name        string
		flags       []string
		config      string
		wantTracing bool
		wantAttrs   []string
	}{
		{
			name:        "applied",
			wantTracing: true,
			wantAttrs:   []string{"traces=\"device settings\"", "trace_endpoint=\"device settings\""},
		},
		{
			name:      "ignored by a flag",
			flags:     []string{"--ignore-device-settings"},
			wantAttrs: []string{"device_settings=ignored", "traces=off"},
		},
		{
			name:      "ignored in the config file",
			config:    "{\"volumes\": {\"home\": {\"ignore-device-settings\": true}}}",
			wantAttrs: []string{"device_settings=ignored", "traces=off"},
		},
		{
			name:      "tracing turned off by a flag",
			flags:     []string{"--trace=false"},
			wantAttrs: []string{"traces=local"},
		},
		{
			name:      "tracing turned off in the config file",
			config:    "{\"volumes\": {\"home\": {\"trace\": false}}}",
			wantAttrs: []string{"traces=local"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stderr bytes.Buffer
			env := fakeEnv(true, &stderr)
			env.userCacheDir = func() (string, error) { return t.TempDir(), nil }
			dir := t.TempDir()
			env.userConfigDir = func() (string, error) { return dir, nil }
			if tt.config != "" {
				path := filepath.Join(dir, "flarefs", configFileName)
				if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(tt.config), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			env.newDialer = func(mountConfig) session.Dialer { return &helloDialer{settings: settings} }
			var tracingOn bool
			var mounted mountConfig
			env.serve = func(_ context.Context, cfg mountConfig, _ *volume.Volume, logger *slog.Logger, _ opObserver) error {
				tracingOn = tracing.Enabled()
				mounted = cfg
				// As the adapters log it.
				logger.Info("mounted", cfg.deviceAttrs()...)
				return errNotImplemented
			}
			args := append([]string{"mount", "https://flarefs.example.com", "home", "/mnt", "--log-level", "debug"}, tt.flags...)
			if err := run(t.Context(), args, env); !errors.Is(err, errNotImplemented) {
				t.Fatalf("err = %v, want %v", err, errNotImplemented)
			}
			if tracing.Enabled() {
				t.Error("tracing is still on after the mount ended")
			}
			if tracingOn != tt.wantTracing {
				t.Errorf("tracing on = %v, want %v", tracingOn, tt.wantTracing)
			}
			if mounted.device == "" {
				t.Error("the mount has no Device ID for its mounted line")
			}
			log := stderr.String()
			line := ""
			for l := range strings.Lines(log) {
				if strings.Contains(l, "msg=mounted") {
					line = l
				}
			}
			if !strings.Contains(line, "device="+mounted.device) {
				t.Errorf("the mounted line doesn't name the Device %s: %s", mounted.device, line)
			}
			for _, want := range tt.wantAttrs {
				if !strings.Contains(line, want) {
					t.Errorf("the mounted line doesn't say %s: %s", want, line)
				}
			}
			if strings.Contains(log, "s3cret") {
				t.Errorf("the log holds a header value:\n%s", log)
			}
		})
	}
}

func TestDeviceMetrics(t *testing.T) {
	everything := telemetrySettings(&flarefsv1.TelemetrySettings{
		Metrics:  proto.Bool(true),
		Endpoint: proto.String("https://otel.example.com"),
		Headers:  map[string]string{"Authorization": headerSecret},
	})
	tests := []struct {
		name     string
		cfg      mountConfig
		env      map[string]string
		settings *flarefsv1.DeviceSettings
		// want is the push to start after Hello, or nil for none.
		want      *metrics.PushOptions
		wantAttrs map[string]string
		wantErr   string
	}{
		{
			name:      "no settings and no local push",
			wantAttrs: map[string]string{"metrics": "off"},
		},
		{
			name:      "settings that leave metrics off",
			settings:  telemetrySettings(&flarefsv1.TelemetrySettings{Traces: proto.Bool(true), Endpoint: proto.String("https://otel.example.com")}),
			wantAttrs: map[string]string{"metrics": "off"},
		},
		{
			name:     "everything from the settings",
			settings: everything,
			want: &metrics.PushOptions{Endpoint: "https://otel.example.com/v1/metrics",
				Headers: map[string]string{"Authorization": headerSecret}},
			wantAttrs: map[string]string{"metrics": "device settings", "metrics_endpoint": "device settings"},
		},
		{
			name:      "a local push wins",
			cfg:       mountConfig{metrics: true, metricsSet: true},
			settings:  everything,
			wantAttrs: map[string]string{"metrics": "local", "metrics_endpoint": "local"},
		},
		{
			name:      "a push turned off locally",
			cfg:       mountConfig{metricsSet: true},
			settings:  everything,
			wantAttrs: map[string]string{"metrics": "local"},
		},
		{
			name:      "settings with only the switch",
			settings:  telemetrySettings(&flarefsv1.TelemetrySettings{Metrics: proto.Bool(true)}),
			want:      &metrics.PushOptions{},
			wantAttrs: map[string]string{"metrics": "device settings", "metrics_endpoint": "local"},
		},
		{
			name:      "a local endpoint sends none of the settings' headers",
			env:       map[string]string{"OTEL_EXPORTER_OTLP_ENDPOINT": "https://local.example.com"},
			settings:  everything,
			want:      &metrics.PushOptions{},
			wantAttrs: map[string]string{"metrics": "device settings", "metrics_endpoint": "local"},
		},
		{
			name:      "local metrics headers use neither the settings' endpoint nor headers",
			env:       map[string]string{"OTEL_EXPORTER_OTLP_METRICS_HEADERS": "x-key=local"},
			settings:  everything,
			want:      &metrics.PushOptions{},
			wantAttrs: map[string]string{"metrics": "device settings", "metrics_endpoint": "local"},
		},
		{
			name:     "a local traces endpoint leaves metrics the settings' pair",
			env:      map[string]string{"OTEL_EXPORTER_OTLP_TRACES_ENDPOINT": "https://local.example.com/v1/traces"},
			settings: everything,
			want: &metrics.PushOptions{Endpoint: "https://otel.example.com/v1/metrics",
				Headers: map[string]string{"Authorization": headerSecret}},
			wantAttrs: map[string]string{"metrics": "device settings", "metrics_endpoint": "device settings"},
		},
		{
			name:      "ignored",
			cfg:       mountConfig{ignoreDeviceSettings: true},
			settings:  everything,
			wantAttrs: map[string]string{"metrics": "off"},
		},
		{
			name:      "ignored, with a local push",
			cfg:       mountConfig{metrics: true, metricsSet: true, ignoreDeviceSettings: true},
			settings:  everything,
			wantAttrs: map[string]string{"metrics": "local", "metrics_endpoint": "local"},
		},
		{
			name:     "trace-names has no bearing",
			cfg:      mountConfig{names: true},
			settings: everything,
			want: &metrics.PushOptions{Endpoint: "https://otel.example.com/v1/metrics",
				Headers: map[string]string{"Authorization": headerSecret}},
			wantAttrs: map[string]string{"metrics": "device settings", "metrics_endpoint": "device settings"},
		},
		{
			name: "an endpoint that isn't valid",
			settings: telemetrySettings(&flarefsv1.TelemetrySettings{Metrics: proto.Bool(true), Endpoint: proto.String("http://otel.example.com"),
				Headers: map[string]string{"Authorization": headerSecret}}),
			wantAttrs: map[string]string{"metrics": "off"},
			wantErr:   "https",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, attrs, err := deviceMetrics(tt.cfg, tt.settings, func(k string) string { return tt.env[k] })
			if tt.wantErr == "" && err != nil {
				t.Fatal(err)
			}
			if tt.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tt.wantErr)) {
				t.Fatalf("err = %v, want one containing %q", err, tt.wantErr)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("push = %+v, want %+v", got, tt.want)
			}
			gotAttrs := map[string]string{}
			for _, a := range attrs {
				gotAttrs[a.Key] = a.Value.String()
			}
			if !maps.Equal(gotAttrs, tt.wantAttrs) {
				t.Errorf("attributes = %v, want %v", gotAttrs, tt.wantAttrs)
			}
		})
	}
}

// metricsEnv clears the OTEL_* variables a metrics push reads, so a test
// sets only those it means to, and keeps timed exports from running.
func metricsEnv(t *testing.T) {
	t.Helper()
	for _, v := range []string{
		"OTEL_EXPORTER_OTLP_ENDPOINT", "OTEL_EXPORTER_OTLP_HEADERS",
		"OTEL_EXPORTER_OTLP_METRICS_ENDPOINT", "OTEL_EXPORTER_OTLP_METRICS_HEADERS",
		"OTEL_RESOURCE_ATTRIBUTES", "OTEL_SERVICE_NAME",
	} {
		t.Setenv(v, "")
	}
	t.Setenv("OTEL_METRIC_EXPORT_INTERVAL", "3600000")
}

func TestRunMountPushesMetricsFromDeviceSettings(t *testing.T) {
	tests := []struct {
		name  string
		flags []string
		// local sends the machine's push to its own receiver.
		local        bool
		wantSettings bool
		wantLocal    bool
		wantAttrs    []string
	}{
		{
			name:         "applied after the first Hello",
			wantSettings: true,
			wantAttrs:    []string{"metrics=\"device settings\"", "metrics_endpoint=\"device settings\""},
		},
		{
			name:      "a local push wins",
			flags:     []string{"--metrics"},
			local:     true,
			wantLocal: true,
			wantAttrs: []string{"metrics=local", "metrics_endpoint=local"},
		},
		{
			name:      "turned off by a flag",
			flags:     []string{"--metrics=false"},
			wantAttrs: []string{"metrics=local"},
		},
		{
			name:      "ignored",
			flags:     []string{"--ignore-device-settings"},
			wantAttrs: []string{"device_settings=ignored", "metrics=off"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			metricsEnv(t)
			remote := otlptest.NewTLS(t)
			local := otlptest.New(t)
			if tt.local {
				t.Setenv("OTEL_EXPORTER_OTLP_METRICS_ENDPOINT", local.URL())
			}
			// The settings' endpoint is https, so the client trusts the
			// receiver's certificate, as OTEL_EXPORTER_OTLP_CERTIFICATE says.
			cert := filepath.Join(t.TempDir(), "ca.pem")
			if err := os.WriteFile(cert, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: remote.Server.Certificate().Raw}), 0o600); err != nil {
				t.Fatal(err)
			}
			settings := telemetrySettings(&flarefsv1.TelemetrySettings{
				Metrics:  proto.Bool(true),
				Endpoint: proto.String(remote.Server.URL),
				Headers:  map[string]string{"Authorization": headerSecret},
			})
			var stderr bytes.Buffer
			env := fakeEnv(true, &stderr)
			env.getenv = func(k string) string {
				if k == "OTEL_EXPORTER_OTLP_CERTIFICATE" {
					return cert
				}
				return os.Getenv(k)
			}
			env.userCacheDir = func() (string, error) { return t.TempDir(), nil }
			env.newDialer = func(mountConfig) session.Dialer { return &helloDialer{settings: settings} }
			var mounted mountConfig
			var beforeUnmount int
			env.serve = func(_ context.Context, cfg mountConfig, _ *volume.Volume, logger *slog.Logger, _ opObserver) error {
				mounted = cfg
				beforeUnmount = len(remote.Requests()) + len(local.Requests())
				logger.Info("mounted", cfg.deviceAttrs()...)
				return errNotImplemented
			}
			args := append([]string{"mount", "https://flarefs.example.com", "home", "/mnt"}, tt.flags...)
			if err := run(t.Context(), args, env); !errors.Is(err, errNotImplemented) {
				t.Fatalf("err = %v, want %v", err, errNotImplemented)
			}
			if beforeUnmount != 0 {
				t.Errorf("%d exports before the unmount, want none before the last", beforeUnmount)
			}
			if got := len(remote.Requests()) > 0; got != tt.wantSettings {
				t.Errorf("pushed to the settings' endpoint %v, want %v", got, tt.wantSettings)
			}
			if got := len(local.Requests()) > 0; got != tt.wantLocal {
				t.Errorf("pushed to the machine's endpoint %v, want %v", got, tt.wantLocal)
			}
			if tt.wantSettings {
				if got := remote.Headers()[0].Get("Authorization"); got != headerSecret {
					t.Errorf("Authorization = %q, want the settings' header", got)
				}
				if got := remote.Resource()["service.instance.id"]; got != mounted.device+"/home" {
					t.Errorf("service.instance.id = %q, want %s/home", got, mounted.device)
				}
			}
			if tt.wantLocal && len(local.Headers()[0].Values("Authorization")) != 0 {
				t.Error("the machine's endpoint got the settings' header")
			}
			log := stderr.String()
			line := ""
			for l := range strings.Lines(log) {
				if strings.Contains(l, "msg=mounted") {
					line = l
				}
			}
			for _, want := range tt.wantAttrs {
				if !strings.Contains(line, want) {
					t.Errorf("the mounted line doesn't say %s: %s", want, line)
				}
			}
			if strings.Contains(log, "s3cret") {
				t.Errorf("the log holds a header value:\n%s", log)
			}
		})
	}
}
