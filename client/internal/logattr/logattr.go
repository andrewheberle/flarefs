// Package logattr marks log values that are for the machine's own
// diagnostics, such as a local path or a chunk's hash, so they stay on the
// machine when a Volume's Device settings push the log to an endpoint the
// machine didn't choose (ADR 0029).
//
// The local log shows a marked value as it is, and so does a push the
// machine turned on itself with --logs. A push the Device settings started
// goes through [Redacting], which shows it as [Redacted].
package logattr

import (
	"context"
	"log/slog"
)

// Redacted is what [Redacting] shows in place of a [Local] value.
const Redacted = "<redacted>"

// local holds a value [Local] marked.
type local struct{ v slog.Value }

// LogValue implements [slog.LogValuer], so a handler that doesn't redact
// shows the value as it is.
func (l local) LogValue() slog.Value { return l.v }

// Local returns an attribute for value, marked as for this machine only.
func Local(key string, value any) slog.Attr {
	return slog.Any(key, local{v: slog.AnyValue(value)})
}

// Redacting returns a handler that passes records to h with every [Local]
// value, in the record or added with WithAttrs, in groups too, replaced by
// [Redacted].
func Redacting(h slog.Handler) slog.Handler { return redacting{h: h} }

type redacting struct{ h slog.Handler }

// Enabled implements [slog.Handler].
func (r redacting) Enabled(ctx context.Context, l slog.Level) bool { return r.h.Enabled(ctx, l) }

// Handle implements [slog.Handler].
func (r redacting) Handle(ctx context.Context, rec slog.Record) error {
	out := slog.NewRecord(rec.Time, rec.Level, rec.Message, rec.PC)
	rec.Attrs(func(a slog.Attr) bool {
		out.AddAttrs(redact(a))
		return true
	})
	return r.h.Handle(ctx, out)
}

// WithAttrs implements [slog.Handler].
func (r redacting) WithAttrs(attrs []slog.Attr) slog.Handler {
	clean := make([]slog.Attr, len(attrs))
	for i, a := range attrs {
		clean[i] = redact(a)
	}
	return redacting{h: r.h.WithAttrs(clean)}
}

// WithGroup implements [slog.Handler].
func (r redacting) WithGroup(name string) slog.Handler { return redacting{h: r.h.WithGroup(name)} }

// redact returns a with any Local value in it replaced.
func redact(a slog.Attr) slog.Attr {
	switch a.Value.Kind() {
	case slog.KindLogValuer:
		if _, ok := a.Value.Any().(local); ok {
			return slog.String(a.Key, Redacted)
		}
	case slog.KindGroup:
		group := a.Value.Group()
		clean := make([]slog.Attr, len(group))
		for i, g := range group {
			clean[i] = redact(g)
		}
		return slog.Attr{Key: a.Key, Value: slog.GroupValue(clean...)}
	}
	return a
}
