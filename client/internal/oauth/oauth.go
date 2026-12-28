// Package oauth signs the command line in through a FlareFS server's own
// OAuth server, and keeps its tokens fresh (ADR 0034).
//
// [Discover] finds the server's OAuth server, [SignIn] runs the
// authorization code flow with PKCE on a loopback address, and [Source]
// hands a mount its access token, refreshing it before it expires and
// after the server refuses it. The tokens are kept as a [Credential], in the
// store `flarefs login` uses.
package oauth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/andrewheberle/flarefs/client/internal/printable"
	"github.com/andrewheberle/flarefs/client/internal/tracing"
)

// loginPath is where a FlareFS server says which OAuth server and client ID
// the command line signs in with.
const loginPath = "/v1/login"

// metadataPath is where an OAuth server describes itself (RFC 8414).
const metadataPath = "/.well-known/oauth-authorization-server"

// maxResponse bounds what's read of any answer from the server.
const maxResponse = 64 << 10

// requestTimeout bounds each request to the server.
const requestTimeout = 30 * time.Second

// Server is what the command line needs of a FlareFS server's OAuth server.
type Server struct {
	// Issuer is the OAuth server's issuer.
	Issuer string
	// ClientID is the command line's client ID there.
	ClientID string
	// Resource is what the tokens are for: the server's /v1 routes.
	Resource string
	// AuthorizationEndpoint, TokenEndpoint and RevocationEndpoint are the
	// OAuth server's endpoints.
	AuthorizationEndpoint string
	TokenEndpoint         string
	RevocationEndpoint    string
}

// Discover asks the FlareFS server at server which OAuth server it signs in
// through, and reads that server's metadata (RFC 8414). The Worker is its own
// OAuth server (ADR 0034), so the issuer and every endpoint must be on
// server's origin: a server can't send a sign-in anywhere else.
func Discover(ctx context.Context, client *http.Client, server *url.URL) (Server, error) {
	return discover(ctx, client, server, func(raw string) error { return checkSameOrigin(server, raw) })
}

// RevocationEndpoint asks the FlareFS server at server where [Revoke] sends a
// sign-in stored for it. Unlike with [Discover], that can be on another origin,
// so that a sign-in from before Discover refused those can still be revoked.
// It gives the server nothing more: it could name itself, and be sent the same.
func RevocationEndpoint(ctx context.Context, client *http.Client, server *url.URL) (string, error) {
	srv, err := discover(ctx, client, server, checkEndpoint)
	return srv.RevocationEndpoint, err
}

// discover is Discover with check deciding which addresses the server may name.
func discover(ctx context.Context, client *http.Client, server *url.URL, check func(string) error) (Server, error) {
	u := *server
	u.Path = loginPath
	var login struct {
		Issuer   string `json:"issuer"`
		ClientID string `json:"client_id"`
		Resource string `json:"resource"`
	}
	if err := getJSON(ctx, client, u.String(), &login); err != nil {
		return Server{}, fmt.Errorf("asking %s how to sign in: %w", server, err)
	}
	if login.ClientID == "" || login.Resource == "" {
		return Server{}, fmt.Errorf("%s gave no client ID or resource to sign in with", server)
	}
	if err := check(login.Issuer); err != nil {
		return Server{}, fmt.Errorf("the issuer %s names: %w", server, err)
	}
	var meta struct {
		Issuer                string   `json:"issuer"`
		AuthorizationEndpoint string   `json:"authorization_endpoint"`
		TokenEndpoint         string   `json:"token_endpoint"`
		RevocationEndpoint    string   `json:"revocation_endpoint"`
		CodeChallengeMethods  []string `json:"code_challenge_methods_supported"`
	}
	if err := getJSON(ctx, client, strings.TrimSuffix(login.Issuer, "/")+metadataPath, &meta); err != nil {
		return Server{}, fmt.Errorf("reading the OAuth server's metadata: %w", err)
	}
	// RFC 8414 §3.3: metadata naming another issuer isn't this one's.
	if meta.Issuer != login.Issuer {
		return Server{}, fmt.Errorf("the OAuth server's metadata names the issuer %q, not %q", meta.Issuer, login.Issuer)
	}
	if !slices.Contains(meta.CodeChallengeMethods, "S256") {
		return Server{}, errors.New("the OAuth server doesn't support PKCE with S256")
	}
	for name, endpoint := range map[string]string{
		"authorization": meta.AuthorizationEndpoint,
		"token":         meta.TokenEndpoint,
		"revocation":    meta.RevocationEndpoint,
	} {
		if err := check(endpoint); err != nil {
			return Server{}, fmt.Errorf("the OAuth server's %s endpoint: %w", name, err)
		}
	}
	return Server{
		Issuer:                login.Issuer,
		ClientID:              login.ClientID,
		Resource:              login.Resource,
		AuthorizationEndpoint: meta.AuthorizationEndpoint,
		TokenEndpoint:         meta.TokenEndpoint,
		RevocationEndpoint:    meta.RevocationEndpoint,
	}, nil
}

