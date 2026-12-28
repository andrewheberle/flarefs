package data

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math/rand/v2"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"strings"
	"time"

	"github.com/andrewheberle/flarefs/client/internal/logattr"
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

// defaultStallAfter is how long a try of a transfer may go without sending
// or receiving anything before it's given up. Without it, a request that's
// accepted and never answered would hold a save forever.
const defaultStallAfter = 30 * time.Second

// errStalled is why a try that stalled was cancelled.
var errStalled = errors.New("nothing was sent or received")

// RetryMessage is the message of the debug line logged for each request
// tried again. The scenario suite looks for it.
const RetryMessage = "trying a chunk transfer again"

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
	// Transport makes the connections; nil means one shared by every
	// HTTPFetcher without its own.
	Transport *Transport
	// RetryFor is how long a request that fails from the network, or with
	// a redirect, a 429 or a 5xx, is tried again, as a dropped Session waits to
	// reconnect. Zero means it isn't. A transfer's first stall is tried
	// again however long it took, and its second ends it.
	RetryFor time.Duration
	// StallAfter is how long a try may go without sending or receiving
	// anything before it's cancelled as stalled; zero means 30 s. Only
	// tests set it.
	StallAfter time.Duration
	// Logger, if set, is warned of each try that stalls, and told at debug
	// level why each request is tried again.
	Logger *slog.Logger
	// OnRetry, if set, is told of each request tried again. It isn't told
	// of one that net/http itself sends again, as a reused connection had
	// closed.
	OnRetry func(upload bool)
	// backoff is the first wait between tries; zero means defaultBackoff.
	backoff time.Duration
}

// Fetch implements Fetcher. It doesn't check the hash: Store does. Its
// errors, and Upload's, never hold the hash: they reach logs and traces,
// where it would confirm a known file.
func (f HTTPFetcher) Fetch(ctx context.Context, hash [32]byte) (b []byte, err error) {
	ctx, span := tracing.Start(ctx, "chunk GET")
	defer tracing.End(span, &err)
	defer func() {
		if span.IsRecording() {
			span.SetAttributes(attribute.Int("flarefs.bytes", len(b)))
		}
	}()
	a, err := f.do(ctx, http.MethodGet, hash, nil)
	if err != nil {
		return nil, fmt.Errorf("fetching a chunk: %w", err)
	}
	switch {
	case a.code == http.StatusOK:
		return a.body, nil
	case a.code == http.StatusNotFound:
		return nil, fmt.Errorf("fetching a chunk: %w", ErrNoChunk)
	case a.corrupt:
		return nil, fmt.Errorf("fetching a chunk: %w", ErrCorruptChunk)
	default:
		return nil, fmt.Errorf("fetching a chunk: %s", a.status)
	}
}

// Upload implements Uploader. The server checks the chunk against its hash.
func (f HTTPFetcher) Upload(ctx context.Context, hash [32]byte, chunk []byte) (err error) {
	ctx, span := tracing.Start(ctx, "chunk PUT")
	defer tracing.End(span, &err)
	if span.IsRecording() {
		span.SetAttributes(attribute.Int("flarefs.bytes", len(chunk)))
	}
	a, err := f.do(ctx, http.MethodPut, hash, chunk)
	if err != nil {
		return fmt.Errorf("uploading a chunk: %w", err)
	}
	if span.IsRecording() {
		// 201 if the chunk is new to the Volume, 200 if it was there.
		span.SetAttributes(attribute.Int("http.response.status_code", a.code))
	}
	if a.code != http.StatusOK && a.code != http.StatusCreated {
		return fmt.Errorf("uploading a chunk: %s", a.status)
	}
	return nil
}

// answer is a response that was read whole.
type answer struct {
	code int
	// status is the code with its standard name, for error text.
	status string
	// corrupt says the server marked the chunk as one that failed its
	// integrity check.
	corrupt bool
	// body is a downloaded chunk, up to a byte over the longest there can
	// be. It's nil for any other answer.
	body []byte
}

