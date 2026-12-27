package session

import (
	"context"
	"errors"
	"fmt"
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
			d := &WebSocketDialer{Server: server, Volume: tt.volume, Tokens: staticTokens(tt.token)}
			tr, err := d.Dial(context.Background())
			tt.check(t, tr, err)
		})
	}
}

// TestWebSocketPingTimeoutKeepsTheConnection checks that a ping whose time
// runs out waiting for its answer leaves the connection open, and that the
// answer coming late does no harm, as the Session may then ping again (#693).
func TestWebSocketPingTimeoutKeepsTheConnection(t *testing.T) {
	answer := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer func() { _ = c.CloseNow() }()
		// Pings are answered only while a Read is in progress.
		select {
		case <-answer:
		case <-r.Context().Done():
			return
		}
		_, _, _ = c.Read(r.Context())
	}))
	defer srv.Close()
	server, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	tr, err := (&WebSocketDialer{Server: server, Volume: "home", Tokens: staticTokens("t")}).Dial(t.Context())
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	defer func() { _ = tr.Close() }()
	go func() { _, _ = tr.Read(context.Background()) }() // takes the answers

	ctx, cancel := context.WithTimeout(t.Context(), 500*time.Millisecond)
	defer cancel()
	if err := tr.Ping(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("the unanswered ping: err = %v, want context.DeadlineExceeded", err)
	}
	close(answer) // the first ping's answer goes out ahead of the second's
	ctx, cancel = context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	if err := tr.Ping(ctx); err != nil {
		t.Errorf("the ping after it: %v", err)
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
				Dialer:           &WebSocketDialer{Server: server, Volume: "home", Tokens: staticTokens("t")},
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
			// A 401 is tried once more, with the token renewed.
			want := int32(1)
			if tt.status == http.StatusUnauthorized {
				want = 2
			}
			if tt.rejected && n != want {
				t.Errorf("%d requests, want %d", n, want)
			}
			if !tt.rejected && n < 2 {
				t.Errorf("%d requests, want retries", n)
			}
		})
	}
}

// TestWebSocketDialerFollowsNoRedirect checks that a redirect, on the same
// host or to another, never takes the token along, and that a Session gets
// through once the redirect stops.
func TestWebSocketDialerFollowsNoRedirect(t *testing.T) {
	var followed atomic.Int32
	elsewhere := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { followed.Add(1) }))
	defer elsewhere.Close()
	for _, tt := range []struct{ name, to string }{
		{"on the same host", "/elsewhere"},
		{"to another host", elsewhere.URL},
	} {
		t.Run(tt.name, func(t *testing.T) {
			followed.Store(0)
			var redirecting atomic.Bool
			redirecting.Store(true)
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/elsewhere" {
					followed.Add(1)
					return
				}
				if redirecting.Load() {
					http.Redirect(w, r, tt.to, http.StatusTemporaryRedirect)
					return
				}
				if c, err := websocket.Accept(w, r, nil); err == nil {
					_ = c.CloseNow()
				}
			}))
			defer srv.Close()
			server, err := url.Parse(srv.URL)
			if err != nil {
				t.Fatal(err)
			}
			d := &WebSocketDialer{Server: server, Volume: "home", Tokens: staticTokens("t")}
			_, err = d.Dial(t.Context())
			if err == nil || Permanent(err) || !strings.Contains(err.Error(), "redirected (307 Temporary Redirect), so check its URL") {
				t.Errorf("err = %v, want one worth retrying that says the server redirected", err)
			}
			if n := followed.Load(); n != 0 {
				t.Errorf("the redirect's target got %d requests, want none", n)
			}
			redirecting.Store(false)
			tr, err := d.Dial(t.Context())
			if err != nil {
				t.Fatalf("once the redirect stopped: %v", err)
			}
			_ = tr.Close()
		})
	}
}

func TestWebSocketDialerUnreachable(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	server, _ := url.Parse(srv.URL)
	srv.Close() // nothing listens there now
	_, err := (&WebSocketDialer{Server: server, Volume: "home", Tokens: staticTokens("t")}).Dial(context.Background())
	if err == nil || errors.Is(err, ErrRejected) {
		t.Fatalf("err = %v, want a retryable error", err)
	}
}

