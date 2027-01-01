// Package oauthtest is a stand-in for a FlareFS server's OAuth server, as
// the command line sees it, for tests.
package oauthtest

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"
)

// ClientID is the command line's client ID at the stand-in.
const ClientID = "cli"

// Server is the stand-in: discovery at /v1/login and the RFC 8414
// metadata, an authorization endpoint that signs in at once, and a token
// endpoint, with rotating refresh tokens, that also revokes. As
// workers-oauth-provider does, a refresh takes a Grant's current refresh
// token or its previous one, and makes the one it took the previous one
// (#528).
type Server struct {
	// URL is its root, which is also its issuer.
	URL string

	mu sync.Mutex
	// codes are the codes issued, with what they were issued for.
	codes map[string]authRequest
	// live is each live refresh token's Grant: its current and previous.
	live map[string]*grant
	// refreshDelay is how long a refresh takes.
	refreshDelay time.Duration
	// access is each access token issued, in order.
	access []string
	// refreshErrors are the errors the token endpoint answers refreshes
	// with, in order, before it answers them as usual: an OAuth error
	// code, or "500".
	refreshErrors []string
	refreshes     int
	revoked       []string
	// authorizeError, if set, is the error the authorization endpoint
	// sends back.
	authorizeError string
	n              int
}

// grant is a Grant's Device, and its current and previous refresh tokens.
type grant struct {
	device, current, previous string
}

// authRequest is what a code was issued for.
type authRequest struct {
	challenge, redirect, device, resource string
}

// NewServer starts a stand-in, which stops when the test ends.
func NewServer(t testing.TB) *Server {
	t.Helper()
	s := &Server{codes: map[string]authRequest{}, live: map[string]*grant{}}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/login", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"issuer": s.URL, "client_id": ClientID, "resource": s.URL + "/v1"})
	})
	mux.HandleFunc("GET /.well-known/oauth-authorization-server", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{
			"issuer":                           s.URL,
			"authorization_endpoint":           s.URL + "/authorize",
			"token_endpoint":                   s.URL + "/token",
			"revocation_endpoint":              s.URL + "/token",
			"code_challenge_methods_supported": []string{"plain", "S256"},
		})
	})
	mux.HandleFunc("GET /authorize", s.authorize)
	mux.HandleFunc("POST /token", s.token)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	s.URL = srv.URL
	return s
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func (s *Server) next(prefix string) string {
	s.n++
	return fmt.Sprintf("%s-%04d", prefix, s.n)
}

func (s *Server) authorize(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	s.mu.Lock()
	defer s.mu.Unlock()
	if q.Get("client_id") != ClientID || q.Get("response_type") != "code" || q.Get("code_challenge_method") != "S256" ||
		q.Get("code_challenge") == "" || q.Get("state") == "" || q.Get("device_id") == "" ||
		!strings.HasPrefix(q.Get("redirect_uri"), "http://127.0.0.1:") {
		http.Error(w, "bad request "+q.Encode(), http.StatusBadRequest)
		return
	}
	back := url.Values{"state": {q.Get("state")}, "iss": {s.URL}}
	if s.authorizeError != "" {
		back.Set("error", s.authorizeError)
		back.Set("error_description", "the identity provider didn't sign you in")
	} else {
		code := s.next("code")
		s.codes[code] = authRequest{challenge: q.Get("code_challenge"), redirect: q.Get("redirect_uri"), device: q.Get("device_id"), resource: q.Get("resource")}
		back.Set("code", code)
	}
	http.Redirect(w, r, q.Get("redirect_uri")+"?"+back.Encode(), http.StatusFound)
}

