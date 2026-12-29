package backup

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math/rand/v2"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/andrewheberle/flarefs/client/internal/data"
	flarefsv1 "github.com/andrewheberle/flarefs/client/internal/gen/flarefs/v1"
	"github.com/andrewheberle/flarefs/client/internal/tracing"
	"go.opentelemetry.io/otel/attribute"
	"google.golang.org/protobuf/proto"
)

// ErrRefused is the server refusing the service key.
var ErrRefused = errors.New("the server refused the service key: it may be revoked or expired, or lack the backup scope, or have been issued in the last minute or so")

// errStartOver is the server refusing to export from where an earlier
// export finished: it's too old, or the Volume was rolled back since.
var errStartOver = errors.New("the server can't export from the last snapshot")

// errNoChunk is returned for a chunk the server doesn't have.
var errNoChunk = errors.New("the server has no such chunk")

// errDamaged is returned for a chunk whose bytes keep differing from the
// SHA-256 R2 keeps of them.
var errDamaged = errors.New("the chunk doesn't match its checksum")

const (
	// maxSealedChunk is the largest chunk as R2 stores it: a format byte, a
	// 12-byte nonce, the largest chunk and a 16-byte tag.
	maxSealedChunk = data.MaxChunkLength + 1 + 12 + 16
	// maxPage is more than any ExportPage: the server ends one at about
	// 4 MiB of records.
	maxPage = 64 << 20
	// maxPages is more than any export has. A page that isn't the last has
	// 2,000 records or about 4 MiB of them, so this many hold 200 million, or
	// 400 GB, and a Volume's whole database is at most 10 GB.
	maxPages = 100_000
	// maxEmptyPages is how many pages in a row may have no records. The
	// server sends none but the last. Its cursors can't tell that an export
	// stands still, as each is sealed afresh.
	maxEmptyPages = 100

	// retryFor is how long a request the network or the server fails is
	// tried again, so a run outlasts a short outage.
	retryFor     = 10 * time.Minute
	firstBackoff = 500 * time.Millisecond
	maxBackoff   = 30 * time.Second
	// startFor is retryFor until the server has answered a request, as a
	// wrong address never will. startMaxBackoff keeps the tries close enough
	// together to notice a server that's back within it.
	startFor        = 30 * time.Second
	startMaxBackoff = 2 * time.Second
	// stallAfter is how long a request may go without receiving anything
	// before it's tried again. Without it, one lost connection would hold
	// the folder's lock for good.
	stallAfter = time.Minute
	// warnEvery is how long after a warning that requests are failing the
	// next one is logged, while they go on failing.
	warnEvery = 5 * time.Minute
	// calmAfter is how long without a failed try ends an outage, so the next
	// failure is logged at once. It's longer than the wait between two
	// failures of one request, which is at most stallAfter and maxBackoff.
	calmAfter = 2 * time.Minute
	// recoveredAfter is calmAfter once a try that started after the last
	// failed one has succeeded. A success alone isn't enough: a server that
	// refuses some of the requests would have most failures logged.
	recoveredAfter = 30 * time.Second
	// damagedTries is how often a chunk that doesn't match its checksum is
	// downloaded, as the damage may be on the way.
	damagedTries = 3
)

// client reads a Volume's export and its sealed chunks, or with the admin
// token, repairs its lost chunks.
type client struct {
	server *url.URL
	volume string
	// key is the service key, or the admin token.
	key string
	// refused is the error for a 401. nil means ErrRefused.
	refused error
	http    *http.Client
	limit   *limiter
	log     *slog.Logger
	// retryFor, startFor, backoff and stall are the constants above, except
	// in tests.
	retryFor, startFor, backoff, stall time.Duration
	// maxPages is the constant too.
	maxPages int

	// answered is whether the headers of an answer have arrived, other than a
	// 429 or 5xx.
	answered atomic.Bool
	outage   outage
}

// outage says which failed tries to log, as many requests can fail at once.
type outage struct {
	mu sync.Mutex
	// failed is when a try last failed, and warned when one was last logged.
	failed, warned time.Time
	// recovered is whether a try that started after failed has succeeded.
	recovered bool
}

// shouldWarn notes a failed try, and reports whether to log it.
func (o *outage) shouldWarn() bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	now := time.Now()
	since := now.Sub(o.failed)
	fresh := since >= calmAfter || o.recovered && since >= recoveredAfter
	o.failed, o.recovered = now, false
	if !fresh && now.Sub(o.warned) < warnEvery {
		return false
	}
	o.warned = now
	return true
}

// succeeded notes a try that began at started and got its whole answer.
func (o *outage) succeeded(started time.Time) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if started.After(o.failed) {
		o.recovered = true
	}
}

// over makes the next failed try one to log.
func (o *outage) over() {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.failed, o.warned = time.Time{}, time.Time{}
}

