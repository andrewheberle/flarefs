package data

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

// pipeListener accepts the server ends of in-memory connections, so the
// tests below run on synctest's clock with the real timeouts. A pipe has no
// buffer: what's written has been read at the other end.
type pipeListener struct {
	conns  chan net.Conn
	closed chan struct{}
	// dials counts the connections made.
	dials atomic.Int32
	// wrap and wrapClient, if set, wrap the server's and the client's end
	// of each connection.
	wrap, wrapClient func(net.Conn) net.Conn
}

func (l *pipeListener) dial(ctx context.Context, _, _ string) (net.Conn, error) {
	client, server := net.Pipe()
	if l.wrap != nil {
		server = l.wrap(server)
	}
	select {
	case l.conns <- server:
		l.dials.Add(1)
		if l.wrapClient != nil {
			return l.wrapClient(client), nil
		}
		return client, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (l *pipeListener) Accept() (net.Conn, error) {
	select {
	case c := <-l.conns:
		return c, nil
	case <-l.closed:
		return nil, net.ErrClosed
	}
}

func (l *pipeListener) Close() error   { close(l.closed); return nil }
func (l *pipeListener) Addr() net.Addr { return &net.TCPAddr{} }

// connKey is the context key of a request's connection, for the server.
type connKey struct{}

// stallServer serves h on in-memory connections, over HTTP/2 or HTTP/1.1,
// and returns an HTTPFetcher for it with the timeouts a mount has by
// default.
func stallServer(t *testing.T, http2 bool, h http.HandlerFunc) (HTTPFetcher, *pipeListener) {
	t.Helper()
	l := &pipeListener{conns: make(chan net.Conn), closed: make(chan struct{})}
	var protocols http.Protocols
	protocols.SetHTTP1(!http2)
	protocols.SetUnencryptedHTTP2(http2)
	// Over HTTP/1.1 the server doesn't notice a client that has gone until
	// it has read the request's body, so the end of the test releases it.
	base, release := context.WithCancel(context.Background())
	srv := &http.Server{
		Handler: h, Protocols: &protocols,
		BaseContext: func(net.Listener) context.Context { return base },
		ConnContext: func(ctx context.Context, c net.Conn) context.Context { return context.WithValue(ctx, connKey{}, c) },
	}
	go func() { _ = srv.Serve(l) }()
	transport := NewTransport(&http.Transport{DialContext: l.dial, Protocols: &protocols})
	t.Cleanup(func() {
		transport.connections().CloseIdleConnections()
		_ = srv.Close()
		release()
		// The server lingers for up to half a second as it closes a
		// connection whose request it didn't read.
		time.Sleep(time.Second)
	})
	return HTTPFetcher{
		Server: &url.URL{Scheme: "http", Host: "flarefs.test"}, Volume: "vol", Tokens: staticTokens("secret"),
		Transport: transport, RetryFor: defaultStallAfter,
	}, l
}

// eachProtocol runs f in a synctest bubble, over HTTP/1.1 and HTTP/2.
func eachProtocol(t *testing.T, f func(t *testing.T, http2 bool)) {
	for _, http2 := range []bool{false, true} {
		name := "HTTP1"
		if http2 {
			name = "HTTP2"
		}
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) { f(t, http2) })
		})
	}
}

// serveChunk answers a request as the Worker does.
func serveChunk(w http.ResponseWriter, r *http.Request, chunk []byte) {
	if r.Method == http.MethodPut {
		_, _ = io.Copy(io.Discard, r.Body)
		w.WriteHeader(http.StatusCreated)
		return
	}
	_, _ = w.Write(chunk)
}

// transfer uploads chunk, or downloads it and checks it.
func transfer(ctx context.Context, f HTTPFetcher, upload bool, chunk []byte) error {
	hash := sha256.Sum256(chunk)
	if upload {
		return f.Upload(ctx, hash, chunk)
	}
	got, err := f.Fetch(ctx, hash)
	if err == nil && !bytes.Equal(got, chunk) {
		return fmt.Errorf("downloaded %d bytes that aren't the chunk", len(got))
	}
	return err
}

