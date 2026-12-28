package oauth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/andrewheberle/flarefs/client/internal/printable"
	"github.com/andrewheberle/flarefs/client/internal/tracing"
)

// callbackPath is the loopback address's path, which the command line's
// client is registered with; any port is allowed (RFC 8252 §7.3).
const callbackPath = "/callback"

// shutdownTimeout bounds how long the loopback server waits to finish
// sending its page once the sign-in has its answer.
const shutdownTimeout = 5 * time.Second

// SignIn signs in through a FlareFS server's OAuth server with the
// authorization code flow and PKCE (RFC 7636), received on a loopback
// address (RFC 8252). With no browser, the user opens the address it prints,
// and pastes back the address the browser ended on.
type SignIn struct {
	// Server is the OAuth server, as [Discover] found it.
	Server Server
	// DeviceID ties the Grant to this Device (ADR 0034).
	DeviceID string
	// Client makes the requests to the OAuth server; nil means one of its
	// own, which follows no redirects.
	Client *http.Client
	// OpenBrowser opens an address in the user's browser. If it's nil or
	// fails, the address is printed for the user to open, and the address
	// the browser ends on is read with Paste.
	OpenBrowser func(ctx context.Context, address string) error
	// Paste reads a line the user pastes. Nil means nothing can be pasted,
	// and the sign-in ends only at the loopback address.
	Paste func(ctx context.Context) (string, error)
	// Out is where the instructions go.
	Out io.Writer
}

// answer is what the browser brought back: the code, or why there's none.
type answer struct {
	code string
	err  error
}

// Run signs in and returns the tokens. It returns once ctx is cancelled,
// as by Ctrl-C.
func (s SignIn) Run(ctx context.Context) (_ Credential, err error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return Credential{}, fmt.Errorf("listening on a loopback address for the sign-in: %w", err)
	}
	redirect := fmt.Sprintf("http://127.0.0.1:%d%s", ln.Addr().(*net.TCPAddr).Port, callbackPath)
	verifier := randomString(32)
	state := randomString(16)
	sum := sha256.Sum256([]byte(verifier))
	q := url.Values{
		"response_type":         {"code"},
		"client_id":             {s.Server.ClientID},
		"redirect_uri":          {redirect},
		"code_challenge":        {base64.RawURLEncoding.EncodeToString(sum[:])},
		"code_challenge_method": {"S256"},
		"state":                 {state},
		"resource":              {s.Server.Resource},
		"device_id":             {s.DeviceID},
	}
	address := s.Server.AuthorizationEndpoint + "?" + q.Encode()

	answers := make(chan answer, 1)
	srv := &http.Server{
		Handler:           s.callback(state, answers),
		ReadHeaderTimeout: 10 * time.Second,
	}
	go func() { _ = srv.Serve(ln) }()
	defer func() {
		// Lets the browser have its page before the command ends.
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), shutdownTimeout)
		defer cancel()
		_ = srv.Shutdown(ctx)
	}()

	// The address can be pasted back even when a browser opens, as an
	// opener can start and still fail to show one.
	var pasted <-chan answer
	if s.OpenBrowser != nil && s.OpenBrowser(ctx, address) == nil {
		_, _ = fmt.Fprintf(s.Out, "Signing in in your browser. If it didn't open, go to:\n\n  %s\n\n", printable.Line(address))
		if s.Paste != nil {
			_, _ = fmt.Fprint(s.Out, "Then paste here the address the browser ends on.\nAddress: ")
			pasted = s.readPasted(ctx, state, true)
		}
	} else {
		_, _ = fmt.Fprintf(s.Out, "To sign in, open this address in a browser:\n\n  %s\n\n", printable.Line(address))
		if s.Paste != nil {
			_, _ = fmt.Fprint(s.Out, "Then paste here the address the browser ends on. It may say it can't connect; that's expected.\nAddress: ")
			pasted = s.readPasted(ctx, state, false)
		}
	}
	var a answer
	select {
	case a = <-answers:
	case a = <-pasted:
	case <-ctx.Done():
		return Credential{}, ctx.Err()
	}
	if a.err != nil {
		return Credential{}, a.err
	}
	return s.exchange(ctx, a.code, redirect, verifier)
}

