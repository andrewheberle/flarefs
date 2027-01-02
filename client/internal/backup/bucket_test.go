package backup

import (
	"bytes"
	"context"
	"crypto/md5" //nolint:gosec // it's what S3 checks an upload by.
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"errors"
	"fmt"
	"html"
	"io"
	"io/fs"
	"log/slog"
	"maps"
	"math/rand/v2"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"github.com/andrewheberle/flarefs/client/internal/tracing"
)

// Made up, and nothing takes them.
const (
	testKeyID     = "FAKEKEYID0000000TEST"
	testSecret    = "fake-secret-not-a-real-one"
	testAWSToken  = "fake-session-token-not-a-real-one"
	testBucketDir = "/backups/dev/"
)

// s3Server answers as much of S3 as the test's handler does, and notes the
// requests.
type s3Server struct {
	*httptest.Server

	mu       sync.Mutex
	requests []*http.Request
}

// newS3Server serves handler, which gets the number of the request, from 1.
func newS3Server(t *testing.T, handler func(w http.ResponseWriter, r *http.Request, n int)) (*s3Server, Bucket) {
	t.Helper()
	s := &s3Server{}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		s.requests = append(s.requests, r)
		n := len(s.requests)
		s.mu.Unlock()
		handler(w, r, n)
	}))
	s.Config.ErrorLog = slog.NewLogLogger(slog.DiscardHandler, slog.LevelError)
	t.Cleanup(s.Close)
	endpoint, err := url.Parse(s.URL)
	if err != nil {
		t.Fatal(err)
	}
	return s, Bucket{
		Name: "backups", Prefix: "dev", Endpoint: endpoint, Region: "us-east-1",
		AccessKeyID: testKeyID, SecretAccessKey: testSecret, SessionToken: testAWSToken, TempDir: t.TempDir(),
	}
}

func (s *s3Server) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.requests)
}

// openS3 returns the store in b, which gives up soon.
func openS3(t *testing.T, b Bucket) *bucket {
	t.Helper()
	s, err := newBucket(b, 1, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	s.backoff, s.retryFor = time.Millisecond, time.Millisecond
	return s
}

func s3Error(w http.ResponseWriter, status int, code, message string) {
	w.WriteHeader(status)
	_, _ = fmt.Fprintf(w, "<Error><Code>%s</Code><Message>%s</Message></Error>", code, message)
}

// TestBucketUploads checks that every upload has the checksum that a bucket
// with a default lock requires, also each part of a large one.
func TestBucketUploads(t *testing.T) {
	for name, size := range map[string]int{"empty": 0, "small": 1000, "in parts": 40 << 20} {
		t.Run(name, func(t *testing.T) {
			content := bytes.Repeat([]byte("0123456789"), size/10+1)[:size]
			var mu sync.Mutex
			parts := map[string][]byte{}
			server, b := newS3Server(t, func(w http.ResponseWriter, r *http.Request, _ int) {
				if r.URL.Path != testBucketDir+"chunks/ab/abc" {
					t.Errorf("a request for %s", r.URL.Path)
				}
				if r.Method == http.MethodPost && r.URL.Query().Has("uploads") {
					_, _ = io.WriteString(w, "<InitiateMultipartUploadResult><UploadId>one</UploadId></InitiateMultipartUploadResult>")
					return
				}
				if r.Method == http.MethodPost {
					_, _ = io.WriteString(w, `<CompleteMultipartUploadResult><Bucket>backups</Bucket><ETag>"x"</ETag></CompleteMultipartUploadResult>`)
					return
				}
				if r.Method != http.MethodPut {
					t.Errorf("a %s request", r.Method)
				}
				body, err := unsigned(r)
				if err != nil {
					t.Errorf("reading an upload: %v", err)
				}
				sum := md5.Sum(body) //nolint:gosec // as above.
				if got := r.Header.Get("Content-Md5"); got != base64.StdEncoding.EncodeToString(sum[:]) {
					t.Errorf("Content-MD5 is %q, which isn't the content's", got)
				}
				mu.Lock()
				defer mu.Unlock()
				parts[r.URL.Query().Get("partNumber")] = body
				w.Header().Set("ETag", `"x"`)
			})
			if err := openS3(t, b).put(t.Context(), "chunks/ab/abc", bytes.NewReader(content), int64(size)); err != nil {
				t.Fatal(err)
			}
			var got []byte
			for _, part := range slices.Sorted(maps.Keys(parts)) {
				got = append(got, parts[part]...)
			}
			if !bytes.Equal(got, content) {
				t.Errorf("%d bytes arrived in %d requests, want the %d sent", len(got), server.count(), size)
			}
		})
	}
}

// unsigned returns an upload's content without the signatures that minio-go
// puts between its parts when it isn't sent over TLS.
func unsigned(r *http.Request) ([]byte, error) {
	body, err := io.ReadAll(r.Body)
	if err != nil || !strings.HasPrefix(r.Header.Get("X-Amz-Content-Sha256"), "STREAMING-") {
		return body, err
	}
	var content []byte
	for {
		head, rest, ok := bytes.Cut(body, []byte("\r\n"))
		var n int
		if _, err := fmt.Sscanf(string(head), "%x;", &n); err != nil || !ok || n > len(rest) {
			return nil, fmt.Errorf("a part starts with %.100q", head)
		}
		if n == 0 {
			return content, nil
		}
		content = append(content, rest[:n]...)
		body = bytes.TrimPrefix(rest[n:], []byte("\r\n"))
	}
}

// TestBucketReadsOn checks that a read whose connection is lost goes on from
// there.
func TestBucketReadsOn(t *testing.T) {
	const content = "0123456789"
	for _, tt := range []struct {
		name  string
		at, n int64
		want  string
	}{
		{"all of it", 0, -1, content},
		{"from the middle", 4, -1, content[4:]},
		{"a part", 2, 5, content[2:7]},
		{"nothing", 3, 0, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			server, b := newS3Server(t, func(w http.ResponseWriter, r *http.Request, _ int) {
				// Three bytes, and then the connection is gone.
				http.ServeContent(&droppingWriter{ResponseWriter: w, left: 3}, r, "", time.Unix(1, 0), strings.NewReader(content))
			})
			body, err := openS3(t, b).get(t.Context(), "a", tt.at, tt.n)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = body.Close() }()
			if got, err := io.ReadAll(body); err != nil || string(got) != tt.want {
				t.Errorf("read %q, %v, in %d requests; want %q", got, err, server.count(), tt.want)
			}
		})
	}
}

