package oauth

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"html"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/andrewheberle/flarefs/client/internal/oauth/oauthtest"
)

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func serverURL(t *testing.T, f *oauthtest.Server) *url.URL {
	t.Helper()
	u, err := url.Parse(f.URL)
	if err != nil {
		t.Fatal(err)
	}
	return u
}

func TestDiscover(t *testing.T) {
	f := oauthtest.NewServer(t)
	got, err := Discover(t.Context(), nil, serverURL(t, f))
	if err != nil {
		t.Fatal(err)
	}
	want := Server{
		Issuer: f.URL, ClientID: "cli", Resource: f.URL + "/v1",
		AuthorizationEndpoint: f.URL + "/authorize", TokenEndpoint: f.URL + "/token", RevocationEndpoint: f.URL + "/token",
	}
	if got != want {
		t.Errorf("Discover = %+v, want %+v", got, want)
	}
}

func TestDiscoverRefuses(t *testing.T) {
	tests := []struct {
		name  string
		login map[string]string
		meta  func(base string) map[string]any
		want  string
	}{
		{
			name: "another issuer's metadata",
			meta: func(base string) map[string]any {
				return map[string]any{"issuer": "https://other.example", "authorization_endpoint": base + "/a", "token_endpoint": base + "/t",
					"revocation_endpoint": base + "/t", "code_challenge_methods_supported": []string{"S256"}}
			},
			want: "names the issuer",
		},
		{
			name: "no S256",
			meta: func(base string) map[string]any {
				return map[string]any{"issuer": base, "authorization_endpoint": base + "/a", "token_endpoint": base + "/t",
					"revocation_endpoint": base + "/t", "code_challenge_methods_supported": []string{"plain"}}
			},
			want: "S256",
		},
		{
			name: "a token endpoint over http elsewhere",
			meta: func(base string) map[string]any {
				return map[string]any{"issuer": base, "authorization_endpoint": base + "/a", "token_endpoint": "http://flarefs.example.com/t",
					"revocation_endpoint": base + "/t", "code_challenge_methods_supported": []string{"S256"}}
			},
			want: "token endpoint",
		},
		{
			name:  "no client ID",
			login: map[string]string{"resource": "x"},
			want:  "no client ID",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var srv *httptest.Server
			srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/v1/login":
					login := tt.login
					if login == nil {
						login = map[string]string{"issuer": srv.URL, "client_id": "cli", "resource": srv.URL + "/v1"}
					}
					writeJSON(w, http.StatusOK, login)
				default:
					writeJSON(w, http.StatusOK, tt.meta(srv.URL))
				}
			}))
			defer srv.Close()
			u, _ := url.Parse(srv.URL)
			if _, err := Discover(t.Context(), nil, u); err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("Discover = %v, want an error saying %q", err, tt.want)
			}
		})
	}
}

// sites is a transport that answers for made-up servers: discovery that names
// issuer and the endpoints given, whichever host is asked.
type sites struct {
	issuer                           string
	authorization, token, revocation string
	asked                            []string
}

func (s *sites) RoundTrip(r *http.Request) (*http.Response, error) {
	s.asked = append(s.asked, r.URL.String())
	w := httptest.NewRecorder()
	if r.URL.Path == "/v1/login" {
		writeJSON(w, http.StatusOK, map[string]string{"issuer": s.issuer, "client_id": "cli", "resource": s.issuer + "/v1"})
	} else {
		writeJSON(w, http.StatusOK, map[string]any{"issuer": s.issuer, "authorization_endpoint": s.authorization, "token_endpoint": s.token,
			"revocation_endpoint": s.revocation, "code_challenge_methods_supported": []string{"S256"}})
	}
	return w.Result(), nil
}