// callback answers the loopback address, sending the first answer for this
// sign-in to answers. A request without the sign-in's state isn't one, as
// any program on this machine can reach the address, so it's turned away
// and the sign-in waits on.
func (s SignIn) callback(state string, answers chan<- answer) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != callbackPath || r.Method != http.MethodGet {
			http.NotFound(w, r)
			return
		}
		a, ok := s.read(r.URL.Query(), state)
		if !ok {
			writePage(w, http.StatusBadRequest, "This isn't the sign-in you started",
				"This page doesn't belong to the sign-in the flarefs command is waiting for. Start the sign-in again from the command line.")
			return
		}
		select {
		case answers <- a:
		default:
			// The sign-in already has its answer.
		}
		if a.err != nil {
			writePage(w, http.StatusOK, "The sign-in didn't finish", a.err.Error()+". Go back to the command line to try again.")
			return
		}
		writePage(w, http.StatusOK, "You're signed in", "FlareFS has your sign-in. You can close this tab and go back to the command line.")
	})
}

// readPasted reads the address the user pastes, and sends what it brings
// back. If optional, as while a browser signs in, failing to read one, as
// when there's no input, sends nothing, leaving the browser to answer.
func (s SignIn) readPasted(ctx context.Context, state string, optional bool) <-chan answer {
	out := make(chan answer, 1)
	go func() {
		line, err := s.Paste(ctx)
		if err != nil {
			if !optional {
				out <- answer{err: fmt.Errorf("reading the address: %w", err)}
			}
			return
		}
		u, err := url.Parse(strings.TrimSpace(line))
		if err != nil || u.RawQuery == "" {
			out <- answer{err: errors.New("that isn't the address the browser ended on: it should start with " +
				"http://127.0.0.1 and have the sign-in's code in it")}
			return
		}
		a, ok := s.read(u.Query(), state)
		if !ok {
			a = answer{err: errors.New("that address is from another sign-in: start again, and paste the address this one ends on")}
		}
		out <- a
	}()
	return out
}

// read reads the redirect's parameters, and reports false if they aren't
// for this sign-in: their state is another's, or they name another issuer
// (RFC 9207).
func (s SignIn) read(q url.Values, state string) (answer, bool) {
	if q.Get("state") != state {
		return answer{}, false
	}
	if iss := q.Get("iss"); iss != "" && iss != s.Server.Issuer {
		return answer{}, false
	}
	if code := q.Get("error"); code != "" {
		return answer{err: &Error{Code: code, Description: q.Get("error_description")}}, true
	}
	code := q.Get("code")
	if code == "" {
		return answer{err: errors.New("the OAuth server sent no code")}, true
	}
	return answer{code: code}, true
}

// exchange exchanges the code for tokens.
func (s SignIn) exchange(ctx context.Context, code, redirect, verifier string) (_ Credential, err error) {
	ctx, span := tracing.Start(ctx, "oauth exchange")
	defer tracing.End(span, &err)
	form := url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {code},
		"redirect_uri":  {redirect},
		"client_id":     {s.Server.ClientID},
		"code_verifier": {verifier},
		"resource":      {s.Server.Resource},
	}
	t, expiry, err := requestTokens(ctx, s.Client, s.Server.TokenEndpoint, form, time.Now())
	if err != nil {
		return Credential{}, fmt.Errorf("finishing the sign-in: %w", err)
	}
	return Credential{
		ClientID:      s.Server.ClientID,
		TokenEndpoint: s.Server.TokenEndpoint,
		Resource:      s.Server.Resource,
		AccessToken:   t.AccessToken,
		RefreshToken:  t.RefreshToken,
		Expiry:        expiry,
	}, nil
}

// randomString returns n random bytes in base64url, as PKCE's verifier and
// the state are.
func randomString(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}