// droppingWriter drops the connection after the first left bytes of the body.
type droppingWriter struct {
	http.ResponseWriter

	left int
}

func (w *droppingWriter) Write(b []byte) (int, error) {
	n, err := w.ResponseWriter.Write(b[:min(len(b), w.left)])
	if w.left -= n; n < len(b) && err == nil {
		_ = http.NewResponseController(w.ResponseWriter).Flush()
		panic(http.ErrAbortHandler)
	}
	return n, err
}

func TestBucketGivesUpReading(t *testing.T) {
	_, b := newS3Server(t, func(w http.ResponseWriter, _ *http.Request, _ int) {
		w.Header().Set("Content-Length", "10")
		w.Header().Set("Last-Modified", "Fri, 01 Jan 2027 00:00:00 GMT")
		_ = http.NewResponseController(w).Flush()
		panic(http.ErrAbortHandler)
	})
	body, err := openS3(t, b).get(t.Context(), "a", 0, -1)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = body.Close() }()
	if got, err := io.ReadAll(body); !errors.Is(err, errStore) || len(got) != 0 || err.Error() != "reading a file: using the bucket: the connection was closed early" {
		t.Errorf("read %q, %v; want the bucket's error", got, err)
	}
}

func TestBucketLists(t *testing.T) {
	_, b := newS3Server(t, func(w http.ResponseWriter, r *http.Request, _ int) {
		q := r.URL.Query()
		if r.URL.Path != "/backups/" || q.Get("prefix") != "dev/snapshots/" || q.Get("delimiter") != "/" {
			t.Errorf("a request for %s", r.URL)
		}
		const file = "<Contents><Key>dev/snapshots/%s</Key><Size>%d</Size><LastModified>2027-01-02T03:04:05.000Z</LastModified></Contents>"
		_, _ = io.WriteString(w, "<ListBucketResult>")
		if q.Get("continuation-token") == "" {
			_, _ = io.WriteString(w, "<IsTruncated>true</IsTruncated><NextContinuationToken>more</NextContinuationToken>")
			// Some tools make an object for a folder.
			_, _ = fmt.Fprintf(w, file+file, "", 0, "a", 1)
		} else {
			_, _ = fmt.Fprintf(w, file+"<CommonPrefixes><Prefix>dev/snapshots/c/</Prefix></CommonPrefixes>", "b", 2)
		}
		_, _ = io.WriteString(w, "</ListBucketResult>")
	})
	s := openS3(t, b)
	got, err := s.list(t.Context(), snapshotsDir)
	at := time.Date(2027, 1, 2, 3, 4, 5, 0, time.UTC)
	want := []stored{{name: "a", size: 1, modified: at}, {name: "b", size: 2, modified: at}, {name: "c", folder: true}}
	if err != nil || !slices.Equal(got, want) {
		t.Errorf("listed %+v, %v; want %+v", got, err, want)
	}
}

// TestBucketListsItsTop checks what a run asks to see whether a bucket, or a
// prefix in it, has anything yet.
func TestBucketListsItsTop(t *testing.T) {
	for prefix, want := range map[string]string{"": "", "dev": "dev/"} {
		_, b := newS3Server(t, func(w http.ResponseWriter, r *http.Request, _ int) {
			if got := r.URL.Query().Get("prefix"); got != want {
				t.Errorf("with the prefix %q, it asked for %q", prefix, got)
			}
			_, _ = fmt.Fprintf(w, "<ListBucketResult><Contents><Key>%sphoto.jpg</Key></Contents></ListBucketResult>", want)
		})
		b.Prefix = prefix
		if got, err := openS3(t, b).list(t.Context(), "."); err != nil || len(got) != 1 || got[0].name != "photo.jpg" {
			t.Errorf("with the prefix %q, it listed %+v, %v", prefix, got, err)
		}
	}
}

// TestBucketAnswerIsLost checks an upload that arrived but whose answer
// didn't, to a bucket that refuses the second try.
func TestBucketAnswerIsLost(t *testing.T) {
	for _, tt := range []struct {
		name, there string
		refused     bool
	}{
		{"its own", "content", false},
		{"another's", "coNtent", true},
		{"another's of another size", "else", true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			_, b := newS3Server(t, func(w http.ResponseWriter, r *http.Request, n int) {
				switch {
				case n == 1:
					_, _ = io.Copy(io.Discard, r.Body)
					panic(http.ErrAbortHandler)
				case r.Method == http.MethodPut:
					s3Error(w, http.StatusConflict, "ObjectLockedByBucketPolicy", "no")
				default:
					http.ServeContent(w, r, "", time.Unix(1, 0), strings.NewReader(tt.there))
				}
			})
			s := openS3(t, b)
			s.retryFor = time.Minute
			if err := s.put(t.Context(), "a", strings.NewReader("content"), 7); errors.Is(err, errLocked) != tt.refused || (err != nil) != tt.refused {
				t.Errorf("err = %v, want it refused: %v", err, tt.refused)
			}
		})
	}
}

