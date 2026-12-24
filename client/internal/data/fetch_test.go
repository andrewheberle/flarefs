package data

import (
	"bytes"
	"io"
	"net/http"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
)

// TestUploadOnAClosedConnection checks that an upload whose reused
// connection the server has closed goes out again at once on another, as a
// download does, and isn't counted as a retry (#639).
func TestUploadOnAClosedConnection(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		chunk := bytes.Repeat([]byte("chunk"), 40_000)
		var served sync.Map
		var closed atomic.Int32
		// Only HTTP/1.1: over HTTP/2 the server says that it's closing.
		f, l := stallServer(t, false, func(w http.ResponseWriter, r *http.Request) {
			// Each connection takes one upload, and is closed without a word
			// at the next, as one the client doesn't know is closed.
			if _, again := served.LoadOrStore(r.Context().Value(connKey{}), true); again {
				closed.Add(1)
				panic(http.ErrAbortHandler)
			}
			serveChunk(w, r, chunk)
		})
		var retries atomic.Int32
		f.OnRetry = func(bool) { retries.Add(1) }
		for i := range 2 {
			if err := transfer(t.Context(), f, true, chunk); err != nil {
				t.Fatalf("upload %d: %v", i+1, err)
			}
			// The connection is idle before the next upload looks for one.
			synctest.Wait()
		}
		if n := closed.Load(); n != 1 {
			t.Fatalf("%d uploads met a closed connection, want 1", n)
		}
		if n := l.dials.Load(); n != 2 {
			t.Errorf("%d connections, want 2", n)
		}
		if n := retries.Load(); n != 0 {
			t.Errorf("OnRetry was told of %d retries, want none", n)
		}
	})
}

// TestUploadSendsNoIdempotencyKey checks that what marks an upload as safe
// to send again stays in the client, and that the chunk arrives whole.
func TestUploadSendsNoIdempotencyKey(t *testing.T) {
	eachProtocol(t, func(t *testing.T, http2 bool) {
		chunk := []byte("chunk content")
		headers := make(chan http.Header, 1)
		f, _ := stallServer(t, http2, func(w http.ResponseWriter, r *http.Request) {
			if b, err := io.ReadAll(r.Body); err != nil || !bytes.Equal(b, chunk) {
				t.Errorf("the server got %q, %v", b, err)
			}
			headers <- r.Header
			w.WriteHeader(http.StatusCreated)
		})
		if err := transfer(t.Context(), f, true, chunk); err != nil {
			t.Fatal(err)
		}
		h := <-headers
		for _, name := range []string{"Idempotency-Key", "X-Idempotency-Key"} {
			if v, ok := h[name]; ok {
				t.Errorf("the server got %s: %q", name, v)
			}
		}
	})
}
