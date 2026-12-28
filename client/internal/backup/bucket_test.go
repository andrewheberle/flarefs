package backup

import (
	"bytes"
	"context"
	"crypto/md5" //nolint:gosec // it's what S3 checks an upload by.
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/andrewheberle/flarefs/client/internal/tracing"
	"github.com/minio/minio-go/v7"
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
	s, err := newBucket(b, 1)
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
	if got, err := io.ReadAll(body); !errors.Is(err, errStore) || len(got) != 0 {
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
			if err := openS3(t, b).put(t.Context(), "a", strings.NewReader("content"), 7); errors.Is(err, errLocked) != tt.refused || (err != nil) != tt.refused {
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
	if err := openS3(t, b).put(t.Context(), "a", strings.NewReader("a"), 1); err != nil || server.count() != 2 {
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

// TestBucketCredentialsStayOut checks that no credential gets into a log, an
// error or a span, even if the service repeats it.
func TestBucketCredentialsStayOut(t *testing.T) {
	var spans bytes.Buffer
	shutdown, err := tracing.Setup(t.Context(), tracing.Options{File: "-", Stdout: &spans})
	if err != nil {
		t.Fatal(err)
	}
	const repeated = testKeyID + " " + testSecret + " " + testAWSToken
	server, b := newS3Server(t, func(w http.ResponseWriter, r *http.Request, _ int) {
		if r.Header.Get("X-Amz-Security-Token") != testAWSToken || !strings.Contains(r.Header.Get("Authorization"), testKeyID) {
			t.Error("a request without the credentials")
		}
		w.Header().Set("X-Amz-Request-Id", repeated)
		s3Error(w, http.StatusBadRequest, "Bad"+testSecret, repeated)
	})
	f := newFixture(t)
	f.cfg.Folder, f.cfg.Bucket = "", &b
	var log strings.Builder
	f.cfg.Logger = slog.New(slog.NewTextHandler(&log, &slog.HandlerOptions{Level: slog.LevelDebug}))
	f.cfg.Logger.Info("the bucket", slog.Any("bucket", b), slog.Any("pointer", &b))

	said := []string{fmt.Sprintf("%v %+v %#v %s %v", b, b, b, b, &b)}
	add := func(err error) {
		if err == nil {
			t.Error("no error")
		}
		said = append(said, fmt.Sprintf("%v %+v %#v", err, err, err))
	}
	add(Run(t.Context(), f.cfg))
	_, err = OpenBucket(t.Context(), b, f.cfg.Logger)
	add(err)
	s := openS3(t, b)
	add(s.put(t.Context(), "a", strings.NewReader("a"), 1))
	add(s.delete(t.Context(), "a"))
	_, err = s.size(t.Context(), "a")
	add(err)
	_, err = s.list(t.Context(), ".")
	add(err)
	server.Close()
	ctx, stop := context.WithTimeout(t.Context(), time.Second)
	defer stop()
	_, err = s.get(ctx, "a", 0, -1)
	add(err)

	if err := shutdown(context.WithoutCancel(t.Context())); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(spans.String(), "backup bucket PUT") {
		t.Errorf("there are no spans of the requests:\n%s", spans.String())
	}
	for what, text := range map[string]string{"an error": strings.Join(said, "\n"), "the log": log.String(), "a span": spans.String()} {
		for _, secret := range []string{testKeyID, testSecret, testAWSToken} {
			if strings.Contains(text, secret) {
				t.Errorf("%s has %q:\n%s", what, secret, text)
			}
		}
	}
}

// TestBucketErrorIsMadePrintable checks that what a bucket's service answers
// can't send a terminal control characters, or start a line of its own.
func TestBucketErrorIsMadePrintable(t *testing.T) {
	err := (&bucket{}).describe(minio.ErrorResponse{StatusCode: http.StatusBadRequest, Code: "Bad", Message: "no\x1b[2J\nroot"})
	if got := err.Error(); !strings.Contains(got, "no\ufffd[2J\ufffdroot") {
		t.Errorf("the error is %q", got)
	}
}
