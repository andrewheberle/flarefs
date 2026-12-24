package data

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"

	"github.com/andrewheberle/flarefs/client/internal/logattr"
)

// TestUploadOnAClosedConnection checks that an upload whose reused
// connection the server has closed goes out again at once on another, as a
// download does, and isn't counted as a retry (#639).
func TestUploadOnAClosedConnection(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		chunk := bytes.Repeat([]byte("chunk"), 40_000)
		var served sync.Map
		var closed atomic.Int32
		// Only HTTP/1.1: over HTTP/2 the server says that it's closing.
		f, l := stallServer(t, false, func(w http.ResponseWriter, r *http.Request) {
			// Each connection takes one upload, and is closed without a word
			// at the next, as one the client doesn't know is closed.
			if _, again := served.LoadOrStore(r.Context().Value(connKey{}), true); again {
				closed.Add(1)
				panic(http.ErrAbortHandler)
			}
			serveChunk(w, r, chunk)
		})
		var retries atomic.Int32
		f.OnRetry = func(bool) { retries.Add(1) }
		for i := range 2 {
			if err := transfer(t.Context(), f, true, chunk); err != nil {
				t.Fatalf("upload %d: %v", i+1, err)
			}
			// The connection is idle before the next upload looks for one.
			synctest.Wait()
		}
		if n := closed.Load(); n != 1 {
			t.Fatalf("%d uploads met a closed connection, want 1", n)
		}
		if n := l.dials.Load(); n != 2 {
			t.Errorf("%d connections, want 2", n)
		}
		if n := retries.Load(); n != 0 {
			t.Errorf("OnRetry was told of %d retries, want none", n)
		}
	})
}

// TestUploadSendsNoIdempotencyKey checks that what marks an upload as safe
// to send again stays in the client, and that the chunk arrives whole.
func TestUploadSendsNoIdempotencyKey(t *testing.T) {
	eachProtocol(t, func(t *testing.T, http2 bool) {
		chunk := []byte("chunk content")
		headers := make(chan http.Header, 1)
		f, _ := stallServer(t, http2, func(w http.ResponseWriter, r *http.Request) {
			if b, err := io.ReadAll(r.Body); err != nil || !bytes.Equal(b, chunk) {
				t.Errorf("the server got %q, %v", b, err)
			}
			headers <- r.Header
			w.WriteHeader(http.StatusCreated)
		})
		if err := transfer(t.Context(), f, true, chunk); err != nil {
			t.Fatal(err)
		}
		h := <-headers
		for _, name := range []string{"Idempotency-Key", "X-Idempotency-Key"} {
			if v, ok := h[name]; ok {
				t.Errorf("the server got %s: %q", name, v)
			}
		}
	})
}

// TestRetriesAreLogged checks that each request tried again is counted, and
// logs its direction and cause at debug level, without the chunk's hash or
// the URL, which holds it.
func TestRetriesAreLogged(t *testing.T) {
	chunk := bytes.Repeat([]byte("chunk"), 40_000)
	drop := func(http.ResponseWriter, *http.Request) { panic(http.ErrAbortHandler) }
	unavailable := func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		w.WriteHeader(http.StatusServiceUnavailable)
	}
	stall := func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() }
	tests := []struct {
		name   string
		upload bool
		// bad answers the first retries requests, or, if it's nil, that many
		// connections are refused first.
		bad  http.HandlerFunc
		want string
		// retries is how many requests are tried again.
		retries int
	}{
		{"an upload whose connection is refused", true, nil, `direction=upload cause="dial tcp 192.0.2.1:443: connection refused"`, 2},
		{"an upload whose connection drops", true, drop, `direction=upload cause=EOF`, 2},
		{"a download whose connection drops", false, drop, `direction=download cause=EOF`, 2},
		{"an upload answered 503", true, unavailable, `direction=upload cause="503 Service Unavailable"`, 2},
		{"a download answered 503", false, unavailable, `direction=download cause="503 Service Unavailable"`, 2},
		{"an upload that stalls", true, stall, `direction=upload cause="nothing was sent or received for 30s"`, 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var tries atomic.Int32
				fails := func() bool { return int(tries.Add(1)) <= tt.retries }
				f, l := stallServer(t, false, func(w http.ResponseWriter, r *http.Request) {
					if tt.bad != nil && fails() {
						tt.bad(w, r)
						return
					}
					serveChunk(w, r, chunk)
				})
				if tt.bad == nil {
					f.Transport = NewTransport(&http.Transport{DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
						if fails() {
							return nil, &net.OpError{Op: "dial", Net: "tcp", Addr: &net.TCPAddr{IP: net.IPv4(192, 0, 2, 1), Port: 443}, Err: errors.New("connection refused")}
						}
						return l.dial(ctx, network, addr)
					}})
					t.Cleanup(func() { f.Transport.connections().CloseIdleConnections() })
				}
				var retries atomic.Int32
				f.OnRetry = func(bool) { retries.Add(1) }
				var local, pushed bytes.Buffer
				debug := &slog.HandlerOptions{Level: slog.LevelDebug}
				f.Logger = slog.New(slog.NewMultiHandler(slog.NewTextHandler(&local, debug), logattr.Redacting(slog.NewTextHandler(&pushed, debug))))

				if err := transfer(t.Context(), f, tt.upload, chunk); err != nil {
					t.Fatal(err)
				}

				if n := int(retries.Load()); n != tt.retries {
					t.Errorf("OnRetry was told of %d retries, want %d", n, tt.retries)
				}
				line := `level=DEBUG msg="` + RetryMessage + `" `
				if n := strings.Count(local.String(), line+tt.want+"\n"); n != tt.retries {
					t.Errorf("%d lines say %s, want %d:\n%s", n, tt.want, tt.retries, local.String())
				}
				direction, _, _ := strings.Cut(tt.want, " ")
				if n := strings.Count(pushed.String(), line+direction+" cause="+logattr.Redacted+"\n"); n != tt.retries {
					t.Errorf("%d redacted lines, want %d:\n%s", n, tt.retries, pushed.String())
				}
				for _, secret := range []string{fmt.Sprintf("%x", sha256.Sum256(chunk)), f.Server.Host, "/chunks/"} {
					if strings.Contains(local.String(), secret) {
						t.Errorf("the log holds %q:\n%s", secret, local.String())
					}
				}
			})
		})
	}
}