// do sends a request for the chunk, with body as its content if it isn't
// nil, and reads the answer, trying again with backoff for up to RetryFor if
// it fails from the network, partway through a download too, or the server,
// or is redirected, which it doesn't follow.
// The first try to stall is followed by another even if that's past
// RetryFor, and a second stall ends the transfer. A chunk the server marks
// corrupt isn't tried again, as asking again won't mend it. A token refused
// with a 401 is renewed through Tokens, and the request sent once more at
// once. When it gives up, the error wraps ErrTransferFailed and keeps the
// cause only as text, so an adapter maps it to EIO rather than to the
// cause's errno.
func (f HTTPFetcher) do(ctx context.Context, method string, hash [32]byte, body []byte) (answer, error) {
	wait := f.backoff
	if wait <= 0 {
		wait = defaultBackoff
	}
	deadline := time.Now().Add(f.RetryFor)
	span := trace.SpanFromContext(ctx)
	token, err := f.Tokens.Token(ctx)
	if err != nil {
		return answer{}, fmt.Errorf("%w: getting the token: %v", ErrTransferFailed, err)
	}
	renewed, stalled := false, false
	for attempt := 1; ; attempt++ {
		if attempt > 1 && span.IsRecording() {
			span.SetAttributes(attribute.Int("flarefs.attempts", attempt))
		}
		a, err := f.try(ctx, method, hash, body, token)
		var cause error
		giveUp := time.Now().Add(wait).After(deadline)
		switch {
		case err != nil:
			if ctx.Err() != nil {
				return answer{}, ctx.Err()
			}
			cause = err
			if errors.Is(err, errStalled) {
				f.warnStalled(ctx, method)
				giveUp = stalled
				stalled = true
			}
		case a.corrupt:
			return a, nil
		case a.code == http.StatusUnauthorized && f.Tokens != nil && !renewed:
			renewed = true
			if token, err = f.Tokens.Refresh(ctx, token); err != nil {
				if ctx.Err() != nil {
					return answer{}, ctx.Err()
				}
				return answer{}, fmt.Errorf("%w: renewing the refused token: %v", ErrTransferFailed, err)
			}
			continue
		case a.code == http.StatusTooManyRequests || a.code >= 500:
			cause = errors.New(a.status)
		case a.code >= 300 && a.code < 400:
			cause = fmt.Errorf("the server redirected (%s), so check its URL", a.status)
		default:
			return a, nil
		}
		if giveUp {
			return answer{}, fmt.Errorf("%w, after %d tries: %v", ErrTransferFailed, attempt, cause)
		}
		// Up to 20% less, so many clients don't retry in step.
		timer := time.NewTimer(wait - time.Duration(rand.Int64N(int64(wait)/5+1)))
		select {
		case <-timer.C:
		case <-ctx.Done():
			timer.Stop()
			return answer{}, ctx.Err()
		}
		wait = min(wait*2, maxBackoff)
		f.logRetry(ctx, method, cause)
		if f.OnRetry != nil {
			f.OnRetry(method == http.MethodPut)
		}
	}
}

// warnStalled logs that a try stalled. It names no chunk, as a hash would
// confirm a known file.
func (f HTTPFetcher) warnStalled(ctx context.Context, method string) {
	if f.Logger == nil {
		return
	}
	f.Logger.WarnContext(ctx, "a chunk transfer stalled", slog.String("direction", direction(method)), slog.Duration("waited", f.stallAfter()))
}

// logRetry logs that a request is tried again, and why. The cause stays on
// the machine, as it can hold an address.
func (f HTTPFetcher) logRetry(ctx context.Context, method string, cause error) {
	if f.Logger == nil {
		return
	}
	f.Logger.DebugContext(ctx, RetryMessage, slog.String("direction", direction(method)), logattr.Local("cause", cause))
}

// direction names which way a request with method carries its chunk.
func direction(method string) string {
	if method == http.MethodPut {
		return "upload"
	}
	return "download"
}

func (f HTTPFetcher) stallAfter() time.Duration {
	if f.StallAfter > 0 {
		return f.StallAfter
	}
	return defaultStallAfter
}

