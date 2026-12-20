package logattr

import (
	"bytes"
	"context"
	"io/fs"
	"log/slog"
	"strings"
	"testing"
)

func TestLocal(t *testing.T) {
	const path = "/home/alice/FlareFS"
	tests := []struct {
		name string
		log  func(*slog.Logger)
	}{
		{name: "in the record", log: func(l *slog.Logger) { l.Info("mounted", Local("mountpoint", path), slog.Int("n", 1)) }},
		{name: "added with WithAttrs", log: func(l *slog.Logger) { l.With(Local("mountpoint", path)).Info("mounted", slog.Int("n", 1)) }},
		{name: "in a group", log: func(l *slog.Logger) { l.Info("mounted", slog.Group("g", Local("mountpoint", path)), slog.Int("n", 1)) }},
		{name: "under WithGroup", log: func(l *slog.Logger) { l.WithGroup("g").Info("mounted", Local("mountpoint", path), slog.Int("n", 1)) }},
		{name: "an error", log: func(l *slog.Logger) {
			l.Info("mounted", Local("mountpoint", &fs.PathError{Op: "open", Path: path, Err: fs.ErrNotExist}), slog.Int("n", 1))
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var plain, redacted bytes.Buffer
			tt.log(slog.New(slog.NewTextHandler(&plain, nil)))
			tt.log(slog.New(Redacting(slog.NewTextHandler(&redacted, nil))))
			if !strings.Contains(plain.String(), path) {
				t.Errorf("the local log = %q, want the path as it is", plain.String())
			}
			if strings.Contains(redacted.String(), path) || !strings.Contains(redacted.String(), "mountpoint="+Redacted) {
				t.Errorf("the redacted log = %q, want %s in place of the path", redacted.String(), Redacted)
			}
			// Other attributes are untouched.
			if !strings.Contains(redacted.String(), "n=1") {
				t.Errorf("the redacted log = %q, want n=1 kept", redacted.String())
			}
		})
	}
}

func TestRedactingEnabled(t *testing.T) {
	h := Redacting(slog.NewTextHandler(&bytes.Buffer{}, &slog.HandlerOptions{Level: slog.LevelWarn}))
	if h.Enabled(context.Background(), slog.LevelInfo) || !h.Enabled(context.Background(), slog.LevelWarn) {
		t.Error("Redacting doesn't keep its handler's level")
	}
}
