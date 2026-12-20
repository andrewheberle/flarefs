package main

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	flarefsv1 "github.com/andrewheberle/flarefs/client/internal/gen/flarefs/v1"
	"github.com/andrewheberle/flarefs/client/internal/logattr"
	"github.com/andrewheberle/flarefs/client/internal/logpush"
	"github.com/andrewheberle/flarefs/client/internal/otlptest"
	"github.com/andrewheberle/flarefs/client/internal/session"
	"github.com/andrewheberle/flarefs/client/internal/tracing"
	"github.com/andrewheberle/flarefs/client/internal/volume"
	"google.golang.org/protobuf/proto"
)

func TestDeviceLogs(t *testing.T) {
	everything := telemetrySettings(&flarefsv1.TelemetrySettings{
		Logs:     proto.Bool(true),
		Endpoint: proto.String("https://otel.example.com"),
		Headers:  map[string]string{"Authorization": headerSecret},
	})
	fromSettings := &logpush.Options{Endpoint: "https://otel.example.com/v1/logs",
		Headers: map[string]string{"Authorization": headerSecret}}
	tests := []struct {
		name     string
		cfg      mountConfig
		env      map[string]string
		settings *flarefsv1.DeviceSettings
		// want is the push to start after Hello, or nil for none.
		want      *logpush.Options
		wantAttrs map[string]string
		wantErr   string
	}{
		{
			name:      "no settings and no local push",
			wantAttrs: map[string]string{"logs": "off"},
		},
		{
			name:      "settings that leave logs off",
			settings:  telemetrySettings(&flarefsv1.TelemetrySettings{Metrics: proto.Bool(true), Endpoint: proto.String("https://otel.example.com")}),
			wantAttrs: map[string]string{"logs": "off"},
		},
		{
			name:      "everything from the settings",
			settings:  everything,
			want:      fromSettings,
			wantAttrs: map[string]string{"logs": "device settings", "logs_endpoint": "device settings"},
		},
		{
			name:      "a local push wins",
			cfg:       mountConfig{logs: true, logsSet: true},
			settings:  everything,
			wantAttrs: map[string]string{"logs": "local", "logs_endpoint": "local"},
		},
		{
			name:      "a push turned off locally",
			cfg:       mountConfig{logsSet: true},
			settings:  everything,
			wantAttrs: map[string]string{"logs": "local"},
		},
		{
			name:      "settings with only the switch",
			settings:  telemetrySettings(&flarefsv1.TelemetrySettings{Logs: proto.Bool(true)}),
			want:      &logpush.Options{},
			wantAttrs: map[string]string{"logs": "device settings", "logs_endpoint": "local"},
		},
		{
			name:      "a local endpoint sends none of the settings' headers",
			env:       map[string]string{"OTEL_EXPORTER_OTLP_ENDPOINT": "https://local.example.com"},
			settings:  everything,
			want:      &logpush.Options{},
			wantAttrs: map[string]string{"logs": "device settings", "logs_endpoint": "local"},
		},
		{
			name:      "a local logs endpoint",
			env:       map[string]string{"OTEL_EXPORTER_OTLP_LOGS_ENDPOINT": "https://local.example.com/v1/logs"},
			settings:  everything,
			want:      &logpush.Options{},
			wantAttrs: map[string]string{"logs": "device settings", "logs_endpoint": "local"},
		},
		{
			name:      "local logs headers use neither the settings' endpoint nor headers",
			env:       map[string]string{"OTEL_EXPORTER_OTLP_LOGS_HEADERS": "x-key=local"},
			settings:  everything,
			want:      &logpush.Options{},
			wantAttrs: map[string]string{"logs": "device settings", "logs_endpoint": "local"},
		},
		{
			name:      "a local metrics endpoint leaves logs the settings' pair",
			env:       map[string]string{"OTEL_EXPORTER_OTLP_METRICS_ENDPOINT": "https://local.example.com/v1/metrics"},
			settings:  everything,
			want:      fromSettings,
			wantAttrs: map[string]string{"logs": "device settings", "logs_endpoint": "device settings"},
		},
		{
			name:      "ignored",
			cfg:       mountConfig{ignoreDeviceSettings: true},
			settings:  everything,
			wantAttrs: map[string]string{"logs": "off"},
		},
		{
			name:      "ignored, with a local push",
			cfg:       mountConfig{logs: true, logsSet: true, ignoreDeviceSettings: true},
			settings:  everything,
			wantAttrs: map[string]string{"logs": "local", "logs_endpoint": "local"},
		},
		{
			name:      "trace-names starts no push from the settings",
			cfg:       mountConfig{names: true},
			settings:  everything,
			wantAttrs: map[string]string{"logs": "off"},
			wantErr:   "--trace-names",
		},
		{
			name:      "trace-names, with settings that don't turn logs on",
			cfg:       mountConfig{names: true},
			settings:  telemetrySettings(&flarefsv1.TelemetrySettings{Traces: proto.Bool(true)}),
			wantAttrs: map[string]string{"logs": "off"},
		},
		{
			name:      "trace-names, with a local push",
			cfg:       mountConfig{names: true, logs: true, logsSet: true},
			settings:  everything,
			wantAttrs: map[string]string{"logs": "local", "logs_endpoint": "local"},
		},
		{
			name: "an endpoint that isn't valid",
			settings: telemetrySettings(&flarefsv1.TelemetrySettings{Logs: proto.Bool(true), Endpoint: proto.String("http://otel.example.com"),
				Headers: map[string]string{"Authorization": headerSecret}}),
			wantAttrs: map[string]string{"logs": "off"},
			wantErr:   "https",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, attrs, err := deviceLogs(tt.cfg, tt.settings, func(k string) string { return tt.env[k] })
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

// logsEnv clears the OTEL_* variables a logs push reads, so a test sets
// only those it means to, and keeps timed exports from running, so records
// go only as the mount ends.
func logsEnv(t *testing.T) {
	t.Helper()
	for _, v := range []string{
		"OTEL_EXPORTER_OTLP_ENDPOINT", "OTEL_EXPORTER_OTLP_HEADERS",
		"OTEL_EXPORTER_OTLP_LOGS_ENDPOINT", "OTEL_EXPORTER_OTLP_LOGS_HEADERS",
		"OTEL_EXPORTER_OTLP_TRACES_ENDPOINT", "OTEL_EXPORTER_OTLP_METRICS_ENDPOINT",
		"OTEL_RESOURCE_ATTRIBUTES", "OTEL_SERVICE_NAME",
	} {
		t.Setenv(v, "")
	}
	t.Setenv("OTEL_BLRP_SCHEDULE_DELAY", "3600000")
	t.Setenv("OTEL_METRIC_EXPORT_INTERVAL", "3600000")
}

// syncBuffer is a [bytes.Buffer] the exporters' goroutines and the test's
// can share.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func TestRunMountPushesLogsFromDeviceSettings(t *testing.T) {
	tests := []struct {
		name   string
		flags  []string
		config string
		// local sends the machine's push to its own receiver.
		local        bool
		wantSettings bool
		wantLocal    bool
		wantAttrs    []string
		// wantWarning is in the local log.
		wantWarning string
		// env is set for the mount.
		env map[string]string
	}{
		{
			name:         "applied after the first Hello",
			wantSettings: true,
			wantAttrs:    []string{"logs=\"device settings\"", "logs_endpoint=\"device settings\""},
		},
		{
			name:      "a local push wins",
			flags:     []string{"--logs"},
			local:     true,
			wantLocal: true,
			wantAttrs: []string{"logs=local", "logs_endpoint=local"},
		},
		{
			name:      "a local push in the config file wins",
			config:    "{\"volumes\": {\"home\": {\"logs\": true}}}",
			local:     true,
			wantLocal: true,
			wantAttrs: []string{"logs=local", "logs_endpoint=local"},
		},
		{
			name:      "turned off by a flag",
			flags:     []string{"--logs=false"},
			wantAttrs: []string{"logs=local"},
		},
		{
			name:      "turned off in the config file",
			config:    "{\"volumes\": {\"home\": {\"logs\": false}}}",
			wantAttrs: []string{"logs=local"},
		},
		{
			name:      "ignored",
			flags:     []string{"--ignore-device-settings"},
			wantAttrs: []string{"device_settings=ignored", "logs=off"},
		},
		{
			name:        "trace-names takes no push from the settings",
			flags:       []string{"--trace-names"},
			wantAttrs:   []string{"logs=off"},
			wantWarning: "--trace-names is on, so logs don't follow the Device settings",
		},
		{
			// The settings' push can't start, as the timeout for its own
			// client isn't valid: the mount goes on without it.
			name:        "settings that can't be applied",
			env:         map[string]string{"OTEL_EXPORTER_OTLP_LOGS_TIMEOUT": "soon"},
			wantAttrs:   []string{"logs=\"device settings\""},
			wantWarning: "not pushing logs as the Device settings say",
		},
		{
			name:      "trace-names with a local push",
			flags:     []string{"--trace-names", "--logs"},
			local:     true,
			wantLocal: true,
			wantAttrs: []string{"logs=local", "logs_endpoint=local"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			logsEnv(t)
			for k, v := range tt.env {
				t.Setenv(k, v)
			}
			remote := otlptest.NewTLS(t)
			local := otlptest.New(t)
			if tt.local {
				t.Setenv("OTEL_EXPORTER_OTLP_LOGS_ENDPOINT", local.LogsURL())
			}
			// The settings' endpoint is https, so the client trusts the
			// receiver's certificate, as OTEL_EXPORTER_OTLP_CERTIFICATE says.
			cert := filepath.Join(t.TempDir(), "ca.pem")
			if err := os.WriteFile(cert, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: remote.Server.Certificate().Raw}), 0o600); err != nil {
				t.Fatal(err)
			}
			settings := telemetrySettings(&flarefsv1.TelemetrySettings{
				Logs:     proto.Bool(true),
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
			var mounted mountConfig
			var beforeUnmount int
			env.serve = func(_ context.Context, cfg mountConfig, _ *volume.Volume, logger *slog.Logger, _ opObserver) error {
				mounted = cfg
				logger.Info("mounted", append(cfg.deviceAttrs(), logattr.Local("mountpoint", cfg.mountpoint))...)
				beforeUnmount = len(remote.LogRequests()) + len(local.LogRequests())
				return errNotImplemented
			}
			args := append([]string{"mount", "https://flarefs.example.com", "home", "/mnt"}, tt.flags...)
			if err := run(t.Context(), args, env); !errors.Is(err, errNotImplemented) {
				t.Fatalf("err = %v, want %v", err, errNotImplemented)
			}
			if beforeUnmount != 0 {
				t.Errorf("%d exports before the unmount, want none before the last", beforeUnmount)
			}
			if got := len(remote.LogRequests()) > 0; got != tt.wantSettings {
				t.Errorf("pushed to the settings' endpoint %v, want %v", got, tt.wantSettings)
			}
			if got := len(local.LogRequests()) > 0; got != tt.wantLocal {
				t.Errorf("pushed to the machine's endpoint %v, want %v", got, tt.wantLocal)
			}
			if tt.wantSettings {
				if got := remote.LogHeaders()[0].Get("Authorization"); got != headerSecret {
					t.Errorf("Authorization = %q, want the settings' header", got)
				}
				if got := remote.LogResource()["service.instance.id"]; got != mounted.device+"/home" {
					t.Errorf("service.instance.id = %q, want %s/home", got, mounted.device)
				}
				// The push starts after the first Hello: the lines before
				// it stay local.
				msgs := remote.Messages()
				if slices.Contains(msgs, "mount requested") || !slices.Contains(msgs, "mounted") {
					t.Errorf("the settings' push sent %q, want the lines after the first Hello", msgs)
				}
				// Values for the machine only stay on it.
				if got := mountpointSent(remote); got != logattr.Redacted {
					t.Errorf("the settings' push sent mountpoint %q, want %s", got, logattr.Redacted)
				}
			}
			if tt.wantLocal {
				if len(local.LogHeaders()[0].Values("Authorization")) != 0 {
					t.Error("the machine's endpoint got the settings' header")
				}
				// A local push starts before the first line.
				msgs := local.Messages()
				if !slices.Contains(msgs, "mount requested") || !slices.Contains(msgs, "mounted") {
					t.Errorf("the local push sent %q, want every line", msgs)
				}
				// The machine chose this push, so it sends what the local
				// log holds.
				if got := mountpointSent(local); got != "/mnt" {
					t.Errorf("the local push sent mountpoint %q, want /mnt", got)
				}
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
			if !strings.Contains(line, "mountpoint=/mnt") {
				t.Errorf("the local log's mounted line doesn't say mountpoint=/mnt: %s", line)
			}
			if tt.wantWarning != "" && !strings.Contains(log, tt.wantWarning) {
				t.Errorf("the log doesn't warn %q:\n%s", tt.wantWarning, log)
			}
			if strings.Contains(log, "s3cret") {
				t.Errorf("the log holds a header value:\n%s", log)
			}
		})
	}
}

// mountpointSent returns the mountpoint r was sent on the mounted line.
func mountpointSent(r *otlptest.Receiver) string {
	for _, rec := range r.LogRecords() {
		if rec.GetBody().GetStringValue() == "mounted" {
			return otlptest.Attributes(rec.GetAttributes())["mountpoint"]
		}
	}
	return ""
}

// logLineTime matches what differs between two runs of a mount's log: the
// time.
var logLineTime = regexp.MustCompile(`time=\S+ `)

// TestRunMountLogsLeaveTheLocalLogUnchanged runs the same mount with and
// without --logs, and wants the same local log, but for the line saying
// logs are pushed, for standard error and for --log-file.
func TestRunMountLogsLeaveTheLocalLogUnchanged(t *testing.T) {
	tests := []struct {
		name    string
		logFile bool
	}{
		{name: "standard error"},
		{name: "a log file", logFile: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			logsEnv(t)
			r := otlptest.New(t)
			t.Setenv("OTEL_EXPORTER_OTLP_LOGS_ENDPOINT", r.LogsURL())
			cache := t.TempDir()
			mount := func(t *testing.T, flags ...string) string {
				t.Helper()
				var stderr bytes.Buffer
				env := fakeEnv(true, &stderr)
				env.getenv = os.Getenv
				env.userCacheDir = func() (string, error) { return cache, nil }
				env.serve = func(ctx context.Context, cfg mountConfig, _ *volume.Volume, logger *slog.Logger, _ opObserver) error {
					logger.Debug("below the level")
					logger.Info("serving", slog.String("volume", cfg.volume), slog.Int("n", 3))
					logger.With(slog.String("component", "adapter")).WithGroup("op").Warn("slow", slog.Duration("took", time.Second))
					logger.ErrorContext(ctx, "failed", slog.Any("err", errors.New("boom")))
					return errNotImplemented
				}
				args := append([]string{"mount", "https://flarefs.example.com", "home", "/mnt"}, flags...)
				path := filepath.Join(t.TempDir(), "mount.log")
				if tt.logFile {
					args = append(args, "--log-file", path)
				}
				if err := run(t.Context(), args, env); !errors.Is(err, errNotImplemented) {
					t.Fatalf("err = %v, want %v", err, errNotImplemented)
				}
				out := stderr.String()
				if tt.logFile {
					b, err := os.ReadFile(path)
					if err != nil {
						t.Fatal(err)
					}
					out = string(b)
				}
				var kept strings.Builder
				for l := range strings.Lines(out) {
					if !strings.Contains(l, `msg="pushing logs"`) {
						kept.WriteString(logLineTime.ReplaceAllString(l, ""))
					}
				}
				return kept.String()
			}
			// The first mount makes the Device's ID, and logs it.
			mount(t, "--logs=false")
			without := mount(t, "--logs=false")
			with := mount(t, "--logs")
			if without != with {
				t.Errorf("--logs changed the local log:\nwithout:\n%s\nwith:\n%s", without, with)
			}
			if !strings.Contains(with, "msg=serving") {
				t.Errorf("the local log lacks the mount's lines:\n%s", with)
			}
			if !slices.Contains(r.Messages(), "serving") {
				t.Errorf("the push sent %q, want the mount's lines", r.Messages())
			}
		})
	}
}

// TestRunMountLogsExportErrorsStayLocal has the receiver refuse the first
// export, and wants the failure in the local log, and never in the push.
func TestRunMountLogsExportErrorsStayLocal(t *testing.T) {
	logsEnv(t)
	r := otlptest.New(t)
	t.Setenv("OTEL_EXPORTER_OTLP_LOGS_ENDPOINT", r.LogsURL())
	t.Setenv("OTEL_BLRP_SCHEDULE_DELAY", "20")
	r.FailLogs(1)
	var stderr syncBuffer
	env := fakeEnv(true, nil)
	env.stderr = &stderr
	env.getenv = os.Getenv
	env.userCacheDir = func() (string, error) { return t.TempDir(), nil }
	env.serve = func(_ context.Context, _ mountConfig, _ *volume.Volume, logger *slog.Logger, _ opObserver) error {
		deadline := time.Now().Add(10 * time.Second)
		for r.LogsFailed() == 0 || !strings.Contains(stderr.String(), "exporting telemetry") {
			if time.Now().After(deadline) {
				return errors.New("no refused export in the local log")
			}
			time.Sleep(5 * time.Millisecond)
		}
		logger.Info("after the refusal")
		return errNotImplemented
	}
	args := []string{"mount", "https://flarefs.example.com", "home", "/mnt", "--logs"}
	if err := run(t.Context(), args, env); !errors.Is(err, errNotImplemented) {
		t.Fatalf("err = %v, want %v\n%s", err, errNotImplemented, stderr.String())
	}
	msgs := r.Messages()
	if !slices.Contains(msgs, "after the refusal") {
		t.Errorf("the push sent %q, want the line after the refusal", msgs)
	}
	for _, rec := range r.LogRecords() {
		if b := rec.GetBody().GetStringValue(); b == "exporting telemetry" || strings.Contains(b, "the last") {
			t.Errorf("the push sent an export failure: %q", b)
		}
	}
}

// TestRunMountLogsCarryTraceIDs logs inside a span, and wants the pushed
// record to carry its IDs in their own fields, and the local line as text.
func TestRunMountLogsCarryTraceIDs(t *testing.T) {
	logsEnv(t)
	r := otlptest.New(t)
	t.Setenv("OTEL_EXPORTER_OTLP_LOGS_ENDPOINT", r.LogsURL())
	var stderr bytes.Buffer
	env := fakeEnv(true, &stderr)
	env.getenv = os.Getenv
	env.stdout = &bytes.Buffer{}
	env.userCacheDir = func() (string, error) { return t.TempDir(), nil }
	var traceID, spanID string
	env.serve = func(ctx context.Context, _ mountConfig, _ *volume.Volume, logger *slog.Logger, _ opObserver) error {
		ctx, span := tracing.Start(ctx, "op")
		traceID, spanID = span.SpanContext().TraceID().String(), span.SpanContext().SpanID().String()
		logger.InfoContext(ctx, "in a span")
		span.End()
		return errNotImplemented
	}
	args := []string{"mount", "https://flarefs.example.com", "home", "/mnt", "--logs", "--trace", "--trace-file", "-"}
	if err := run(t.Context(), args, env); !errors.Is(err, errNotImplemented) {
		t.Fatalf("err = %v, want %v", err, errNotImplemented)
	}
	if !strings.Contains(stderr.String(), "trace_id="+traceID) {
		t.Errorf("the local line lacks trace_id=%s:\n%s", traceID, stderr.String())
	}
	var found bool
	for _, rec := range r.LogRecords() {
		if rec.GetBody().GetStringValue() != "in a span" {
			continue
		}
		found = true
		if got := hex.EncodeToString(rec.GetTraceId()); got != traceID {
			t.Errorf("trace ID = %s, want %s", got, traceID)
		}
		if got := hex.EncodeToString(rec.GetSpanId()); got != spanID {
			t.Errorf("span ID = %s, want %s", got, spanID)
		}
		attrs := otlptest.Attributes(rec.GetAttributes())
		if _, ok := attrs["trace_id"]; ok {
			t.Errorf("the trace ID is an attribute too: %v", attrs)
		}
		if _, ok := attrs["span_id"]; ok {
			t.Errorf("the span ID is an attribute too: %v", attrs)
		}
	}
	if !found {
		t.Errorf("the push sent %q, want the line in the span", r.Messages())
	}
}

// TestRunMountLogsResourceMatches pushes traces, metrics and logs to one
// receiver, and wants the same resource on each.
func TestRunMountLogsResourceMatches(t *testing.T) {
	logsEnv(t)
	r := otlptest.New(t)
	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", r.Server.URL)
	var stderr bytes.Buffer
	env := fakeEnv(true, &stderr)
	env.getenv = os.Getenv
	env.userCacheDir = func() (string, error) { return t.TempDir(), nil }
	var device string
	env.serve = func(ctx context.Context, cfg mountConfig, _ *volume.Volume, logger *slog.Logger, _ opObserver) error {
		device = cfg.device
		_, span := tracing.Start(ctx, "op")
		span.End()
		logger.Info("serving")
		return errNotImplemented
	}
	args := []string{"mount", "https://flarefs.example.com", "home", "/mnt", "--logs", "--metrics", "--trace", "--trace-min-duration", "0"}
	if err := run(t.Context(), args, env); !errors.Is(err, errNotImplemented) {
		t.Fatalf("err = %v, want %v", err, errNotImplemented)
	}
	logs, metrics, traces := r.LogResource(), r.Resource(), r.TraceResource()
	if logs["service.instance.id"] != device+"/home" || logs["service.name"] != "flarefs" || logs["host.name"] == "" || logs["service.version"] == "" {
		t.Errorf("the logs' resource = %v, want the mount's", logs)
	}
	if !maps.Equal(logs, metrics) {
		t.Errorf("the logs' resource = %v, the metrics' = %v, want the same", logs, metrics)
	}
	if !maps.Equal(logs, traces) {
		t.Errorf("the logs' resource = %v, the traces' = %v, want the same", logs, traces)
	}
}
