package backup

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math/rand/v2"
	"net"
	"net/http"
	"net/url"
	"path"
	"strings"
	"sync/atomic"
	"time"

	"github.com/andrewheberle/flarefs/client/internal/printable"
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

// firstRetryFor is how long a request is tried again before the bucket has
// answered any: a wrong endpoint should fail soon.
const firstRetryFor = 15 * time.Second

// bucket is a store in an S3-compatible bucket.
type bucket struct {
	Bucket

	api minio.Core
	// answered is whether the service has answered a request.
	answered atomic.Bool
	// retryFor, backoff and stall are the package's constants, except in
	// tests, which set them before the first request.
	retryFor, backoff, stall time.Duration
}

// newBucket returns a store in b that makes up to conns requests at once.
func newBucket(b Bucket, conns int) (*bucket, error) {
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
	s := &bucket{Bucket: b, retryFor: retryFor, backoff: firstBackoff, stall: stallAfter}
	dial := transport.DialContext
	transport.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		conn, err := dial(ctx, network, addr)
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
		Transport: checkedTransport{transport},
	})
	if err != nil {
		return nil, fmt.Errorf("setting up the bucket: %w", s.describe(err))
	}
	s.api = *api
	return s, nil
}

// key is the object that holds the file name.
func (b *bucket) key(name string) string { return path.Join(b.Prefix, name) }

// checkedTransport checks the lock that a change needs before each request,
// as minio-go tries some again itself.
type checkedTransport struct{ http.RoundTripper }

func (t checkedTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if err := checkLock(req.Context()); err != nil {
		if req.Body != nil {
			_ = req.Body.Close()
		}
		return nil, err
	}
	return t.RoundTripper.RoundTrip(req) //nolint:wrapcheck // retry describes it.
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
	err = b.retry(ctx, "writing a file", func() error {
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
	// lost counts connections lost since the last byte arrived.
	lost int
}

// maxLost is how many connections in a row can be lost with nothing read.
const maxLost = 5

func (r *bucketReader) open() error {
	return hintMissing(r.bucket.retry(r.ctx, "reading a file", func() error {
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
		body, info, _, err := r.bucket.api.GetObject(r.ctx, r.bucket.Name, r.bucket.key(r.name), opts)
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
	}))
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
		_ = r.body.Close()
		r.body = nil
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
	return r.body.Close() //nolint:wrapcheck // nothing is lost if it fails.
}

func (b *bucket) size(ctx context.Context, name string) (size int64, err error) {
	ctx, span := tracing.Start(ctx, "backup bucket HEAD")
	defer tracing.End(span, &err)
	err = b.retry(ctx, "looking for a file", func() error {
		info, err := b.api.StatObject(ctx, b.Name, b.key(name), minio.StatObjectOptions{})
		size = info.Size
		return err //nolint:wrapcheck // retry describes it.
	})
	return size, hintMissing(err)
}

func (b *bucket) delete(ctx context.Context, name string) (err error) {
	ctx, span := tracing.Start(ctx, "backup bucket DELETE")
	defer tracing.End(span, &err)
	err = b.retry(ctx, "deleting a file", func() error {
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
	err = b.retry(ctx, "listing files", func() error {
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
// retryFor, so that a run outlasts a short outage.
func (b *bucket) retry(ctx context.Context, doing string, do func() error) error {
	wait, started := b.backoff, time.Now()
	for {
		err := do()
		if ctx.Err() != nil {
			return context.Cause(ctx) //nolint:wrapcheck // the caller says what was interrupted.
		}
		if err == nil {
			b.answered.Store(true)
			return nil
		}
		failed := b.describe(err)
		if failed.status != 0 {
			b.answered.Store(true)
		}
		limit := b.retryFor
		if !b.answered.Load() {
			limit = min(limit, firstRetryFor)
		}
		if !failed.passing() || time.Since(started)+wait > limit {
			return fmt.Errorf("%s: %w", doing, failed)
		}
		// Up to 20% less, so requests failing together don't retry in step.
		if err := sleep(ctx, wait-time.Duration(rand.Int64N(int64(wait)/5+1))); err != nil {
			return err
		}
		wait = min(wait*2, maxBackoff)
	}
}

// bucketError is a failed request to a bucket. It holds text rather than the
// error it's from, which could hold a credential that the service repeats.
type bucketError struct {
	// status is the answer's, or 0 if there was none.
	status int
	code   string
	text   string
}

// describe returns what's safe to log of a request's error.
func (b *bucket) describe(err error) *bucketError {
	e := &bucketError{}
	if resp, ok := errors.AsType[minio.ErrorResponse](err); ok {
		e.status, e.code = resp.StatusCode, b.redact(resp.Code)
		e.text = fmt.Sprintf("it answered %d %s: %s", resp.StatusCode, resp.Code, resp.Error())
	} else {
		e.text = withoutURL(err).Error()
		if u, ok := errors.AsType[*url.Error](err); ok {
			// minio-go repeats the URL in some, which has a file's name in it.
			e.text = strings.ReplaceAll(e.text, u.URL, b.Endpoint.Host)
		}
	}
	e.text = b.redact(e.text)
	return e
}

// redact takes the credentials out of text.
func (b *bucket) redact(text string) string {
	for _, secret := range []string{b.SessionToken, b.SecretAccessKey, b.AccessKeyID} {
		if secret != "" {
			text = strings.ReplaceAll(text, secret, "[redacted]")
		}
	}
	return text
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

func (e *bucketError) Error() string { return errStore.Error() + ": " + printable.Line(e.text) }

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