// TestBucketStalls checks that a request goes on over another connection once
// the service has gone quiet, partway through a download or before it answers.
func TestBucketStalls(t *testing.T) {
	release := make(chan struct{})
	server, b := newS3Server(t, func(w http.ResponseWriter, r *http.Request, n int) {
		switch n {
		case 1:
			<-release
		case 2:
			w.Header().Set("Content-Length", "10")
			w.Header().Set("Last-Modified", "Fri, 01 Jan 2027 00:00:00 GMT")
			_, _ = io.WriteString(w, "0123")
			_ = http.NewResponseController(w).Flush()
			<-release
		default:
			http.ServeContent(w, r, "", time.Unix(1, 0), strings.NewReader("0123456789"))
		}
	})
	t.Cleanup(func() { close(release) }) // Before the server's, which waits.
	s := openS3(t, b)
	s.stall, s.retryFor = 100*time.Millisecond, time.Minute
	body, err := s.get(t.Context(), "a", 0, -1)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = body.Close() }()
	if got, err := io.ReadAll(body); err != nil || string(got) != "0123456789" {
		t.Errorf("read %q, %v, in %d requests", got, err, server.count())
	}
}

// TestBucketLeavesOutTheLength checks an answer that doesn't say how long it
// is, as from some proxies.
func TestBucketLeavesOutTheLength(t *testing.T) {
	_, b := newS3Server(t, func(w http.ResponseWriter, r *http.Request, _ int) {
		w.Header().Set("Last-Modified", "Fri, 01 Jan 2027 00:00:00 GMT")
		if r.Method == http.MethodHead {
			w.Header().Set("Content-Length", "10")
			return
		}
		_ = http.NewResponseController(w).Flush()
		_, _ = io.WriteString(w, "0123456789")
	})
	if got, err := readAll(t.Context(), openS3(t, b), "a", 100); err != nil || string(got) != "0123456789" {
		t.Errorf("read %q, %v", got, err)
	}
}

func TestBucketErrors(t *testing.T) {
	for _, tt := range []struct {
		status  int
		code    string
		missing bool
		refused bool
	}{
		{http.StatusNotFound, "NoSuchKey", true, false},
		{http.StatusNotFound, "NoSuchBucket", false, false},
		{http.StatusForbidden, "AccessDenied", false, true},                 // S3, for a locked object.
		{http.StatusConflict, "ObjectLockedByBucketPolicy", false, true},    // R2, for one.
		{http.StatusBadRequest, "InvalidRequest", false, false},             // An upload without a checksum.
		{http.StatusTemporaryRedirect, "TemporaryRedirect", false, false},   // Another region's bucket.
		{http.StatusNotImplemented, "NotImplemented", false, false},         // A header the service doesn't know.
		{http.StatusInsufficientStorage, "XStorageFull", false, false},      // A server that's full.
		{http.StatusUnauthorized, "InvalidAccessKeyId", false, false},       // A key that's gone.
		{http.StatusPreconditionFailed, "PreconditionFailed", false, false}, // Nothing asks for one.
	} {
		t.Run(tt.code, func(t *testing.T) {
			_, b := newS3Server(t, func(w http.ResponseWriter, _ *http.Request, _ int) {
				w.Header().Set("Location", "https://bucket.invalid/")
				s3Error(w, tt.status, tt.code, "no")
			})
			s := openS3(t, b)
			_, getErr := s.get(t.Context(), "a", 0, -1)
			putErr := s.put(t.Context(), "a", strings.NewReader("a"), 1)
			for method, err := range map[string]error{"get": getErr, "put": putErr} {
				if err == nil {
					t.Errorf("%s returned no error", method)
				}
				if errors.Is(err, fs.ErrNotExist) != tt.missing || errors.Is(err, errStore) == tt.missing || errors.Is(err, errLocked) != tt.refused {
					t.Errorf("%s returned %v, which isn't what it should be", method, err)
				}
			}
			if err := s.delete(t.Context(), "a"); errors.Is(err, errLocked) != tt.refused || (err == nil) != tt.missing {
				t.Errorf("delete returned %v", err)
			}
		})
	}
}

// TestBucketHidesWhatIsMissing has a bucket that answers 403 for an object
// that isn't there, as B2 and S3 do for a key that may not list buckets or the
// bucket. That can't be told from a bucket that refuses, so it stops a run, and
// the error says what the key may lack.
func TestBucketHidesWhatIsMissing(t *testing.T) {
	server, b := newS3Server(t, func(w http.ResponseWriter, r *http.Request, _ int) {
		if r.Method == http.MethodGet && r.URL.Query().Has("list-type") {
			_, _ = io.WriteString(w, "<ListBucketResult></ListBucketResult>")
			return
		}
		s3Error(w, http.StatusForbidden, "AccessDenied", "Cannot access bucket")
	})
	f := newFixture(t)
	f.cfg.Folder, f.cfg.Bucket = "", &b
	s := openS3(t, b)
	_, getErr := s.get(t.Context(), "a", 0, -1)
	_, sizeErr := s.size(t.Context(), "a")
	for name, err := range map[string]error{"a run": Run(t.Context(), f.cfg), "get": getErr, "size": sizeErr} {
		if !errors.Is(err, errStore) || errors.Is(err, fs.ErrNotExist) {
			t.Errorf("%s: %v, want the bucket's refusal", name, err)
			continue
		}
		for _, permission := range []string{"listBuckets", "s3:ListBucket"} {
			if !strings.Contains(err.Error(), permission) {
				t.Errorf("%s: %q doesn't name %s", name, err, permission)
			}
		}
	}
	server.mu.Lock()
	defer server.mu.Unlock()
	for _, r := range server.requests {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			t.Errorf("a %s request, though the bucket refused the reads", r.Method)
		}
	}
}

