package scenario

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestRetryCheck(t *testing.T) {
	// serve returns the address of a mount's metrics, with its retries.
	serve := func(t *testing.T, down, up int) string {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = fmt.Fprintf(w, "flarefs_chunk_transfer_retries_total{direction=\"download\"} %d\n", down)
			_, _ = fmt.Fprintf(w, "flarefs_chunk_transfer_retries_total{direction=\"upload\"} %d\n", up)
			_, _ = fmt.Fprintln(w, `flarefs_chunk_transfer_duration_seconds_count{direction="upload"} 9`)
		}))
		t.Cleanup(srv.Close)
		return srv.URL
	}
	type mount struct {
		session  string
		down, up int
		// logged is what the mount's log says of its retries.
		logged []string
	}
	tests := []struct {
		name   string
		mounts []mount
		// want is what the error says; none means there isn't one.
		want []string
	}{
		{"no mounts", nil, nil},
		{"none", []mount{{"a", 0, 0, nil}, {"b", 0, 0, nil}}, nil},
		{"an upload", []mount{{"a", 0, 1, nil}, {"b", 0, 0, nil}}, []string{"session a tried 1 upload"}},
		{"on a mount replaced since", []mount{{"a", 2, 0, nil}, {"a", 0, 0, nil}}, []string{"session a tried 2 download"}},
		{"on both a Session's mounts", []mount{{"a", 0, 1, nil}, {"a", 0, 3, nil}}, []string{"session a tried 4 upload"}},
		{"on two Sessions", []mount{{"a", 1, 0, nil}, {"b", 0, 1, nil}}, []string{"session a tried 1 download", "session b tried 1 upload"}},
		{"with its cause logged", []mount{{"a", 0, 1, []string{"cause=EOF"}}, {"b", 0, 0, nil}}, []string{"session a tried 1 upload requests again", "\n  session a: cause=EOF"}},
		{"with causes from a mount replaced since", []mount{{"a", 1, 0, []string{"cause=one"}}, {"a", 0, 1, []string{"cause=two"}}},
			[]string{"\n  session a: cause=one\n  session a: cause=two"}},
		{"with no cause logged", []mount{{"a", 0, 1, nil}}, []string{"\n  session a: its log doesn't say why"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var c RetryCheck
			for _, m := range tt.mounts {
				if err := c.Add(t.Context(), http.DefaultClient, m.session, serve(t, m.down, m.up), func() []string { return m.logged }); err != nil {
					t.Fatal(err)
				}
			}
			err := c.Err()
			if (err != nil) != (len(tt.want) > 0) {
				t.Fatalf("Err = %v, want %q", err, tt.want)
			}
			for _, w := range tt.want {
				if !strings.Contains(err.Error(), w) {
					t.Errorf("Err = %v, want it to say %q", err, w)
				}
			}
		})
	}
}

// TestRetryCheckNeedsTheSeries checks that metrics without the series fail
// the check, rather than counting as no retries.
func TestRetryCheckNeedsTheSeries(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = fmt.Fprintln(w, "go_goroutines 12")
	}))
	t.Cleanup(srv.Close)
	var c RetryCheck
	if err := c.Add(t.Context(), http.DefaultClient, "a", srv.URL, func() []string { return nil }); err == nil {
		t.Error("Add took metrics that don't count retries")
	}
}
