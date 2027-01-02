package backup

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"math/rand/v2"
	"net"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"os"
	"path"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/andrewheberle/flarefs/client/internal/tracing"
	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"
)

// Bucket is where a Backup is kept in an S3-compatible bucket, and how to
// reach it.
type Bucket struct {
	Name string
	// Prefix is the folder in the bucket, with no / around it. It's empty for
	// the whole bucket.
	Prefix string
	// Endpoint is the service's address: only a scheme and a host.
	Endpoint *url.URL
	Region   string
	// The credentials. They never reach a log, an error or a span.
	AccessKeyID, SecretAccessKey, SessionToken string
	// TempDir is where temporary copies go. Empty is the system's folder.
	TempDir string
}

// String names the bucket, and leaves out the credentials.
func (b Bucket) String() string {
	return "s3://" + strings.TrimSuffix(b.Name+"/"+b.Prefix, "/")
}

// GoString is String, so that %#v shows no credentials either.
func (b Bucket) GoString() string { return b.String() }

// firstRetryFor is how long a request has to get the bucket's first answer, also
// partway through a try: a wrong endpoint should fail soon.
const firstRetryFor = startFor

// bucket is a store in an S3-compatible bucket.
type bucket struct {
	Bucket

	api minio.Core
	log *slog.Logger
	// answered is whether the service has answered a request, with an error or
	// with what was asked for. A page that isn't S3's doesn't count.
	answered atomic.Bool
	// reached is whether it has given an answer that doesn't say to try again,
	// which ends the first outage.
	reached atomic.Bool
	outage  outage
	// retryFor, backoff and stall are the package's constants, and dial
	// connects to the service, except in tests, which set them before the
	// first request.
	retryFor, backoff, stall time.Duration
	dial                     func(ctx context.Context, network, addr string) (net.Conn, error)
}

// newBucket returns a store in b that makes up to conns requests at once, and
// logs to log when they fail.
func newBucket(b Bucket, conns int, log *slog.Logger) (*bucket, error) {
	transport, ok := http.DefaultTransport.(*http.Transport)
	if !ok {
		return nil, errors.New("the default HTTP transport isn't one")
	}
	transport = transport.Clone()
	transport.MaxIdleConnsPerHost = conns
	// An object has to arrive as it was stored.
	transport.DisableCompression = true
	// Uploads sharing one HTTP/2 connection would share its speed.
	transport.Protocols = new(http.Protocols)
	transport.Protocols.SetHTTP1(true)
	s := &bucket{Bucket: b, log: log, retryFor: retryFor, backoff: firstBackoff, stall: stallAfter, dial: transport.DialContext}
	transport.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		conn, err := s.dial(ctx, network, addr)
		if err != nil {
			return nil, err //nolint:wrapcheck // retry describes it.
		}
		return stallingConn{Conn: conn, stall: &s.stall}, nil
	}
	api, err := minio.NewCore(b.Endpoint.Host, &minio.Options{
		Creds:  credentials.NewStaticV4(b.AccessKeyID, b.SecretAccessKey, b.SessionToken),
		Secure: b.Endpoint.Scheme == "https",
		Region: b.Region,
		// minio-go follows no redirects, which could take what's sent elsewhere.
		Transport: bucketTransport{RoundTripper: transport, bucket: s},
	})
	if err != nil {
		// Nothing has been asked of the service yet, and minio-go only checks the
		// endpoint here.
		return nil, errors.New("setting up the bucket: its endpoint can't be used")
	}
	s.api = *api
	return s, nil
}

// key is the object that holds the file name.
func (b *bucket) key(name string) string { return path.Join(b.Prefix, name) }

// bucketTransport sees every request that minio-go makes, also those that it
// tries again itself. It checks the lock that a change needs before each, and
// that there's time left for it, and notes how each ended.
type bucketTransport struct {
	http.RoundTripper

	bucket *bucket
}