func TestBucketTriesAgain(t *testing.T) {
	server, b := newS3Server(t, func(w http.ResponseWriter, _ *http.Request, n int) {
		if n == 1 {
			s3Error(w, http.StatusServiceUnavailable, "SlowDown", "wait")
		}
	})
	s := openS3(t, b)
	s.retryFor = time.Minute
	if err := s.put(t.Context(), "a", strings.NewReader("a"), 1); err != nil || server.count() != 2 {
		t.Errorf("err = %v after %d requests, want none after 2", err, server.count())
	}
}

// TestBucketStopsTryingWithoutTheLock checks that a change isn't tried again
// once the lock is lost, by minio-go or by us, even if nothing has stopped the
// run yet.
func TestBucketStopsTryingWithoutTheLock(t *testing.T) {
	for method, change := range map[string]func(store) error{
		"put":    func(s store) error { return s.put(t.Context(), "a", strings.NewReader("a"), 1) },
		"delete": func(s store) error { return s.delete(t.Context(), "a") },
	} {
		// minio-go itself tries SlowDown again, and not XStorageFull.
		for status, code := range map[int]string{http.StatusServiceUnavailable: "SlowDown", http.StatusInsufficientStorage: "XStorageFull"} {
			lock := &bucketLock{times: bucketLockTimes, renewed: time.Now()}
			server, b := newS3Server(t, func(w http.ResponseWriter, _ *http.Request, _ int) {
				lock.mu.Lock()
				lock.renewed = time.Now().Add(-lock.times.stop)
				lock.mu.Unlock()
				s3Error(w, status, code, "no")
			})
			s := openS3(t, b)
			s.retryFor = time.Minute
			if err := change(lockedStore{store: s, lock: lock}); !errors.Is(err, errLockLost) || server.count() != 1 {
				t.Errorf("%s, answered %d: err = %v after %d requests, want the lock lost after 1", method, status, err, server.count())
			}
		}
	}
}

// TestBucketCredentialsStayOut checks that nothing a service repeats of a
// request, in any form, gets into a log, an error or a span.
func TestBucketCredentialsStayOut(t *testing.T) {
	var spans bytes.Buffer
	shutdown, err := tracing.Setup(t.Context(), tracing.Options{File: "-", Stdout: &spans})
	if err != nil {
		t.Fatal(err)
	}
	var said []string
	var log strings.Builder
	repeated := strings.Join(secretForms(), " ")
	for i, answer := range []func(w http.ResponseWriter){
		func(w http.ResponseWriter) {
			s3Error(w, http.StatusBadRequest, "Bad"+testSecret, html.EscapeString(repeated))
		},
		func(w http.ResponseWriter) { w.WriteHeader(http.StatusBadRequest); _, _ = io.WriteString(w, repeated) },
		func(w http.ResponseWriter) {
			w.Header().Set("X-Minio-Error-Code", repeated)
			w.Header().Set("X-Minio-Error-Desc", repeated)
			w.WriteHeader(http.StatusForbidden)
		},
		func(w http.ResponseWriter) {
			w.Header().Set("Last-Modified", repeated)
			_, _ = io.WriteString(w, "<html><p>"+repeated)
		},
	} {
		server, b := newS3Server(t, func(w http.ResponseWriter, r *http.Request, _ int) {
			if r.Header.Get("X-Amz-Security-Token") != testAWSToken || !strings.Contains(r.Header.Get("Authorization"), testKeyID) {
				t.Error("a request without the credentials")
			}
			w.Header().Set("X-Amz-Request-Id", repeated)
			answer(w)
		})
		f := newFixture(t)
		f.cfg.Folder, f.cfg.Bucket = "", &b
		f.cfg.Logger = slog.New(slog.NewTextHandler(&log, &slog.HandlerOptions{Level: slog.LevelDebug}))
		f.cfg.Logger.Info("the bucket", slog.Any("bucket", b), slog.Any("pointer", &b))

		said = append(said, fmt.Sprintf("%v %+v %#v %s %v", b, b, b, b, &b))
		add := func(err error) {
			if err != nil {
				said = append(said, fmt.Sprintf("%v %+v %#v", err, err, err))
			}
		}
		const name = "chunks/ab/abc"
		s := openS3(t, b)
		s.log = f.cfg.Logger
		add(s.put(t.Context(), name, strings.NewReader("a"), 1))
		add(s.delete(t.Context(), name))
		_, err = s.size(t.Context(), name)
		add(err)
		_, err = s.list(t.Context(), ".")
		add(err)
		_, err = s.get(t.Context(), name, 0, -1)
		add(err)
		// These try again for 30 seconds what isn't an error.
		ctx, stop := context.WithTimeout(t.Context(), time.Second)
		add(Run(ctx, f.cfg))
		_, err = OpenBucket(ctx, b, f.cfg.Logger)
		add(err)
		stop()
		if i == 0 {
			server.Close()
			_, err = s.get(t.Context(), name, 0, -1)
			add(err)
		}
	}
	if len(said) < 4*6 {
		t.Errorf("%d errors, want nearly every request to fail", len(said))
	}

	if err := shutdown(context.WithoutCancel(t.Context())); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(spans.String(), "backup bucket PUT") {
		t.Errorf("there are no spans of the requests:\n%s", spans.String())
	}
	for what, text := range map[string]string{"an error": strings.Join(said, "\n"), "the log": log.String(), "a span": spans.String()} {
		for _, secret := range append(secretForms(), testKeyID) {
			if strings.Contains(text, secret) {
				t.Errorf("%s has %q:\n%s", what, secret, text)
			}
		}
	}
}

