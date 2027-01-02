package backup

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"maps"
	"net"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/iotest"
	"time"
)

// fakeBucket is a bucket in memory.
type fakeBucket struct {
	mu      sync.Mutex
	objects map[string]fakeObject
	// locks is whether it refuses to replace or delete an object, as R2's
	// bucket locks do.
	locks bool
	// ahead is how far its clock is ahead of the machine's.
	ahead time.Duration
	// fail, if set, may fail a call, which is "<method> <name>".
	fail func(call string) error
	// breaks, if set, is the name of an object whose content can't be read
	// past its first breaksAt bytes.
	breaks   string
	breaksAt int
	// calls are those made.
	calls []string
}

type fakeObject struct {
	b        []byte
	modified time.Time
}

func newFakeBucket(locks bool) *fakeBucket {
	return &fakeBucket{objects: map[string]fakeObject{}, locks: locks}
}

// errGone is a bucket that can't be reached, and errRefusedObject one that
// refuses to change an object.
var (
	errGone          = &bucketError{text: "it can't be reached"}
	errRefusedObject = &bucketError{status: http.StatusConflict, code: "ObjectLockedByBucketPolicy", text: "it's locked"}
	errNoObject      = &bucketError{status: http.StatusNotFound, code: "NoSuchKey", text: "it isn't there"}
)

// call notes a call, and returns the error it's to fail with. The caller
// unlocks b.mu, which it locks.
func (b *fakeBucket) call(ctx context.Context, method, name string) error {
	b.mu.Lock()
	if ctx.Err() != nil {
		return context.Cause(ctx)
	}
	b.calls = append(b.calls, method+" "+name)
	if b.fail != nil {
		return b.fail(method + " " + name)
	}
	return nil
}

func (b *fakeBucket) put(ctx context.Context, name string, body io.ReadSeeker, size int64) error {
	defer b.mu.Unlock()
	if err := b.call(ctx, "put", name); err != nil {
		return err
	}
	if _, ok := b.objects[name]; ok && b.locks {
		return errRefusedObject
	}
	if _, err := body.Seek(0, io.SeekStart); err != nil {
		return err
	}
	content, err := io.ReadAll(body)
	if err != nil || int64(len(content)) != size {
		return &bucketError{status: http.StatusBadRequest, text: "the size is wrong"}
	}
	b.objects[name] = fakeObject{b: content, modified: b.now()}
	return nil
}

// now is its time, to the second, as a real one gives.
func (b *fakeBucket) now() time.Time { return time.Now().Add(b.ahead).Truncate(time.Second) }

func (b *fakeBucket) get(ctx context.Context, name string, at, n int64) (io.ReadCloser, error) {
	defer b.mu.Unlock()
	if err := b.call(ctx, "get", name); err != nil {
		return nil, err
	}
	o, ok := b.objects[name]
	if !ok {
		return nil, errNoObject
	}
	rest := o.b[min(at, int64(len(o.b))):]
	if n >= 0 {
		rest = rest[:min(n, int64(len(rest)))]
	}
	if name == b.breaks {
		return io.NopCloser(io.MultiReader(bytes.NewReader(rest[:b.breaksAt]), iotest.ErrReader(errGone))), nil
	}
	return io.NopCloser(bytes.NewReader(rest)), nil
}

func (b *fakeBucket) size(ctx context.Context, name string) (int64, error) {
	defer b.mu.Unlock()
	if err := b.call(ctx, "size", name); err != nil {
		return 0, err
	}
	o, ok := b.objects[name]
	if !ok {
		return 0, errNoObject
	}
	return int64(len(o.b)), nil
}

func (b *fakeBucket) delete(ctx context.Context, name string) error {
	defer b.mu.Unlock()
	if err := b.call(ctx, "delete", name); err != nil {
		return err
	}
	if _, ok := b.objects[name]; ok && b.locks {
		return errRefusedObject
	}
	delete(b.objects, name)
	return nil
}

func (b *fakeBucket) list(ctx context.Context, dir string) ([]stored, error) {
	defer b.mu.Unlock()
	if err := b.call(ctx, "list", dir); err != nil {
		return nil, err
	}
	prefix := path.Clean(dir) + "/"
	if prefix == "./" {
		prefix = ""
	}
	var files []stored
	for _, name := range slices.Sorted(maps.Keys(b.objects)) {
		rest, ok := strings.CutPrefix(name, prefix)
		if !ok {
			continue
		}
		if folder, _, ok := strings.Cut(rest, "/"); ok {
			if len(files) == 0 || files[len(files)-1].name != folder {
				files = append(files, stored{name: folder, folder: true})
			}
			continue
		}
		o := b.objects[name]
		files = append(files, stored{name: rest, size: int64(len(o.b)), modified: o.modified})
	}
	return files, nil
}

// names returns the names of the objects that start with prefix.
func (b *fakeBucket) names(prefix string) []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return slices.DeleteFunc(slices.Sorted(maps.Keys(b.objects)), func(name string) bool { return !strings.HasPrefix(name, prefix) })
}

// took returns the calls made since the last time that start with prefix.
func (b *fakeBucket) took(prefix string) []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	calls := b.calls
	b.calls = nil
	return slices.DeleteFunc(calls, func(call string) bool { return !strings.HasPrefix(call, prefix) })
}

func (b *fakeBucket) setFail(fail func(call string) error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.fail = fail
}

// pass has d go by for the bucket alone.
func (b *fakeBucket) pass(d time.Duration) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.ahead += d
}

