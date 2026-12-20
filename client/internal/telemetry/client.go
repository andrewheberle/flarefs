package telemetry

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"
)

// defaultTimeout is how long an export may take when no
// OTEL_EXPORTER_OTLP_*TIMEOUT variable says, as for the OTLP exporters.
const defaultTimeout = 10 * time.Second

// HTTPClient returns the client to send signal with to a [Destination] the
// Device settings gave. It follows a redirect only to the same https host
// and port, so the settings' headers and the signal's data go nowhere else,
// and never out in plain text. As an exporter given its
// own client reads no OTEL_EXPORTER_OTLP_* variable, it takes from those
// getenv reads the timeout and the certificate to trust, the signal's
// variable first, and the proxy from the usual variables. Client
// certificates, for mutual TLS, go only with an endpoint the machine sets.
func HTTPClient(getenv func(string) string, signal Signal) (*http.Client, error) {
	upper := strings.ToUpper(signal.name())
	timeout := defaultTimeout
	if v := firstSet(getenv, "OTEL_EXPORTER_OTLP_"+upper+"_TIMEOUT", "OTEL_EXPORTER_OTLP_TIMEOUT"); v != "" {
		ms, err := strconv.ParseUint(v, 10, 32)
		if err != nil {
			return nil, fmt.Errorf("the OTLP timeout %q isn't a whole number of milliseconds", v)
		}
		timeout = time.Duration(ms) * time.Millisecond
	}
	// The default transport's settings, proxy included, as the exporters'
	// own transport has.
	transport, ok := http.DefaultTransport.(*http.Transport)
	if !ok {
		return nil, errors.New("the default HTTP transport isn't an *http.Transport")
	}
	transport = transport.Clone()
	if path := firstSet(getenv, "OTEL_EXPORTER_OTLP_"+upper+"_CERTIFICATE", "OTEL_EXPORTER_OTLP_CERTIFICATE"); path != "" {
		pem, err := os.ReadFile(path)
		if err != nil {
			return nil, fmt.Errorf("reading the OTLP certificate: %w", err)
		}
		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM(pem) {
			return nil, fmt.Errorf("the OTLP certificate %s holds no PEM certificate", path)
		}
		transport.TLSClientConfig = &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}
	}
	return &http.Client{
		Transport:     transport,
		Timeout:       timeout,
		CheckRedirect: checkRedirect,
	}, nil
}

// maxRedirects is as many redirects as [http.Client] follows by default.
const maxRedirects = 10

// checkRedirect is a [http.Client] CheckRedirect that follows a redirect
// only to the first request's scheme and host, https with its port, as
// [http.Client] copies headers to a redirect on the same host whatever its
// scheme, and headers other than Authorization and cookies to any host.
func checkRedirect(req *http.Request, via []*http.Request) error {
	if req.URL.Scheme != "https" {
		return errors.New("refusing a redirect away from https")
	}
	if len(via) > 0 && req.URL.Host != via[0].URL.Host {
		return errors.New("refusing a redirect to another host")
	}
	if len(via) >= maxRedirects {
		return fmt.Errorf("stopped after %d redirects", maxRedirects)
	}
	return nil
}

// firstSet returns the value of the first of vars getenv gives a value,
// trimmed, or "" if none has one.
func firstSet(getenv func(string) string, vars ...string) string {
	for _, v := range vars {
		if s := strings.TrimSpace(getenv(v)); s != "" {
			return s
		}
	}
	return ""
}