// secretForms are ways a service could repeat a request's credentials and the
// file's name.
func secretForms() []string {
	const hard = "fake/secret+with&odd=<characters>"
	return []string{
		testSecret, url.QueryEscape(hard), html.EscapeString(hard), hard[:len(hard)-4], testAWSToken[4:20],
		base64.StdEncoding.EncodeToString([]byte(testSecret)), strings.ToUpper(testSecret), "chunks/ab/abc",
	}
}

// logOf returns a logger, and what it has logged without the times.
func logOf() (*slog.Logger, *strings.Builder) {
	var log strings.Builder
	return slog.New(slog.NewTextHandler(&log, &slog.HandlerOptions{ReplaceAttr: func(_ []string, a slog.Attr) slog.Attr {
		if a.Key == slog.TimeKey {
			return slog.Attr{}
		}
		return a
	}})), &log
}

// lastFailed comes before the reason in the error of a bucket that never
// answered, and after errStore's text.
const lastFailed = "it didn't answer in time, and the last try failed: "

const bucketWarning = "a request to the bucket failed: trying again"

// TestBucketFailureReasons checks the whole text of the first warning, and of
// the error at the end, for each way a request fails.
func TestBucketFailureReasons(t *testing.T) {
	repeated := strings.Join(secretForms(), " ")
	answer := func(status int, body string) func(http.ResponseWriter, *http.Request) {
		return func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("X-Amz-Request-Id", repeated)
			w.Header().Set("X-Minio-Error-Desc", repeated)
			w.WriteHeader(status)
			_, _ = io.WriteString(w, body)
		}
	}
	fails := func(err error) func() error { return func() error { return err } }
	for _, tt := range []struct {
		name string
		// answer is what every request gets, or dial what connecting does.
		answer func(http.ResponseWriter, *http.Request)
		dial   func() error
		want   string
		// left is the time in the warning. It's empty if there's none.
		left string
		// final is whether nothing is tried again, so there's no warning.
		final bool
		// late is whether the error at the end says that no answer came in time.
		late bool
	}{
		{
			name:   "an S3 error",
			answer: answer(503, "<Error><Code>SlowDown</Code><Message>"+html.EscapeString(repeated)+"</Message></Error>"),
			want:   "the bucket answered 503 Service Unavailable (SlowDown)", left: "10m0s",
		},
		{
			name:   "an S3 error whose code isn't listed",
			answer: answer(500, "<Error><Code>"+testSecret+"</Code></Error>"),
			want:   "the bucket answered 500 Internal Server Error", left: "10m0s",
		},
		{
			name: "a code in a header",
			answer: func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("X-Minio-Error-Code", testAWSToken)
				answer(502, "")(w, r)
			},
			want: "the bucket answered 502 Bad Gateway", left: "10m0s",
		},
		{
			name: "an error that isn't S3's XML", answer: answer(503, "<html>"+repeated),
			want: "the bucket answered 503 Service Unavailable", left: "10m0s",
		},
		{
			name: "a status without a name", answer: answer(520, repeated),
			want: "the bucket answered 520", left: "10m0s",
		},
		{
			name: "a page that isn't S3's", answer: answer(200, "<html><p>"+repeated),
			want: "using the bucket: its answer isn't one that S3 gives", left: "30s",
		},
		{
			name: "an empty page", answer: answer(200, ""),
			want: "using the bucket: its answer isn't one that S3 gives", left: "30s",
		},
		{
			name: "an answer that isn't HTTP",
			answer: func(w http.ResponseWriter, _ *http.Request) {
				conn, _, err := http.NewResponseController(w).Hijack()
				if err != nil {
					return
				}
				_, _ = io.WriteString(conn, repeated+"\r\n\r\n")
				_ = conn.Close()
			},
			want: "using the bucket: the connection failed, or its answer made no sense", left: "30s", late: true,
		},
		{
			name: "an answer that's cut short",
			answer: func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Length", "1000")
				_, _ = io.WriteString(w, "<ListBucketResult><Prefix>"+html.EscapeString(repeated))
				_ = http.NewResponseController(w).Flush()
				panic(http.ErrAbortHandler)
			},
			want: "using the bucket: the connection was closed early", left: "30s",
		},
		{
			name: "a connection that's closed", answer: func(http.ResponseWriter, *http.Request) { panic(http.ErrAbortHandler) },
			want: "using the bucket: the connection was closed early", left: "30s", late: true,
		},
		{
			name: "no answer", answer: func(_ http.ResponseWriter, r *http.Request) { hang(r) },
			// The first try takes all the time there is.
			want: "using the bucket: it didn't answer in time", final: true,
		},
		{
			name: "a refused connection", dial: fails(&net.OpError{Op: "dial", Net: "tcp", Err: syscall.ECONNREFUSED}),
			want: "using the bucket: connection refused", left: "30s", late: true,
		},
		{
			name: "a connection that times out", dial: fails(&net.OpError{Op: "dial", Net: "tcp", Err: os.ErrDeadlineExceeded}),
			want: "using the bucket: connecting took too long", left: "30s", late: true,
		},
		{
			name: "no such host", dial: fails(&net.DNSError{Err: repeated, Name: "s3.example.com", IsNotFound: true}),
			want: `using the bucket: there's no host named "s3.example.com": check the endpoint`, final: true,
		},
		{
			name: "a lookup that fails", dial: fails(&net.DNSError{Err: repeated, Name: testSecret}),
			want: "using the bucket: looking up its address failed", left: "30s", late: true,
		},
		{
			name: "an error of another kind", dial: fails(errors.New(repeated)),
			want: "using the bucket: the connection failed, or its answer made no sense", left: "30s", late: true,
		},
		{
			name: "a refusal", answer: answer(403, "<Error><Code>AccessDenied</Code><Message>no</Message></Error>"),
			want: "the bucket answered 403 Forbidden (AccessDenied)", final: true,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				log, logged := logOf()
				s, _ := (&s3Network{handler: http.HandlerFunc(tt.answer), dialFault: tt.dial}).open(t, 1, log)
				_, err := s.list(t.Context(), ".")
				end := tt.want
				if tt.late {
					end = strings.Replace(end, ": ", ": "+lastFailed, 1)
				}
				if err == nil || err.Error() != "listing files: "+end {
					t.Errorf("err = %v, want it to say %q", err, end)
				}
				first, _, _ := strings.Cut(logged.String(), "\n")
				want := fmt.Sprintf("level=WARN msg=%q err=%q", bucketWarning, tt.want)
				if tt.left != "" {
					want += " for_up_to=" + tt.left
				}
				if tt.final {
					want = ""
				}
				if first != want {
					t.Errorf("the first warning is\n%s\nwant\n%s", first, want)
				}
				all := fmt.Sprintf("%v %+v %#v %s", err, err, err, logged)
				for _, secret := range secretForms() {
					if strings.Contains(all, secret) {
						t.Errorf("%q is in\n%s", secret, all)
					}
				}
			})
		})
	}
}

