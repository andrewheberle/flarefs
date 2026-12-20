package data

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"strings"
	"time"

	"github.com/andrewheberle/flarefs/client/internal/tracing"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"
)

// ErrNoChunk is returned for a chunk the server doesn't have.
var ErrNoChunk = errors.New("the server has no such chunk")

// ErrTransferFailed says a chunk upload or download kept failing, from the
// network or the server, for as long as it was retried.
var ErrTransferFailed = errors.New("a chunk transfer failed")

// ErrCorruptChunk says the server holds a chunk that failed its integrity
// check. Trying again won't mend it, so a download fails at once (ADR 0030).
// An adapter maps it to EIO, as it does a chunk whose hash doesn't match.
var ErrCorruptChunk = errors.New("the server's copy of a chunk failed its integrity check")

// ErrChunkMismatch says a chunk came back from the server as bytes that
// don't match its hash or length: as unusable as a corrupt one, though the
// server didn't say so.
var ErrChunkMismatch = errors.New("a chunk came back as bytes that don't match it")

// chunkStatusHeader marks the server's 500 answer for a chunk that failed
// its integrity check, with the value "corrupt".
const chunkStatusHeader = "X-FlareFS-Chunk"

// The first wait between tries of a transfer, and the longest.
const (
	defaultBackoff = 250 * time.Millisecond
	maxBackoff     = 5 * time.Second
)

// Fetcher downloads chunks.
type Fetcher interface {
	Fetch(ctx context.Context, hash [32]byte) ([]byte, error)
}

// Uploader uploads chunks.
type Uploader interface {
	Upload(ctx context.Context, hash [32]byte, chunk []byte) error
}

// TokenSource hands out the bearer token, and a new one once the server has
// refused one.
type TokenSource interface {
	Token(ctx context.Context) (string, error)
	// Refresh returns a token other than refused.
	Refresh(ctx context.Context, refused string) (string, error)
}

// PassSource hands out the Session's Chunk pass (ADR 0046), or "" for none.
type PassSource interface {
	ChunkPass() string
}

// chunkPassHeader carries the Chunk pass beside the bearer token. A pass is a
// credential, so the name contains "token": Workers Logs keep a request
// header's value unless its name contains auth, jwt, key, secret or token.
const chunkPassHeader = "X-FlareFS-Chunk-Pass-Token"

// HTTPFetcher downloads and uploads chunks at the Worker's chunk endpoint,
// `/v1/volumes/<volume>/chunks/<sha256>`, with the bearer token, and the
// Session's Chunk pass, which lets the Worker skip checking the token.
type HTTPFetcher struct {
	// Server is the Worker's root URL.
	Server *url.URL
	Volume string
	// Tokens hands out the token.
	Tokens TokenSource
	// Passes, if set, hands out the Chunk pass each request carries.
	Passes PassSource
	// Client makes the requests; nil means http.DefaultClient.
	Client *http.Client
	// RetryFor is how long a request that fails from the network, or with
	// a 429 or 5xx, is tried again, as a dropped Session waits to
	// reconnect. Zero means it isn't.
	RetryFor time.Duration
	// OnRetry, if set, is told of each request tried again.
	OnRetry func(upload bool)
	// backoff is the first wait between tries; zero means defaultBackoff.
	backoff time.Duration
}