func (t bucketTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	ctx, b := req.Context(), t.bucket
	c, ok := ctx.Value(callKey{}).(*call)
	if !ok { // No request is made outside a call today.
		c = newCall(b)
		c.returned = true
	}
	err := ctx.Err()
	if err == nil {
		err = checkLock(ctx)
	}
	var current *try
	if err == nil {
		current, err = c.next(req)
	}
	if err != nil {
		if req.Body != nil {
			_ = req.Body.Close()
		}
		return nil, err
	}
	sent := req.WithContext(ctx)
	if req.Body != nil && req.Body != http.NoBody {
		sent.Body = movingBody{ReadCloser: req.Body, moved: func() { c.moved(current) }}
	}
	// net/http makes a request again itself if a connection it had used before
	// fails. If that took as long as a stall, it wasn't just an old connection.
	var started time.Time
	resp, err := t.RoundTripper.RoundTrip(sent.WithContext(httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{
		GetConn: func(string) {
			if !started.IsZero() && time.Since(started) >= b.stall {
				c.failed(ctx, current, b.networkError(os.ErrDeadlineExceeded))
				_ = c.checkTime(current) // It ends ctx if there's none left.
			}
			started = time.Now()
		},
	})))
	if err != nil {
		c.noHost(err)
		c.failed(ctx, current, b.networkError(err))
		return nil, err //nolint:wrapcheck // retry describes it.
	}
	if err := c.begun(current); err != nil {
		_ = resp.Body.Close()
		return nil, err
	}
	e := &bucketError{status: resp.StatusCode}
	succeeded := resp.StatusCode/100 == 2
	if !succeeded {
		b.answered.Store(true)
	}
	if !succeeded || req.Method == http.MethodPost {
		// The end of an upload in parts can fail with a 200.
		e.code, err = peekCode(resp)
	}
	if e.code != "" {
		b.answered.Store(true)
	}
	if !e.triedAgain() && !b.reached.Swap(true) {
		b.outage.over()
	}
	if err != nil {
		c.failed(ctx, current, b.networkError(err))
		return resp, nil // Reading the body gives the error.
	}
	switch {
	case e.triedAgain():
		c.failed(ctx, current, e)
	case succeeded && e.code == "":
		c.succeeded(current)
		resp.Body = &watchedBody{
			ReadCloser: movingBody{ReadCloser: resp.Body, moved: func() { c.moved(current) }},
			failed:     func(err error) { c.failed(ctx, current, b.networkError(err)) },
			whole:      func() { c.whole(started, resp.ContentLength >= 0) },
		}
	}
	return resp, nil
}

// maxErrorBody is how much of an answer minio-go looks for an error in.
const maxErrorBody = 1 << 20

// peekCode returns the error code of an answer, if it's one in s3Codes, and
// leaves the body to be read again.
func peekCode(resp *http.Response) (string, error) {
	read, err := io.ReadAll(io.LimitReader(resp.Body, maxErrorBody))
	rest := io.Reader(resp.Body)
	if err != nil {
		rest = failingReader{err}
	}
	resp.Body = struct {
		io.Reader
		io.Closer
	}{io.MultiReader(bytes.NewReader(read), rest), resp.Body}
	if err != nil {
		return "", err //nolint:wrapcheck // networkError describes it.
	}
	var answer struct {
		XMLName xml.Name `xml:"Error"`
		Code    string
	}
	if xml.Unmarshal(read, &answer) != nil {
		answer.Code = ""
	}
	// minio-go prefers this header, which MinIO sends.
	if code := resp.Header.Get("X-Minio-Error-Code"); code != "" {
		answer.Code = code
	}
	return listedCode(answer.Code), nil
}

// failingReader is a reader that always fails.
type failingReader struct{ err error }

func (r failingReader) Read([]byte) (int, error) { return 0, r.err }

// movingBody is a body that calls moved each time some of it is read.
type movingBody struct {
	io.ReadCloser

	moved func()
}

func (m movingBody) Read(p []byte) (int, error) {
	n, err := m.ReadCloser.Read(p)
	if n > 0 {
		m.moved()
	}
	return n, err //nolint:wrapcheck // a Reader's EOF has to be returned as it is.
}

// watchedBody is the body of an answer. It calls failed if it's cut short, or
// whole once all of it has been read.
type watchedBody struct {
	io.ReadCloser

	failed func(error)
	whole  func()
	// ended is whether either was called, or the body closed.
	ended atomic.Bool
}

func (w *watchedBody) Read(p []byte) (int, error) {
	n, err := w.ReadCloser.Read(p)
	if err != nil && !w.ended.Swap(true) {
		if err == io.EOF {
			w.whole()
		} else {
			w.failed(err)
		}
	}
	return n, err //nolint:wrapcheck // a Reader's EOF has to be returned as it is.
}

func (w *watchedBody) Close() error {
	w.ended.Store(true)
	return w.ReadCloser.Close() //nolint:wrapcheck // the caller describes it.
}

// callKey is the context's key for the call that a request is part of.
type callKey struct{}

// call is one call of retry, and what became of its requests. Retry can go
// through them more than once, each of which is a round.
type call struct {
	bucket  *bucket
	started time.Time

	mu sync.Mutex
	// returned is whether retry has. A download's body is read after that.
	returned bool
	// noted is whether the last request failed and that was noted.
	noted bool
	// good is when the last request started, if its whole answer arrived. The
	// next request, or the end of the call, shows that it made sense too.
	good time.Time

	// round counts the rounds, and cancel ends this one's requests.
	round  int
	cancel context.CancelCauseFunc
	// stopped is why the call was ended partway through a round, if it was.
	stopped *bucketError
	// done counts the requests that have succeeded in this round. most is the
	// most that any round had, and further when it was reached, or when a request
	// that no round has got past first began to fail.
	done, most int
	further    time.Time
	// failing has the requests whose last try failed.
	failing map[requestKey]failingRequest
	// last is the last try, and failure why the last one that failed did.
	last    *try
	failure *bucketError
}