// TestBucketNetworkReasons checks the reason given for each other way a
// connection fails.
func TestBucketNetworkReasons(t *testing.T) {
	for _, tt := range []struct {
		fault error
		want  string
	}{
		{&net.DNSError{IsTimeout: true}, "looking up its address took too long"},
		{&net.OpError{Op: "remote error", Err: errors.New(testSecret)}, "it refused the TLS connection"},
		{tls.RecordHeaderError{Msg: testSecret}, "what answered doesn't use TLS"},
		{&tls.CertificateVerificationError{Err: x509.HostnameError{Certificate: &x509.Certificate{}, Host: testSecret}}, "its certificate is for another host"},
		{&tls.CertificateVerificationError{Err: x509.CertificateInvalidError{Reason: x509.Expired}}, "its certificate has expired, or isn't valid yet"},
		{&tls.CertificateVerificationError{Err: x509.CertificateInvalidError{Reason: x509.NotAuthorizedToSign}}, "its certificate isn't valid"},
		{context.DeadlineExceeded, "connecting took too long"},
		{&fs.PathError{Op: "read", Path: testSecret, Err: syscall.EIO}, "reading what to write: " + syscall.EIO.Error()},
		{&fs.PathError{Op: "read", Path: testSecret, Err: fs.ErrClosed}, "reading what to write failed"},
	} {
		t.Run(tt.want, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				s, _ := (&s3Network{dialFault: func() error { return tt.fault }}).open(t, 1, slog.New(slog.DiscardHandler))
				if _, err := s.size(t.Context(), "a"); err == nil || err.Error() != "looking for a file: using the bucket: "+lastFailed+tt.want {
					t.Errorf("err = %v, want it to say %q", err, tt.want)
				}
			})
		})
	}
}

// TestBucketTLSReasons checks what's said of a service whose TLS isn't right.
func TestBucketTLSReasons(t *testing.T) {
	handler := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, testSecret) })
	quiet := slog.NewLogLogger(slog.DiscardHandler, slog.LevelError)
	untrusted, plain := httptest.NewUnstartedServer(handler), httptest.NewUnstartedServer(handler)
	untrusted.Config.ErrorLog, plain.Config.ErrorLog = quiet, quiet
	untrusted.StartTLS()
	defer untrusted.Close()
	plain.Start()
	defer plain.Close()
	for want, addr := range map[string]net.Addr{
		"its certificate is from an authority that isn't trusted": untrusted.Listener.Addr(),
		"it answered with HTTP, not HTTPS":                        plain.Listener.Addr(),
	} {
		s := openS3(t, Bucket{Name: "backups", Endpoint: &url.URL{Scheme: "https", Host: addr.String()}, Region: "us-east-1", AccessKeyID: testKeyID, SecretAccessKey: testSecret})
		log, logged := logOf()
		s.log = log
		if _, err := s.size(t.Context(), "a"); err == nil || err.Error() != "looking for a file: using the bucket: "+lastFailed+want {
			t.Errorf("err = %v, want it to say %q", err, want)
		}
		if !strings.Contains(logged.String(), want) {
			t.Errorf("the log doesn't say %q:\n%s", want, logged)
		}
	}
}

