// Package oauthtest is a stand-in for a FlareFS server's OAuth server, as
// the command line sees it, for tests.
package oauthtest

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
)

// ClientID is the command line's client ID at the stand-in.
const ClientID = "cli"

// Server is the stand-in: discovery at /v1/login and the RFC 8414
// metadata, an authorization endpoint that signs in at once, and a token
// endpoint, with rotating refresh tokens, that also revokes.
type Server struct {
	// URL is its root, which is also its issuer.
	URL string

	mu sync.Mutex
	// codes are the codes issued, with what they were issued for.
	codes map[string]authRequest
	// live is each live refresh token's Device.
	live map[string]string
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

// authRequest is what a code was issued for.
type authRequest struct {
	challenge, redirect, device, resource string
}

// NewServer starts a stand-in, which stops when the test ends.
func NewServer(t testing.TB) *Server {
	t.Helper()
	s := &Server{codes: map[string]authRequest{}, live: map[string]string{}}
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
	s.mu.Lock()
	defer s.mu.Unlock()
	fail := func(code string) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": code, "error_description": "no"})
	}
	if r.Form.Get("client_id") != ClientID {
		fail("invalid_client")
		return
	}
	var device string
	switch {
	case r.Form.Has("token_type_hint"):
		s.revoked = append(s.revoked, r.Form.Get("token"))
		delete(s.live, r.Form.Get("token"))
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
		device = req.device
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
		var ok bool
		device, ok = s.live[r.Form.Get("refresh_token")]
		if !ok {
			fail("invalid_grant")
			return
		}
		delete(s.live, r.Form.Get("refresh_token"))
	default:
		fail("unsupported_grant_type")
		return
	}
	access, refresh := s.next("access"), s.next("refresh")
	s.access = append(s.access, access)
	s.live[refresh] = device
	writeJSON(w, http.StatusOK, map[string]any{"access_token": access, "token_type": "bearer", "refresh_token": refresh, "expires_in": 3600})
}

// Grant makes refresh a live refresh token for device, as a sign-in would.
func (s *Server) Grant(refresh, device string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.live[refresh] = device
}

// Spend makes refresh no longer live, as using it elsewhere would.
func (s *Server) Spend(refresh string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.live, refresh)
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
	return s.live[refresh]
}

// Browser follows a sign-in's redirects to the loopback address, as a
// browser on the same machine does, keeping cookies as a browser would.
func Browser(ctx context.Context, address string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return err
	}
	resp, err := (&http.Client{Jar: &jar{}}).Do(req)
	if err != nil {
		return err
	}
	return resp.Body.Close()
}

// Landing follows a sign-in's redirects up to the command line's loopback
// address, and returns that address, which a browser on another machine
// ends on. It keeps cookies as a browser would.
func Landing(ctx context.Context, address string) (string, error) {
	client := &http.Client{Jar: &jar{}, CheckRedirect: func(req *http.Request, _ []*http.Request) error {
		if strings.HasPrefix(req.URL.String(), "http://127.0.0.1:") && req.URL.Path == "/callback" {
			return http.ErrUseLastResponse
		}
		return nil
	}}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return "", err
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusFound {
		return "", fmt.Errorf("the sign-in ended at %s, not a redirect to the loopback address", resp.Status)
	}
	return resp.Header.Get("Location"), nil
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