func newCall(b *bucket) *call {
	now := time.Now()
	return &call{bucket: b, started: now, further: now, cancel: func(error) {}, failing: map[requestKey]failingRequest{}}
}

// requestKey tells the requests of a round apart, and is the same for one that's
// made again in a later round. They're made one after another, also the parts of
// an upload.
type requestKey struct {
	method string
	// after is how many requests succeeded before it.
	after int
}

// failingRequest is a request whose last try failed.
type failingRequest struct {
	// since is when its time to be tried again began, and round the round of the
	// last try.
	since time.Time
	round int
}

// try is one try of a request.
type try struct {
	key requestKey
	// since is when the request's time to be tried again began. Until a try has
	// failed, which fixed notes, that's when something last moved.
	since time.Time
	fixed bool
	// tidies is whether it gives up an upload in parts, which has failed. minio-go
	// has its own limit of a minute for that.
	tidies bool
	// begun is whether its answer has, and failed whether it did.
	begun, failed bool
	// furthest is whether its success got the call further than any before.
	furthest bool
}

// again starts a round, whose requests cancel ends.
func (c *call) again(cancel context.CancelCauseFunc) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.round++
	c.cancel, c.done = cancel, 0
}

// next is called before each try of a request. It returns an error if there's
// no time left for one.
func (c *call) next(req *http.Request) (*try, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.settle()
	c.noted = false
	if req.Method == http.MethodDelete && req.URL.Query().Has("uploadId") {
		return &try{tidies: true}, nil
	}
	t := &try{key: requestKey{method: req.Method, after: c.done}, since: time.Now()}
	if f, ok := c.failing[t.key]; ok {
		t.since, t.fixed = f.since, true
	}
	if err := c.timeFor(t); err != nil {
		return nil, err
	}
	c.last = t
	return t, nil
}

// moved notes that some of t's request or answer has.
func (c *call) moved(t *try) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !t.fixed {
		t.since = time.Now()
	}
}

// checkTime ends the round, and returns an error, if there's no time left to
// try t's request again.
func (c *call) checkTime(t *try) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.timeFor(t)
}

// timeFor is checkTime. The caller holds c.mu.
func (c *call) timeFor(t *try) error {
	if t.tidies || c.failure == nil || c.left(t) > 0 {
		return nil
	}
	// A later round that took long to get to the request still tries it once.
	if c.bucket.answered.Load() && c.failing[t.key].round != c.round {
		return nil
	}
	c.stop(c.final(c.failure))
	return c.stopped
}

// left is how long t's request is still tried by minio-go. The caller holds c.mu.
func (c *call) left(t *try) time.Duration {
	if !c.bucket.answered.Load() {
		return c.bucket.limit() - time.Since(c.started)
	}
	return c.bucket.limit() - time.Since(t.since)
}

// stop ends the round, and the call with it. Only that keeps minio-go from
// trying again. The caller holds c.mu.
func (c *call) stop(why *bucketError) {
	if c.stopped == nil {
		c.stopped = why
	}
	c.cancel(c.stopped)
}

// whyStopped returns stopped.
func (c *call) whyStopped() *bucketError {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.stopped
}

// begun notes that t's answer has begun, unless the call was ended first.
func (c *call) begun(t *try) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.stopped != nil && !t.tidies {
		return c.stopped
	}
	t.begun = true
	return nil
}

// unanswered is called once the time for the bucket's first answer is up. It
// ends the call, unless one has come, or has begun.
func (c *call) unanswered() {
	c.mu.Lock()
	defer c.mu.Unlock()
	waiting := c.last != nil && !c.last.failed
	switch {
	case c.bucket.answered.Load() || waiting && c.last.begun:
	case !waiting && c.failure != nil:
		c.stop(c.final(c.failure))
	default:
		why := &bucketError{text: "it didn't answer in time"}
		if c.failure != nil {
			// This try may have had only a moment, so the one before says more.
			why.text += ", and the try before failed: " + c.failure.reason()
		}
		c.stop(why)
	}
}

// final returns the error that the call ends with when there's no time left and
// the last try failed with e. The caller holds c.mu.
func (c *call) final(e *bucketError) *bucketError {
	if c.bucket.answered.Load() || c.last == nil || c.last.begun {
		return e
	}
	return &bucketError{text: "it didn't answer in time, and the last try failed: " + e.reason()}
}

