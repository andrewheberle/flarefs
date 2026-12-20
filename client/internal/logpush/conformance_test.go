package logpush

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"testing"
	"testing/slogtest"
)

// TestHandlerConformance runs the standard library's checks of a
// slog.Handler on a started Handler, whose push here is a JSON handler, so
// groups, empty attributes and WithGroup("") behave as slog expects.
func TestHandlerConformance(t *testing.T) {
	var buf bytes.Buffer
	slogtest.Run(t, func(t *testing.T) slog.Handler {
		buf.Reset()
		p := NewHandler(slog.LevelInfo)
		p.Start(slog.NewJSONHandler(&buf, nil))
		return p
	}, func(t *testing.T) map[string]any {
		var m map[string]any
		if err := json.Unmarshal(buf.Bytes(), &m); err != nil {
			t.Fatal(err)
		}
		return m
	})
}