// TestDiscoverKeepsToTheServer checks that a sign-in goes only to the server
// the user named, however they wrote its address.
func TestDiscoverKeepsToTheServer(t *testing.T) {
	const real = "https://flarefs.example.com"
	tests := []struct {
		name   string
		server string
		// origin is where the server says it is.
		origin string
		// set changes what it says.
		set  func(*sites)
		want string
	}{
		{name: "the server's own", server: real, origin: real},
		{name: "in capitals", server: "https://FlareFS.Example.COM", origin: real},
		{name: "with the usual port", server: real + ":443", origin: real},
		{name: "with a port of its own", server: real + ":8443", origin: real + ":8443"},
		{name: "with a final dot", server: real + ".", origin: real},
		{name: "with a final dot at both", server: real + ".", origin: real + "."},
		{name: "in another alphabet", server: "https://B\u00fccher.example", origin: "https://xn--bcher-kva.example"},
		{name: "in another alphabet, in capitals", server: "https://B\u00dcCHER.example", origin: "https://xn--bcher-kva.example"},
		{name: "a port with a zero before it", server: "http://127.0.0.1:08787", origin: "http://127.0.0.1:8787"},
		{name: "an issuer that only looks the same in lower case", server: "https://i.example", origin: "https://\u0130.example", want: "the issuer"},
		{name: "a name that only looks the same in lower case", server: "https://\u0130.example", origin: "https://i.example", want: "the issuer"},
		{name: "a letter that lookup maps to another", server: "https://\u03f2.example", origin: "https://xn--4xa.example"},
		{name: "a letter that lower case maps otherwise than lookup", server: "https://\u03f2.example", origin: "https://xn--3xa.example", want: "the issuer"},
		{name: "a port too large to be one", server: real, origin: real + ":18446744073709551616", want: "the issuer"},
		{name: "another name for this machine", server: "http://localhost:8787", origin: "http://127.0.0.1:8787"},
		{name: "this machine over IPv6", server: "http://[::1]:8787", origin: "http://127.0.0.1:8787"},
		{name: "another port of this machine", server: "http://localhost:8787", origin: "http://127.0.0.1:9999", want: "the issuer"},
		{name: "another issuer", server: real, origin: "https://other.example", want: "the issuer"},
		{name: "another port", server: real, origin: real + ":8443", want: "the issuer"},
		{name: "this machine, for a server elsewhere", server: real, origin: "http://127.0.0.1:8787", want: "the issuer"},
		{name: "a name that only starts the same", server: real, origin: real + ".evil.example", want: "the issuer"},
		{name: "an authorization endpoint elsewhere", server: real, origin: real,
			set: func(s *sites) { s.authorization = "https://other.example/authorize" }, want: "authorization endpoint"},
		{name: "a token endpoint elsewhere", server: real, origin: real,
			set: func(s *sites) { s.token = "https://other.example/token" }, want: "token endpoint"},
		{name: "a revocation endpoint elsewhere", server: real, origin: real,
			set: func(s *sites) { s.revocation = "https://other.example/token" }, want: "revocation endpoint"},
		{name: "a token endpoint on this machine", server: real, origin: real,
			set: func(s *sites) { s.token = "http://127.0.0.1:1234/token" }, want: "token endpoint"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			u, err := url.Parse(tt.server)
			if err != nil {
				t.Fatal(err)
			}
			s := &sites{issuer: tt.origin, authorization: tt.origin + "/authorize", token: tt.origin + "/oauth/token", revocation: tt.origin + "/oauth/token"}
			if tt.set != nil {
				tt.set(s)
			}
			got, err := Discover(t.Context(), &http.Client{Transport: s}, u)
			if tt.want == "" {
				if err != nil {
					t.Fatal(err)
				}
				if got.TokenEndpoint != tt.origin+"/oauth/token" {
					t.Errorf("the token endpoint is %q", got.TokenEndpoint)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("Discover = %v, want an error saying %q", err, tt.want)
			}
			for _, asked := range s.asked {
				if !strings.HasPrefix(asked, u.String()+"/") {
					t.Errorf("it asked %s", asked)
				}
			}
		})
	}
}

// landing is where a browser on another machine ends.
func landing(t *testing.T, address string) string {
	t.Helper()
	landed, err := oauthtest.Landing(t.Context(), address)
	if err != nil {
		t.Error(err)
	}
	return landed
}