// noHost ends the call if err is that the bucket's host doesn't exist, and the
// bucket hasn't answered yet: a mistyped name never starts to work.
func (c *call) noHost(err error) {
	dns, ok := errors.AsType[*net.DNSError](err)
	if !ok || !dns.IsNotFound || c.bucket.answered.Load() {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.stop(&bucketError{text: fmt.Sprintf("there's no host named %q: check the endpoint", dns.Name)})
}

// succeeded notes that t's request did, as far as its status tells.
func (c *call) succeeded(t *try) {
	if t.tidies {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.failing, t.key)
	if c.done++; c.done > c.most {
		c.most, c.further, t.furthest = c.done, time.Now(), true
	}
}

// roundsLeft is how long rounds may still start. One that gets no further than
// those before it doesn't add any time. The caller holds c.mu.
func (c *call) roundsLeft() time.Duration {
	since := c.started
	if c.bucket.answered.Load() {
		since = c.further
	}
	return c.bucket.limit() - time.Since(since)
}

// noTime returns the error to end with if there's no time for another round
// after wait, and the last failed with e.
func (c *call) noTime(wait time.Duration, e *bucketError) *bucketError {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.roundsLeft() >= wait {
		return nil
	}
	return c.final(e)
}

// settle notes the success of the last request. The caller holds c.mu.
func (c *call) settle() {
	if !c.good.IsZero() {
		c.bucket.answered.Store(true)
		c.bucket.outage.succeeded(c.good)
		c.good = time.Time{}
	}
}

// end is called when retry returns.
func (c *call) end(succeeded bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if succeeded {
		c.settle()
	}
	c.returned = true
}

// whole notes that all of the answer to a request that began at started has
// arrived. sized is whether the answer said how long it is: only the download's
// reader can tell whether one that didn't is whole.
func (c *call) whole(started time.Time, sized bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.returned && !sized {
		return
	}
	c.good = started
	if c.returned {
		c.settle()
	}
}

// unusable notes that the last request's answer made no sense, unless the
// request has been noted as failed already.
func (c *call) unusable(ctx context.Context, e *bucketError) {
	c.mu.Lock()
	noted, last := c.noted, c.last
	c.good = time.Time{}
	c.mu.Unlock()
	if !noted {
		c.failed(ctx, last, e)
	}
}

// failed notes a failed request that's tried again, and logs it if an outage
// starts with it, or has gone on for a while since the last warning. One that
// ctx ended hasn't failed. t is nil if there was no request.
func (c *call) failed(ctx context.Context, t *try, e *bucketError) {
	if ctx.Err() != nil {
		return
	}
	c.mu.Lock()
	c.noted = true
	returned := c.returned
	var left time.Duration
	if t != nil && !t.tidies {
		c.failure, t.failed = e, true
		if !t.fixed && (t.furthest || t.key.after == c.most) && t.since.After(c.further) {
			c.further = t.since
		}
		t.fixed = true
		c.failing[t.key] = failingRequest{since: t.since, round: c.round}
		// Without time for another round, only minio-go tries again.
		left = min(c.left(t), c.roundsLeft())
	}
	c.mu.Unlock()
	b := c.bucket
	if !b.outage.shouldWarn() {
		return
	}
	attrs := []slog.Attr{slog.Any("err", e)}
	// Once retry has returned, a download is picked up again by another call.
	// An error that only minio-go tries again has no such time either.
	if !returned && e.passing() {
		if end, ok := ctx.Deadline(); ok {
			left = min(left, time.Until(end))
		}
		if left = left.Round(time.Second); left > 0 {
			attrs = append(attrs, slog.Duration("for_up_to", left))
		}
	}
	b.log.LogAttrs(ctx, slog.LevelWarn, "a request to the bucket failed: trying again", attrs...)
}

// limit is how long a request that fails is tried again.
func (b *bucket) limit() time.Duration {
	if !b.answered.Load() {
		return min(b.retryFor, firstRetryFor)
	}
	return b.retryFor
}

// stallingConn is a connection that fails once nothing has moved on it for a
// while. Otherwise a service that went quiet would hold up a run for good,
// which would go on renewing its lock.
type stallingConn struct {
	net.Conn

	stall *time.Duration
}

func (c stallingConn) Read(p []byte) (int, error) {
	_ = c.SetReadDeadline(time.Now().Add(*c.stall))
	return c.Conn.Read(p) //nolint:wrapcheck // a connection's errors have to be its own.
}

// Write puts off the end of the read that's waiting for the answer too.
func (c stallingConn) Write(p []byte) (int, error) {
	_ = c.SetDeadline(time.Now().Add(*c.stall))
	return c.Conn.Write(p) //nolint:wrapcheck // as above.
}

func (b *bucket) put(ctx context.Context, name string, body io.ReadSeeker, size int64) (err error) {
	ctx, span := tracing.Start(ctx, "backup bucket PUT")
	defer tracing.End(span, &err)
	span.SetAttributes(attribute.Int64("flarefs.bytes", size))
	err = b.retry(ctx, "writing a file", func(ctx context.Context) error {
		if _, err := body.Seek(0, io.SeekStart); err != nil {
			return fmt.Errorf("reading what to write: %w", err)
		}
		_, err := b.api.Client.PutObject(ctx, b.Name, b.key(name), body, size, minio.PutObjectOptions{
			ContentType: "application/octet-stream",
			// A bucket that locks objects takes an upload only with this, or a
			// checksum header that some services don't know.
			SendContentMd5: true,
		})
		return err //nolint:wrapcheck // retry describes it.
	})
	// If the answer to an upload is lost, it's sent again, and a bucket that
	// locks objects refuses that.
	if errors.Is(err, errLocked) && b.holds(ctx, name, body, size) {
		return nil
	}
	return err
}

// holds reports whether the file name has all of body, and nothing else.
func (b *bucket) holds(ctx context.Context, name string, body io.ReadSeeker, size int64) bool {
	if n, err := b.size(ctx, name); err != nil || n != size {
		return false
	}
	if _, err := body.Seek(0, io.SeekStart); err != nil {
		return false
	}
	there, err := b.get(ctx, name, 0, -1)
	if err != nil {
		return false
	}
	defer func() { _ = there.Close() }()
	want, got := sha256.New(), sha256.New()
	if _, err := io.Copy(want, body); err != nil {
		return false
	}
	if _, err := io.Copy(got, there); err != nil {
		return false
	}
	return bytes.Equal(want.Sum(nil), got.Sum(nil))
}

func (b *bucket) get(ctx context.Context, name string, at, n int64) (io.ReadCloser, error) {
	ctx, span := tracing.Start(ctx, "backup bucket GET")
	r := &bucketReader{ctx: ctx, span: span, bucket: b, name: name, at: at, left: n}
	if n == 0 {
		return r, nil
	}
	if err := r.open(); err != nil {
		tracing.End(span, &err)
		return nil, err
	}
	return r, nil
}

// bucketReader reads an object, and goes on from where it was if the
// connection is lost.
type bucketReader struct {
	ctx context.Context //nolint:containedctx // it's the one get was called with.
	// span lasts until the reader is closed.
	span   trace.Span
	bucket *bucket
	name   string
	at     int64
	// left is how much there is still to read. It's negative until the bucket
	// has said.
	left int64
	body io.ReadCloser
	// release lets go of what body's request held.
	release func()
	// lost counts connections lost since the last byte arrived.
	lost int
}

// maxLost is how many connections in a row can be lost with nothing read.
const maxLost = 5

func (r *bucketReader) open() error {
	release, err := r.bucket.retryHeld(r.ctx, "reading a file", func(ctx context.Context) error {
		opts := minio.GetObjectOptions{}
		var err error
		switch {
		case r.left > 0:
			err = opts.SetRange(r.at, r.at+r.left-1)
		case r.at > 0:
			err = opts.SetRange(r.at, 0)
		}
		if err != nil {
			return err //nolint:wrapcheck // retry describes it.
		}
		body, info, _, err := r.bucket.api.GetObject(ctx, r.bucket.Name, r.bucket.key(r.name), opts)
		if err != nil {
			return err //nolint:wrapcheck // as above.
		}
		if info.Size < 0 && r.left < 0 {
			// A proxy can leave out how long the answer is.
			size, err := r.bucket.size(r.ctx, r.name)
			if err != nil {
				_ = body.Close()
				return err
			}
			info.Size = max(0, size-r.at)
		}
		r.body = body
		if info.Size >= 0 {
			r.left = info.Size
		}
		return nil
	})
	if err != nil {
		if r.body != nil { // It was interrupted just as the answer came.
			_ = r.body.Close()
			r.body = nil
		}
		return hintMissing(err)
	}
	r.release = release
	return nil
}

// closeBody closes the body, which has to be there.
func (r *bucketReader) closeBody() error {
	err := r.body.Close()
	r.release()
	r.body = nil
	return err //nolint:wrapcheck // the caller describes it.
}

func (r *bucketReader) Read(p []byte) (int, error) {
	n, err := r.read(p)
	if err != nil && !errors.Is(err, io.EOF) {
		tracing.Record(r.span, err)
	}
	return n, err
}

func (r *bucketReader) read(p []byte) (int, error) {
	for {
		if r.left == 0 {
			return 0, io.EOF
		}
		if r.body == nil {
			if err := r.open(); err != nil {
				return 0, err
			}
			continue
		}
		n, err := r.body.Read(p[:min(int64(len(p)), r.left)])
		r.at, r.left = r.at+int64(n), r.left-int64(n)
		if n > 0 {
			r.lost = 0
			return n, nil
		}
		if err == nil {
			return 0, nil
		}
		if err == io.EOF {
			// The answer didn't say how long it is, so nothing else noticed.
			err = io.ErrUnexpectedEOF
			(&call{bucket: r.bucket, returned: true}).failed(r.ctx, nil, r.bucket.networkError(err))
		}
		_ = r.closeBody()
		if r.ctx.Err() != nil {
			return 0, context.Cause(r.ctx)
		}
		if r.lost++; r.lost >= maxLost {
			return 0, fmt.Errorf("reading a file: %w", r.bucket.describe(err))
		}
	}
}

func (r *bucketReader) Close() error {
	r.span.End()
	if r.body == nil {
		return nil
	}
	if err := r.closeBody(); err != nil {
		return r.bucket.describe(err)
	}
	return nil
}

func (b *bucket) size(ctx context.Context, name string) (size int64, err error) {
	ctx, span := tracing.Start(ctx, "backup bucket HEAD")
	defer tracing.End(span, &err)
	err = b.retry(ctx, "looking for a file", func(ctx context.Context) error {
		info, err := b.api.StatObject(ctx, b.Name, b.key(name), minio.StatObjectOptions{})
		size = info.Size
		return err //nolint:wrapcheck // retry describes it.
	})
	return size, hintMissing(err)
}

func (b *bucket) delete(ctx context.Context, name string) (err error) {
	ctx, span := tracing.Start(ctx, "backup bucket DELETE")
	defer tracing.End(span, &err)
	err = b.retry(ctx, "deleting a file", func(ctx context.Context) error {
		return b.api.RemoveObject(ctx, b.Name, b.key(name), minio.RemoveObjectOptions{}) //nolint:wrapcheck // retry describes it.
	})
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}

func (b *bucket) list(ctx context.Context, dir string) (files []stored, err error) {
	ctx, span := tracing.Start(ctx, "backup bucket list")
	defer tracing.End(span, &err)
	prefix := b.key(dir) + "/"
	if prefix == "./" {
		prefix = "" // The whole bucket.
	}
	err = b.retry(ctx, "listing files", func(ctx context.Context) error {
		files = nil
		for o := range b.api.ListObjectsIter(ctx, b.Name, minio.ListObjectsOptions{Prefix: prefix}) {
			if o.Err != nil {
				return o.Err
			}
			name := strings.TrimPrefix(o.Key, prefix)
			folder := strings.HasSuffix(name, "/")
			// The prefix itself can be an object, as some tools make for a
			// folder.
			if name = strings.TrimSuffix(name, "/"); name != "" {
				files = append(files, stored{name: name, folder: folder, size: o.Size, modified: o.LastModified})
			}
		}
		return ctx.Err()
	})
	span.SetAttributes(attribute.Int("flarefs.files", len(files)))
	return files, err
}

// retry calls do, which makes a request, until it succeeds or fails for good.
// minio-go tries each request again for about 10 seconds. This goes on for
// retryFor, so that a run outlasts a short outage, or firstRetryFor if the
// bucket hasn't answered yet. Requests that go on succeeding, such as those for
// the pages of a list, each have that long. They have to be made with the
// context that do is given.
func (b *bucket) retry(ctx context.Context, doing string, do func(ctx context.Context) error) error {
	release, err := b.retryHeld(ctx, doing, do)
	if err != nil {
		return err
	}
	release()
	return nil
}

// retryHeld is retry for a do that leaves an answer to be read. The context it
// was given lasts until release is called, which the caller has to do once it
// has read the answer.
func (b *bucket) retryHeld(ctx context.Context, doing string, do func(ctx context.Context) error) (release func(), err error) {
	wait, c := b.backoff, newCall(b)
	defer func() { c.end(err == nil) }()
	if !b.answered.Load() {
		defer time.AfterFunc(firstRetryFor, c.unanswered).Stop()
	}
	calling := context.WithValue(ctx, callKey{}, c)
	for {
		round, cancel := context.WithCancelCause(calling)
		c.again(cancel)
		err := do(round)
		if err == nil && ctx.Err() == nil {
			b.answered.Store(true)
			return func() { cancel(nil) }, nil
		}
		cancel(nil)
		if ctx.Err() != nil {
			return nil, context.Cause(ctx) //nolint:wrapcheck // the caller says what was interrupted.
		}
		if why := c.whyStopped(); why != nil {
			return nil, fmt.Errorf("%s: %w", doing, why)
		}
		failed := b.describe(err)
		if failed.status != 0 {
			b.answered.Store(true)
		}
		if !b.answered.Load() {
			wait = min(wait, startMaxBackoff)
		}
		if !failed.passing() {
			return nil, fmt.Errorf("%s: %w", doing, failed)
		}
		if why := c.noTime(wait, failed); why != nil {
			return nil, fmt.Errorf("%s: %w", doing, why)
		}
		c.unusable(ctx, failed)
		// Up to 20% less, so requests failing together don't retry in step.
		if err := sleep(ctx, wait-time.Duration(rand.Int64N(int64(wait)/5+1))); err != nil {
			return nil, err
		}
		wait = min(wait*2, maxBackoff)
	}
}

// bucketError is a failed request to a bucket. It gives a short reason that
// FlareFS makes itself, which is the same in the log and in the error that a
// command ends with: the answer's status and an error code that s3Codes has, or
// what went wrong on the network.
type bucketError struct {
	// status is the answer's, or 0 if there was none, or none that made sense.
	status int
	// code is empty for one that s3Codes doesn't have.
	code string
	// text is the reason, if there's no status.
	text string
}

// s3Codes are the error codes that an error may show, and whether minio-go
// tries a request that failed with one again whatever its status. An expired
// token never recovers, so it isn't marked though minio-go does.
var s3Codes = map[string]bool{
	"AccessDenied":                 false,
	"AccountProblem":               false,
	"AllAccessDisabled":            false,
	"AuthorizationHeaderMalformed": false,
	"BadDigest":                    false,
	"Conflict":                     false,
	"EntityTooLarge":               false,
	"EntityTooSmall":               false,
	"ExpiredToken":                 false,
	"ExpiredTokenException":        false,
	"IncompleteBody":               false,
	"InternalError":                true,
	"InvalidAccessKeyId":           false,
	"InvalidArgument":              false,
	"InvalidBucketName":            false,
	"InvalidDigest":                false,
	"InvalidObjectState":           false,
	"InvalidPart":                  false,
	"InvalidPartOrder":             false,
	"InvalidRange":                 false,
	"InvalidRegion":                false,
	"InvalidRequest":               false,
	"InvalidSecurity":              false,
	"InvalidToken":                 false,
	"KeyTooLongError":              false,
	"MalformedXML":                 false,
	"MethodNotAllowed":             false,
	"MissingContentLength":         false,
	"MissingContentMD5":            false,
	"NoSuchBucket":                 false,
	"NoSuchKey":                    false,
	"NoSuchUpload":                 false,
	"NotImplemented":               false,
	"ObjectLockedByBucketPolicy":   false,
	"OperationAborted":             false,
	"PermanentRedirect":            false,
	"PreconditionFailed":           false,
	"QuotaExceeded":                false,
	"RequestError":                 true,
	"RequestLimitExceeded":         true,
	"RequestThrottled":             true,
	"RequestTimeTooSkewed":         false,
	"RequestTimeout":               true,
	"ServiceUnavailable":           false,
	"SignatureDoesNotMatch":        false,
	"SlowDown":                     true,
	"SlowDownRead":                 true,
	"SlowDownWrite":                true,
	"TemporaryRedirect":            false,
	"Throttling":                   true,
	"ThrottlingException":          true,
	"TooManyRequests":              false,
	"XAmzContentSHA256Mismatch":    false,
	"XMinioInvalidObjectName":      false,
	"XMinioStorageFull":            false,
}

// listedCode returns code if s3Codes has it, and otherwise nothing.
func listedCode(code string) string {
	if _, ok := s3Codes[code]; ok {
		return code
	}
	return ""
}

// notS3 is the reason for an answer that isn't an error, or one that S3 gives.
const notS3 = "its answer isn't one that S3 gives"

// connectingTooLong is the reason for a connection that timed out.
const connectingTooLong = "connecting took too long"

// describe returns why a call to minio-go failed.
func (b *bucket) describe(err error) *bucketError {
	if _, ok := errors.AsType[*bucketError](err); ok {
		// From a request within another. Only this one's status counts.
		return &bucketError{text: err.Error()}
	}
	if resp, ok := errors.AsType[minio.ErrorResponse](err); ok {
		if resp.StatusCode == 0 {
			return &bucketError{text: notS3} // It can't use the headers.
		}
		return &bucketError{status: resp.StatusCode, code: listedCode(resp.Code)}
	}
	_, syntax := errors.AsType[*xml.SyntaxError](err)
	_, kind := errors.AsType[xml.UnmarshalError](err)
	if syntax || kind || err == io.EOF { // The last is an empty answer.
		return &bucketError{text: notS3}
	}
	return b.networkError(err)
}

// networkError returns why a request got no whole answer, in a few words of
// FlareFS's or the system's.
func (b *bucket) networkError(err error) *bucketError {
	return &bucketError{text: b.networkReason(withoutURL(err))}
}

func (b *bucket) networkReason(err error) string {
	errno, isErrno := errors.AsType[syscall.Errno](err)
	if _, ok := errors.AsType[*fs.PathError](err); ok {
		if isErrno {
			return "reading what to write: " + errno.Error()
		}
		return "reading what to write failed"
	}
	if dns, ok := errors.AsType[*net.DNSError](err); ok {
		switch {
		case dns.IsNotFound:
			return "no such host"
		case dns.IsTimeout:
			return "looking up its address took too long"
		}
		return "looking up its address failed"
	}
	if isErrno {
		return errno.Error()
	}
	op, isOp := errors.AsType[*net.OpError](err)
	if isOp && op.Op == "dial" && op.Timeout() {
		return connectingTooLong // It can be an os.ErrDeadlineExceeded too.
	}
	if errors.Is(err, os.ErrDeadlineExceeded) {
		return fmt.Sprintf("nothing arrived for %s", b.stall)
	}
	if reason := tlsReason(err); reason != "" {
		return reason
	}
	if timeout, ok := errors.AsType[net.Error](err); ok && timeout.Timeout() {
		return connectingTooLong
	}
	text := err.Error()
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, net.ErrClosed) ||
		// minio-go's own for those two, and net/http's, which have no type.
		strings.HasPrefix(text, "Connection closed by foreign host") || strings.HasSuffix(text, "http: server closed idle connection") {
		return "the connection was closed early"
	}
	return "the connection failed, or its answer made no sense"
}

