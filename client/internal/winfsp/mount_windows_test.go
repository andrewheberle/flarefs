package winfsp

import (
	"strings"
	"testing"
	"time"
)

// TestNewRefusesAFileInfoTimeout checks that New refuses a timeout below
// zero or past MaxFileInfoTimeout before it mounts anything: WinFsp would
// cache file data with an infinite one.
func TestNewRefusesAFileInfoTimeout(t *testing.T) {
	for _, d := range []time.Duration{-time.Second, MaxFileInfoTimeout + time.Millisecond} {
		t.Run(d.String(), func(t *testing.T) {
			m, err := New(t.Context(), "Q:", newFakeFS(), Options{FileInfoTimeout: d})
			if err == nil {
				m.Unmount()
				t.Fatal("New mounted, want a refusal of the timeout")
			}
			if !strings.Contains(err.Error(), "file info timeout") {
				t.Errorf("New = %v, want a refusal of the timeout", err)
			}
		})
	}
}
