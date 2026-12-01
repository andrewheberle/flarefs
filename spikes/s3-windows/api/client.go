package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"time"
)

// CallCounter is told about every server call made on its behalf, so the
// trace can record how many calls each filesystem callback cost.
type CallCounter interface {
	AddCall()
}

// Client talks to the spike server. It adds a fixed delay before every call
// to stand in for WAN latency.
type Client struct {
	base    string
	session string
	latency time.Duration
	http    *http.Client
}

// NewClient returns a client for the server at base (for example
// "http://192.168.1.10:8080"). Calls fail fast when the server is
// unreachable rather than hanging.
func NewClient(base string, latency time.Duration) *Client {
	transport := &http.Transport{
		DialContext:         (&net.Dialer{Timeout: 2 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
		MaxIdleConnsPerHost: 64,
		IdleConnTimeout:     90 * time.Second,
	}
	return &Client{
		base:    base,
		latency: latency,
		http:    &http.Client{Transport: transport, Timeout: 30 * time.Second},
	}
}

// SetSession sets the Session name sent with every request.
func (c *Client) SetSession(name string) { c.session = name }

// Volume returns the Volume's label and sizes.
func (c *Client) Volume(cc CallCounter) (VolumeInfo, error) {
	var out VolumeInfo
	err := c.do(cc, http.MethodGet, "/v1/volume", nil, nil, &out)
	return out, err
}

// RegisterSession registers this client's Session, replacing any existing
// Session with the same name.
func (c *Client) RegisterSession(cc CallCounter, name string) error {
	return c.do(cc, http.MethodPost, "/v1/sessions", nil, Session{Name: name}, nil)
}

// DropSession removes a Session.
func (c *Client) DropSession(cc CallCounter, name string) error {
	return c.do(cc, http.MethodDelete, "/v1/sessions/"+url.PathEscape(name), nil, nil, nil)
}

// Stat looks up a path.
func (c *Client) Stat(cc CallCounter, path string) (Entry, error) {
	var out Entry
	err := c.do(cc, http.MethodGet, "/v1/stat", url.Values{"path": {path}}, nil, &out)
	return out, err
}

// List returns the entries of the folder with the given ID.
func (c *Client) List(cc CallCounter, id uint64) ([]Entry, error) {
	var out []Entry
	err := c.do(cc, http.MethodGet, "/v1/list", url.Values{"id": {strconv.FormatUint(id, 10)}}, nil, &out)
	return out, err
}

// Content returns the whole content of the file with the given ID.
func (c *Client) Content(cc CallCounter, id uint64) ([]byte, error) {
	var out []byte
	err := c.do(cc, http.MethodGet, "/v1/content", url.Values{"id": {strconv.FormatUint(id, 10)}}, nil, &out)
	return out, err
}

// Open opens an existing file or folder and registers a Handle for it, or
// fails with CodeSharingViolation or CodeDeletePending.
func (c *Client) Open(cc CallCounter, req OpenRequest) (Opened, error) {
	var out Opened
	err := c.do(cc, http.MethodPost, "/v1/open", nil, req, &out)
	return out, err
}

// Create makes an empty file or folder, registering a Handle for it when
// req.Register is set.
func (c *Client) Create(cc CallCounter, req CreateRequest) (Opened, error) {
	var out Opened
	err := c.do(cc, http.MethodPost, "/v1/create", nil, req, &out)
	return out, err
}

// Release releases a Handle.
func (c *Client) Release(cc CallCounter, handle uint64) error {
	return c.do(cc, http.MethodDelete, "/v1/handles/"+strconv.FormatUint(handle, 10), nil, nil, nil)
}

// MarkDelete marks a file, or an empty folder, delete pending.
func (c *Client) MarkDelete(cc CallCounter, id uint64) error {
	return c.do(cc, http.MethodPost, "/v1/delete-mark", url.Values{"id": {strconv.FormatUint(id, 10)}}, nil, nil)
}

// Unmark clears a delete-pending mark this Session set.
func (c *Client) Unmark(cc CallCounter, id uint64) error {
	return c.do(cc, http.MethodDelete, "/v1/delete-mark", url.Values{"id": {strconv.FormatUint(id, 10)}}, nil, nil)
}

// Commit replaces a file's whole content, making it visible to other
// Sessions. The server stamps "written" and "changed" with its clock.
func (c *Client) Commit(cc CallCounter, id uint64, data []byte) (Entry, error) {
	var out Entry
	err := c.do(cc, http.MethodPut, "/v1/content", url.Values{"id": {strconv.FormatUint(id, 10)}}, rawBody(data), &out)
	return out, err
}

// SetMeta changes attributes and timestamps.
func (c *Client) SetMeta(cc CallCounter, id uint64, req MetaRequest) (Entry, error) {
	var out Entry
	err := c.do(cc, http.MethodPatch, "/v1/meta", url.Values{"id": {strconv.FormatUint(id, 10)}}, req, &out)
	return out, err
}

// Rename moves or renames an entry, keeping its stable ID.
func (c *Client) Rename(cc CallCounter, from, to string, replace bool) (Entry, error) {
	var out Entry
	err := c.do(cc, http.MethodPost, "/v1/rename", nil, RenameRequest{From: from, To: to, Replace: replace}, &out)
	return out, err
}

// Delete removes a file or an empty folder. If other Sessions still have
// Handles on it, the server removes it when the last of them is released.
func (c *Client) Delete(cc CallCounter, id uint64) error {
	return c.do(cc, http.MethodDelete, "/v1/entry", url.Values{"id": {strconv.FormatUint(id, 10)}}, nil, nil)
}

// rawBody marks a request body to send as bytes rather than JSON.
type rawBody []byte

// do performs one server call. body may be nil, a rawBody, or a value to
// send as JSON. out may be nil, a *[]byte for raw content, or a pointer to a
// JSON-decodable value.
func (c *Client) do(cc CallCounter, method, path string, query url.Values, body, out any) error {
	if c.latency > 0 {
		time.Sleep(c.latency)
	}
	if cc != nil {
		cc.AddCall()
	}

	u := c.base + path
	if len(query) > 0 {
		u += "?" + query.Encode()
	}
	var reader io.Reader
	contentType := ""
	switch b := body.(type) {
	case nil:
	case rawBody:
		reader = bytes.NewReader(b)
		contentType = "application/octet-stream"
	default:
		j, err := json.Marshal(b)
		if err != nil {
			return err
		}
		reader = bytes.NewReader(j)
		contentType = "application/json"
	}
	req, err := http.NewRequest(method, u, reader)
	if err != nil {
		return err
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	if c.session != "" {
		req.Header.Set(SessionHeader, c.session)
	}

	resp, err := c.http.Do(req)
	if err != nil {
		return &NetworkError{Err: err}
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 400 {
		apiErr := &Error{Status: resp.StatusCode}
		if err := json.NewDecoder(resp.Body).Decode(apiErr); err != nil || apiErr.Code == "" {
			apiErr.Code = http.StatusText(resp.StatusCode)
		}
		return apiErr
	}

	switch v := out.(type) {
	case nil:
		_, _ = io.Copy(io.Discard, resp.Body)
		return nil
	case *[]byte:
		b, err := io.ReadAll(resp.Body)
		if err != nil {
			return &NetworkError{Err: err}
		}
		*v = b
		return nil
	default:
		if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
			var netErr net.Error
			if errors.As(err, &netErr) {
				return &NetworkError{Err: err}
			}
			return fmt.Errorf("decoding %s %s: %w", method, path, err)
		}
		return nil
	}
}