// tlsReason returns what's wrong with the TLS of a connection, or nothing if
// it isn't that.
func tlsReason(err error) string {
	if record, ok := errors.AsType[tls.RecordHeaderError](err); ok && string(record.RecordHeader[:]) != "HTTP/" {
		return "what answered doesn't use TLS"
	} else if ok || errors.Is(err, http.ErrSchemeMismatch) {
		return "it answered with HTTP, not HTTPS"
	}
	if _, ok := errors.AsType[x509.UnknownAuthorityError](err); ok {
		return "its certificate is from an authority that isn't trusted"
	}
	if _, ok := errors.AsType[x509.HostnameError](err); ok {
		return "its certificate is for another host"
	}
	if invalid, ok := errors.AsType[x509.CertificateInvalidError](err); ok && invalid.Reason == x509.Expired {
		return "its certificate has expired, or isn't valid yet"
	}
	if _, ok := errors.AsType[*tls.CertificateVerificationError](err); ok {
		return "its certificate isn't valid"
	}
	if op, ok := errors.AsType[*net.OpError](err); ok && op.Op == "remote error" {
		return "it refused the TLS connection"
	}
	return ""
}

// hintMissing adds to a bucket's refusal to read a file what may be behind it.
// S3 and B2 answer 403 for a file that isn't there if the key may not learn
// that. It's still a refusal, as nothing tells the two apart.
func hintMissing(err error) error {
	if e, ok := errors.AsType[*bucketError](err); ok && e.status == http.StatusForbidden {
		return fmt.Errorf("%w (if the file isn't there, the key may lack the permission to see that: listBuckets on Backblaze B2, or s3:ListBucket on Amazon S3)", err)
	}
	return err
}