// putFor has a number of uploads at a time go on for d, one after another.
func putFor(t *testing.T, s store, atOnce int, d time.Duration) {
	t.Helper()
	start := time.Now()
	var wg sync.WaitGroup
	for i := range atOnce {
		wg.Go(func() {
			for time.Since(start) < d {
				if err := s.put(t.Context(), fmt.Sprintf("chunks/%d", i), strings.NewReader("a"), 1); err != nil {
					t.Error(err)
					return
				}
				time.Sleep(5 * time.Second)
			}
		})
	}
	wg.Wait()
}

// failing returns a fault that lasts from the time after to the time until,
// both counted from now.
func failing(after, until time.Duration) func(http.ResponseWriter, *http.Request, int) bool {
	start := time.Now()
	return func(w http.ResponseWriter, _ *http.Request, _ int) bool {
		since := time.Since(start)
		if since < after || since >= until {
			return false
		}
		s3Error(w, http.StatusServiceUnavailable, "SlowDown", "no")
		return true
	}
}

// TestBucketOutages checks how many warnings are logged as uploads fail.
func TestBucketOutages(t *testing.T) {
	for _, tt := range []struct {
		name  string
		fault func() func(http.ResponseWriter, *http.Request, int) bool
		lasts time.Duration
		// The fewest and the most warnings.
		least, most int
	}{
		{"for a moment", func() func(http.ResponseWriter, *http.Request, int) bool { return failing(time.Minute, 65*time.Second) }, 5 * time.Minute, 1, 1},
		{"for 9 minutes", func() func(http.ResponseWriter, *http.Request, int) bool {
			return failing(time.Minute, 10*time.Minute)
		}, 12 * time.Minute, 2, 2},
		{"for a minute, twice", func() func(http.ResponseWriter, *http.Request, int) bool {
			first, second := failing(time.Minute, 2*time.Minute), failing(3*time.Minute, 4*time.Minute)
			return func(w http.ResponseWriter, r *http.Request, n int) bool { return first(w, r, n) || second(w, r, n) }
		}, 6 * time.Minute, 2, 2},
		{"half of the requests", func() func(http.ResponseWriter, *http.Request, int) bool {
			all := failing(0, forever)
			return func(w http.ResponseWriter, r *http.Request, n int) bool { return rand.IntN(2) == 0 && all(w, r, n) }
		}, 30 * time.Minute, 5, 15},
	} {
		for _, atOnce := range []int{1, 8} {
			if tt.most > 2 && atOnce == 1 {
				continue // Its failures pause for 30 seconds by chance.
			}
			t.Run(fmt.Sprintf("%s, %d at a time", tt.name, atOnce), func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					log, logged := logOf()
					s, _ := (&s3Network{handler: newFakeBucket(false), fault: tt.fault()}).open(t, atOnce, log)
					putFor(t, s, atOnce, tt.lasts)
					if n := strings.Count(logged.String(), bucketWarning); n < tt.least || n > tt.most {
						t.Errorf("%d warnings, want %d to %d:\n%s", n, tt.least, tt.most, logged)
					}
				})
			})
		}
	}
}

// TestBucketFirstAnswer checks that the bucket's first answer ends the outage
// before it, but not one that only minio-go tries again.
func TestBucketFirstAnswer(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		log, logged := logOf()
		statuses := []int{503, 499, 400, 200, 503}
		s, _ := (&s3Network{handler: newFakeBucket(false), fault: func(w http.ResponseWriter, _ *http.Request, n int) bool {
			if n > len(statuses) || statuses[n-1] == http.StatusOK {
				return false
			}
			s3Error(w, statuses[n-1], "RequestTimeout", "no")
			return true
		}}).open(t, 1, log)
		for want := 1; want <= 2; want++ {
			if _, err := s.list(t.Context(), "."); err != nil {
				t.Fatal(err)
			}
			if n := strings.Count(logged.String(), bucketWarning); n != want {
				t.Errorf("%d warnings after listing %d times, want %d:\n%s", n, want, want, logged)
			}
		}
	})
}

// TestBucketGivesUp checks when a bucket that never works is given up on, and
// after how many requests, if that's certain.
func TestBucketGivesUp(t *testing.T) {
	for _, tt := range []struct {
		name        string
		network     *s3Network
		least, most time.Duration
		requests    int
	}{
		{"refuses", &s3Network{dialFault: func() error { return syscall.ECONNREFUSED }}, 25 * time.Second, 30 * time.Second, 0},
		{"answers 503", &s3Network{handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { s3Error(w, 503, "SlowDown", "no") })}, 9 * time.Minute, 10*time.Minute + 10*time.Second, 0},
		{"never answers", &s3Network{handler: http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { hang(r) })}, 30 * time.Second, 30 * time.Second, 1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				start := time.Now()
				s, _ := tt.network.open(t, 1, slog.New(slog.DiscardHandler))
				_, err := s.size(t.Context(), "a")
				if took := time.Since(start); err == nil || took < tt.least || took > tt.most {
					t.Errorf("it gave up after %v with %v, want %v to %v", took, err, tt.least, tt.most)
				}
				if n := tt.network.made(); tt.requests > 0 && n != tt.requests {
					t.Errorf("%d requests, want %d", n, tt.requests)
				}
			})
		})
	}
}