// checkEndpoint accepts an https URL, or http on a loopback address, as the
// server accepts for its own origin.
func checkEndpoint(raw string) error {
	_, err := parseEndpoint(raw)
	return err
}

// parseEndpoint returns the URL raw is, if checkEndpoint accepts it.
func parseEndpoint(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.User != nil || u.Fragment != "" {
		return nil, fmt.Errorf("%q isn't an absolute URL", raw)
	}
	switch {
	case u.Scheme == "https":
		return u, nil
	case u.Scheme == "http" && isLoopback(u.Hostname()):
		return u, nil
	default:
		return nil, fmt.Errorf("%q must be https, or http on a loopback address", raw)
	}
}

// checkSameOrigin is checkEndpoint for a URL that also has to be on server's
// origin.
func checkSameOrigin(server *url.URL, raw string) error {
	u, err := parseEndpoint(raw)
	if err != nil {
		return err
	}
	if !sameOrigin(server, u) {
		return fmt.Errorf("%q isn't on %s, the server to sign in to", raw, server)
	}
	return nil
}

// sameOrigin reports whether u is on the origin of server, as the user wrote
// it. The names of this machine count as one, as a local server is told of
// only one of them.
func sameOrigin(server, u *url.URL) bool {
	named, ok := asciiHost(server.Hostname())
	if !ok || server.Scheme != u.Scheme || portOf(server) != portOf(u) {
		return false
	}
	// A server gives its name in ASCII. Only what the user wrote is encoded, as
	// the browser and net/http could each make another name of the rest.
	given := u.Hostname()
	if !isASCII(given) {
		return false
	}
	given = plainHost(given)
	return named == given || isLoopback(named) && isLoopback(given)
}

// portOf returns u's port without zeros before it, or its scheme's if it names
// none.
func portOf(u *url.URL) string {
	if port := u.Port(); port != "" {
		return strings.TrimLeft(port, "0")
	}
	if u.Scheme == "https" {
		return "443"
	}
	return "80"
}

// plainHost returns host in lower case, without a final dot.
func plainHost(host string) string { return strings.TrimSuffix(strings.ToLower(host), ".") }

func isASCII(s string) bool {
	return !strings.ContainsFunc(s, func(r rune) bool { return r > unicode.MaxASCII })
}

// asciiHost returns the host name the user wrote as its server knows it: as
// plainHost does, and encoded (xn--...) if it isn't ASCII. It reports false for
// one that can't be.
func asciiHost(host string) (string, bool) {
	if !isASCII(host) {
		// Only the transport's own encoding is sure to name the host it asks,
		// and it only shows it to what connects.
		var dialled string
		t := &http.Transport{DialContext: func(_ context.Context, _, address string) (net.Conn, error) {
			dialled = address
			return nil, errors.New("only the address is wanted")
		}}
		r := &http.Request{Method: http.MethodGet, URL: &url.URL{Scheme: "http", Host: host}, Header: http.Header{}}
		if resp, err := t.RoundTrip(r); err == nil {
			_ = resp.Body.Close()
		}
		var err error
		if host, _, err = net.SplitHostPort(dialled); err != nil || !isASCII(host) {
			return "", false
		}
	}
	return plainHost(host), true
}

// isLoopback reports whether host is localhost or a loopback IP address,
// rather than a name that only starts like one, such as 127.example.com.
func isLoopback(host string) bool {
	if host == "localhost" {
		return true
	}
	a, err := netip.ParseAddr(host)
	return err == nil && a.IsLoopback()
}

// getJSON GETs u and decodes its JSON answer into v.
func getJSON(ctx context.Context, client *http.Client, u string, v any) error {
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return fmt.Errorf("building the request: %w", err)
	}
	req.Header.Set("Accept", "application/json")
	resp, err := httpClient(client).Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxResponse))
		return fmt.Errorf("%s answered %s", u, resp.Status)
	}
	return decodeJSON(resp, v)
}

// decodeJSON decodes resp's body, which must be JSON, into v.
func decodeJSON(resp *http.Response, v any) error {
	if mt, _, err := mime.ParseMediaType(resp.Header.Get("Content-Type")); err != nil || mt != "application/json" {
		return fmt.Errorf("the answer isn't JSON (%s)", resp.Header.Get("Content-Type"))
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxResponse)).Decode(v); err != nil {
		return fmt.Errorf("reading the answer: %w", err)
	}
	return nil
}