func (s *Server) token(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if r.Form.Get("grant_type") == "refresh_token" {
		s.mu.Lock()
		delay := s.refreshDelay
		s.mu.Unlock()
		time.Sleep(delay)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	fail := func(code string) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": code, "error_description": "no"})
	}
	if r.Form.Get("client_id") != ClientID {
		fail("invalid_client")
		return
	}
	var g *grant
	switch {
	case r.Form.Has("token_type_hint"):
		s.revoked = append(s.revoked, r.Form.Get("token"))
		if g := s.live[r.Form.Get("token")]; g != nil {
			delete(s.live, g.current)
			delete(s.live, g.previous)
		}
		w.WriteHeader(http.StatusOK)
		return
	case r.Form.Get("grant_type") == "authorization_code":
		req, ok := s.codes[r.Form.Get("code")]
		delete(s.codes, r.Form.Get("code"))
		// PKCE: the verifier must be the one the challenge was made from.
		sum := sha256.Sum256([]byte(r.Form.Get("code_verifier")))
		if !ok || req.redirect != r.Form.Get("redirect_uri") || req.resource != r.Form.Get("resource") ||
			base64.RawURLEncoding.EncodeToString(sum[:]) != req.challenge {
			fail("invalid_grant")
			return
		}
		g = &grant{device: req.device}
	case r.Form.Get("grant_type") == "refresh_token":
		s.refreshes++
		if len(s.refreshErrors) > 0 {
			code := s.refreshErrors[0]
			s.refreshErrors = s.refreshErrors[1:]
			if code == "500" {
				http.Error(w, "down", http.StatusInternalServerError)
				return
			}
			fail(code)
			return
		}
		presented := r.Form.Get("refresh_token")
		g = s.live[presented]
		if g == nil {
			fail("invalid_grant")
			return
		}
		// Only the token presented stays live beside the new one.
		for _, old := range []string{g.current, g.previous} {
			if old != presented {
				delete(s.live, old)
			}
		}
		g.previous = presented
	default:
		fail("unsupported_grant_type")
		return
	}
	access, refresh := s.next("access"), s.next("refresh")
	s.access = append(s.access, access)
	g.current = refresh
	s.live[refresh] = g
	writeJSON(w, http.StatusOK, map[string]any{"access_token": access, "token_type": "bearer", "refresh_token": refresh, "expires_in": 3600})
}

// Grant makes refresh a live refresh token for device, as a sign-in would.
func (s *Server) Grant(refresh, device string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.live[refresh] = &grant{device: device, current: refresh}
}

// Spend makes refresh no longer live, as using it elsewhere would.
func (s *Server) Spend(refresh string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.live, refresh)
}

// DelayRefreshes makes each refresh take d, as a slow server would.
func (s *Server) DelayRefreshes(d time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.refreshDelay = d
}

// FailRefreshes answers the next refreshes with codes, in order: OAuth
// error codes, or "500".
func (s *Server) FailRefreshes(codes ...string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.refreshErrors = append(s.refreshErrors, codes...)
}

// FailAuthorize makes the authorization endpoint send back code.
func (s *Server) FailAuthorize(code string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.authorizeError = code
}

// Refreshes is how many refreshes it has been asked for.
func (s *Server) Refreshes() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.refreshes
}

// Revoked is the tokens it was asked to revoke, in order.
func (s *Server) Revoked() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.revoked...)
}

// Access is the access tokens it issued, in order.
func (s *Server) Access() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.access...)
}

// Device is the Device refresh is live for, or "" if it isn't live.
func (s *Server) Device(refresh string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if g := s.live[refresh]; g != nil {
		return g.device
	}
	return ""
}

// Browser follows a sign-in to the loopback address, as a browser on the same
// machine does, pressing Continue if the server asks and keeping cookies as a
// browser would.
func Browser(ctx context.Context, address string) error {
	resp, err := signIn(ctx, &http.Client{Jar: &jar{}}, address)
	if err != nil {
		return err
	}
	return resp.Body.Close()
}

