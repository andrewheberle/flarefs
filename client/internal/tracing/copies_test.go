package tracing_test

import (
	"testing"
	"time"

	"github.com/andrewheberle/flarefs/client/internal/tracing"
	"github.com/andrewheberle/flarefs/client/internal/work"
)

// A copy of a file without an extension, made on a machine with a dot in
// its name, shows nothing of the machine's name.
func TestCopiesOfExtensionlessFiles(t *testing.T) {
	was := tracing.Names()
	tracing.SetNames(false)
	t.Cleanup(func() { tracing.SetNames(was) })
	at := time.Date(2026, 12, 3, 9, 5, 7, 0, time.Local)
	tests := []struct{ name, copy string }{
		{"Conflicted copy", work.ConflictName("Makefile", "pc.corp.example", at)},
		{"Recovered copy", work.RecoveredName("Makefile", "pc.corp.example", at)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tracing.Quote(tt.copy); got != `"*"` {
				t.Errorf("Quote(%q) = %s, want %q", tt.copy, got, "*")
			}
			if got := tracing.LogName("path", "Docs/"+tt.copy).Value.Resolve().String(); got != "*" {
				t.Errorf("LogName(%q) = %q, want %q", tt.copy, got, "*")
			}
		})
	}
}