// TestStalledTransfers checks what a transfer does when its tries stall or
// break off: a first stall is tried again on a new connection, and a second
// ends the transfer.
func TestStalledTransfers(t *testing.T) {
	chunk := bytes.Repeat([]byte("chunk"), 40_000)
	// Each holds or breaks a request in its own way.
	unanswered := func(_ http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		<-r.Context().Done()
	}
	unread := func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() }
	partWay := func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", fmt.Sprint(len(chunk)))
		_, _ = w.Write(chunk[:len(chunk)/2])
		_ = http.NewResponseController(w).Flush()
		<-r.Context().Done()
	}
	cutOff := func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Length", fmt.Sprint(len(chunk)))
		_, _ = w.Write(chunk[:len(chunk)/2])
		_ = http.NewResponseController(w).Flush()
		panic(http.ErrAbortHandler)
	}
	tests := []struct {
		name   string
		upload bool
		// bad answers the first fails requests; -1 means every one.
		bad   http.HandlerFunc
		fails int32
		// wantTries is how many requests the server sees, and stalls how
		// many of them stall.
		wantTries, stalls int32
		wantErr           bool
	}{
		{"an upload never answered", true, unanswered, 1, 2, 1, false},
		{"an upload never read", true, unread, 1, 2, 1, false},
		{"a download never answered", false, unanswered, 1, 2, 1, false},
		{"a download that stalls partway", false, partWay, 1, 2, 1, false},
		{"a download cut off partway", false, cutOff, 1, 2, 0, false},
		{"an upload that always stalls", true, unanswered, -1, 2, 2, true},
		{"a download that always stalls", false, partWay, -1, 2, 2, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			eachProtocol(t, func(t *testing.T, http2 bool) {
				var tries atomic.Int32
				conns := make(chan any, 10)
				f, _ := stallServer(t, http2, func(w http.ResponseWriter, r *http.Request) {
					conns <- r.Context().Value(connKey{})
					if n := tries.Add(1); tt.fails < 0 || n <= tt.fails {
						tt.bad(w, r)
						return
					}
					serveChunk(w, r, chunk)
				})
				var retries, wrong atomic.Int32
				f.OnRetry = func(upload bool) {
					retries.Add(1)
					if upload != tt.upload {
						wrong.Add(1)
					}
				}
				var log bytes.Buffer
				f.Logger = slog.New(slog.NewTextHandler(&log, nil))

				start := time.Now()
				err := transfer(t.Context(), f, tt.upload, chunk)
				took := time.Since(start)

				if tt.wantErr != errors.Is(err, ErrTransferFailed) || (err != nil && !tt.wantErr) {
					t.Errorf("err = %v, want ErrTransferFailed: %t", err, tt.wantErr)
				}
				hash := fmt.Sprintf("%x", sha256.Sum256(chunk))
				if err != nil && strings.Contains(err.Error(), hash) {
					t.Errorf("err = %v names the chunk's hash", err)
				}
				if n := tries.Load(); n != tt.wantTries {
					t.Errorf("%d tries, want %d", n, tt.wantTries)
				}
				if n := retries.Load(); n != tt.wantTries-1 || wrong.Load() != 0 {
					t.Errorf("OnRetry was told of %d retries, %d with the wrong direction, want %d", n, wrong.Load(), tt.wantTries-1)
				}
				if least := time.Duration(tt.stalls) * defaultStallAfter; took < least || took > least+time.Second {
					t.Errorf("took %s, want about %s", took, least)
				}
				if first, second := <-conns, <-conns; tt.stalls > 0 && first == second {
					t.Error("the retry used the stalled try's connection")
				}
				direction := "download"
				if tt.upload {
					direction = "upload"
				}
				if n := strings.Count(log.String(), "level=WARN msg=\"a chunk transfer stalled\" direction="+direction+" waited=30s\n"); n != int(tt.stalls) || strings.Count(log.String(), "\n") != n {
					t.Errorf("want %d warnings and nothing else, got:\n%s", tt.stalls, log.String())
				}
			})
		})
	}
}

// slowLink is a connection that takes pause to carry each perPause bytes,
// each way.
type slowLink struct {
	net.Conn
	perPause    int
	pause       time.Duration
	read, wrote int
}

func (c *slowLink) Read(b []byte) (int, error) {
	n, err := c.Conn.Read(b[:min(len(b), c.perPause-c.read)])
	if c.read += n; c.read == c.perPause {
		c.read = 0
		time.Sleep(c.pause)
	}
	return n, err
}