// printedAddress is the address a sign-in printed for the user to open.
func printedAddress(out string) string {
	for _, line := range strings.Split(out, "\n") {
		if s := strings.TrimSpace(line); strings.HasPrefix(s, "http") {
			return s
		}
	}
	return ""
}

func TestSignInLoopback(t *testing.T) {
	f := oauthtest.NewServer(t)
	srv, err := Discover(t.Context(), nil, serverURL(t, f))
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	s := SignIn{Server: srv, DeviceID: strings.Repeat("a", 32), Out: &out, OpenBrowser: oauthtest.Browser,
		// No input to paste from, as under a service manager: the browser
		// still signs in.
		Paste: func(context.Context) (string, error) { return "", io.EOF },
	}
	c, err := s.Run(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if c.AccessToken != f.Access()[0] || c.ClientID != "cli" || c.TokenEndpoint != srv.TokenEndpoint || c.Resource != srv.Resource {
		t.Errorf("credential = %+v", c)
	}
	if d := time.Until(c.Expiry); d < 59*time.Minute || d > time.Hour {
		t.Errorf("expires in %v, want an hour", d)
	}
	if f.Device(c.RefreshToken) != strings.Repeat("a", 32) {
		t.Errorf("the Grant isn't tied to the Device")
	}
}

// TestSignInPage checks the page the browser ends on, whether or not the
// sign-in worked: it follows the browser's light or dark setting, names the
// logo once, and runs and fetches nothing.
func TestSignInPage(t *testing.T) {
	logo := func(file string) string {
		b, err := os.ReadFile("../../../docs/brand/lockups/" + file)
		if err != nil {
			t.Fatal(err)
		}
		return "data:image/svg+xml;base64," + base64.StdEncoding.EncodeToString(b)
	}
	light, dark := logo("flarefs-horizontal.svg"), logo("flarefs-horizontal-reversed-transparent.svg")
	for _, tt := range []struct {
		name, refusal, heading string
	}{
		{name: "signed in", heading: "You're signed in"},
		{name: "refused", refusal: "access_denied", heading: "The sign-in didn't finish"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := oauthtest.NewServer(t)
			if tt.refusal != "" {
				f.FailAuthorize(tt.refusal)
			}
			srv, err := Discover(t.Context(), nil, serverURL(t, f))
			if err != nil {
				t.Fatal(err)
			}
			type answer struct {
				header http.Header
				body   string
				err    error
			}
			answers := make(chan answer, 1)
			var out bytes.Buffer
			_, err = SignIn{Server: srv, DeviceID: strings.Repeat("e", 32), Out: &out,
				OpenBrowser: func(_ context.Context, address string) error {
					go func() {
						resp, err := http.Get(address)
						if err != nil {
							answers <- answer{err: err}
							return
						}
						b, err := io.ReadAll(resp.Body)
						_ = resp.Body.Close()
						answers <- answer{resp.Header, string(b), err}
					}()
					return nil
				},
			}.Run(t.Context())
			if (err != nil) != (tt.refusal != "") {
				t.Fatalf("Run = %v", err)
			}
			a := <-answers
			if a.err != nil {
				t.Fatal(a.err)
			}
			// html/template writes + as an entity in an attribute.
			page := html.UnescapeString(a.body)
			for what, want := range map[string]string{
				"the heading":             "<h1>" + tt.heading + "</h1>",
				"both colour schemes":     "color-scheme:light dark",
				"the dark palette":        "@media (prefers-color-scheme:dark){:root{--page:#0f1829;--raised:#18243c;--ink:#eef2f9}}",
				"the page's colours":      "body{margin:0;background:var(--page);color:var(--ink);",
				"the box's colour":        "padding:2rem;background:var(--raised);",
				"the logo":                `<img src="` + light + `" alt="FlareFS">`,
				"the logo on a dark page": `<source media="(prefers-color-scheme: dark)" srcset="` + dark + `">`,
			} {
				if !strings.Contains(page, want) {
					t.Errorf("the page lacks %s: %q", what, want)
				}
			}
			// An inline logo would be announced by its own title as well.
			for _, no := range []string{"<svg", "<script", "http:", "https:"} {
				if strings.Contains(page, no) {
					t.Errorf("the page has %q", no)
				}
			}
			_, nonce, _ := strings.Cut(page, `<style nonce="`)
			nonce, _, _ = strings.Cut(nonce, `"`)
			want := "default-src 'none'; style-src 'nonce-" + nonce + "'; img-src data:; form-action 'none'; frame-ancestors 'none'; base-uri 'none'"
			if got := a.header.Get("Content-Security-Policy"); nonce == "" || got != want {
				t.Errorf("the security policy = %q, want %q", got, want)
			}
		})
	}
}

