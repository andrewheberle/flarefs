package data

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
)

// ErrNoChunk is returned for a chunk the server doesn't have.
var ErrNoChunk = errors.New("the server has no such chunk")

// Fetcher downloads chunks.
type Fetcher interface {
	Fetch(ctx context.Context, hash [32]byte) ([]byte, error)
}

// HTTPFetcher downloads chunks from the Worker's chunk endpoint,
// `/v1/volumes/<volume>/chunks/<sha256>`, with the bearer token.
type HTTPFetcher struct {
	// Server is the Worker's root URL.
	Server *url.URL
	Volume string
	Token  string
	// Client makes the requests; nil means http.DefaultClient.
	Client *http.Client
}

// Fetch implements Fetcher. It doesn't check the hash: Store does.
func (f HTTPFetcher) Fetch(ctx context.Context, hash [32]byte) ([]byte, error) {
	u := *f.Server
	u.Path = "/v1/volumes/" + url.PathEscape(f.Volume) + "/chunks/" + hex.EncodeToString(hash[:])
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, fmt.Errorf("building the request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+f.Token)
	client := f.Client
	if client == nil {
		client = http.DefaultClient
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("fetching a chunk: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusNotFound:
		return nil, fmt.Errorf("%x: %w", hash, ErrNoChunk)
	default:
		return nil, fmt.Errorf("fetching chunk %x: %s", hash, resp.Status)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, MaxChunkLength+1))
	if err != nil {
		return nil, fmt.Errorf("reading chunk %x: %w", hash, err)
	}
	return b, nil
}
