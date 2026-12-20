package telemetry

import (
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// TestHTTPClientRefusesRedirectToHTTP has an https collector redirect an
// export to a plain http listener on the same host, which must receive
// neither the headers nor the spans.
func TestHTTPClientRefusesRedirectToHTTP(t *testing.T) {
	var plain atomic.Int32
	listener := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		plain.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(listener.Close)
	collector := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, listener.URL+r.URL.Path, http.StatusTemporaryRedirect)
	}))
	t.Cleanup(collector.Close)
	if host(t, listener.URL) != host(t, collector.URL) {
		t.Fatalf("the listener and the collector are on different hosts: %s, %s", listener.URL, collector.URL)
	}

	client, err := HTTPClient(trusting(t, collector), Traces)
	if err != nil {
		t.Fatal(err)
	}
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, collector.URL+"/v1/traces", strings.NewReader("spans"))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", secret)
	if resp, err := client.Do(req); err == nil {
		_ = resp.Body.Close()
		t.Fatalf("the export was redirected to http, status %s", resp.Status)
	}
	if n := plain.Load(); n != 0 {
		t.Errorf("the http listener got %d requests, want none", n)
	}
}

// TestHTTPClientRefusesRedirectToAnotherHost has an https collector
// redirect an export to another https server, which must receive neither
// the headers nor the data, as Go copies a header such as X-Api-Key to
// any host.
func TestHTTPClientRefusesRedirectToAnotherHost(t *testing.T) {
	var other atomic.Int32
	elsewhere := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		other.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(elsewhere.Close)
	collector := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, elsewhere.URL+r.URL.Path, http.StatusTemporaryRedirect)
	}))
	t.Cleanup(collector.Close)

	// httptest's servers share one certificate, so trusting the
	// collector's trusts the other too, and only the redirect check stops
	// the export.
	client, err := HTTPClient(trusting(t, collector), Traces)
	if err != nil {
		t.Fatal(err)
	}
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, collector.URL+"/v1/traces", strings.NewReader("spans"))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("X-Api-Key", secret)
	if resp, err := client.Do(req); err == nil {
		_ = resp.Body.Close()
		t.Fatalf("the export was redirected to another host, status %s", resp.Status)
	}
	if n := other.Load(); n != 0 {
		t.Errorf("the other server got %d requests, want none", n)
	}
}

func TestHTTPClientFollowsHTTPSRedirects(t *testing.T) {
	var got atomic.Value
	collector := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/old/v1/traces" {
			http.Redirect(w, r, "/new/v1/traces", http.StatusTemporaryRedirect)
			return
		}
		got.Store(r.Header.Get("Authorization"))
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(collector.Close)
	client, err := HTTPClient(trusting(t, collector), Traces)
	if err != nil {
		t.Fatal(err)
	}
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, collector.URL+"/old/v1/traces", strings.NewReader("spans"))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", secret)
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK || got.Load() != secret {
		t.Errorf("status %s, Authorization %v; want 200 with the header", resp.Status, got.Load())
	}
}

func TestHTTPClientSettings(t *testing.T) {
	tests := []struct {
		name        string
		env         map[string]string
		wantTimeout time.Duration
		wantErr     string
	}{
		{name: "defaults", wantTimeout: defaultTimeout},
		{name: "the timeout", env: map[string]string{"OTEL_EXPORTER_OTLP_TIMEOUT": "2500"}, wantTimeout: 2500 * time.Millisecond},
		{
			name:        "the signal's timeout first",
			env:         map[string]string{"OTEL_EXPORTER_OTLP_TIMEOUT": "2500", "OTEL_EXPORTER_OTLP_TRACES_TIMEOUT": "700"},
			wantTimeout: 700 * time.Millisecond,
		},
		{name: "a timeout that isn't a number", env: map[string]string{"OTEL_EXPORTER_OTLP_TIMEOUT": "5s"}, wantErr: "milliseconds"},
		{name: "a missing certificate", env: map[string]string{"OTEL_EXPORTER_OTLP_CERTIFICATE": "/nonexistent/ca.pem"}, wantErr: "reading the OTLP certificate"},
		{name: "a certificate file with no certificate", env: map[string]string{"OTEL_EXPORTER_OTLP_CERTIFICATE": "client_test.go"}, wantErr: "no PEM certificate"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client, err := HTTPClient(func(k string) string { return tt.env[k] }, Traces)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("err = %v, want one containing %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if client.Timeout != tt.wantTimeout {
				t.Errorf("timeout = %s, want %s", client.Timeout, tt.wantTimeout)
			}
		})
	}
}

// trusting returns a getenv whose OTEL_EXPORTER_OTLP_CERTIFICATE is a file
// holding server's certificate.
func trusting(t *testing.T, server *httptest.Server) func(string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "collector.pem")
	if err := os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw}), 0o600); err != nil {
		t.Fatal(err)
	}
	return func(k string) string {
		if k == "OTEL_EXPORTER_OTLP_CERTIFICATE" {
			return path
		}
		return ""
	}
}

func host(t *testing.T, raw string) string {
	t.Helper()
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	return u.Hostname()
}
