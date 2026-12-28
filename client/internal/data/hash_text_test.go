package data

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/andrewheberle/flarefs/client/internal/tracing"
)

// TestFailuresNameNoChunk checks that a chunk that can't be transferred,
// checked or cached leaves its hash out of the error, the log at debug
// level and the spans, as it would confirm a known file.
func TestFailuresNameNoChunk(t *testing.T) {
	b, e := numbered(1, 100)
	answer := func(code int, body []byte) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.Copy(io.Discard, r.Body)
			w.WriteHeader(code)
			_, _ = w.Write(body)
		}
	}
	// echo answers with a status line whose text quotes the chunk's hash, as
	// a proxy that names what it blocked could.
	echo := func(code string) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.Copy(io.Discard, r.Body)
			c, _, err := w.(http.Hijacker).Hijack()
			if err != nil {
				t.Error(err)
				return
			}
			_, _ = io.WriteString(c, "HTTP/1.1 "+code+" Blocked "+hex.EncodeToString(e.Hash[:])+"\r\nContent-Length: 0\r\nConnection: close\r\n\r\n")
			_ = c.Close()
		}
	}
	drop := func(http.ResponseWriter, *http.Request) { panic(http.ErrAbortHandler) }
	read := func(ctx context.Context, _ HTTPFetcher, s *Store) error {
		_, err := s.ReadAt(ctx, e, make([]byte, len(b)), 0)
		return err
	}
	upload := func(ctx context.Context, f HTTPFetcher, _ *Store) error { return f.Upload(ctx, e.Hash, b) }
	tests := []struct {
		name   string
		server http.HandlerFunc
		do     func(context.Context, HTTPFetcher, *Store) error
		// want is part of the error, or of the log if logged.
		want   string
		logged bool
	}{
		{"a download of a chunk the server lacks", answer(http.StatusNotFound, nil), read, ErrNoChunk.Error(), false},
		{"a refused download", answer(http.StatusForbidden, nil), read, "403 Forbidden", false},
		{"a download that keeps being dropped", drop, read, "EOF", false},
		{"a download of other bytes", answer(http.StatusOK, make([]byte, len(b))), read, ErrChunkMismatch.Error(), false},
		{"a download of too few bytes", answer(http.StatusOK, b[:10]), read, ErrChunkMismatch.Error(), false},
		{"a refused upload", answer(http.StatusForbidden, nil), upload, "403 Forbidden", false},
		{"an upload that keeps being dropped", drop, upload, "EOF", false},
		{"a refused download whose status names it", echo("403"), read, "403 Forbidden", false},
		{"a refused upload whose status names it", echo("403"), upload, "403 Forbidden", false},
		{"an upload that keeps failing with a status that names it", echo("503"), upload, "503 Service Unavailable", false},
		{"a redirect whose status names it", echo("302"), read, "302 Found", false},
		{"a status without a name of its own", echo("520"), read, "status 520", false},
		{"a wait that's given up", func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() }, func(ctx context.Context, f HTTPFetcher, s *Store) error {
			ctx, cancel := context.WithTimeout(ctx, 20*time.Millisecond)
			defer cancel()
			return read(ctx, f, s)
		}, context.DeadlineExceeded.Error(), false},
		{"a wait for other transfers that the unmount ends", drop, func(ctx context.Context, f HTTPFetcher, s *Store) error {
			for range MaxTransfers {
				s.slots <- struct{}{}
			}
			time.AfterFunc(20*time.Millisecond, s.end)
			return read(ctx, f, s)
		}, "waiting to fetch a chunk", false},
		{"a cached chunk that can't be read", drop, func(ctx context.Context, f HTTPFetcher, s *Store) error {
			if err := s.Put(e.Hash, b); err != nil {
				return err
			}
			readFile = func(string) ([]byte, error) { return nil, syscall.EIO }
			return read(ctx, f, s)
		}, syscall.EIO.Error(), false},
		{"a chunk that can't be cached", answer(http.StatusOK, b), func(ctx context.Context, f HTTPFetcher, s *Store) error {
			writeFile = func(string, []byte, os.FileMode) error { return errDiskFull }
			return read(ctx, f, s)
		}, uncachedMessage, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Cleanup(func() { readFile, writeFile = readSealed, os.WriteFile })
			srv := httptest.NewServer(tt.server)
			t.Cleanup(srv.Close)
			u, err := url.Parse(srv.URL)
			if err != nil {
				t.Fatal(err)
			}
			var log, spans bytes.Buffer
			logger := slog.New(slog.NewTextHandler(&log, &slog.HandlerOptions{Level: slog.LevelDebug}))
			f := HTTPFetcher{Server: u, Volume: "vol", Tokens: staticTokens("secret"), Logger: logger, RetryFor: 30 * time.Millisecond, backoff: 10 * time.Millisecond}
			s, err := OpenStore(t.Context(), t.TempDir(), 1<<20, f, logger)
			if err != nil {
				t.Fatal(err)
			}
			if err := s.SetKey(testKey); err != nil {
				t.Fatal(err)
			}
			shutdown, err := tracing.Setup(t.Context(), tracing.Options{File: "-", Stdout: &spans})
			if err != nil {
				t.Fatal(err)
			}

			err = tt.do(t.Context(), f, s)
			srv.CloseClientConnections()
			s.Close()
			if serr := shutdown(t.Context()); serr != nil {
				t.Fatal(serr)
			}

			text := ""
			if err != nil {
				text = err.Error()
			}
			said := text
			if tt.logged {
				said = log.String()
			} else if err == nil {
				t.Error("it worked")
			}
			if !strings.Contains(said, tt.want) {
				t.Errorf("got %q, want it to say %q", said, tt.want)
			}
			for where, out := range map[string]string{"error": text, "log": log.String(), "spans": spans.String()} {
				if strings.Contains(out, hex.EncodeToString(e.Hash[:])) {
					t.Errorf("the %s holds the chunk's hash:\n%s", where, out)
				}
			}
		})
	}
}

// TestFetcherErrorsKeepTheirCause checks that leaving the URL out of a
// transfer's error leaves what went wrong in it.
func TestFetcherErrorsKeepTheirCause(t *testing.T) {
	refused := errors.New("connection refused")
	f := HTTPFetcher{Server: &url.URL{Scheme: "https", Host: "flarefs.test"}, Volume: "vol", Tokens: staticTokens("secret"), Transport: NewTransport(&http.Transport{
		Proxy: func(*http.Request) (*url.URL, error) { return nil, refused },
	})}
	_, err := f.Fetch(t.Context(), sha256.Sum256([]byte("chunk")))
	if !errors.Is(err, ErrTransferFailed) || !strings.Contains(err.Error(), refused.Error()) {
		t.Errorf("err = %v, want ErrTransferFailed, saying %q", err, refused)
	}
	if err != nil && strings.Contains(err.Error(), "/chunks/") {
		t.Errorf("err = %v, which holds the chunk's URL", err)
	}
}
