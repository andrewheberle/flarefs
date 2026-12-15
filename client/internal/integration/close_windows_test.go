//go:build integration && windows

package integration

import (
	"os"
	"slices"
	"testing"
	"time"
)

// TestCloseDoesntWaitForTheRelease opens a file for writing through the
// proxy and closes it unchanged, so Cleanup has nothing to commit and only
// the Handle to release. The close shouldn't wait the round trip for the
// Release's reply (#125).
func TestCloseDoesntWaitForTheRelease(t *testing.T) {
	m := startMount(t, "")
	path := m.path("closed.txt")
	if err := os.WriteFile(path, []byte("content"), 0o644); err != nil {
		t.Fatal(err)
	}
	const closes = 11
	times := make([]time.Duration, closes)
	for i := range times {
		f, err := os.OpenFile(path, os.O_WRONLY, 0)
		if err != nil {
			t.Fatal(err)
		}
		start := time.Now()
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}
		times[i] = time.Since(start)
	}
	slices.Sort(times)
	median, roundTrip := times[closes/2], 2*env.profile.oneWay.p50
	t.Logf("closing an unchanged file through a %s round trip: median %s, all %v", roundTrip, median, times)
	if median >= roundTrip/2 {
		t.Errorf("closing an unchanged file took %s (median), want under half the %s round trip: it waits for the Release", median, roundTrip)
	}
}
