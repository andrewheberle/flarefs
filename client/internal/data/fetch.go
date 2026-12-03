package data

import (
	"bytes"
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

// Uploader uploads chunks.
type Uploader interface {
	Upload(ctx context.Context, hash [32]byte, chunk []byte) error
}

// HTTPFetcher downloads and uploads chunks at the Worker's chunk endpoint,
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
	resp, err := f.do(ctx, http.MethodGet, hash, nil)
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

// Upload implements Uploader. The server checks the chunk against its hash.
func (f HTTPFetcher) Upload(ctx context.Context, hash [32]byte, chunk []byte) error {
	resp, err := f.do(ctx, http.MethodPut, hash, chunk)
	if err != nil {
		return fmt.Errorf("uploading a chunk: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusCreated {
		return fmt.Errorf("uploading chunk %x: %s", hash, resp.Status)
	}
	return nil
}

// do sends a request for the chunk, with body as its content if it isn't
// nil.
func (f HTTPFetcher) do(ctx context.Context, method string, hash [32]byte, body []byte) (*http.Response, error) {
	u := *f.Server
	u.Path = "/v1/volumes/" + url.PathEscape(f.Volume) + "/chunks/" + hex.EncodeToString(hash[:])
	var r io.Reader
	if body != nil {
		// A bytes.Reader gives the request its Content-Length, which the
		// server requires.
		r = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, u.String(), r)
	if err != nil {
		return nil, fmt.Errorf("building the request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+f.Token)
	client := f.Client
	if client == nil {
		client = http.DefaultClient
	}
	return client.Do(req)
}