// Landing follows a sign-in as [Browser] does, up to the command line's
// loopback address, and returns that address, which a browser on another
// machine ends on.
func Landing(ctx context.Context, address string) (string, error) {
	client := &http.Client{Jar: &jar{}, CheckRedirect: func(req *http.Request, _ []*http.Request) error {
		if strings.HasPrefix(req.URL.String(), "http://127.0.0.1:") && req.URL.Path == "/callback" {
			return http.ErrUseLastResponse
		}
		return nil
	}}
	resp, err := signIn(ctx, client, address)
	if err != nil {
		return "", err
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusFound {
		return "", fmt.Errorf("the sign-in ended at %s, not a redirect to the loopback address", resp.Status)
	}
	return resp.Header.Get("Location"), nil
}

// maxPage bounds how much of a page is read.
const maxPage = 1 << 20

// continueButton is the button that goes on with a sign-in, on the page a
// server asks with, hiddenField each field its form sends with it, and refresh
// where the page after it goes on to by itself.
var (
	continueButton = regexp.MustCompile(`<button type="submit" name="([^"]+)" value="([^"]+)"[^>]*>Continue</button>`)
	refresh        = regexp.MustCompile(`<meta http-equiv="refresh" content="\d+;url=([^"]+)">`)
	hiddenField    = regexp.MustCompile(`<input type="hidden" name="([^"]+)" value="([^"]*)">`)
)

// signIn opens a sign-in's address and, if the server answers with a page
// that has a Continue button, presses it, and goes on from the page after it
// without the wait. The form posts to the page's own address, without its
// query. The caller closes the response's body.
func signIn(ctx context.Context, client *http.Client, address string) (*http.Response, error) {
	resp, page, err := open(ctx, client, address)
	if err != nil {
		return nil, err
	}
	button := continueButton.FindSubmatch(page)
	if button == nil {
		// The loopback address's answer, which ends the sign-in.
		return resp, nil
	}
	form := url.Values{string(button[1]): {string(button[2])}}
	for _, field := range hiddenField.FindAllSubmatch(page, -1) {
		form.Set(string(field[1]), html.UnescapeString(string(field[2])))
	}
	action := *resp.Request.URL
	action.RawQuery = ""
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, action.String(), strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, page, err = read(client.Do(req))
	if err != nil {
		return nil, err
	}
	if next := refresh.FindSubmatch(page); next != nil {
		resp, _, err = open(ctx, client, html.UnescapeString(string(next[1])))
	}
	return resp, err
}

// open gets address, and returns the response and its body.
func open(ctx context.Context, client *http.Client, address string) (*http.Response, []byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, nil, err
	}
	return read(client.Do(req))
}

// read reads a response's body, leaving it to be read again.
func read(resp *http.Response, err error) (*http.Response, []byte, error) {
	if err != nil {
		return nil, nil, err
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxPage))
	_ = resp.Body.Close()
	if err != nil {
		return nil, nil, err
	}
	resp.Body = io.NopCloser(bytes.NewReader(body))
	return resp, body, nil
}

// jar keeps cookies by host name, as a browser does on loopback addresses:
// it sends Secure ones over http too, as a browser treats a loopback
// address as secure, which net/http/cookiejar doesn't, so a server under
// wrangler dev can bind a sign-in to the browser.
type jar struct {
	mu      sync.Mutex
	cookies map[string]map[string]*http.Cookie
}

func (j *jar) SetCookies(u *url.URL, cookies []*http.Cookie) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.cookies == nil {
		j.cookies = map[string]map[string]*http.Cookie{}
	}
	host := j.cookies[u.Hostname()]
	if host == nil {
		host = map[string]*http.Cookie{}
		j.cookies[u.Hostname()] = host
	}
	for _, c := range cookies {
		if c.MaxAge < 0 || c.Value == "" {
			delete(host, c.Name)
			continue
		}
		host[c.Name] = c
	}
}

func (j *jar) Cookies(u *url.URL) []*http.Cookie {
	j.mu.Lock()
	defer j.mu.Unlock()
	var out []*http.Cookie
	for _, c := range j.cookies[u.Hostname()] {
		out = append(out, &http.Cookie{Name: c.Name, Value: c.Value})
	}
	return out
}