// Fetch implements Fetcher. It doesn't check the hash: Store does.
func (f HTTPFetcher) Fetch(ctx context.Context, hash [32]byte) (b []byte, err error) {
	ctx, span := tracing.Start(ctx, "chunk GET")
	defer tracing.End(span, &err)
	defer func() {
		if span.IsRecording() {
			span.SetAttributes(attribute.Int("flarefs.bytes", len(b)))
		}
	}()
	resp, err := f.do(ctx, http.MethodGet, hash, nil)
	if err != nil {
		return nil, fmt.Errorf("fetching a chunk: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusNotFound:
		return nil, fmt.Errorf("%x: %w", hash, ErrNoChunk)
	case http.StatusInternalServerError:
		if corrupt(resp) {
			// No hash: the error may reach a log, and a hash would
			// confirm a known file.
			return nil, fmt.Errorf("fetching a chunk: %w", ErrCorruptChunk)
		}
		return nil, fmt.Errorf("fetching chunk %x: %s", hash, resp.Status)
	default:
		return nil, fmt.Errorf("fetching chunk %x: %s", hash, resp.Status)
	}
	b, err = io.ReadAll(io.LimitReader(resp.Body, MaxChunkLength+1))
	if err != nil {
		return nil, fmt.Errorf("reading chunk %x: %w", hash, err)
	}
	return b, nil
}

// Upload implements Uploader. The server checks the chunk against its hash.
func (f HTTPFetcher) Upload(ctx context.Context, hash [32]byte, chunk []byte) (err error) {
	ctx, span := tracing.Start(ctx, "chunk PUT")
	defer tracing.End(span, &err)
	if span.IsRecording() {
		span.SetAttributes(attribute.Int("flarefs.bytes", len(chunk)))
	}
	resp, err := f.do(ctx, http.MethodPut, hash, chunk)
	if err != nil {
		return fmt.Errorf("uploading a chunk: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	if span.IsRecording() {
		// 201 if the chunk is new to the Volume, 200 if it was there.
		span.SetAttributes(attribute.Int("http.response.status_code", resp.StatusCode))
	}
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusCreated {
		return fmt.Errorf("uploading chunk %x: %s", hash, resp.Status)
	}
	return nil
}

// do sends a request for the chunk, with body as its content if it isn't
// nil, trying again with backoff for up to RetryFor if it fails from the
// network or the server. A chunk the server marks corrupt isn't tried
// again, as asking again won't mend it. A token refused with a 401 is
// renewed through Tokens, and the request sent once more at once. When it
// gives up, the error wraps ErrTransferFailed and keeps the cause only as
// text, so an adapter maps it to EIO rather than to the cause's errno.
func (f HTTPFetcher) do(ctx context.Context, method string, hash [32]byte, body []byte) (*http.Response, error) {
	wait := f.backoff
	if wait <= 0 {
		wait = defaultBackoff
	}
	deadline := time.Now().Add(f.RetryFor)
	span := trace.SpanFromContext(ctx)
	token, err := f.Tokens.Token(ctx)
	if err != nil {
		return nil, fmt.Errorf("%w: getting the token: %v", ErrTransferFailed, err)
	}
	renewed := false
	for attempt := 1; ; attempt++ {
		if attempt > 1 && span.IsRecording() {
			span.SetAttributes(attribute.Int("flarefs.attempts", attempt))
		}
		resp, err := f.try(ctx, method, hash, body, token)
		var cause error
		switch {
		case err != nil:
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			cause = err
		case corrupt(resp):
			return resp, nil
		case resp.StatusCode == http.StatusUnauthorized && f.Tokens != nil && !renewed:
			_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
			_ = resp.Body.Close()
			renewed = true
			if token, err = f.Tokens.Refresh(ctx, token); err != nil {
				if ctx.Err() != nil {
					return nil, ctx.Err()
				}
				return nil, fmt.Errorf("%w: renewing the refused token: %v", ErrTransferFailed, err)
			}
			continue
		case resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500:
			cause = errors.New(resp.Status)
			_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
			_ = resp.Body.Close()
		default:
			return resp, nil
		}
		if time.Now().Add(wait).After(deadline) {
			return nil, fmt.Errorf("%w, after %d tries: %v", ErrTransferFailed, attempt, cause)
		}
		// Up to 20% less, so many clients don't retry in step.
		timer := time.NewTimer(wait - time.Duration(rand.Int64N(int64(wait)/5+1)))
		select {
		case <-timer.C:
		case <-ctx.Done():
			timer.Stop()
			return nil, ctx.Err()
		}
		wait = min(wait*2, maxBackoff)
		if f.OnRetry != nil {
			f.OnRetry(method == http.MethodPut)
		}
	}
}

// corrupt reports whether resp is the server's answer for a chunk that
// failed its integrity check.
func corrupt(resp *http.Response) bool {
	return resp.StatusCode == http.StatusInternalServerError && resp.Header.Get(chunkStatusHeader) == "corrupt"
}

// try sends one request for the chunk. On a recording span it notes
// whether the connection was reused and the Cloudflare Ray ID of the reply,
// which names the request in the Worker's traces (#156).
func (f HTTPFetcher) try(ctx context.Context, method string, hash [32]byte, body []byte, token string) (*http.Response, error) {
	span := trace.SpanFromContext(ctx)
	if span.IsRecording() {
		ctx = httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{
			GotConn: func(info httptrace.GotConnInfo) {
				span.SetAttributes(attribute.Bool("flarefs.conn_reused", info.Reused))
			},
		})
	}
	u := *f.Server
	u.Path = "/v1/volumes/" + url.PathEscape(f.Volume) + "/chunks/" + hex.EncodeToString(hash[:])
	var r io.Reader
	if body != nil {
		// A bytes.Reader gives the request its Content-Length, which the
		// server requires.
		r = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, u.String(), r)
	if err != nil {
		return nil, fmt.Errorf("building the request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	if f.Passes != nil {
		if pass := f.Passes.ChunkPass(); pass != "" {
			req.Header.Set(chunkPassHeader, pass)
		}
	}
	client := f.Client
	if client == nil {
		client = http.DefaultClient
	}
	if req.Header.Get(chunkPassHeader) != "" {
		client = keepPassOn(client, u.Host)
	}
	resp, err := client.Do(req)
	if err == nil && span.IsRecording() {
		setRay(span, resp.Header.Get("CF-Ray"))
	}
	return resp, err
}

// keepPassOn returns a copy of client that drops the Chunk pass from a
// redirect to any host but host. net/http drops the bearer token from such
// a redirect itself, but copies custom headers like the pass.
func keepPassOn(client *http.Client, host string) *http.Client {
	c := *client
	check := client.CheckRedirect
	c.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if req.URL.Host != host {
			req.Header.Del(chunkPassHeader)
		}
		if check != nil {
			return check(req, via)
		}
		if len(via) >= 10 {
			return errors.New("stopped after 10 redirects")
		}
		return nil
	}
	return &c
}

// setRay records a reply's Cloudflare Ray ID on span, and the colo that
// served it, which is the ID's suffix after its last "-".
func setRay(span trace.Span, ray string) {
	if ray == "" {
		return
	}
	span.SetAttributes(attribute.StringSlice("http.response.header.cf-ray", []string{ray}))
	if i := strings.LastIndexByte(ray, '-'); i >= 0 && i < len(ray)-1 {
		span.SetAttributes(attribute.String("flarefs.colo", ray[i+1:]))
	}
}