func TestSignInPaste(t *testing.T) {
	f := oauthtest.NewServer(t)
	srv, err := Discover(t.Context(), nil, serverURL(t, f))
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name string
		// paste turns the address the browser ended on into what's pasted.
		paste   func(landed string) string
		browser func(context.Context, string) error
		wantErr string
	}{
		{name: "no browser", paste: func(landed string) string { return landed + "\n" }},
		{
			name:    "the browser can't be opened",
			paste:   func(landed string) string { return "  " + landed + "  \n" },
			browser: func(context.Context, string) error { return errors.New("no display") },
		},
		{
			// An opener that starts but shows no browser.
			name:    "the browser doesn't open",
			paste:   func(landed string) string { return landed + "\n" },
			browser: func(context.Context, string) error { return nil },
		},
		{
			name: "another sign-in's address",
			paste: func(landed string) string {
				u, _ := url.Parse(landed)
				q := u.Query()
				q.Set("state", "someone-elses")
				u.RawQuery = q.Encode()
				return u.String()
			},
			wantErr: "another sign-in",
		},
		{name: "not an address", paste: func(string) string { return "yes" }, wantErr: "isn't the address"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var out bytes.Buffer
			s := SignIn{Server: srv, DeviceID: strings.Repeat("b", 32), Out: &out, OpenBrowser: tt.browser,
				Paste: func(context.Context) (string, error) {
					return tt.paste(landing(t, printedAddress(out.String()))), nil
				},
			}
			c, err := s.Run(t.Context())
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("Run = %v, want an error saying %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if c.AccessToken == "" || c.RefreshToken == "" {
				t.Errorf("credential = %+v", c)
			}
			if !strings.Contains(out.String(), "paste") {
				t.Errorf("the instructions don't ask for the address: %q", out.String())
			}
		})
	}
}

func TestSignInIgnoresAnotherState(t *testing.T) {
	f := oauthtest.NewServer(t)
	srv, err := Discover(t.Context(), nil, serverURL(t, f))
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	s := SignIn{Server: srv, DeviceID: strings.Repeat("c", 32), Out: &out,
		OpenBrowser: func(ctx context.Context, address string) error {
			go func() {
				landed := landing(t, address)
				u, _ := url.Parse(landed)
				// A request with another state is turned away, and the
				// sign-in waits for its own.
				forged := *u
				q := forged.Query()
				q.Set("state", "forged")
				q.Set("code", "forged")
				forged.RawQuery = q.Encode()
				resp, err := http.Get(forged.String())
				if err != nil {
					t.Error(err)
					return
				}
				_ = resp.Body.Close()
				if resp.StatusCode != http.StatusBadRequest {
					t.Errorf("a forged callback = %s, want 400", resp.Status)
				}
				resp, err = http.Get(landed)
				if err == nil {
					_ = resp.Body.Close()
				}
			}()
			return nil
		},
	}
	if _, err := s.Run(t.Context()); err != nil {
		t.Fatal(err)
	}
}

func TestSignInRefused(t *testing.T) {
	f := oauthtest.NewServer(t)
	f.FailAuthorize("access_denied")
	srv, err := Discover(t.Context(), nil, serverURL(t, f))
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	_, err = SignIn{Server: srv, DeviceID: strings.Repeat("d", 32), Out: &out, OpenBrowser: oauthtest.Browser}.Run(t.Context())
	var oe *Error
	if !errors.As(err, &oe) || oe.Code != "access_denied" {
		t.Errorf("Run = %v, want access_denied", err)
	}
}