func (c *slowLink) Write(b []byte) (int, error) {
	sent := 0
	for sent < len(b) {
		n, err := c.Conn.Write(b[sent:min(len(b), sent+c.perPause-c.wrote)])
		sent += n
		if err != nil {
			return sent, err
		}
		if c.wrote += n; c.wrote == c.perPause {
			c.wrote = 0
			time.Sleep(c.pause)
		}
	}
	return sent, nil
}

// TestSlowTransfersArentStalled checks that a transfer that takes longer
// than the stall timeout, but never goes that long without moving, isn't
// cancelled. It runs in real time: net/http holds a mutex as it writes to
// an HTTP/2 connection, and synctest's clock stops while another goroutine
// waits for one, so a write to a slow link would never end.
func TestSlowTransfersArentStalled(t *testing.T) {
	chunk := bytes.Repeat([]byte("chunk"), 100_000)
	const stallAfter = time.Second
	for _, upload := range []bool{true, false} {
		for _, http2 := range []bool{false, true} {
			t.Run(fmt.Sprintf("upload=%t/http2=%t", upload, http2), func(t *testing.T) {
				t.Parallel()
				var tries atomic.Int32
				f, l := stallServer(t, http2, func(w http.ResponseWriter, r *http.Request) {
					tries.Add(1)
					serveChunk(w, r, chunk)
				})
				l.wrap = func(c net.Conn) net.Conn {
					return &slowLink{Conn: c, perPause: len(chunk) / 30, pause: stallAfter / 10}
				}
				f.StallAfter, f.RetryFor = stallAfter, stallAfter
				// A new HTTP/2 connection sends small frames until it has the
				// server's settings, so use it once first.
				if err := transfer(t.Context(), f, true, []byte("first")); err != nil {
					t.Fatal(err)
				}
				tries.Store(0)
				start := time.Now()
				if err := transfer(t.Context(), f, upload, chunk); err != nil {
					t.Error(err)
				}
				if took := time.Since(start); took < 2*stallAfter {
					t.Errorf("took %s, too short to test this", took)
				}
				if n := tries.Load(); n != 1 {
					t.Errorf("%d tries, want 1", n)
				}
			})
		}
	}
}

// TestStallLeavesOtherTransfersAlone checks that a transfer moving on the
// connection another stalls on carries on, as they share one over HTTP/2.
func TestStallLeavesOtherTransfersAlone(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		stalls, slow := []byte("stalls"), []byte("slow")
		stallsPath := fmt.Sprintf("/v1/volumes/vol/chunks/%x", sha256.Sum256(stalls))
		var stalled, slowTries atomic.Int32
		f, l := stallServer(t, true, func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == stallsPath {
				if stalled.Add(1) == 1 {
					<-r.Context().Done()
					return
				}
				_, _ = w.Write(stalls)
				return
			}
			slowTries.Add(1)
			for _, b := range slow {
				_, _ = w.Write([]byte{b})
				_ = http.NewResponseController(w).Flush()
				time.Sleep(defaultStallAfter / 2)
			}
		})
		done := make(chan error, 1)
		go func() { done <- transfer(t.Context(), f, false, slow) }()
		// Once its connection is there to share.
		synctest.Wait()
		if err := transfer(t.Context(), f, false, stalls); err != nil {
			t.Error(err)
		}
		if err := <-done; err != nil {
			t.Error(err)
		}
		if n := slowTries.Load(); n != 1 {
			t.Errorf("the transfer that kept moving took %d tries, want 1", n)
		}
		if n := l.dials.Load(); n != 2 {
			t.Errorf("%d connections, want one shared and one for the retry", n)
		}
	})
}

// TestCancelEndsAStalledTransfer checks that the caller's context ends a
// transfer at once, with the context's error.
func TestCancelEndsAStalledTransfer(t *testing.T) {
	eachProtocol(t, func(t *testing.T, http2 bool) {
		f, _ := stallServer(t, http2, func(_ http.ResponseWriter, r *http.Request) {
			_, _ = io.Copy(io.Discard, r.Body)
			<-r.Context().Done()
		})
		for _, upload := range []bool{true, false} {
			ctx, cancel := context.WithTimeout(t.Context(), time.Second)
			start := time.Now()
			err := transfer(ctx, f, upload, []byte("chunk"))
			cancel()
			if !errors.Is(err, context.DeadlineExceeded) || errors.Is(err, ErrTransferFailed) {
				t.Errorf("err = %v, want the context's", err)
			}
			if took := time.Since(start); took != time.Second {
				t.Errorf("took %s, want 1s", took)
			}
		}
	})
}