// try sends one request for the chunk and reads the answer. If nothing is
// sent or received for the stall timeout, it cancels the request, and
// returns errStalled. The request carries the trace context of ctx's span,
// the same on every try of a transfer. On a recording span it notes whether
// the connection was reused and the Cloudflare Ray ID of the reply, which
// names the request in the Worker's traces (#156).
func (f HTTPFetcher) try(ctx context.Context, method string, hash [32]byte, body []byte, token string) (_ answer, err error) {
	span := trace.SpanFromContext(ctx)
	if span.IsRecording() {
		ctx = httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{
			GotConn: func(info httptrace.GotConnInfo) {
				span.SetAttributes(attribute.Bool("flarefs.conn_reused", info.Reused))
			},
		})
	}
	transport := f.Transport
	if transport == nil {
		transport = sharedTransport()
	}
	conns := transport.connections()

	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	after := f.stallAfter()
	stall := time.AfterFunc(after, func() { cancel(errStalled) })
	defer stall.Stop()
	progress := func() { stall.Reset(after) }
	defer func() {
		if err != nil && errors.Is(context.Cause(ctx), errStalled) {
			transport.leave(conns)
			err = fmt.Errorf("%w for %s", errStalled, after)
		}
	}()

	// The path comes after, as an error here names the URL, and with it the
	// chunk's hash.
	req, err := http.NewRequestWithContext(ctx, method, f.Server.String(), nil)
	if err != nil {
		return answer{}, fmt.Errorf("building the request: %w", err)
	}
	req.URL.Path = "/v1/volumes/" + url.PathEscape(f.Volume) + "/chunks/" + hex.EncodeToString(hash[:])
	if len(body) > 0 {
		// The transport reads more of the body once it has sent what it
		// read before.
		req.GetBody = func() (io.ReadCloser, error) {
			return io.NopCloser(progressReader{bytes.NewReader(body), progress}), nil
		}
		req.Body, _ = req.GetBody()
		// The server requires it.
		req.ContentLength = int64(len(body))
		// Not a mistake: with this key in the map, net/http takes the PUT as
		// safe to send again, and as it has no value, it isn't sent. So if a
		// reused connection closes before any answer, net/http sends the PUT
		// again at once on another, as it does a GET (#639). It's safe, as a
		// chunk is named by its hash. If sending the body fails partway,
		// net/http gives up, and do tries again.
		req.Header["Idempotency-Key"] = nil
	}
	req.Header.Set("Authorization", "Bearer "+token)
	if f.Passes != nil {
		if pass := f.Passes.ChunkPass(); pass != "" {
			req.Header.Set(chunkPassHeader, pass)
		}
	}
	tracing.Inject(ctx, req.Header)
	// Cancelling the request doesn't always end it: over HTTP/2, reading and
	// closing the response's body can wait to write to a connection that no
	// longer takes writes, for as long as the system keeps it open. So a
	// try that's cancelled leaves send behind, to end with the connection.
	type result struct {
		a   answer
		err error
	}
	sent := make(chan result, 1)
	go func() {
		a, err := send(req, conns, progress)
		sent <- result{a, err}
	}()
	select {
	case r := <-sent:
		return r.a, r.err
	case <-ctx.Done():
		return answer{}, context.Cause(ctx) //nolint:wrapcheck // do says what failed.
	}
}

// send makes the request with conns and reads the answer, calling progress
// as it sends and receives. See try, which may stop waiting for it.
func send(req *http.Request, conns *http.Transport, progress func()) (answer, error) {
	// Not through an http.Client, whose errors name the URL, and with it the
	// chunk's hash, and which follows redirects. The server never redirects
	// these, and following one could take the credentials off https or to
	// another host.
	resp, err := conns.RoundTrip(req)
	if err != nil {
		return answer{}, err //nolint:wrapcheck // do says what failed.
	}
	defer func() { _ = resp.Body.Close() }()
	progress()
	if span := trace.SpanFromContext(req.Context()); span.IsRecording() {
		setRay(span, resp.Header.Get("CF-Ray"))
	}
	a := answer{code: resp.StatusCode, status: statusText(resp.StatusCode)}
	a.corrupt = a.code == http.StatusInternalServerError && resp.Header.Get(chunkStatusHeader) == "corrupt"
	received := progressReader{resp.Body, progress}
	if req.Method == http.MethodGet && a.code == http.StatusOK {
		if a.body, err = io.ReadAll(io.LimitReader(received, MaxChunkLength+1)); err != nil {
			return answer{}, fmt.Errorf("reading the chunk: %w", err)
		}
		return a, nil
	}
	// These are final, so they don't wait for the rest, which could stall.
	if a.corrupt || a.code == http.StatusNotFound {
		return a, nil
	}
	// The rest says nothing more, and is read so the connection can be used
	// again. Failing to matters only if it stalled.
	if _, err := io.Copy(io.Discard, io.LimitReader(received, 4096)); err != nil && context.Cause(req.Context()) != nil {
		return answer{}, fmt.Errorf("reading the answer: %w", err)
	}
	return a, nil
}

// statusText returns a status code with its standard name. The response's
// own text comes from the server or a proxy, which could quote the URL, and
// with it the chunk's hash.
func statusText(code int) string {
	name := http.StatusText(code)
	if name == "" {
		return fmt.Sprintf("status %d", code)
	}
	return fmt.Sprintf("%d %s", code, name)
}

// maxProgressRead is the most a progressReader reads at once. Over HTTP/2 the
// transport would otherwise read up to a whole chunk, and show nothing while
// it sends it, which takes more than the stall timeout on a slow link with
// several uploads under way.
const maxProgressRead = 16 << 10

// progressReader calls progress before and after each read of r: before, as
// what an upload read last has been handed to the connection, and after, as a
// download received something.
type progressReader struct {
	r        io.Reader
	progress func()
}

func (p progressReader) Read(b []byte) (int, error) {
	p.progress()
	n, err := p.r.Read(b[:min(len(b), maxProgressRead)])
	if n > 0 {
		p.progress()
	}
	return n, err //nolint:wrapcheck // a Reader's EOF has to be returned as it is.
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
