//go:build integration

package integration

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"net/url"
	"testing"
	"time"

	"github.com/andrewheberle/flarefs/client/internal/data"
	"github.com/andrewheberle/flarefs/client/internal/device"
	"github.com/andrewheberle/flarefs/client/internal/oauth"
	"github.com/andrewheberle/flarefs/client/internal/session"
)

// fixedToken is a TokenSource of one token, which it can't renew.
type fixedToken string

func (f fixedToken) Token(context.Context) (string, error) { return string(f), nil }

func (f fixedToken) Refresh(context.Context, string) (string, error) {
	return "", errors.New("a fixed token can't be renewed")
}

// TestChunkRequestsTakeTheSessionsChunkPass checks, against the Worker, that
// a Session's Chunk pass gets its chunk requests in (ADR 0046): with a
// bearer token the Worker would refuse, only the pass can.
func TestChunkRequestsTakeTheSessionsChunkPass(t *testing.T) {
	ctx := t.Context()
	cache := t.TempDir()
	cred, err := oauth.Decode(signedIn(t, cache))
	if err != nil {
		t.Fatal(err)
	}
	id, err := device.ID(ctx, cache)
	if err != nil {
		t.Fatal(err)
	}
	server, err := url.Parse("http://" + env.server)
	if err != nil {
		t.Fatal(err)
	}
	tokens := fixedToken(cred.AccessToken)
	s, err := session.Open(ctx, session.Config{
		Dialer:           session.WebSocketDialer{Server: server, Volume: volume, Tokens: tokens},
		Machine:          "chunk-pass",
		DeviceID:         id,
		ReconnectTimeout: 10 * time.Second,
		Tokens:           tokens,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	if s.ChunkPass() == "" {
		t.Fatal("the Hello gave no Chunk pass")
	}

	chunk := randomBytes(4096)
	hash := sha256.Sum256(chunk)
	refused := fixedToken("not-a-token")
	passed := data.HTTPFetcher{Server: server, Volume: volume, Tokens: refused, Passes: s}
	if err := passed.Upload(ctx, hash, chunk); err != nil {
		t.Fatalf("uploading with the pass: %v", err)
	}
	got, err := passed.Fetch(ctx, hash)
	if err != nil {
		t.Fatalf("downloading with the pass: %v", err)
	}
	if !bytes.Equal(got, chunk) {
		t.Error("downloaded other bytes than were uploaded")
	}
	if _, err := (data.HTTPFetcher{Server: server, Volume: volume, Tokens: refused}).Fetch(ctx, hash); err == nil {
		t.Error("downloaded without the pass, with a token the Worker should refuse")
	}
}