// deadUplink is a client's end of a connection that takes no more writes
// once dead is closed, as when the network drops everything sent. They
// return only once the connection is given up, at gone.
type deadUplink struct {
	net.Conn
	dead, gone chan struct{}
}

func (c *deadUplink) Write(b []byte) (int, error) {
	select {
	case <-c.dead:
		<-c.gone
		return 0, net.ErrClosed
	default:
		return c.Conn.Write(b)
	}
}

// TestStallWithABlockedWrite checks that a transfer settles when its HTTP/2
// connection no longer takes writes. Reading and closing a response's body
// both write to the connection, holding or waiting for a mutex, and
// cancelling the request ends neither. It runs in real time for the reason
// TestSlowTransfersArentStalled does.
func TestStallWithABlockedWrite(t *testing.T) {
	chunk := bytes.Repeat([]byte("chunk"), 40_000)
	const stallAfter = 300 * time.Millisecond
	tests := []struct {
		name string
		// dead is how many connections die; the rest work.
		dead    int32
		cancel  bool
		wantErr error
	}{
		{"the retry works", 1, false, nil},
		{"the retry stalls too", 2, false, ErrTransferFailed},
		{"cancelled by the caller", 1, true, context.Canceled},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			gone := make(chan struct{})
			var mu sync.Mutex
			var links []chan struct{}
			var tries atomic.Int32
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			f, l := stallServer(t, true, func(w http.ResponseWriter, r *http.Request) {
				n := tries.Add(1)
				if n > tt.dead {
					serveChunk(w, r, chunk)
					return
				}
				w.Header().Set("Content-Length", fmt.Sprint(len(chunk)))
				_ = http.NewResponseController(w).Flush()
				mu.Lock()
				close(links[n-1])
				mu.Unlock()
				_, _ = w.Write(chunk[:len(chunk)/2])
				_ = http.NewResponseController(w).Flush()
				if tt.cancel {
					time.AfterFunc(stallAfter/3, cancel)
				}
				<-r.Context().Done()
			})
			// Before stallServer's cleanup, which closes the connections.
			t.Cleanup(func() { close(gone) })
			l.wrapClient = func(c net.Conn) net.Conn {
				mu.Lock()
				defer mu.Unlock()
				links = append(links, make(chan struct{}))
				return &deadUplink{Conn: c, dead: links[len(links)-1], gone: gone}
			}
			f.StallAfter, f.RetryFor = stallAfter, stallAfter
			if tt.cancel {
				f.StallAfter = time.Minute
			}
			done := make(chan error, 1)
			go func() { done <- transfer(ctx, f, false, chunk) }()
			select {
			case err := <-done:
				if !errors.Is(err, tt.wantErr) {
					t.Errorf("err = %v, want %v", err, tt.wantErr)
				}
			case <-time.After(10 * time.Second):
				t.Error("the transfer is still waiting for the connection")
			}
		})
	}
}

// TestCorruptChunkWhoseAnswerStalls checks that the server's mark of a
// corrupt chunk, or its answer that it has none, stands though the rest of
// the answer never arrives.
func TestCorruptChunkWhoseAnswerStalls(t *testing.T) {
	tests := []struct {
		name string
		code int
		mark string
		want error
	}{
		{"corrupt", http.StatusInternalServerError, "corrupt", ErrCorruptChunk},
		{"missing", http.StatusNotFound, "", ErrNoChunk},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			eachProtocol(t, func(t *testing.T, http2 bool) {
				var tries atomic.Int32
				f, _ := stallServer(t, http2, func(w http.ResponseWriter, r *http.Request) {
					tries.Add(1)
					if tt.mark != "" {
						w.Header().Set(chunkStatusHeader, tt.mark)
					}
					w.WriteHeader(tt.code)
					_ = http.NewResponseController(w).Flush()
					<-r.Context().Done()
				})
				start := time.Now()
				if err := transfer(t.Context(), f, false, []byte("chunk")); !errors.Is(err, tt.want) {
					t.Errorf("err = %v, want %v", err, tt.want)
				}
				if took := time.Since(start); took != 0 || tries.Load() != 1 {
					t.Errorf("took %s and %d tries, want one that doesn't wait", took, tries.Load())
				}
			})
		})
	}
}
