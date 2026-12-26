package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/url"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	flarefsv1 "github.com/andrewheberle/flarefs/client/internal/gen/flarefs/v1"
	"github.com/andrewheberle/flarefs/client/internal/session"
	"github.com/andrewheberle/flarefs/client/internal/tracing"
	"google.golang.org/protobuf/proto"
)

// holdersServer answers the calls the holders command makes, for the entry
// with ID 12 at "Docs/books.db", and records their kinds.
type holdersServer struct {
	kind    flarefsv1.Kind
	holders []*flarefsv1.Holder
	// lookupErr and listErr, if set, are what the calls fail with.
	lookupErr, listErr error

	calls  []string
	listed uint64
}

func (s *holdersServer) Call(_ context.Context, msg *flarefsv1.ClientMessage) (*flarefsv1.Reply, error) {
	s.calls = append(s.calls, session.CallKind(msg))
	switch c := msg.GetCall().(type) {
	case *flarefsv1.ClientMessage_Lookup:
		if s.lookupErr != nil {
			return nil, s.lookupErr
		}
		return &flarefsv1.Reply{Result: &flarefsv1.Reply_Lookup{Lookup: &flarefsv1.LookupResult{Entry: &flarefsv1.Entry{
			Id: 12, Parent: 3, Name: "books.db", Kind: s.kind,
		}}}}, nil
	case *flarefsv1.ClientMessage_ListHolders:
		s.listed = c.ListHolders.GetId()
		if s.listErr != nil {
			return nil, s.listErr
		}
		return &flarefsv1.Reply{Result: &flarefsv1.Reply_ListHolders{ListHolders: &flarefsv1.ListHoldersResult{Holders: s.holders}}}, nil
	default:
		return nil, errors.New("unexpected call " + session.CallKind(msg))
	}
}

func TestRunHolders(t *testing.T) {
	tests := []struct {
		name    string
		holders []*flarefsv1.Holder
		want    string
	}{
		{
			name: "none",
			want: "No one has Docs/books.db open in a way that stops others using it\n",
		},
		{
			name: "one line for each Handle, oldest first",
			holders: []*flarefsv1.Holder{
				{Principal: "alice@example.com", Machine: "desk-1", Access: &flarefsv1.Access{Read: true, Write: true}},
				{Principal: "bob@example.com", Machine: "laptop", Access: &flarefsv1.Access{Read: true}},
				{Principal: "bob@example.com", Machine: "laptop", Access: &flarefsv1.Access{Delete: true}},
				{Principal: "svc:ci", Machine: "runner", Access: &flarefsv1.Access{Write: true}},
			},
			want: "" +
				"WHO                MACHINE  OPEN FOR\n" +
				"alice@example.com  desk-1   writing\n" +
				"bob@example.com    laptop   reading\n" +
				"bob@example.com    laptop   deleting\n" +
				"svc:ci             runner   writing\n",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := &holdersServer{kind: flarefsv1.Kind_KIND_FILE, holders: tt.holders}
			var out bytes.Buffer
			if err := runHolders(t.Context(), s, []string{"Docs", "books.db"}, &out); err != nil {
				t.Fatal(err)
			}
			if out.String() != tt.want {
				t.Errorf("printed\n%s\nwant\n%s", out.String(), tt.want)
			}
			if want := []string{"lookup", "list_holders"}; !slices.Equal(s.calls, want) || s.listed != 12 {
				t.Errorf("calls %v for file %d, want %v for 12", s.calls, s.listed, want)
			}
		})
	}
}