// newClient returns a client that makes up to conns requests at once, and
// what closes its connections.
func newClient(server *url.URL, volume, key string, conns int, log *slog.Logger) (*client, func(), error) {
	transport, ok := http.DefaultTransport.(*http.Transport)
	if !ok {
		return nil, nil, errors.New("the default HTTP transport isn't one")
	}
	transport = transport.Clone()
	transport.MaxIdleConnsPerHost = conns
	return &client{
		server: server, volume: volume, key: key,
		http: &http.Client{
			Transport: transport,
			// The server never redirects these routes, and following one
			// could take the key elsewhere, or off HTTPS.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
		log:      log,
		retryFor: retryFor, startFor: startFor, backoff: firstBackoff, stall: stallAfter,
		maxPages: maxPages,
	}, transport.CloseIdleConnections, nil
}

// request is what to ask the server.
type request struct {
	method string
	// path is the whole path, already escaped.
	path  string
	query url.Values
	body  []byte
	// limit is the most bytes the answer may have.
	limit int64
}

// answer is a response that was read whole, or only the status and headers of
// one that refuses the request for good.
type answer struct {
	status int
	header http.Header
	body   []byte
}

// currentKey returns the Volume's key as it's wrapped now, from the first
// page of an export.
func (c *client) currentKey(ctx context.Context, from string) (*flarefsv1.WrappedKey, error) {
	p, err := c.page(ctx, url.Values{"from": {from}})
	if errors.Is(err, errStartOver) {
		p, err = c.page(ctx, nil)
	}
	if err != nil {
		return nil, err
	}
	return p.GetKey(), nil
}

// export reads an export page by page, passing each to page: a full one
// with from empty, and otherwise what changed since the export that
// finished with from. It returns errStartOver if the server can't go on
// from there, perhaps after some pages, and another error if the export goes on
// without giving anything, or past maxPages.
func (c *client) export(ctx context.Context, from string, page func(*flarefsv1.ExportPage) error) (finished string, err error) {
	query := url.Values{}
	if from != "" {
		query.Set("from", from)
	}
	empty := 0
	for range c.maxPages {
		p, err := c.page(ctx, query)
		if err != nil {
			return "", err
		}
		if err := page(p); err != nil {
			return "", err
		}
		switch at := p.GetProgress().(type) {
		case *flarefsv1.ExportPage_Finished:
			if at.Finished == "" {
				return "", errors.New("reading the export: the last page has no token")
			}
			return at.Finished, nil
		case *flarefsv1.ExportPage_Cursor:
			if at.Cursor == "" || at.Cursor == query.Get("cursor") {
				return "", errors.New("reading the export: a page doesn't say where the next one starts")
			}
			if len(p.GetRecords()) > 0 {
				empty = 0
			} else if empty++; empty == maxEmptyPages {
				return "", fmt.Errorf("reading the export: it isn't getting anywhere, as the last %d pages had no records: the server may be faulty", empty)
			}
			query = url.Values{"cursor": {at.Cursor}}
		default:
			return "", errors.New("reading the export: a page doesn't say whether it's the last")
		}
	}
	return "", fmt.Errorf("reading the export: it hasn't ended after %d pages, more than any Volume needs: the server may be faulty", c.maxPages)
}

func (c *client) page(ctx context.Context, query url.Values) (_ *flarefsv1.ExportPage, err error) {
	ctx, span := tracing.Start(ctx, "backup export page")
	defer tracing.End(span, &err)
	a, err := c.get(ctx, "export", query, maxPage)
	if err != nil {
		return nil, fmt.Errorf("reading the export: %w", err)
	}
	switch a.status {
	case http.StatusOK:
	case http.StatusGone:
		return nil, errStartOver
	case http.StatusNotFound:
		return nil, fmt.Errorf("reading the export: the server has no Volume %q for this service account: check its ID, and that its viewers or users list names the account", c.volume)
	default:
		return nil, fmt.Errorf("reading the export: the server answered %d %s", a.status, http.StatusText(a.status))
	}
	p := &flarefsv1.ExportPage{}
	if err := proto.Unmarshal(a.body, p); err != nil {
		return nil, fmt.Errorf("decoding a page of the export: %w", err)
	}
	if err := checkPage(p); err != nil {
		return nil, fmt.Errorf("reading the export: %w", err)
	}
	span.SetAttributes(attribute.Int("flarefs.records", len(p.GetRecords())))
	return p, nil
}

// checkPage checks what a page holds before the folder relies on it.
func checkPage(p *flarefsv1.ExportPage) error {
	k := p.GetKey()
	if !plainID.MatchString(k.GetId()) || !plainID.MatchString(k.GetMasterId()) || len(k.GetWrapped()) == 0 {
		return errors.New("a page has no valid wrapped key")
	}
	for _, r := range p.GetRecords() {
		if err := checkRecord(r); err != nil {
			return err
		}
	}
	return nil
}

// chunk downloads the chunk with this keyed name, as R2 stores it, with the
// SHA-256 it was checked against.
func (c *client) chunk(ctx context.Context, name chunkName) (b []byte, sum [32]byte, err error) {
	ctx, span := tracing.Start(ctx, "backup chunk GET")
	defer tracing.End(span, &err)
	for range damagedTries {
		a, err := c.get(ctx, "chunks/"+hex.EncodeToString(name[:]), nil, maxSealedChunk)
		if err != nil {
			return nil, sum, fmt.Errorf("downloading a chunk: %w", err)
		}
		switch a.status {
		case http.StatusOK:
		case http.StatusNotFound:
			return nil, sum, errNoChunk
		default:
			return nil, sum, fmt.Errorf("downloading a chunk: the server answered %d %s", a.status, http.StatusText(a.status))
		}
		want, ok := parseDigest(a.header.Get("Repr-Digest"))
		if !ok {
			return nil, sum, errors.New("downloading a chunk: the server gave no checksum for it: the server may be older than this client")
		}
		if sum = sha256.Sum256(a.body); sum == want {
			span.SetAttributes(attribute.Int("flarefs.bytes", len(a.body)))
			return a.body, sum, nil
		}
	}
	return nil, sum, errDamaged
}

// parseDigest reads the SHA-256 from a Repr-Digest header (RFC 9530).
func parseDigest(header string) (sum [32]byte, ok bool) {
	for _, member := range strings.Split(header, ",") {
		v, found := strings.CutPrefix(strings.TrimSpace(member), "sha-256=:")
		if !found {
			continue
		}
		b, err := base64.StdEncoding.DecodeString(strings.TrimSuffix(v, ":"))
		if err != nil || len(b) != len(sum) {
			return sum, false
		}
		return [32]byte(b), true
	}
	return sum, false
}

// get sends a GET for path under the Volume's backup routes, and reads the
// answer, of at most limit bytes. See do.
func (c *client) get(ctx context.Context, path string, query url.Values, limit int64) (answer, error) {
	return c.do(ctx, request{method: http.MethodGet, path: "/v1/volumes/" + c.volume + "/backup/" + path, query: query, limit: limit})
}

// errNoAnswer ends a try that's still waiting for the server's first answer
// when the time for it is up.
var errNoAnswer = errors.New("the server didn't answer in time")

// do sends a request, and reads the answer. One that fails from the network,
// or with a 429 or 5xx, is tried again with backoff for up to retryFor, or
// startFor if the server has answered none yet. Until then, a host that
// doesn't exist is final. A 401 always is, as neither a service key nor the
// admin token can be renewed.
func (c *client) do(ctx context.Context, r request) (answer, error) {
	wait := c.backoff
	started := time.Now()
	var last error
	for attempt := 1; ; attempt++ {
		tried := time.Now()
		a, err := c.try(ctx, r, started.Add(c.startFor))
		switch {
		case ctx.Err() != nil:
			return answer{}, ctx.Err()
		case err != nil:
		case a.status == http.StatusUnauthorized:
			return answer{}, cmp.Or(c.refused, ErrRefused)
		case passing(a.status):
			err = fmt.Errorf("the server answered %d %s", a.status, http.StatusText(a.status))
		default:
			// The body of a refusal isn't read, so it may not have arrived.
			if a.status < http.StatusBadRequest {
				c.outage.succeeded(tried)
			}
			return a, nil
		}
		if errors.Is(err, errNoAnswer) && last != nil {
			// It may have had only a moment, so the try before it says more.
			err = fmt.Errorf("%w, and the try before failed: %w", err, last)
		}
		last = err

		limit := c.retryFor
		if !c.answered.Load() {
			if dns, ok := errors.AsType[*net.DNSError](err); ok && dns.IsNotFound {
				return answer{}, fmt.Errorf("there's no host named %q: check the address", dns.Name)
			}
			limit, wait = min(limit, c.startFor), min(wait, startMaxBackoff)
		}
		left := limit - time.Since(started)
		giveUp := wait > left
		if c.outage.shouldWarn() {
			if giveUp {
				// The first try can take all the time there is.
				c.log.Warn("a request to the server failed: giving up", slog.Any("err", err))
			} else {
				c.log.Warn("a request to the server failed: trying again", slog.Any("err", err), slog.Duration("for_up_to", left.Round(time.Second)))
			}
		}
		if giveUp {
			tries := "tries"
			if attempt == 1 {
				tries = "try"
			}
			return answer{}, fmt.Errorf("gave up after %d %s: %w", attempt, tries, err)
		}
		// Up to 20% less, so downloads failing together don't retry in step.
		if err := sleep(ctx, wait-time.Duration(rand.Int64N(int64(wait)/5+1))); err != nil {
			return answer{}, err
		}
		wait = min(wait*2, maxBackoff)
	}
}

// passing reports whether a request answered with status may succeed later.
func passing(status int) bool {
	return status == http.StatusTooManyRequests || status >= 500
}

// try sends a request once. If the server has answered none yet, it has until
// startBy to begin an answer.
func (c *client) try(ctx context.Context, r request, startBy time.Time) (answer, error) {
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	stalled := time.AfterFunc(c.stall, func() { cancel(fmt.Errorf("nothing arrived for %s", c.stall)) })
	defer stalled.Stop()
	late := time.AfterFunc(time.Until(startBy), func() {
		if !c.answered.Load() {
			cancel(errNoAnswer)
		}
	})
	defer late.Stop()

	u := *c.server
	u.Path = r.path
	u.RawQuery = r.query.Encode()
	var sending io.Reader
	if r.body != nil {
		// What's sent shows it hasn't stalled, as what arrives does.
		sending = &progressReader{r: bytes.NewReader(r.body), progress: func() { stalled.Reset(c.stall) }}
	}
	req, err := http.NewRequestWithContext(ctx, r.method, u.String(), sending)
	if err != nil {
		return answer{}, fmt.Errorf("building the request: %w", err)
	}
	if r.body != nil {
		req.ContentLength = int64(len(r.body))
	}
	req.Header.Set("Authorization", "Bearer "+c.key)
	resp, err := c.http.Do(req)
	if err != nil {
		return answer{}, causeOf(ctx, withoutURL(err))
	}
	defer func() { _ = resp.Body.Close() }()
	// The address is right, even if the body is then cut short. It also ends
	// the wait for startBy, as the first page can take longer than startFor to
	// arrive on a slow line, or under a low rate limit.
	if !passing(resp.StatusCode) && !c.answered.Swap(true) {
		c.outage.over()
	}
	if resp.StatusCode >= http.StatusBadRequest && !passing(resp.StatusCode) {
		// It's final, and only its status is used, so a body that stalls or is
		// cut short mustn't have it tried again.
		return answer{status: resp.StatusCode, header: resp.Header}, nil
	}
	var body bytes.Buffer
	buf := make([]byte, 32<<10)
	for {
		stalled.Reset(c.stall)
		n, err := resp.Body.Read(buf)
		body.Write(buf[:n])
		if int64(body.Len()) > r.limit {
			return answer{}, fmt.Errorf("the answer is over %d bytes", r.limit)
		}
		if err != nil && err != io.EOF {
			return answer{}, causeOf(ctx, err)
		}
		// The wait for the rate limit isn't a stall. The last read counts
		// too: it can be the only one.
		stalled.Stop()
		if err := c.limit.wait(ctx, n); err != nil {
			return answer{}, err
		}
		if err == io.EOF {
			return answer{status: resp.StatusCode, header: resp.Header, body: body.Bytes()}, nil
		}
	}
}

// progressReader calls progress before each read of r.
type progressReader struct {
	r        io.Reader
	progress func()
}

func (p *progressReader) Read(b []byte) (int, error) {
	p.progress()
	return p.r.Read(b) //nolint:wrapcheck // a Reader's EOF has to be returned as it is.
}

// causeOf returns why ctx was cancelled if it was, and otherwise err.
func causeOf(ctx context.Context, err error) error {
	if cause := context.Cause(ctx); cause != nil {
		return cause
	}
	return err
}

// withoutURL drops the URL from an HTTP client's error, as its query can
// hold a cursor, which is long.
func withoutURL(err error) error {
	if u, ok := errors.AsType[*url.Error](err); ok {
		return u.Err
	}
	return err
}

// limiter spaces out downloads to keep them under a rate, across every
// request that shares it. A nil one doesn't limit.
type limiter struct {
	// rate is in bytes a second.
	rate float64

	mu   sync.Mutex
	next time.Time
}

// newLimiter returns a limiter to rate bytes a second, or nil for 0.
func newLimiter(rate uint64) *limiter {
	if rate == 0 {
		return nil
	}
	return &limiter{rate: float64(rate)}
}

// wait counts n bytes received, and waits until the rate allows more.
func (l *limiter) wait(ctx context.Context, n int) error {
	if l == nil {
		return nil
	}
	l.mu.Lock()
	now := time.Now()
	if l.next.Before(now) {
		l.next = now
	}
	l.next = l.next.Add(time.Duration(float64(n) / l.rate * float64(time.Second)))
	until := l.next.Sub(now)
	l.mu.Unlock()
	return sleep(ctx, until)
}

// sleep waits for d, or until ctx ends.
func sleep(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-timer.C:
		return nil
	case <-ctx.Done():
		return context.Cause(ctx)
	}
}
