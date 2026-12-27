package session

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
)

// maxMessage is the largest message read: Cloudflare's WebSocket message
// limit, which a GetExtents reply for the largest file comes close to.
const maxMessage = 32 << 20

// TokenSource hands out the bearer token, and a new one once the server has
// refused one.
type TokenSource interface {
	Token(ctx context.Context) (string, error)
	// Refresh returns a token other than refused. An error wrapping
	// ErrRejected means there will be none.
	Refresh(ctx context.Context, refused string) (string, error)
}

// WebSocketDialer dials a Volume's Session endpoint on the Worker,
// `/v1/volumes/<volume>/session`, with the bearer token.
type WebSocketDialer struct {
	// Server is the Worker's root URL, http or https.
	Server *url.URL
	Volume string
	// Tokens hands out the token.
	Tokens TokenSource
	// HTTPClient is used for the upgrade; nil means http.DefaultClient. It
	// follows no redirects, whatever its CheckRedirect.
	HTTPClient *http.Client

	// renewedInVain is when the server last refused a token just renewed, in
	// Unix nanoseconds, or 0 if it has answered otherwise since.
	renewedInVain atomic.Int64
}

// renewAgainAfter is how long a Dial doesn't renew a refused token for, once
// the server has refused one just renewed. Renewing is how a client finds out
// that its sign-in has ended, so it's still tried now and then.
const renewAgainAfter = 10 * time.Minute

// Dial implements Dialer. A 4xx answer to the upgrade, other than 408 or
// 429, wraps ErrRejected, and says what a 401, 403 or 404 means. A token
// refused with a 401 is renewed through Tokens, and the upgrade tried once
// more. If that gets a 401 too, renewing doesn't help, so a later Dial that
// gets one makes only the one request, for renewAgainAfter. A redirect isn't
// followed, as it would take the token with it, and fails with an error worth
// retrying, as it may be brief.
func (d *WebSocketDialer) Dial(ctx context.Context) (Transport, error) {
	token, err := d.Tokens.Token(ctx)
	if err != nil {
		return nil, fmt.Errorf("getting the token: %w", err)
	}
	t, status, err := d.dial(ctx, token)
	if vain := d.renewedInVain.Load(); status == http.StatusUnauthorized && (vain == 0 || time.Since(time.Unix(0, vain)) >= renewAgainAfter) {
		if token, err = d.Tokens.Refresh(ctx, token); err != nil {
			return nil, fmt.Errorf("renewing the refused token: %w", err)
		}
		t, status, err = d.dial(ctx, token)
		if status == http.StatusUnauthorized {
			d.renewedInVain.Store(time.Now().UnixNano())
		}
	}
	// No answer at all, as when the network is down, says nothing about the
	// token.
	if answered := err == nil || status != 0; answered && status != http.StatusUnauthorized {
		d.renewedInVain.Store(0)
	}
	return t, err
}

// dial makes one upgrade with token, returning the status of a refusal.
func (d *WebSocketDialer) dial(ctx context.Context, token string) (Transport, int, error) {
	u := *d.Server
	u.Path = "/v1/volumes/" + url.PathEscape(d.Volume) + "/session"
	client := http.Client{}
	if d.HTTPClient != nil {
		client = *d.HTTPClient
	}
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	c, resp, err := websocket.Dial(ctx, u.String(), &websocket.DialOptions{
		HTTPClient: &client,
		HTTPHeader: http.Header{"Authorization": {"Bearer " + token}},
	})
	if resp != nil && resp.Body != nil {
		_ = resp.Body.Close()
	}
	if err != nil {
		status := 0
		if resp != nil {
			status = resp.StatusCode
		}
		if resp != nil && resp.StatusCode >= 400 && resp.StatusCode < 500 &&
			resp.StatusCode != http.StatusRequestTimeout && resp.StatusCode != http.StatusTooManyRequests {
			return nil, status, fmt.Errorf("%w: %s", ErrRejected, rejection(resp, d.Volume))
		}
		if status >= 300 && status < 400 {
			return nil, status, fmt.Errorf("dialing %s: the server redirected (%s), so check its URL", u.Redacted(), resp.Status)
		}
		return nil, status, fmt.Errorf("dialing %s: %w", u.Redacted(), err)
	}
	c.SetReadLimit(maxMessage)
	return &wsTransport{c: c, token: token}, 0, nil
}

// rejection says what the server's refusal of the upgrade means, for the
// person reading the error.
func rejection(resp *http.Response, volume string) string {
	switch resp.StatusCode {
	case http.StatusUnauthorized:
		return fmt.Sprintf("the token was refused (%s)", resp.Status)
	case http.StatusForbidden:
		return fmt.Sprintf("access was refused (%s)", resp.Status)
	case http.StatusNotFound:
		return fmt.Sprintf("the server has no Volume %q (%s)", volume, resp.Status)
	default:
		return resp.Status
	}
}

// signInEnded is the close code the server ends a Session with when its
// sign-in has ended, such as after refusing a Renew (ADR 0041).
const signInEnded websocket.StatusCode = 4401

// refusedRenew reports whether err, a connection's failure, is the server
// closing it because the sign-in has ended.
func refusedRenew(err error) bool {
	return websocket.CloseStatus(err) == signInEnded
}

// gracefulCloser is a Transport that can tell the other end it's closing
// normally, rather than just dropping.
type gracefulCloser interface {
	CloseNormally(reason string) error
}

// wsTransport is a Transport over a WebSocket.
type wsTransport struct {
	c *websocket.Conn
	// token is the credential the upgrade carried.
	token string
}

// Credential returns the credential the upgrade carried.
func (t *wsTransport) Credential() string { return t.token }

// CloseNormally closes the WebSocket with code 1000.
func (t *wsTransport) CloseNormally(reason string) error {
	if err := t.c.Close(websocket.StatusNormalClosure, reason); err != nil {
		return fmt.Errorf("closing the WebSocket: %w", err)
	}
	return nil
}

func (t *wsTransport) Read(ctx context.Context) ([]byte, error) {
	typ, b, err := t.c.Read(ctx)
	if err != nil {
		return nil, fmt.Errorf("reading from the WebSocket: %w", err)
	}
	if typ != websocket.MessageBinary {
		return nil, errors.New("the server sent a text message")
	}
	return b, nil
}

func (t *wsTransport) Write(ctx context.Context, msg []byte) error {
	if err := t.c.Write(ctx, websocket.MessageBinary, msg); err != nil {
		return fmt.Errorf("writing to the WebSocket: %w", err)
	}
	return nil
}

func (t *wsTransport) Ping(ctx context.Context) error {
	if err := t.c.Ping(ctx); err != nil {
		return fmt.Errorf("pinging: %w", err)
	}
	return nil
}

func (t *wsTransport) Close() error {
	if err := t.c.CloseNow(); err != nil {
		return fmt.Errorf("closing the WebSocket: %w", err)
	}
	return nil
}