func TestSignInCancelled(t *testing.T) {
	f := oauthtest.NewServer(t)
	srv, err := Discover(t.Context(), nil, serverURL(t, f))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	var out bytes.Buffer
	_, err = SignIn{Server: srv, Out: &out, OpenBrowser: func(context.Context, string) error { cancel(); return nil }}.Run(ctx)
	if !errors.Is(err, context.Canceled) {
		t.Errorf("Run = %v, want it cancelled", err)
	}
}

func TestCheckEndpoint(t *testing.T) {
	tests := []struct {
		url string
		ok  bool
	}{
		{url: "https://flarefs.example.com/token", ok: true},
		{url: "http://127.0.0.1:8787/token", ok: true},
		{url: "http://127.1.2.3/token", ok: true},
		{url: "http://[::1]:8787/token", ok: true},
		{url: "http://localhost:8787/token", ok: true},
		{url: "http://flarefs.example.com/token"},
		// Names that only look like loopback addresses.
		{url: "http://127.files.example/token"},
		{url: "http://127.0.0.1.example/token"},
		{url: "http://192.168.1.2/token"},
		{url: "/token"},
	}
	for _, tt := range tests {
		t.Run(tt.url, func(t *testing.T) {
			if err := checkEndpoint(tt.url); (err == nil) != tt.ok {
				t.Errorf("checkEndpoint = %v, want ok %v", err, tt.ok)
			}
		})
	}
}

func TestCredentialEncoding(t *testing.T) {
	c := Credential{ClientID: "cli", TokenEndpoint: "https://flarefs.example.com/oauth/token", Resource: "https://flarefs.example.com/v1",
		AccessToken: "u:g:a", RefreshToken: "u:g:r", Expiry: time.Date(2026, 12, 12, 1, 2, 3, 0, time.UTC)}
	got, err := Decode(c.Encode())
	if err != nil {
		t.Fatal(err)
	}
	if got != c {
		t.Errorf("Decode(Encode(c)) = %+v, want %+v", got, c)
	}
	tests := []struct {
		name, stored string
		notOAuth     bool
	}{
		{name: "a shared token", stored: strings.Repeat("x", 64), notOAuth: true},
		{name: "not JSON", stored: "{nope"},
		{name: "another type", stored: `{"type":"other"}`},
		{name: "no tokens", stored: `{"type":"oauth","client_id":"cli","resource":"r","token_endpoint":"https://x/t","expiry":"2026-12-12T00:00:00Z"}`},
		{name: "a token endpoint over http", stored: strings.Replace(c.Encode(), "https://", "http://", 1)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Decode(tt.stored)
			if err == nil || errors.Is(err, ErrNotOAuth) != tt.notOAuth {
				t.Errorf("Decode = %v, want an error (not OAuth: %v)", err, tt.notOAuth)
			}
		})
	}
}

func TestRevoke(t *testing.T) {
	f := oauthtest.NewServer(t)
	f.Grant("refresh-x", "device")
	c := Credential{ClientID: oauthtest.ClientID, RefreshToken: "refresh-x"}
	if err := Revoke(t.Context(), nil, f.URL+"/token", c); err != nil {
		t.Fatal(err)
	}
	if r := f.Revoked(); len(r) != 1 || r[0] != "refresh-x" || f.Device("refresh-x") != "" {
		t.Errorf("revoked %v", r)
	}
}

// TestBrandMatches checks the built-in copies of the brand's files against
// docs/brand/.
func TestBrandMatches(t *testing.T) {
	for embedded, original := range map[string]string{
		"brand/favicon.svg":                                 "../../../docs/brand/web/favicon.svg",
		"brand/flarefs-horizontal.svg":                      "../../../docs/brand/lockups/flarefs-horizontal.svg",
		"brand/flarefs-horizontal-reversed-transparent.svg": "../../../docs/brand/lockups/flarefs-horizontal-reversed-transparent.svg",
	} {
		a, err := os.ReadFile(embedded)
		if err != nil {
			t.Fatal(err)
		}
		b, err := os.ReadFile(original)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(a, b) {
			t.Errorf("%s differs from %s: copy it again", embedded, original)
		}
	}
}
