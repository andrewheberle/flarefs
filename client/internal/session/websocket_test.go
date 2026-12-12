package session

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
)

// TestWebSocketDialer runs the dialer against an in-process HTTP server on
// the loopback interface, standing in for the Worker.
func TestWebSocketDialer(t *testing.T) {
	const token = "test-token-0123456789abcdef0123456"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+token {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		if r.URL.Path != "/v1/volumes/home/session" {
			http.NotFound(w, r)
			return
		}
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer func() { _ = c.CloseNow() }()
		// Echo one binary message, then send a text one.
		ctx := r.Context()
		typ, b, err := c.Read(ctx)
		if err != nil || typ != websocket.MessageBinary {
			return
		}
		_ = c.Write(ctx, websocket.MessageBinary, b)
		_ = c.Write(ctx, websocket.MessageText, []byte("text"))
		_, _, _ = c.Read(ctx)
	}))
	defer srv.Close()
	server, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name   string
		volume string
		token  string
		check  func(*testing.T, Transport, error)
	}{
		{
			name:   "binary messages, with pings",
			volume: "home",
			token:  token,
			check: func(t *testing.T, tr Transport, err error) {
				t.Helper()
				if err != nil {
					t.Fatalf("Dial: %v", err)
				}
				defer func() { _ = tr.Close() }()
				ctx := context.Background()
				if err := tr.Write(ctx, []byte{1, 2, 3}); err != nil {
					t.Fatalf("Write: %v", err)
				}
				b, err := tr.Read(ctx)
				if err != nil || string(b) != "\x01\x02\x03" {
					t.Fatalf("Read: %v %v", b, err)
				}
				if _, err := tr.Read(ctx); err == nil {
					t.Error("a text message was accepted")
				}
			},
		},
		{
			name:   "wrong token is rejected",
			volume: "home",
			token:  "wrong",
			check: func(t *testing.T, _ Transport, err error) {
				t.Helper()
				if !errors.Is(err, ErrRejected) {
					t.Errorf("err = %v, want ErrRejected", err)
				}
			},
		},
		{
			name:   "unknown volume is rejected",
			volume: "other",
			token:  token,
			check: func(t *testing.T, _ Transport, err error) {
				t.Helper()
				if !errors.Is(err, ErrRejected) {
					t.Errorf("err = %v, want ErrRejected", err)
				}
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d := WebSocketDialer{Server: server, Volume: tt.volume, Token: tt.token}
			tr, err := d.Dial(context.Background())
			tt.check(t, tr, err)
		})
	}
}

// TestOpenOverWebSocket checks how Open treats each refusal of the
// upgrade: a refused credential or an unknown Volume fails at once, saying
// which, while a 5xx or 429 is retried until the reconnect timeout.
func TestOpenOverWebSocket(t *testing.T) {
	tests := []struct {
		status   int
		want     string
		rejected bool
	}{
		{http.StatusUnauthorized, "the token was refused (401 Unauthorized)", true},
		{http.StatusForbidden, "access was refused (403 Forbidden)", true},
		{http.StatusNotFound, `the server has no Volume "home" (404 Not Found)`, true},
		{http.StatusServiceUnavailable, "503", false},
		{http.StatusTooManyRequests, "429", false},
	}
	for _, tt := range tests {
		t.Run(http.StatusText(tt.status), func(t *testing.T) {
			var requests atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				requests.Add(1)
				http.Error(w, http.StatusText(tt.status), tt.status)
			}))
			defer srv.Close()
			server, err := url.Parse(srv.URL)
			if err != nil {
				t.Fatal(err)
			}
			s, err := Open(t.Context(), Config{
				Dialer:           WebSocketDialer{Server: server, Volume: "home", Token: "t"},
				ReconnectTimeout: 200 * time.Millisecond,
				MinBackoff:       time.Millisecond,
				MaxBackoff:       5 * time.Millisecond,
			})
			if s != nil {
				_ = s.Close()
				t.Fatal("Open succeeded")
			}
			if errors.Is(err, ErrRejected) != tt.rejected || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("err = %v, want rejected %v, saying %q", err, tt.rejected, tt.want)
			}
			n := requests.Load()
			if tt.rejected && n != 1 {
				t.Errorf("%d requests, want 1", n)
			}
			if !tt.rejected && n < 2 {
				t.Errorf("%d requests, want retries", n)
			}
		})
	}
}

func TestWebSocketDialerUnreachable(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	server, _ := url.Parse(srv.URL)
	srv.Close() // nothing listens there now
	_, err := WebSocketDialer{Server: server, Volume: "home", Token: "t"}.Dial(context.Background())
	if err == nil || errors.Is(err, ErrRejected) {
		t.Fatalf("err = %v, want a retryable error", err)
	}
}
