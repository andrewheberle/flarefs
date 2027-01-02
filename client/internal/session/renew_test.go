package session

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
	"google.golang.org/protobuf/proto"

	flarefsv1 "github.com/andrewheberle/flarefs/client/internal/gen/flarefs/v1"
)

// settableTokens is a TokenSource whose token a test sets as it goes. Refresh gives a new
// token unless refreshErr is set.
type settableTokens struct {
	mu         sync.Mutex
	token      string
	err        error
	refreshErr error
	refreshes  int
}

func (f *settableTokens) Token(context.Context) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return "", f.err
	}
	return f.token, nil
}

func (f *settableTokens) Refresh(_ context.Context, refused string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.refreshes++
	if f.refreshErr != nil {
		return "", f.refreshErr
	}
	f.token = fmt.Sprintf("%s-refreshed", refused)
	return f.token, nil
}

func (f *settableTokens) set(token string, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.token, f.err = token, err
}

// renewServer answers each Renew with result, and each Lookup with an Entry, after refusing the first expired Lookups with
// CODE_SIGN_IN_EXPIRED.
type renewServer struct {
	result *flarefsv1.RenewResult
	// withheld, if set, is pushed ahead of each Renew's answer.
	withheld *flarefsv1.Change
	// expired is how many Lookups to refuse first.
	expired atomic.Int32
	// close4401, if set, closes the connection with 4401 instead of
	// answering a Renew.
	close4401 bool
	// server is the fake server whose connections hand calls to onCall.
	server *fakeServer
	// replied is closed once a Renew is answered. The fake handles each
	// message on a goroutine of its own, so a call written after a Renew
	// waits for it, to be answered in order, as the server answers.
	replied     chan struct{}
	repliedOnce sync.Once
}

func (r *renewServer) onCall(c *fakeConn, m *flarefsv1.ClientMessage) {
	if renew := m.GetRenew(); renew != nil {
		if r.close4401 {
			c.closeWith(websocket.CloseError{Code: signInEnded, Reason: "the sign-in has ended"})
			return
		}
		if r.withheld != nil {
			c.push(r.withheld)
		}
		result := proto.CloneOf(r.result)
		r.server.mu.Lock()
		if at := r.server.expiresLocked(); at != nil {
			result.ExpiresMs = at
		}
		r.server.mu.Unlock()
		c.reply(&flarefsv1.Reply{Id: m.GetId(), Result: &flarefsv1.Reply_Renew{Renew: result}})
		r.repliedOnce.Do(func() { close(r.replied) })
		return
	}
	if !r.close4401 && slices.Contains(c.server.writtenKinds(), "renew") {
		select {
		case <-r.replied:
		case <-c.closed:
			return
		}
	}
	if m.GetLookup() == nil {
		c.reply(&flarefsv1.Reply{Id: m.GetId()})
		return
	}
	if r.expired.Add(-1) >= 0 {
		c.reply(&flarefsv1.Reply{Id: m.GetId(), Result: &flarefsv1.Reply_Error{Error: &flarefsv1.Error{Code: flarefsv1.Code_CODE_SIGN_IN_EXPIRED}}})
		return
	}
	answerLookups(c, m)
}

// renewedWith returns the credential of each Renew, in the order the
// client wrote them.
func (r *renewServer) renewedWith() []string {
	return r.server.writtenRenews()
}

// renewSetup opens a Session that renews, with its token source, fake server
// and Renew answerer.
func renewSetup(t *testing.T, change func(*Config)) (*Session, *settableTokens, *fakeServer, *renewServer) {
	t.Helper()
	tokens := &settableTokens{token: "t1"}
	f := newFakeServer()
	r := &renewServer{result: &flarefsv1.RenewResult{}, server: f, replied: make(chan struct{})}
	f.tokens = tokens
	f.onCall = r.onCall
	cfg := testConfig(f)
	cfg.Tokens = tokens
	if change != nil {
		change(&cfg)
	}
	return open(t, cfg), tokens, f, r
}