// TestBucketFinalAnswersArentLogged checks that a file that isn't there, a
// refusal and an interrupted request log nothing.
func TestBucketFinalAnswersArentLogged(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		log, logged := logOf()
		s, _ := (&s3Network{handler: newFakeBucket(true), fault: func(_ http.ResponseWriter, r *http.Request, _ int) bool {
			if strings.HasSuffix(r.URL.Path, "/slow") {
				hang(r)
				return true
			}
			return false
		}}).open(t, 1, log)
		if _, err := s.get(t.Context(), "a", 0, -1); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("get: %v", err)
		}
		if _, err := s.size(t.Context(), "a"); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("size: %v", err)
		}
		for i, refused := range []bool{false, true} {
			if err := s.put(t.Context(), "b", strings.NewReader(strconv.Itoa(i)), 1); errors.Is(err, errLocked) != refused {
				t.Errorf("put: %v, want it refused: %t", err, refused)
			}
		}
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		defer cancel()
		if _, err := s.get(ctx, "slow", 0, -1); !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("get, interrupted: %v", err)
		}
		if logged.Len() > 0 {
			t.Errorf("it logged\n%s", logged)
		}
	})
}

// TestBucketDownloadIsCutShort checks that a download that's cut short is
// logged, without a time, and goes on, also if the answer didn't say how long
// it is, as from some proxies.
func TestBucketDownloadIsCutShort(t *testing.T) {
	const content = "0123456789"
	for name, get := range map[string]func(w http.ResponseWriter, r *http.Request){
		"with a length": func(w http.ResponseWriter, r *http.Request) {
			http.ServeContent(&droppingWriter{ResponseWriter: w, left: 3}, r, "", time.Unix(1, 0), strings.NewReader(content))
		},
		"without a length": func(w http.ResponseWriter, r *http.Request) {
			at := 0
			_, _ = fmt.Sscanf(r.Header.Get("Range"), "bytes=%d-", &at)
			w.Header().Set("Last-Modified", "Fri, 01 Jan 2027 00:00:00 GMT")
			_ = http.NewResponseController(w).Flush()
			_, _ = io.WriteString(w, content[at:min(at+3, len(content))])
		},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				log, logged := logOf()
				s, _ := (&s3Network{handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if r.Method == http.MethodHead {
						w.Header().Set("Content-Length", strconv.Itoa(len(content)))
						w.Header().Set("Last-Modified", "Fri, 01 Jan 2027 00:00:00 GMT")
						return
					}
					get(w, r)
				})}).open(t, 1, log)
				if got, err := readAll(t.Context(), s, "a", 100); err != nil || string(got) != content {
					t.Errorf("read %q, %v", got, err)
				}
				if want := fmt.Sprintf("level=WARN msg=%q err=%q\n", bucketWarning, "using the bucket: the connection was closed early"); logged.String() != want {
					t.Errorf("it logged\n%swant\n%s", logged, want)
				}
			})
		})
	}
}

// TestBucketUploadInPartsFails checks an upload in parts whose end fails with
// a 200, which minio-go tries again itself.
func TestBucketUploadInPartsFails(t *testing.T) {
	ends := 0
	_, b := newS3Server(t, func(w http.ResponseWriter, r *http.Request, _ int) {
		_, _ = io.Copy(io.Discard, r.Body)
		switch {
		case r.Method == http.MethodPost && r.URL.Query().Has("uploads"):
			_, _ = io.WriteString(w, "<InitiateMultipartUploadResult><UploadId>one</UploadId></InitiateMultipartUploadResult>")
		case r.Method == http.MethodPost:
			if ends++; ends == 1 {
				s3Error(w, http.StatusOK, "InternalError", testSecret)
				return
			}
			_, _ = io.WriteString(w, `<CompleteMultipartUploadResult><Bucket>backups</Bucket><ETag>"x"</ETag></CompleteMultipartUploadResult>`)
		default:
			w.Header().Set("ETag", `"x"`)
		}
	})
	log, logged := logOf()
	s := openS3(t, b)
	s.log, s.retryFor = log, time.Minute
	const size = 20 << 20
	if err := s.put(t.Context(), "a", bytes.NewReader(make([]byte, size)), size); err != nil {
		t.Error(err)
	}
	if want := fmt.Sprintf("level=WARN msg=%q err=%q\n", bucketWarning, "the bucket answered 200 OK with an error (InternalError)"); logged.String() != want {
		t.Errorf("it logged\n%swant\n%s", logged, want)
	}
}

// TestCommandsLogTheirBucketFailing checks that a run, and a command that
// reads, log what the bucket they open answers.
func TestCommandsLogTheirBucketFailing(t *testing.T) {
	for name, open := range map[string]func(*fixture, Bucket) error{
		"a run": func(f *fixture, b Bucket) error {
			f.cfg.Folder, f.cfg.Bucket = "", &b
			return f.run()
		},
		"reading": func(f *fixture, b Bucket) error {
			_, err := OpenBucket(t.Context(), b, f.cfg.Logger)
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			_, b := newS3Server(t, func(w http.ResponseWriter, _ *http.Request, n int) {
				if n == 1 {
					s3Error(w, http.StatusServiceUnavailable, "SlowDown", "no")
					return
				}
				s3Error(w, http.StatusForbidden, "AccessDenied", "no")
			})
			f := newFixture(t)
			if err := open(f, b); !errors.Is(err, errStore) {
				t.Errorf("err = %v, want the bucket's", err)
			}
			if log := f.log.String(); strings.Count(log, bucketWarning) != 1 || !strings.Contains(log, `err="the bucket answered 503 Service Unavailable (SlowDown)" for_up_to=10m0s`) {
				t.Errorf("it logged\n%s", log)
			}
		})
	}
}