func TestRunHoldersFails(t *testing.T) {
	refused := func(code flarefsv1.Code) error { return &session.RefusalError{Code: code} }
	tests := []struct {
		name    string
		server  holdersServer
		wantErr string
	}{
		{name: "no such file", server: holdersServer{lookupErr: refused(flarefsv1.Code_CODE_NOT_FOUND)}, wantErr: "there's no file \"Docs/books.db\" on the Volume"},
		{name: "no such folder on the path", server: holdersServer{lookupErr: refused(flarefsv1.Code_CODE_PATH_NOT_FOUND)}, wantErr: "there's no file \"Docs/books.db\" on the Volume"},
		{name: "a lookup that fails otherwise", server: holdersServer{lookupErr: session.ErrConnectionLost}, wantErr: `looking up "Docs/books.db"`},
		{name: "a folder", server: holdersServer{kind: flarefsv1.Kind_KIND_FOLDER}, wantErr: `"Docs/books.db" is a folder`},
		{name: "gone since the lookup", server: holdersServer{kind: flarefsv1.Kind_KIND_FILE, listErr: refused(flarefsv1.Code_CODE_NOT_FOUND)}, wantErr: "deleted or replaced just now"},
		{name: "a listing that fails otherwise", server: holdersServer{kind: flarefsv1.Kind_KIND_FILE, listErr: session.ErrConnectionLost}, wantErr: "listing who has \"Docs/books.db\" open"},
	}
	// As the command does.
	names := tracing.Names()
	tracing.SetNames(true)
	t.Cleanup(func() { tracing.SetNames(names) })
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var out bytes.Buffer
			err := runHolders(t.Context(), &tt.server, []string{"Docs", "books.db"}, &out)
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("err = %v, want one mentioning %q", err, tt.wantErr)
			}
			if out.Len() != 0 {
				t.Errorf("printed %q, want nothing", out.String())
			}
		})
	}
}

// TestPrintHoldersReportsAFailedWrite checks that output that can't be
// written is an error, with holders and without.
func TestPrintHoldersReportsAFailedWrite(t *testing.T) {
	for _, holders := range [][]*flarefsv1.Holder{nil, {{Principal: "alice@example.com", Machine: "desk-1"}}} {
		r, w := io.Pipe()
		_ = r.Close()
		if err := printHolders(w, "a.txt", holders); !errors.Is(err, io.ErrClosedPipe) {
			t.Errorf("with %d holders, err = %v, want io.ErrClosedPipe", len(holders), err)
		}
	}
}

func TestNewHoldersConfig(t *testing.T) {
	const server = "https://flarefs.example.com"
	tests := []struct {
		name     string
		args     []string
		signedIn bool
		wantPath []string
		wantErr  string
	}{
		{name: "a path with either separator", args: []string{server, "home", `Docs\2026/books.db`}, signedIn: true, wantPath: []string{"Docs", "2026", "books.db"}},
		{name: "no path", args: []string{server, "home"}, signedIn: true, wantErr: "got 2 arguments"},
		{name: "the Volume's root", args: []string{server, "home", "/"}, signedIn: true, wantErr: "names no file"},
		{name: "a bad volume ID", args: []string{server, "Home", "a"}, signedIn: true, wantErr: "volume ID"},
		{name: "a bad server URL", args: []string{"ftp://flarefs.example.com", "home", "a"}, signedIn: true, wantErr: "server"},
		{name: "plain HTTP to another machine", args: []string{"http://flarefs.example.com", "home", "a"}, signedIn: true, wantErr: "must start with https://, as http://"},
		// Refused before the credentials are read, so not for lacking them.
		{name: "plain HTTP, not signed in", args: []string{"http://192.0.2.1:8787", "home", "a"}, wantErr: "must start with https://, as http://"},
		{name: "plain HTTP to this machine", args: []string{"http://127.0.0.1:8787", "home", "a"}, signedIn: true, wantPath: []string{"a"}},
		{name: "not signed in", args: []string{server, "home", "a"}, wantErr: "flarefs login"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := newHoldersConfig(tt.args, holdersFlags{}, fakeEnv(tt.signedIn, &bytes.Buffer{}))
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("err = %v, want one mentioning %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got.server.String() != tt.args[0] || got.volume != "home" || !slices.Equal(got.path, tt.wantPath) || got.creds.signIn == nil {
				t.Errorf("got %+v, want %v on home at %s, with the sign-in", got, tt.wantPath, tt.args[0])
			}
		})
	}
}