func TestHelloSaysItRenewsWithATokenSource(t *testing.T) {
	for _, tt := range []struct {
		name   string
		tokens TokenSource
		want   bool
	}{
		{"with a token source", &settableTokens{token: "t1"}, true},
		{"without one", nil, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := newFakeServer()
			cfg := testConfig(f)
			cfg.Tokens = tt.tokens
			open(t, cfg)
			f.mu.Lock()
			got := f.hellos[0].GetRenewsSignIn()
			f.mu.Unlock()
			if got != tt.want {
				t.Errorf("renews_sign_in = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestRenewsAheadOfACallOnceTheTokenChanges(t *testing.T) {
	ctx := context.Background()
	s, tokens, f, r := renewSetup(t, nil)
	if _, err := s.Call(ctx, lookup("a")); err != nil {
		t.Fatal(err)
	}
	if got := f.writtenKinds(); !slices.Equal(got, []string{"lookup"}) {
		t.Fatalf("calls with the token it connected with = %v, want only the lookup", got)
	}

	tokens.set("t2", nil)
	if _, err := s.Call(ctx, lookup("b")); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Call(ctx, lookup("c")); err != nil {
		t.Fatal(err)
	}
	if got, want := f.writtenKinds(), []string{"lookup", "renew", "lookup", "lookup"}; !slices.Equal(got, want) {
		t.Errorf("calls = %v, want %v: one Renew, just ahead of the first call after the change", got, want)
	}
	if got := r.renewedWith(); !slices.Equal(got, []string{"t2"}) {
		t.Errorf("renewed with %v, want [t2]", got)
	}
	waitFor(t, func() bool { return s.Stats().Renewals.OK == 1 }, "the Renew counted as ok")
	if f.helloCount() != 1 {
		t.Errorf("%d Hellos, want 1: renewing doesn't reconnect", f.helloCount())
	}
}

func TestSendRenewsAhead(t *testing.T) {
	ctx := context.Background()
	s, tokens, f, _ := renewSetup(t, nil)
	tokens.set("t2", nil)
	wait, err := s.Send(ctx, lookup("a"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := wait(ctx); err != nil {
		t.Fatal(err)
	}
	if got, want := f.writtenKinds(), []string{"renew", "lookup"}; !slices.Equal(got, want) {
		t.Errorf("calls = %v, want %v", got, want)
	}
}

func TestIdleSessionSendsNothing(t *testing.T) {
	_, tokens, f, _ := renewSetup(t, nil)
	tokens.set("t2", nil)
	time.Sleep(50 * time.Millisecond)
	if got := f.writtenKinds(); len(got) != 0 {
		t.Errorf("an idle Session sent %v, want nothing: renewing waits for a call", got)
	}
}

func TestCallRefusedAsExpiredIsRenewedAndSentAgain(t *testing.T) {
	ctx := context.Background()
	s, tokens, f, r := renewSetup(t, nil)
	r.expired.Store(1)
	if _, err := s.Call(ctx, lookup("a")); err != nil {
		t.Fatalf("the call = %v, want it renewed and answered", err)
	}
	if got, want := f.writtenKinds(), []string{"lookup", "renew", "lookup"}; !slices.Equal(got, want) {
		t.Errorf("calls = %v, want %v", got, want)
	}
	// The token hadn't changed, so it was refreshed.
	if got := r.renewedWith(); !slices.Equal(got, []string{"t1-refreshed"}) {
		t.Errorf("renewed with %v, want the refreshed token", got)
	}
	tokens.mu.Lock()
	refreshes := tokens.refreshes
	tokens.mu.Unlock()
	if refreshes != 1 {
		t.Errorf("%d refreshes, want 1", refreshes)
	}
	if got := s.Stats().Renewals.Expired; got != 1 {
		t.Errorf("Renewals.Expired = %d, want 1", got)
	}
}

// TestSentMessageRefusedAsExpiredIsNotSentAgain checks that a message sent
// without waiting for its reply, refused as expired, renews the Session for
// what follows but isn't sent again, as a later message may have landed
// since and sending it again would undo that.
func TestSentMessageRefusedAsExpiredIsNotSentAgain(t *testing.T) {
	ctx := context.Background()
	s, _, f, r := renewSetup(t, nil)
	r.expired.Store(1)
	wait, err := s.Send(ctx, lookup("a"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := wait(ctx); !expiredRefusal(err) {
		t.Fatalf("the sent message = %v, want its CODE_SIGN_IN_EXPIRED refusal", err)
	}
	if got, want := f.writtenKinds(), []string{"lookup", "renew"}; !slices.Equal(got, want) {
		t.Errorf("calls = %v, want %v: renewed, not sent again", got, want)
	}
	if _, err := s.Call(ctx, lookup("b")); err != nil {
		t.Fatalf("the next call = %v, want it answered on the renewed Session", err)
	}
	if got := r.renewedWith(); !slices.Equal(got, []string{"t1-refreshed"}) {
		t.Errorf("renewed with %v, want the refreshed token once", got)
	}
}

// TestReleaseGoesThroughARenewalThatMayPass checks that a Release is sent
// when renewing fails for a reason that may pass, as the server answers it
// on an expired Session, and the Handle would otherwise stay locked.
func TestReleaseGoesThroughARenewalThatMayPass(t *testing.T) {
	ctx := context.Background()
	release := &flarefsv1.ClientMessage{Call: &flarefsv1.ClientMessage_Release{Release: &flarefsv1.Release{Handle: 7}}}
	for _, tt := range []struct {
		name string
		send bool
	}{
		{"through Call", false},
		{"through Send", true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s, tokens, f, _ := renewSetup(t, nil)
			tokens.set("", errors.New("the network is down"))
			var err error
			if tt.send {
				var wait func(context.Context) (*flarefsv1.Reply, error)
				if wait, err = s.Send(ctx, release); err == nil {
					_, err = wait(ctx)
				}
			} else {
				_, err = s.Call(ctx, release)
			}
			if err != nil {
				t.Fatalf("the Release = %v, want it sent and answered", err)
			}
			if got, want := f.writtenKinds(), []string{"release"}; !slices.Equal(got, want) {
				t.Errorf("calls = %v, want %v", got, want)
			}
		})
	}
}

func TestCallRefusedAsExpiredTwiceFails(t *testing.T) {
	s, _, f, r := renewSetup(t, nil)
	r.expired.Store(2)
	_, err := s.Call(context.Background(), lookup("a"))
	if !expiredRefusal(err) {
		t.Fatalf("the call = %v, want the second refusal: it's sent again only once", err)
	}
	if got, want := f.writtenKinds(), []string{"lookup", "renew", "lookup"}; !slices.Equal(got, want) {
		t.Errorf("calls = %v, want %v", got, want)
	}
}

func TestRefusedRenewalEndsTheSession(t *testing.T) {
	refused := fmt.Errorf("%w: the provider refused", ErrRejected)
	for _, tt := range []struct {
		name string
		// arrange sets up the refusal the Session meets at its next call.
		arrange func(*settableTokens, *renewServer)
	}{
		{"the token source refuses a renewal", func(tokens *settableTokens, _ *renewServer) { tokens.set("", refused) }},
		{"a service key the server says expired, which can't be renewed", func(tokens *settableTokens, r *renewServer) {
			tokens.refreshErr = refused
			r.expired.Store(1)
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s, tokens, f, r := renewSetup(t, nil)
			first := nextConn(t, f)
			tt.arrange(tokens, r)
			_, err := s.Call(context.Background(), lookup("a"))
			if !errors.Is(err, ErrRejected) {
				t.Fatalf("the call = %v, want ErrRejected", err)
			}
			if !first.closedNormally.Load() {
				t.Error("the connection wasn't closed with 1000, so the server would keep its Handles as after a drop")
			}
			if _, err := s.Call(context.Background(), lookup("b")); !errors.Is(err, ErrRejected) {
				t.Errorf("a later call = %v, want ErrRejected: the Session has ended", err)
			}
			time.Sleep(20 * time.Millisecond)
			if f.helloCount() != 1 {
				t.Errorf("%d Hellos, want 1: a Session whose sign-in has ended doesn't reconnect", f.helloCount())
			}
			if got := s.Stats().Renewals.Refused; got != 1 {
				t.Errorf("Renewals.Refused = %d, want 1", got)
			}
		})
	}
}

func TestRenewalThatMayPassFailsOnlyTheCall(t *testing.T) {
	s, tokens, f, _ := renewSetup(t, nil)
	tokens.set("", errors.New("the network is down"))
	if _, err := s.Call(context.Background(), lookup("a")); !errors.Is(err, ErrDisconnected) {
		t.Fatalf("the call = %v, want ErrDisconnected, as on a lost connection", err)
	}
	tokens.set("t2", nil)
	if _, err := s.Call(context.Background(), lookup("b")); err != nil {
		t.Fatalf("the next call = %v, want it renewed and answered", err)
	}
	if f.helloCount() != 1 {
		t.Errorf("%d Hellos, want 1", f.helloCount())
	}
}

func TestRenewResultAppliedBeforeTheCallBehindIt(t *testing.T) {
	var stale atomic.Bool
	var usage atomic.Pointer[Usage]
	size := uint64(1000)
	s, tokens, _, r := renewSetup(t, func(cfg *Config) {
		cfg.OnCachesStale = func() { stale.Store(true) }
		cfg.OnUsage = func(u Usage) { usage.Store(&u) }
	})
	r.result = &flarefsv1.RenewResult{CachesStale: true, Usage: &flarefsv1.Usage{Size: &size, Used: 400}}
	tokens.set("t2", nil)
	if _, err := s.Call(context.Background(), lookup("a")); err != nil {
		t.Fatal(err)
	}
	if !stale.Load() {
		t.Error("OnCachesStale wasn't called before the reply to the call behind the Renew")
	}
	if u := usage.Load(); u == nil || *u != (Usage{Limited: true, Size: 1000, Used: 400}) {
		t.Errorf("usage = %+v, want the RenewResult's", u)
	}
}

func TestChunkPassComesFromTheLastHelloOrRenew(t *testing.T) {
	tests := []struct {
		name string
		// passes has the server issue Chunk passes.
		passes               bool
		wantHello, wantRenew string
	}{
		{"issued", true, "pass-1", "renewed-pass"},
		{"none", false, "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s, tokens, _, r := renewSetup(t, func(cfg *Config) {
				// The Dialer is the fake server, which answers the Hello.
				cfg.Dialer.(*fakeServer).chunkPasses = tt.passes
			})
			if tt.passes {
				r.result = &flarefsv1.RenewResult{ChunkPass: "renewed-pass"}
			}
			if got := s.ChunkPass(); got != tt.wantHello {
				t.Errorf("after Hello, ChunkPass() = %q, want %q", got, tt.wantHello)
			}
			tokens.set("t2", nil)
			if _, err := s.Call(context.Background(), lookup("a")); err != nil {
				t.Fatal(err)
			}
			// The Renew's reply was handled before the reply to the call behind it.
			if got := s.ChunkPass(); got != tt.wantRenew {
				t.Errorf("after Renew, ChunkPass() = %q, want %q", got, tt.wantRenew)
			}
		})
	}
}

func TestRenewTheServerRefusesReconnects(t *testing.T) {
	s, tokens, f, r := renewSetup(t, nil)
	r.close4401 = true
	tokens.set("t2", nil)
	// The call behind the Renew is lost with the connection.
	_, _ = s.Call(context.Background(), &flarefsv1.ClientMessage{Call: &flarefsv1.ClientMessage_Release{Release: &flarefsv1.Release{Handle: 1}}})
	waitFor(t, func() bool { return s.Stats().Renewals.Refused == 1 }, "the refused Renew counted")
	waitFor(t, func() bool { return f.helloCount() == 2 }, "a reconnect, whose upgrade finds whether the sign-in has ended")
}

// waitFor waits up to 5 s for cond.
func waitFor(t *testing.T, cond func() bool, what string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// stalledTokens is a TokenSource whose first Token call gives slow, once
// release is closed, after closing entered; later calls give fast.
type stalledTokens struct {
	slow, fast string
	entered    chan struct{}
	release    chan struct{}
	calls      atomic.Int32
}

func (s *stalledTokens) Token(context.Context) (string, error) {
	if s.calls.Add(1) == 1 {
		close(s.entered)
		<-s.release
		return s.slow, nil
	}
	return s.fast, nil
}

func (s *stalledTokens) Refresh(context.Context, string) (string, error) {
	return "", errors.New("not refreshed")
}

// TestEarlierTokenIsNotSentAfterALaterOne checks that a call that took its
// token before another call did can't send it after the other's Renew,
// undoing it.
func TestEarlierTokenIsNotSentAfterALaterOne(t *testing.T) {
	ctx := context.Background()
	tokens := &stalledTokens{slow: "t2", fast: "t3", entered: make(chan struct{}), release: make(chan struct{})}
	s, _, _, r := renewSetup(t, func(c *Config) { c.Tokens = tokens })
	var wg sync.WaitGroup
	wg.Go(func() {
		if _, err := s.Call(ctx, lookup("a")); err != nil {
			t.Errorf("a: %v", err)
		}
	})
	<-tokens.entered
	wg.Go(func() {
		if _, err := s.Call(ctx, lookup("b")); err != nil {
			t.Errorf("b: %v", err)
		}
	})
	// Long enough for b's call to renew first, if it could.
	time.Sleep(50 * time.Millisecond)
	close(tokens.release)
	wg.Wait()
	if got, want := r.renewedWith(), []string{"t2", "t3"}; !slices.Equal(got, want) {
		t.Errorf("renewed with %v, want %v: the later token last", got, want)
	}
}

// TestUnansweredRenewDoesNotWaitForTheConnection checks that a Renew whose
// reply times out stops waiting, rather than wait for the connection, which
// is still open, to close.
func TestUnansweredRenewDoesNotWaitForTheConnection(t *testing.T) {
	ctx := context.Background()
	s, tokens, f, _ := renewSetup(t, func(c *Config) { c.ReplyTimeout = 50 * time.Millisecond })
	f.onCall = func(c *fakeConn, m *flarefsv1.ClientMessage) {
		if m.GetLookup() != nil {
			answerLookups(c, m)
		}
	}
	tokens.set("t2", nil)
	if _, err := s.Call(ctx, lookup("a")); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool {
		buf := make([]byte, 1<<20)
		return !strings.Contains(string(buf[:runtime.Stack(buf, true)]), "(*Session).renewWith.func")
	}, "the Renew's waiter to end")
}

// lockedTokens is a TokenSource whose Refresh waits for ctx to end, as one
// waiting for another process's lock on the credentials does. It closes
// entered as it starts waiting.
type lockedTokens struct {
	entered chan struct{}
}

func (lockedTokens) Token(context.Context) (string, error) { return "t1", nil }

func (l lockedTokens) Refresh(ctx context.Context, _ string) (string, error) {
	close(l.entered)
	<-ctx.Done()
	return "", ctx.Err()
}

// TestCloseEndsARenewalAfterASentMessage checks that the wait for a message
// sent without waiting, refused as expired, ends once the Session closes,
// even while its renewal waits for the credentials, as unmounting waits
// for it (ADR 0048).
func TestCloseEndsARenewalAfterASentMessage(t *testing.T) {
	ctx := context.Background()
	tokens := lockedTokens{entered: make(chan struct{})}
	s, _, _, r := renewSetup(t, func(c *Config) { c.Tokens = tokens })
	r.expired.Store(1)
	wait, err := s.Send(ctx, lookup("a"))
	if err != nil {
		t.Fatal(err)
	}
	waited := make(chan error, 1)
	go func() {
		_, err := wait(ctx)
		waited <- err
	}()
	<-tokens.entered
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-waited:
		if !expiredRefusal(err) {
			t.Errorf("the sent message = %v, want its CODE_SIGN_IN_EXPIRED refusal", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the wait for the sent message didn't end once the Session closed")
	}
}
