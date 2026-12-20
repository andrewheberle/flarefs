//go:build integration && linux

package integration

import (
	"encoding/json"
	"encoding/pem"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/andrewheberle/flarefs/client/internal/device"
)

// TestDeviceSettingsSendTraces gives a Device settings (ADR 0029) that
// point at a local OTLP receiver, and has a mount with no telemetry set on
// the machine send its spans there, with the settings' headers. The
// receiver is https, as the server takes no other endpoint, and the mount
// trusts its certificate through SSL_CERT_FILE, which Go reads on Linux.
func TestDeviceSettingsSendTraces(t *testing.T) {
	const secret = "Bearer device-settings-test-secret"
	var (
		mu      sync.Mutex
		exports int
		auth    []string
	)
	receiver := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/otlp/v1/traces" {
			http.NotFound(w, r)
			return
		}
		body, err := io.ReadAll(r.Body)
		if err != nil || len(body) == 0 {
			http.Error(w, "no spans", http.StatusBadRequest)
			return
		}
		mu.Lock()
		exports++
		auth = append(auth, r.Header.Get("Authorization"))
		mu.Unlock()
		w.Header().Set("Content-Type", "application/x-protobuf")
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(receiver.Close)
	certFile := filepath.Join(t.TempDir(), "receiver.pem")
	if err := os.WriteFile(certFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: receiver.Certificate().Raw}), 0o600); err != nil {
		t.Fatal(err)
	}

	// A first mount makes the Device, and the Volume's object, before the
	// Device is given settings of its own, so no other test's mount gets
	// them.
	first := startMount(t, "")
	first.stop()
	id, err := device.ID(t.Context(), first.cache)
	if err != nil {
		t.Fatal(err)
	}
	settings, err := json.Marshal(map[string]any{
		"traces":             true,
		"endpoint":           receiver.URL + "/otlp",
		"headers":            map[string]string{"Authorization": secret},
		"traceMinDurationMs": 0,
	})
	if err != nil {
		t.Fatal(err)
	}
	volumeSQL(t, "INSERT INTO device_settings (device, settings) VALUES ('"+id+"', '"+string(settings)+"')")
	// Deferred, as volumeSQL uses the test's context, which ends before
	// its cleanups run.
	defer volumeSQL(t, "DELETE FROM device_settings WHERE device = '"+id+"'")

	// Nothing about telemetry on the machine: no OTEL_* variable and no
	// flag, only trust in the receiver's certificate.
	var environ []string
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "OTEL_") && !strings.HasPrefix(kv, "SSL_CERT_") {
			environ = append(environ, kv)
		}
	}
	addr := env.proxy.addr()
	environ = append(environ, "SSL_CERT_FILE="+certFile)
	environ = append(environ, storeSignIn(t, addr, signedIn(t, first.cache))...)
	dir, point, extra := newMountpoint(t)
	m := mountOn(t, addr, first.cache, dir, point, extra, environ, nil)

	if err := writeFile(m.path("traced.txt"), randomBytes(4096)); err != nil {
		t.Fatal(err)
	}
	eventually(t, 30*time.Second, "spans reach the receiver", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return exports > 0
	})
	mu.Lock()
	for _, got := range auth {
		if got != secret {
			t.Errorf("an export's Authorization = %q, want the settings' header", got)
		}
	}
	mu.Unlock()

	log := m.logText()
	var mounted string
	for line := range strings.Lines(log) {
		if strings.Contains(line, "msg=mounted") {
			mounted = line
		}
	}
	for _, want := range []string{"device=" + id, "traces=\"device settings\"", "trace_endpoint=\"device settings\"", "trace_min_duration=\"device settings\""} {
		if !strings.Contains(mounted, want) {
			t.Errorf("the mounted line doesn't say %s: %s", want, mounted)
		}
	}
	if strings.Contains(log, "device-settings-test-secret") {
		t.Errorf("the mount's log holds the header's value:\n%s", log)
	}
}