// saveTo writes the objects as files in the folder dir.
func (b *fakeBucket) saveTo(t *testing.T, dir string) {
	t.Helper()
	b.mu.Lock()
	defer b.mu.Unlock()
	for name, o := range b.objects {
		file := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, o.b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

// loadFrom makes an object of each file in the folder dir.
func (b *fakeBucket) loadFrom(t *testing.T, dir string) {
	t.Helper()
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := filepath.WalkDir(dir, func(file string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		name, err := filepath.Rel(dir, file)
		if err != nil {
			return err
		}
		content, err := os.ReadFile(file)
		b.objects[filepath.ToSlash(name)] = fakeObject{b: content, modified: b.now()}
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

// ServeHTTP answers as S3 would for the prefix dev of the bucket backups.
func (b *fakeBucket) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimPrefix(r.URL.Path, testBucketDir)
	switch {
	case r.Method == http.MethodPut:
		body, err := unsigned(r)
		if err == nil {
			err = b.put(r.Context(), name, bytes.NewReader(body), int64(len(body)))
		}
		answerS3(w, err)
	case r.Method == http.MethodDelete:
		if err := b.delete(r.Context(), name); err != nil {
			answerS3(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	case r.URL.Query().Has("list-type"):
		prefix := r.URL.Query().Get("prefix")
		files, err := b.list(r.Context(), path.Clean(strings.TrimPrefix(prefix, "dev/")))
		if err != nil {
			answerS3(w, err)
			return
		}
		_, _ = io.WriteString(w, "<ListBucketResult>")
		for _, f := range files {
			if f.folder {
				_, _ = fmt.Fprintf(w, "<CommonPrefixes><Prefix>%s%s/</Prefix></CommonPrefixes>", prefix, f.name)
				continue
			}
			_, _ = fmt.Fprintf(w, "<Contents><Key>%s%s</Key><Size>%d</Size><LastModified>%s</LastModified></Contents>",
				prefix, f.name, f.size, f.modified.UTC().Format(time.RFC3339))
		}
		_, _ = io.WriteString(w, "</ListBucketResult>")
	default:
		size, err := b.size(r.Context(), name)
		if err != nil {
			answerS3(w, err)
			return
		}
		body, err := b.get(r.Context(), name, 0, size)
		if err != nil {
			answerS3(w, err)
			return
		}
		content, _ := io.ReadAll(body)
		http.ServeContent(w, r, "", time.Unix(1, 0), bytes.NewReader(content))
	}
}

func answerS3(w http.ResponseWriter, err error) {
	if e, ok := errors.AsType[*bucketError](err); ok {
		s3Error(w, e.status, e.code, "no")
	} else if err != nil {
		s3Error(w, http.StatusBadRequest, "IncompleteBody", "no")
	}
}

// s3Network takes connections to handler without the machine's network, so a
// test in a synctest bubble can use the real timings.
type s3Network struct {
	handler http.Handler
	// fault answers the nth request itself, counted from 1, if it returns true.
	fault func(w http.ResponseWriter, r *http.Request, n int) bool
	// dialFault, if set, is what connecting fails with, or nil if it doesn't.
	dialFault func() error
	// secure is whether it's reached over TLS, which the handler's side never
	// sets up.
	secure bool

	conns   chan net.Conn
	stopped chan struct{}

	mu sync.Mutex
	// requests counts those that arrived, and the connections that failed.
	requests int
}

// open returns the store in a bucket reached through n. It stops when the test
// ends, which has to be one in a synctest bubble.
func (n *s3Network) open(t *testing.T, conns int, log *slog.Logger) (*bucket, Bucket) {
	t.Helper()
	b := Bucket{
		Name: "backups", Prefix: "dev", Endpoint: &url.URL{Scheme: "http", Host: "s3.example.com"}, Region: "us-east-1",
		AccessKeyID: testKeyID, SecretAccessKey: testSecret, SessionToken: testAWSToken, TempDir: t.TempDir(),
	}
	if n.secure {
		b.Endpoint.Scheme = "https"
	}
	s, err := newBucket(b, conns, log)
	if err != nil {
		t.Fatal(err)
	}
	n.conns, n.stopped = make(chan net.Conn), make(chan struct{})
	server := &http.Server{Handler: n, ErrorLog: slog.NewLogLogger(slog.DiscardHandler, slog.LevelError)} //nolint:gosec // nothing reaches it but the test.
	go func() { _ = server.Serve(n) }()
	t.Cleanup(func() {
		close(n.stopped)
		_ = server.Close()
	})
	s.dial = func(ctx context.Context, _, _ string) (net.Conn, error) {
		if n.dialFault != nil {
			if err := n.dialFault(); err != nil {
				n.count()
				return nil, err
			}
		}
		ours, theirs := net.Pipe()
		select {
		case n.conns <- theirs:
			return ours, nil
		case <-n.stopped:
			return nil, net.ErrClosed
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return s, b
}

func (n *s3Network) count() int {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.requests++
	return n.requests
}

// made returns how many requests were made.
func (n *s3Network) made() int {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.requests
}

func (n *s3Network) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if count := n.count(); n.fault != nil && n.fault(w, r, count) {
		return
	}
	n.handler.ServeHTTP(w, r)
}

// Accept, Close and Addr make n a net.Listener.
func (n *s3Network) Accept() (net.Conn, error) {
	select {
	case conn := <-n.conns:
		return conn, nil
	case <-n.stopped:
		return nil, net.ErrClosed
	}
}

func (*s3Network) Close() error   { return nil }
func (*s3Network) Addr() net.Addr { return &net.TCPAddr{} }

// hang waits until the client gives a request up, which the server notices
// once it has read the body.
func hang(r *http.Request) {
	_, _ = io.Copy(io.Discard, r.Body)
	<-r.Context().Done()
}
