// Package spike is the client side of the S1/S2 spike Worker (#30): an HTTP
// client that adds the bearer token and times each call, and percentile
// helpers.
package spike

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

// Client calls the spike Worker at a base URL with the SPIKE_TOKEN.
type Client struct {
	Base  string
	Token string
	HTTP  *http.Client
}

// NewClient returns a client with its own connection pool. Reuse it to
// measure warm requests; make a new one to measure a cold one.
func NewClient(base, token string, maxConns int) *Client {
	t := &http.Transport{
		Proxy:               http.ProxyFromEnvironment,
		DialContext:         (&net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
		ForceAttemptHTTP2:   true,
		MaxIdleConns:        maxConns,
		MaxIdleConnsPerHost: maxConns,
		IdleConnTimeout:     90 * time.Second,
		TLSHandshakeTimeout: 10 * time.Second,
	}
	return &Client{Base: strings.TrimRight(base, "/"), Token: token, HTTP: &http.Client{Transport: t, Timeout: 120 * time.Second}}
}

// TokenFromEnv reads SPIKE_TOKEN, or exits with a message saying how to set it.
func TokenFromEnv() string {
	t := os.Getenv("SPIKE_TOKEN")
	if t == "" {
		fmt.Fprintln(os.Stderr, "set SPIKE_TOKEN to the token given to `wrangler secret put SPIKE_TOKEN`")
		os.Exit(2)
	}
	return t
}

// Result is one timed call.
type Result struct {
	Status  int
	Body    []byte
	Elapsed time.Duration
}

// Do makes one call and times it, from sending the request to reading the
// whole body.
func (c *Client) Do(ctx context.Context, method, path string, query url.Values) (Result, error) {
	u := c.Base + path
	if len(query) > 0 {
		u += "?" + query.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, method, u, nil)
	if err != nil {
		return Result{}, err
	}
	req.Header.Set("Authorization", "Bearer "+c.Token)
	start := time.Now()
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return Result{}, err
	}
	body, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	elapsed := time.Since(start)
	if err != nil {
		return Result{}, err
	}
	return Result{Status: resp.StatusCode, Body: body, Elapsed: elapsed}, nil
}

// JSON makes a call that must succeed and decodes its JSON reply.
func (c *Client) JSON(ctx context.Context, method, path string, query url.Values, out any) (Result, error) {
	r, err := c.Do(ctx, method, path, query)
	if err != nil {
		return r, err
	}
	if r.Status != http.StatusOK {
		return r, &StatusError{Status: r.Status, Body: strings.TrimSpace(string(r.Body))}
	}
	if out != nil {
		if err := json.Unmarshal(r.Body, out); err != nil {
			return r, fmt.Errorf("decoding %s: %w", path, err)
		}
	}
	return r, nil
}

// StatusError is a non-200 reply.
type StatusError struct {
	Status int
	Body   string
}

func (e *StatusError) Error() string { return fmt.Sprintf("HTTP %d: %s", e.Status, e.Body) }

// IsOverloaded reports whether err is the Worker's 503 for an overloaded
// Durable Object.
func IsOverloaded(err error) bool {
	var se *StatusError
	return errors.As(err, &se) && se.Status == http.StatusServiceUnavailable
}

// WebSocketURL turns the base URL into a ws:// or wss:// URL for path.
func (c *Client) WebSocketURL(path string, query url.Values) string {
	u := c.Base + path
	if len(query) > 0 {
		u += "?" + query.Encode()
	}
	switch {
	case strings.HasPrefix(u, "https://"):
		return "wss://" + strings.TrimPrefix(u, "https://")
	case strings.HasPrefix(u, "http://"):
		return "ws://" + strings.TrimPrefix(u, "http://")
	}
	return u
}
