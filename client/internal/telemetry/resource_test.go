package telemetry

import (
	"bytes"
	"errors"
	"log/slog"
	"strings"
	"testing"

	"go.opentelemetry.io/otel"
)

func TestLogErrors(t *testing.T) {
	var buf bytes.Buffer
	LogErrors(slog.New(slog.NewTextHandler(&buf, nil)))
	otel.Handle(errors.New("failed to upload metrics"))
	if out := buf.String(); !strings.Contains(out, "level=WARN") || !strings.Contains(out, "failed to upload metrics") {
		t.Errorf("log = %q, want a warning with the error", out)
	}
}