// fakeTokens hands out token, and renewed once it's refused, or fails to
// renew with err.
type fakeTokens struct {
	token, renewed string
	err            error
	refreshes      atomic.Int32
}

func (f *fakeTokens) Token(context.Context) (string, error) { return f.token, nil }

func (f *fakeTokens) Refresh(_ context.Context, refused string) (string, error) {
	f.refreshes.Add(1)
	if refused != f.token {
		return "", errors.New("refreshed a token it didn't hand out")
	}
	if f.err != nil {
		return "", f.err
	}
	return f.renewed, nil
}

// TestWebSocketDialerRenewsARefusedToken checks that a token refused with a
// 401 is renewed once, and the upgrade tried again with the new one.
func TestWebSocketDialerRenewsARefusedToken(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer new" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		_ = c.CloseNow()
	}))
	defer srv.Close()
	server, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name     string
		tokens   *fakeTokens
		rejected bool
	}{
		{name: "renewed", tokens: &fakeTokens{token: "old", renewed: "new"}},
		{name: "renewed, and refused again", tokens: &fakeTokens{token: "old", renewed: "newer"}, rejected: true},
		{name: "renewal refused", tokens: &fakeTokens{token: "old", err: fmt.Errorf("%w: sign in again", ErrRejected)}, rejected: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tr, err := (&WebSocketDialer{Server: server, Volume: "home", Tokens: tt.tokens}).Dial(t.Context())
			if tt.rejected {
				if !errors.Is(err, ErrRejected) {
					t.Errorf("Dial = %v, want ErrRejected", err)
				}
			} else if err != nil {
				t.Fatalf("Dial: %v", err)
			} else {
				_ = tr.Close()
			}
			if n := tt.tokens.refreshes.Load(); n != 1 {
				t.Errorf("%d refreshes, want 1", n)
			}
		})
	}
}

// TestWebSocketDialerRefusedAfterRenewing checks that a server that refuses
// renewed tokens too gets one request for each later dial, with no renewal,
// until it lets one in, answers otherwise, or renewAgainAfter has passed. A
// dial that gets no answer changes nothing.
func TestWebSocketDialerRefusedAfterRenewing(t *testing.T) {
	var requests atomic.Int32
	var letsIn, unknown, down atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if down.Load() {
			panic(http.ErrAbortHandler) // drops the connection
		}
		if unknown.Load() {
			http.NotFound(w, r)
			return
		}
		if !letsIn.Load() {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		if c, err := websocket.Accept(w, r, nil); err == nil {
			_ = c.CloseNow()
		}
	}))
	defer srv.Close()
	// Or the HTTP client itself tries again on a reused connection that drops.
	srv.Config.SetKeepAlivesEnabled(false)
	server, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	tokens := &fakeTokens{token: "old", renewed: "new"}
	d := &WebSocketDialer{Server: server, Volume: "home", Tokens: tokens}
	dial := func(wantRequests, wantRefreshes int32) {
		t.Helper()
		requests.Store(0)
		tokens.refreshes.Store(0)
		tr, err := d.Dial(t.Context())
		if err == nil {
			_ = tr.Close()
		}
		if letsIn.Load() != (err == nil) || err != nil && errors.Is(err, ErrRejected) == down.Load() {
			t.Errorf("Dial = %v with the server letting it in: %t", err, letsIn.Load())
		}
		if n, r := requests.Load(), tokens.refreshes.Load(); n != wantRequests || r != wantRefreshes {
			t.Errorf("%d requests and %d renewals, want %d and %d", n, r, wantRequests, wantRefreshes)
		}
	}
	dial(2, 1)
	dial(1, 0)
	dial(1, 0)
	down.Store(true)
	dial(1, 0)
	down.Store(false)
	dial(1, 0)
	letsIn.Store(true)
	dial(1, 0)
	letsIn.Store(false)
	dial(2, 1)
	dial(1, 0)
	unknown.Store(true)
	dial(1, 0)
	unknown.Store(false)
	dial(2, 1)
	d.renewedInVain.Add(-int64(renewAgainAfter))
	dial(2, 1)
	dial(1, 0)
}

// staticTokens hands out one token, and the same one again when it's
// refused, as a credential that can't be renewed.
type staticTokens string

func (s staticTokens) Token(context.Context) (string, error) { return string(s), nil }

func (s staticTokens) Refresh(context.Context, string) (string, error) { return string(s), nil }