// keptDialer is a helloDialer that keeps the connections it makes, so a test
// can drop them, and counts the lookups they're sent.
type keptDialer struct {
	helloDialer
	made    chan session.Transport
	lookups atomic.Int32
	// held, if it's set, has the first connection leave lookups
	// unanswered, and is sent on as each one arrives.
	held chan struct{}
	// dials counts the connections made, to tell the first.
	dials atomic.Int32
}

func (d *keptDialer) Dial(ctx context.Context) (session.Transport, error) {
	t, err := d.helloDialer.Dial(ctx)
	if err != nil {
		return t, err
	}
	kt := &keptTransport{helloTransport: t.(*helloTransport), kept: d, hold: d.held != nil && d.dials.Add(1) == 1}
	d.made <- kt
	return kt, nil
}

// keptTransport is a keptDialer's connection.
type keptTransport struct {
	*helloTransport
	kept *keptDialer
	// hold is whether lookups go unanswered.
	hold bool
}

func (t *keptTransport) Write(ctx context.Context, b []byte) error {
	var m flarefsv1.ClientMessage
	if err := proto.Unmarshal(b, &m); err != nil {
		return err
	}
	if m.GetLookup() != nil {
		// A closed connection refuses the lookup, so it doesn't reach the
		// server and isn't counted.
		if t.isClosed() {
			return errors.New("closed")
		}
		t.kept.lookups.Add(1)
		if t.hold {
			t.kept.held <- struct{}{}
			return nil
		}
	}
	return t.helloTransport.Write(ctx, b)
}

// TestOpenSessionStopsAtARollback checks that a command's calls carry on over
// a dropped connection, but not once the Volume's Incarnation has changed, as
// the IDs they carry may then be other files' (ADR 0027).
func TestOpenSessionStopsAtARollback(t *testing.T) {
	for _, tt := range []struct {
		name, after string
		// midCall is whether the connection drops after the lookup has
		// reached the server, but before its answer, rather than before
		// the lookup is sent.
		midCall bool
		want    error
		// lookups is how many times the lookup reaches the server.
		lookups int32
	}{
		{name: "the same Incarnation", after: "one", lookups: 1},
		{name: "another Incarnation", after: "two", want: errRolledBack, lookups: 0},
		{name: "the same Incarnation, mid-call", after: "one", midCall: true, lookups: 2},
		{name: "another Incarnation, mid-call", after: "two", midCall: true, want: errRolledBack, lookups: 1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			d := &keptDialer{made: make(chan session.Transport, 10)}
			if tt.midCall {
				d.held = make(chan struct{}, 1)
			}
			d.incarnation.Store("one")
			env := fakeEnv(true, &bytes.Buffer{})
			env.newDialer = func(mountConfig) session.Dialer { return d }
			ctx, stop := context.WithCancelCause(t.Context())
			defer stop(nil)
			s, err := openSession(ctx, stop, &url.URL{Scheme: "https", Host: "flarefs.example.com"}, "home", credentials{}, env)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = s.Close() }()

			first := <-d.made
			drop := func() {
				d.incarnation.Store(tt.after)
				_ = first.Close()
			}
			if !tt.midCall {
				drop()
			}
			done := make(chan error, 1)
			go func() {
				// A lookup is sent again on the next connection if this
				// one's gone, or goes before its answer.
				_, err := s.Call(ctx, &flarefsv1.ClientMessage{Call: &flarefsv1.ClientMessage_Lookup{Lookup: &flarefsv1.Lookup{Path: []string{"a.txt"}}}})
				done <- err
			}()
			if tt.midCall {
				<-d.held
				drop()
			}
			if err := rolledBack(ctx, <-done); !errors.Is(err, tt.want) {
				t.Errorf("after the drop, err = %v, want %v", err, tt.want)
			}
			if n := d.lookups.Load(); n != tt.lookups {
				t.Errorf("the lookup reached the server %d times, want %d", n, tt.lookups)
			}
		})
	}
}