func (e *bucketError) Error() string {
	if e.status == 0 {
		return errStore.Error() + ": " + e.text
	}
	return e.reason()
}

// reason is the error without saying that it's from using the bucket.
func (e *bucketError) reason() string {
	if e.status == 0 {
		return e.text
	}
	text := strings.TrimSpace(fmt.Sprintf("the bucket answered %d %s", e.status, http.StatusText(e.status)))
	if e.status/100 == 2 {
		text += " with an error"
	}
	if e.code != "" {
		text += " (" + e.code + ")"
	}
	return text
}

// Is reports what the error means to a Backup.
func (e *bucketError) Is(target error) bool {
	missing := e.status == http.StatusNotFound && e.code != minio.NoSuchBucket
	switch target {
	case fs.ErrNotExist:
		return missing
	case errStore:
		return !missing
	case errLocked:
		// R2 answers 409, and S3 403, for an object that's locked, or a key
		// that may not delete.
		return e.status == http.StatusConflict || e.status == http.StatusForbidden || e.status == http.StatusMethodNotAllowed
	}
	return false
}

// passing reports whether the request may succeed later.
func (e *bucketError) passing() bool {
	return e.status == 0 || e.status == http.StatusRequestTimeout || e.status == http.StatusTooManyRequests || e.status >= 500
}

// statusClientClosed is nginx's for a client that went away, which minio-go
// tries again.
const statusClientClosed = 499

// triedAgain reports whether the request is tried again, by minio-go or by
// retry.
func (e *bucketError) triedAgain() bool {
	return e.passing() || e.status == statusClientClosed || s3Codes[e.code]
}