// httpClient returns client, or one of its own if it's nil. A redirect isn't
// followed, as none of the OAuth server's answers to the command line is
// one.
func httpClient(client *http.Client) *http.Client {
	if client != nil {
		return client
	}
	return &http.Client{
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

// Error is an error the OAuth server answered with (RFC 6749 §5.2).
type Error struct {
	// Code is the error code, such as invalid_grant.
	Code        string
	Description string
	// Status is the HTTP status it came with.
	Status int
}

func (e *Error) Error() string {
	if e.Description == "" {
		return fmt.Sprintf("the OAuth server answered %s", printable.Line(e.Code))
	}
	return fmt.Sprintf("the OAuth server answered %s: %s", printable.Line(e.Code), printable.Line(e.Description))
}

// tokens is the token endpoint's answer (RFC 6749 §5.1).
type tokens struct {
	AccessToken  string `json:"access_token"`
	TokenType    string `json:"token_type"`
	RefreshToken string `json:"refresh_token"`
	ExpiresIn    int64  `json:"expires_in"`
}

// postForm posts form to endpoint, returning the response for a 200, an
// [*Error] for the OAuth server's error answer, and another error otherwise.
func postForm(ctx context.Context, client *http.Client, endpoint string, form url.Values) (*http.Response, error) {
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		cancel()
		return nil, fmt.Errorf("building the request: %w", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	resp, err := httpClient(client).Do(req)
	if err != nil {
		cancel()
		return nil, err
	}
	resp.Body = cancelOnClose{resp.Body, cancel}
	if resp.StatusCode == http.StatusOK {
		return resp, nil
	}
	defer func() { _ = resp.Body.Close() }()
	var e struct {
		Error       string `json:"error"`
		Description string `json:"error_description"`
	}
	if resp.StatusCode >= 400 && resp.StatusCode < 500 && decodeJSON(resp, &e) == nil && e.Error != "" {
		return nil, &Error{Code: e.Error, Description: e.Description, Status: resp.StatusCode}
	}
	return nil, fmt.Errorf("%s answered %s", endpoint, resp.Status)
}

// cancelOnClose cancels a request's context once its body is closed.
type cancelOnClose struct {
	io.ReadCloser
	cancel context.CancelFunc
}

func (c cancelOnClose) Close() error {
	defer c.cancel()
	return c.ReadCloser.Close()
}

// requestTokens posts form to the token endpoint, and checks its answer.
func requestTokens(ctx context.Context, client *http.Client, endpoint string, form url.Values, now time.Time) (t tokens, expiry time.Time, err error) {
	resp, err := postForm(ctx, client, endpoint, form)
	if err != nil {
		return tokens{}, time.Time{}, err
	}
	defer func() { _ = resp.Body.Close() }()
	if err := decodeJSON(resp, &t); err != nil {
		return tokens{}, time.Time{}, err
	}
	switch {
	case !strings.EqualFold(t.TokenType, "bearer"):
		return tokens{}, time.Time{}, fmt.Errorf("the OAuth server gave a token of type %q, not a bearer token", t.TokenType)
	case !validToken(t.AccessToken):
		return tokens{}, time.Time{}, errors.New("the OAuth server gave no usable access token")
	case !validToken(t.RefreshToken):
		return tokens{}, time.Time{}, errors.New("the OAuth server gave no usable refresh token")
	case t.ExpiresIn <= 0:
		return tokens{}, time.Time{}, errors.New("the OAuth server didn't say when the access token expires")
	}
	return t, now.Add(time.Duration(t.ExpiresIn) * time.Second), nil
}

// validToken reports whether a token can be sent in a header and stored:
// not empty, and only printable ASCII without spaces.
func validToken(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] <= ' ' || s[i] > '~' {
			return false
		}
	}
	return true
}

// Refresh exchanges c's refresh token for new tokens (RFC 6749 §6), and
// returns c with them. The old refresh token is spent: store the result
// before using it.
func Refresh(ctx context.Context, client *http.Client, c Credential) (_ Credential, err error) {
	ctx, span := tracing.Start(ctx, "oauth refresh")
	defer tracing.End(span, &err)
	form := url.Values{
		"grant_type":    {"refresh_token"},
		"refresh_token": {c.RefreshToken},
		"client_id":     {c.ClientID},
		"resource":      {c.Resource},
	}
	t, expiry, err := requestTokens(ctx, client, c.TokenEndpoint, form, time.Now())
	if err != nil {
		return Credential{}, fmt.Errorf("renewing the sign-in: %w", err)
	}
	c.AccessToken, c.RefreshToken, c.Expiry = t.AccessToken, t.RefreshToken, expiry
	return c, nil
}

// Revoke revokes c's refresh token, and with it its Grant's tokens (RFC
// 7009), at the revocation endpoint.
func Revoke(ctx context.Context, client *http.Client, endpoint string, c Credential) (err error) {
	ctx, span := tracing.Start(ctx, "oauth revoke")
	defer tracing.End(span, &err)
	form := url.Values{
		"token":           {c.RefreshToken},
		"token_type_hint": {"refresh_token"},
		"client_id":       {c.ClientID},
	}
	resp, err := postForm(ctx, client, endpoint, form)
	if err != nil {
		return fmt.Errorf("revoking the sign-in: %w", err)
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxResponse))
	_ = resp.Body.Close()
	return nil
}
