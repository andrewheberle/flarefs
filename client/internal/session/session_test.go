package session

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	flarefsv1 "github.com/andrewheberle/flarefs/client/internal/gen/flarefs/v1"
	"github.com/andrewheberle/flarefs/client/internal/tracing"
	"google.golang.org/protobuf/proto"
)

// fakeServer is a Dialer whose connections answer Hello by themselves and
// hand every other call to onCall.
type fakeServer struct {
	mu        sync.Mutex
	dials     int
	hellos    []*flarefsv1.Hello
	dialErr   error
	helloCode flarefsv1.Code
	onCall    func(c *fakeConn, m *flarefsv1.ClientMessage)
	conns     chan *fakeConn
	// written holds the path of each Lookup, in the order they were
	// written.
	written []string
	// renewed holds the credential of each Renew, in the order they were
	// written. Each message is handled on a goroutine of its own, so only
	// Write sees them in order.
	renewed []string
	// writeGate, if set, holds each write of a call other than Hello until
	// it's closed, after a send to writing. Like coder/websocket, a write
	// whose context is cancelled while it's held closes the connection.
	writeGate, writing chan struct{}
	// holdHello holds every Hello's write until its context is done, which
	// then closes the connection, as coder/websocket does.
	holdHello bool
	// calls counts the calls other than Hello that were written.
	calls int
	// sendsCacheKey answers a Hello carrying a device ID with a cache key
	// made from it, as a server since ADR 0024 does.
	sendsCacheKey bool
	// size, if set, is the Volume size each Hello gives, with used.
	size *uint64
	used uint64
	// usageAfterHello, if set, is pushed right after each Hello's reply.
	usageAfterHello *flarefsv1.Usage
	// incarnation is what each Hello is answered with.
	incarnation []byte
	// chunkPasses has each Hello answered with a Chunk pass naming its
	// connection, as a server with FLAREFS_CHUNK_PASS_KEY does.
	chunkPasses bool
	// deviceSettings are what each Hello is answered with.
	deviceSettings *flarefsv1.DeviceSettings
	// tokens, if set, gives each connection the token it was dialled with.
	tokens *settableTokens
	// kinds holds the kind of each call other than Hello that was written,
	// in order.
	kinds []string
	// resumes resumes a Session whose Hello names it with the secret its
	// last HelloResult gave, as a server since ADR 0040 does.
	resumes bool
	// log, if set, is the seq of the Volume's latest change, which each
	// Hello is answered with, as a server since ADR 0048 does. A Hello
	// with since_seq is sent ahead first, one message each.
	log   *uint64
	ahead [][]*flarefsv1.Change
	// cachesStale is what each Hello with since_seq is answered with.
	cachesStale bool
	// dropAhead drops the connection once ahead is sent, that many times.
	dropAhead int
	// ttl, if set, is how long after it each Hello and Renew says the sign-in
	// expires.
	ttl time.Duration
	// secrets holds the resume secret last given for each Session.
	secrets map[string][]byte
}

func (f *fakeServer) incarnationNow() []byte {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.incarnation
}

func (f *fakeServer) setIncarnation(inc string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.incarnation = []byte(inc)
}

// expiresLocked is when a sign-in given now expires. f.mu is held.
func (f *fakeServer) expiresLocked() *uint64 {
	if f.ttl == 0 {
		return nil
	}
	ms := uint64(time.Now().Add(f.ttl).UnixMilli())
	return &ms
}

// writtenKinds returns the kind of each call other than Hello written so
// far, in order.
func (f *fakeServer) writtenKinds() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.kinds)
}

// cacheKeyFor is the cache key the fake server gives the Device id.
func cacheKeyFor(id string) []byte {
	key := sha256.Sum256([]byte(id))
	return key[:]
}

func (f *fakeServer) writtenLookups() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.written)
}

// writtenRenews returns the credential of each Renew written so far, in
// order.
func (f *fakeServer) writtenRenews() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.renewed)
}

func newFakeServer() *fakeServer {
	return &fakeServer{conns: make(chan *fakeConn, 16)}
}

func (f *fakeServer) Dial(context.Context) (Transport, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.dialErr != nil {
		return nil, f.dialErr
	}
	f.dials++
	c := &fakeConn{server: f, n: f.dials, toClient: make(chan []byte, 64), closed: make(chan struct{})}
	if f.tokens != nil {
		c.credential, _ = f.tokens.Token(context.Background())
	}
	f.conns <- c
	return c, nil
}

func (f *fakeServer) setDialErr(err error) {
	f.mu.Lock()
	f.dialErr = err
	f.mu.Unlock()
}

func (f *fakeServer) helloCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.hellos)
}

// fakeConn is the client's end of one fake connection.
type fakeConn struct {
	server   *fakeServer
	n        int
	toClient chan []byte
	closed   chan struct{}
	once     sync.Once
	pingErr  atomic.Pointer[error]
	// stallPing makes each ping wait until its context is done, as a ping
	// on a connection that has silently died does.
	stallPing atomic.Bool
	// pingDelay, if set, is how long a ping takes before it gives pingErr.
	pingDelay atomic.Int64
	pings     atomic.Int32
	// credential is the token the connection was dialled with.
	credential string
	// readErr, if set before the connection closes, is what Read returns
	// then, such as the server's close code.
	readErr atomic.Pointer[error]
	// closedNormally is set when the client closed it with code 1000.
	closedNormally atomic.Bool
	// normalDelay, if set, is how long CloseNormally takes before it
	// closes, as a close frame's write takes time.
	normalDelay atomic.Int64
}

func (c *fakeConn) Credential() string { return c.credential }

// CloseNormally closes the connection with code 1000, unless it's
// already closed, as the first close of a WebSocket wins.
func (c *fakeConn) CloseNormally(string) error {
	time.Sleep(time.Duration(c.normalDelay.Load()))
	c.once.Do(func() {
		c.closedNormally.Store(true)
		close(c.closed)
	})
	return nil
}

// closeWith ends the connection from the server's side, with err as the
// reason Read gives.
func (c *fakeConn) closeWith(err error) {
	c.readErr.Store(&err)
	_ = c.Close()
}

func (c *fakeConn) Read(ctx context.Context) ([]byte, error) {
	select {
	case b := <-c.toClient:
		return b, nil
	case <-c.closed:
		if p := c.readErr.Load(); p != nil {
			return nil, *p
		}
		return nil, errors.New("closed")
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (c *fakeConn) Write(ctx context.Context, b []byte) error {
	select {
	case <-c.closed:
		return errors.New("closed")
	default:
	}
	var m flarefsv1.ClientMessage
	if err := proto.Unmarshal(b, &m); err != nil {
		return err
	}
	c.server.mu.Lock()
	gate, writing, holdHello := c.server.writeGate, c.server.writing, c.server.holdHello
	if m.GetHello() == nil {
		c.server.calls++
		c.server.kinds = append(c.server.kinds, CallKind(&m))
	}
	c.server.mu.Unlock()
	if holdHello && m.GetHello() != nil {
		<-ctx.Done()
		_ = c.Close()
		return errors.New("the write's context was cancelled, which closes the connection")
	}
	if gate != nil && m.GetHello() == nil {
		writing <- struct{}{}
		select {
		case <-gate:
		case <-ctx.Done():
			_ = c.Close()
			return errors.New("the write's context was cancelled, which closes the connection")
		}
	}
	if l := m.GetLookup(); l != nil {
		c.server.mu.Lock()
		c.server.written = append(c.server.written, strings.Join(l.GetPath(), "/"))
		c.server.mu.Unlock()
	}
	if r := m.GetRenew(); r != nil {
		c.server.mu.Lock()
		c.server.renewed = append(c.server.renewed, r.GetCredential())
		c.server.mu.Unlock()
	}
	go c.handle(&m)
	return nil
}

func (c *fakeConn) handle(m *flarefsv1.ClientMessage) {
	f := c.server
	if h := m.GetHello(); h != nil {
		f.mu.Lock()
		f.hellos = append(f.hellos, h)
		code, sendsKey, size, used, after, passes := f.helloCode, f.sendsCacheKey, f.size, f.used, f.usageAfterHello, f.chunkPasses
		f.mu.Unlock()
		if code != flarefsv1.Code_CODE_UNSPECIFIED {
			c.reply(&flarefsv1.Reply{Id: m.GetId(), Result: &flarefsv1.Reply_Error{Error: &flarefsv1.Error{Code: code, Detail: "no"}}})
			return
		}
		result := &flarefsv1.HelloResult{Session: fmt.Sprintf("s%d", c.n), VolumeLabel: "Test", HoldsCommits: true, AcceptsDeltas: true, AcceptsCommitAttributes: true, Size: size, Used: used, Incarnation: f.incarnationNow(),
			ResumeSecret: []byte(fmt.Sprintf("secret-%d", c.n)), DeviceSettings: f.deviceSettings}
		f.mu.Lock()
		if r := h.GetResume(); f.resumes && r != nil && bytes.Equal(f.secrets[r.GetSession()], r.GetSecret()) {
			result.Session, result.Resumed = r.GetSession(), true
		}
		if f.secrets == nil {
			f.secrets = map[string][]byte{}
		}
		f.secrets[result.GetSession()] = result.GetResumeSecret()
		f.mu.Unlock()
		if sendsKey && h.GetDeviceId() != "" {
			result.CacheKey = cacheKeyFor(h.GetDeviceId())
		}
		if passes {
			result.ChunkPass = fmt.Sprintf("pass-%d", c.n)
		}
		f.mu.Lock()
		result.Seq = f.log
		result.ExpiresMs = f.expiresLocked()
		ahead, drop := f.ahead, false
		if h.SinceSeq == nil {
			ahead = nil
		} else {
			result.CachesStale = f.cachesStale
			if drop = f.dropAhead > 0; drop {
				f.dropAhead--
			}
		}
		f.mu.Unlock()
		for _, changes := range ahead {
			c.push(changes...)
		}
		if drop {
			// Once the client has read them all.
			for len(c.toClient) > 0 {
				time.Sleep(time.Millisecond)
			}
			c.drop()
			return
		}
		c.reply(&flarefsv1.Reply{Id: m.GetId(), Result: &flarefsv1.Reply_Hello{Hello: result}})
		if after != nil {
			c.send(&flarefsv1.ServerMessage{Kind: &flarefsv1.ServerMessage_Usage{Usage: after}})
		}
		return
	}
	if f.onCall != nil {
		f.onCall(c, m)
	}
}

func (c *fakeConn) Ping(ctx context.Context) error {
	c.pings.Add(1)
	if c.stallPing.Load() {
		<-ctx.Done()
		return ctx.Err()
	}
	time.Sleep(time.Duration(c.pingDelay.Load()))
	if p := c.pingErr.Load(); p != nil {
		return *p
	}
	return nil
}

func (c *fakeConn) Close() error {
	c.once.Do(func() { close(c.closed) })
	return nil
}

// drop ends the connection from the server's side.
func (c *fakeConn) drop() { _ = c.Close() }

func (c *fakeConn) send(m *flarefsv1.ServerMessage) {
	b, err := proto.Marshal(m)
	if err != nil {
		panic(err)
	}
	select {
	case c.toClient <- b:
	case <-c.closed:
	}
}

// push sends changes as one push.
func (c *fakeConn) push(changes ...*flarefsv1.Change) {
	c.send(&flarefsv1.ServerMessage{Kind: &flarefsv1.ServerMessage_Changes{Changes: &flarefsv1.Changes{Changes: changes}}})
}

func (c *fakeConn) reply(r *flarefsv1.Reply) {
	c.send(&flarefsv1.ServerMessage{Kind: &flarefsv1.ServerMessage_Reply{Reply: r}})
}

// lookup is a call to send in tests.
func lookup(path string) *flarefsv1.ClientMessage {
	return &flarefsv1.ClientMessage{Call: &flarefsv1.ClientMessage_Lookup{Lookup: &flarefsv1.Lookup{Path: []string{path}}}}
}

// setInfo is a call that changes something, so one whose connection drops
// before its reply fails rather than being sent again.
func setInfo() *flarefsv1.ClientMessage {
	return &flarefsv1.ClientMessage{Call: &flarefsv1.ClientMessage_SetInfo{SetInfo: &flarefsv1.SetInfo{}}}
}

// answerLookups replies to each Lookup with an Entry named after its path.
func answerLookups(c *fakeConn, m *flarefsv1.ClientMessage) {
	c.reply(&flarefsv1.Reply{Id: m.GetId(), Result: &flarefsv1.Reply_Lookup{Lookup: &flarefsv1.LookupResult{
		Entry: &flarefsv1.Entry{Name: m.GetLookup().GetPath()[0]},
	}}})
}

func testConfig(f *fakeServer) Config {
	return Config{
		Dialer:           f,
		Machine:          "test-machine",
		ReconnectTimeout: time.Second,
		PingInterval:     time.Hour,
		MinBackoff:       time.Millisecond,
		MaxBackoff:       5 * time.Millisecond,
	}
}

func open(t *testing.T, cfg Config) *Session {
	t.Helper()
	s, err := Open(context.Background(), cfg)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func nextConn(t *testing.T, f *fakeServer) *fakeConn {
	t.Helper()
	select {
	case c := <-f.conns:
		return c
	case <-time.After(5 * time.Second):
		t.Fatal("no connection")
		return nil
	}
}

func TestOpenSaysHello(t *testing.T) {
	f := newFakeServer()
	s := open(t, testConfig(f))
	if got := s.Info(); got.SessionID != "s1" || got.VolumeLabel != "Test" || !got.HoldsCommits || !got.AcceptsDeltas || !got.AcceptsCommitAttributes || got.CacheKey != nil {
		t.Errorf("Info() = %+v", got)
	}
	h := f.hellos[0]
	if h.GetProtocolVersion() != ProtocolVersion || h.GetMachine() != "test-machine" {
		t.Errorf("Hello = %v", h)
	}
}

func TestOpenFailures(t *testing.T) {
	tests := []struct {
		name    string
		setup   func(*fakeServer)
		wantErr func(error) bool
	}{
		{
			name:  "unsupported protocol",
			setup: func(f *fakeServer) { f.helloCode = flarefsv1.Code_CODE_UNSUPPORTED_PROTOCOL },
			wantErr: func(err error) bool {
				var r *RefusalError
				return errors.As(err, &r) && r.Code == flarefsv1.Code_CODE_UNSUPPORTED_PROTOCOL
			},
		},
		{
			name:    "rejected",
			setup:   func(f *fakeServer) { f.dialErr = fmt.Errorf("%w: 401 Unauthorized", ErrRejected) },
			wantErr: func(err error) bool { return errors.Is(err, ErrRejected) },
		},
		{
			name:    "unreachable",
			setup:   func(f *fakeServer) { f.dialErr = errors.New("connection refused") },
			wantErr: func(err error) bool { return err != nil },
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFakeServer()
			tt.setup(f)
			s, err := Open(context.Background(), testConfig(f))
			if s != nil {
				_ = s.Close()
			}
			if !tt.wantErr(err) {
				t.Errorf("Open: err = %v", err)
			}
		})
	}
}

// downDialer fails its first down dials as an unreachable server does,
// then hands the rest to the Dialer it wraps.
type downDialer struct {
	Dialer
	down  int32
	dials atomic.Int32
}

func (d *downDialer) Dial(ctx context.Context) (Transport, error) {
	if d.dials.Add(1) <= d.down {
		return nil, errors.New("dial tcp: connect: network is unreachable")
	}
	return d.Dialer.Dial(ctx)
}

// TestOpenWaitsForTheServer checks that Open retries a server it can't
// reach, as at a sign-in before the network is up, for up to the reconnect
// timeout counted from the call, and logs that it's waiting only once.
func TestOpenWaitsForTheServer(t *testing.T) {
	tests := []struct {
		name      string
		down      int32
		timeout   time.Duration
		wantOpen  bool
		wantDials func(int32) bool
	}{
		{
			name:      "a server that comes up within the timeout",
			down:      3,
			timeout:   5 * time.Second,
			wantOpen:  true,
			wantDials: func(n int32) bool { return n == 4 },
		},
		{
			name:      "a server that doesn't",
			down:      1 << 30,
			timeout:   100 * time.Millisecond,
			wantDials: func(n int32) bool { return n > 1 },
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var logs bytes.Buffer
			d := &downDialer{Dialer: newFakeServer(), down: tt.down}
			cfg := testConfig(newFakeServer())
			cfg.Dialer = d
			cfg.ReconnectTimeout = tt.timeout
			cfg.Logger = slog.New(slog.NewTextHandler(&logs, nil))
			start := time.Now()
			s, err := Open(t.Context(), cfg)
			elapsed := time.Since(start)
			// Counted before Close, which can race a reconnect.
			dials := d.dials.Load()
			if s != nil {
				_ = s.Close()
			}
			if tt.wantOpen && err != nil {
				t.Fatalf("Open: %v", err)
			}
			if !tt.wantOpen {
				if err == nil {
					t.Fatal("Open succeeded without a server")
				}
				if elapsed < tt.timeout {
					t.Errorf("Open gave up after %v, before the timeout of %v", elapsed, tt.timeout)
				}
				if !strings.Contains(err.Error(), "network is unreachable") {
					t.Errorf("err = %v, want the last failure", err)
				}
			}
			if !tt.wantDials(dials) {
				t.Errorf("dialled %d times", dials)
			}
			if n := strings.Count(logs.String(), "waiting for the server"); n != 1 {
				t.Errorf("logged waiting %d times, want once:\n%s", n, logs.String())
			}
		})
	}
}

// TestOpenFailsAtOnceWhenRefused checks that a permanent failure isn't
// retried, however long the reconnect timeout.
func TestOpenFailsAtOnceWhenRefused(t *testing.T) {
	tests := []struct {
		name  string
		setup func(*fakeServer)
	}{
		{"rejected", func(f *fakeServer) { f.dialErr = fmt.Errorf("%w: 401 Unauthorized", ErrRejected) }},
		{"unsupported protocol", func(f *fakeServer) { f.helloCode = flarefsv1.Code_CODE_UNSUPPORTED_PROTOCOL }},
		{"no cache key", func(*fakeServer) {}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFakeServer()
			tt.setup(f)
			d := &downDialer{Dialer: f}
			cfg := testConfig(f)
			cfg.Dialer = d
			cfg.DeviceID = "device" // f doesn't send a key
			cfg.ReconnectTimeout = time.Hour
			s, err := Open(t.Context(), cfg)
			dials := d.dials.Load()
			if s != nil {
				_ = s.Close()
			}
			if !Permanent(err) {
				t.Errorf("Open: err = %v, want a permanent failure", err)
			}
			if dials != 1 {
				t.Errorf("dialled %d times, want once", dials)
			}
		})
	}
}

func TestRepliesMatchedOutOfOrder(t *testing.T) {
	f := newFakeServer()
	// Hold the reply to "first" until "second" has been answered.
	secondDone := make(chan struct{})
	f.onCall = func(c *fakeConn, m *flarefsv1.ClientMessage) {
		if m.GetLookup().GetPath()[0] == "first" {
			<-secondDone
		}
		answerLookups(c, m)
	}
	s := open(t, testConfig(f))

	firstResult := make(chan string, 1)
	go func() {
		r, err := s.Call(context.Background(), lookup("first"))
		if err != nil {
			firstResult <- err.Error()
			return
		}
		firstResult <- r.GetLookup().GetEntry().GetName()
	}()
	r, err := s.Call(context.Background(), lookup("second"))
	if err != nil || r.GetLookup().GetEntry().GetName() != "second" {
		t.Fatalf("second: %v %v", r, err)
	}
	close(secondDone)
	if got := <-firstResult; got != "first" {
		t.Errorf("first = %q", got)
	}
}

func TestLostChunksDelivered(t *testing.T) {
	f := newFakeServer()
	got := make(chan [][]byte, 1)
	cfg := testConfig(f)
	cfg.OnLostChunks = func(hashes [][]byte) { got <- hashes }
	open(t, cfg)
	c := nextConn(t, f)
	hash := bytes.Repeat([]byte{9}, 32)
	c.send(&flarefsv1.ServerMessage{Kind: &flarefsv1.ServerMessage_LostChunks{LostChunks: &flarefsv1.LostChunks{
		Hashes: [][]byte{hash},
	}}})
	select {
	case hashes := <-got:
		if len(hashes) != 1 || !bytes.Equal(hashes[0], hash) {
			t.Errorf("hashes = %x", hashes)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no push")
	}
}

func TestUsageDelivered(t *testing.T) {
	size := uint64(1 << 30)
	tests := []struct {
		name  string
		size  *uint64
		hello Usage
	}{
		{"a Volume with a size", &size, Usage{Limited: true, Size: 1 << 30, Used: 500}},
		{"an unlimited Volume", nil, Usage{Used: 500}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFakeServer()
			f.size, f.used = tt.size, 500
			got := make(chan Usage, 2)
			cfg := testConfig(f)
			cfg.OnUsage = func(u Usage) { got <- u }
			open(t, cfg)
			if u := <-got; u != tt.hello {
				t.Errorf("at Hello: %+v, want %+v", u, tt.hello)
			}
			c := nextConn(t, f)
			c.send(&flarefsv1.ServerMessage{Kind: &flarefsv1.ServerMessage_Usage{Usage: &flarefsv1.Usage{Size: tt.size, Used: 700}}})
			want := tt.hello
			want.Used = 700
			select {
			case u := <-got:
				if u != want {
					t.Errorf("pushed: %+v, want %+v", u, want)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("no push")
			}
		})
	}
}

// TestUsageInWireOrder checks that a Usage push right after the Hello's
// reply is taken after the Hello's figures, never before them, so the
// older figures can't overwrite it.
func TestUsageInWireOrder(t *testing.T) {
	size := uint64(1000)
	for range 50 {
		f := newFakeServer()
		f.size, f.used = &size, 800
		f.usageAfterHello = &flarefsv1.Usage{Size: &size, Used: 0}
		var mu sync.Mutex
		var got []Usage
		cfg := testConfig(f)
		cfg.OnUsage = func(u Usage) {
			mu.Lock()
			got = append(got, u)
			mu.Unlock()
		}
		s := open(t, cfg)
		deadline := time.Now().Add(5 * time.Second)
		for {
			mu.Lock()
			n := len(got)
			mu.Unlock()
			if n >= 2 || time.Now().After(deadline) {
				break
			}
			time.Sleep(time.Millisecond)
		}
		mu.Lock()
		first := slices.Clone(got)
		mu.Unlock()
		_ = s.Close()
		if len(first) < 2 || first[0].Used != 800 || first[1].Used != 0 {
			t.Fatalf("usage delivered %+v: want the Hello's, then the push's", first)
		}
	}
}

func TestPushDelivered(t *testing.T) {
	f := newFakeServer()
	got := make(chan []*flarefsv1.Change, 1)
	cfg := testConfig(f)
	cfg.OnChanges = func(c []*flarefsv1.Change) { got <- c }
	s := open(t, cfg)
	c := nextConn(t, f)
	c.send(&flarefsv1.ServerMessage{Kind: &flarefsv1.ServerMessage_Changes{Changes: &flarefsv1.Changes{
		Changes: []*flarefsv1.Change{{Seq: 7, Id: 42, Parent: 1, Kind: flarefsv1.ChangeKind_CHANGE_KIND_CONTENT}},
	}}})
	select {
	case changes := <-got:
		if len(changes) != 1 || changes[0].GetId() != 42 || changes[0].GetKind() != flarefsv1.ChangeKind_CHANGE_KIND_CONTENT {
			t.Errorf("changes = %v", changes)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no push")
	}
	if got := s.Stats().Changes; got != 1 {
		t.Errorf("Stats().Changes = %d, want 1", got)
	}
}

func TestRefusal(t *testing.T) {
	f := newFakeServer()
	f.onCall = func(c *fakeConn, m *flarefsv1.ClientMessage) {
		c.reply(&flarefsv1.Reply{Id: m.GetId(), Result: &flarefsv1.Reply_Error{Error: &flarefsv1.Error{
			Code: flarefsv1.Code_CODE_SHARING_VIOLATION, Detail: "open elsewhere",
		}}})
	}
	s := open(t, testConfig(f))
	_, err := s.Call(context.Background(), lookup("x"))
	var r *RefusalError
	if !errors.As(err, &r) || r.Code != flarefsv1.Code_CODE_SHARING_VIOLATION || r.Detail != "open elsewhere" {
		t.Fatalf("err = %v", err)
	}
}

func TestCallWaitsThroughReconnect(t *testing.T) {
	f := newFakeServer()
	f.onCall = answerLookups
	reconnected := make(chan struct{}, 1)
	cfg := testConfig(f)
	cfg.OnReconnect = func(bool) { reconnected <- struct{}{} }
	s := open(t, cfg)
	first := nextConn(t, f)
	if st := s.Stats(); !st.Connected || st.Reconnects != 0 {
		t.Errorf("Stats() = %+v, want connected, with no reconnects", st)
	}

	// Refuse to connect for a while, then let it.
	f.setDialErr(errors.New("connection refused"))
	first.drop()
	for deadline := time.Now().Add(5 * time.Second); s.Stats().Connected; {
		if time.Now().After(deadline) {
			t.Fatal("still connected after the drop")
		}
		time.Sleep(time.Millisecond)
	}
	go func() {
		time.Sleep(100 * time.Millisecond)
		f.setDialErr(nil)
	}()

	r, err := s.Call(context.Background(), lookup("after"))
	if err != nil || r.GetLookup().GetEntry().GetName() != "after" {
		t.Fatalf("Call: %v %v", r, err)
	}
	select {
	case <-reconnected:
	default:
		t.Error("OnReconnect wasn't called before the call went through")
	}
	if n := f.helloCount(); n != 2 {
		t.Errorf("%d Hellos, want 2", n)
	}
	if got := s.Info().SessionID; got != "s2" {
		t.Errorf("SessionID = %q, want the new Session's", got)
	}
	if st := s.Stats(); !st.Connected || st.Reconnects != 1 {
		t.Errorf("Stats() = %+v, want connected, after 1 reconnect", st)
	}
}

func TestCallKind(t *testing.T) {
	tests := []struct {
		msg  *flarefsv1.ClientMessage
		want string
	}{
		{lookup("x"), "lookup"},
		{&flarefsv1.ClientMessage{Call: &flarefsv1.ClientMessage_Commit{Commit: &flarefsv1.Commit{}}}, "commit"},
		{&flarefsv1.ClientMessage{}, "unknown"},
	}
	for _, tt := range tests {
		t.Run(tt.want, func(t *testing.T) {
			if got := CallKind(tt.msg); got != tt.want {
				t.Errorf("CallKind() = %q, want %q", got, tt.want)
			}
		})
	}
}

// TestSend sends a call whose reply is held back: Send returns at once, a
// call made after it is written after it, and wait gives the reply or the
// refusal when it comes.
func TestSend(t *testing.T) {
	tests := []struct {
		name    string
		code    flarefsv1.Code
		wantErr bool
	}{
		{"a reply", flarefsv1.Code_CODE_UNSPECIFIED, false},
		{"a refusal", flarefsv1.Code_CODE_NOT_FOUND, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFakeServer()
			hold := make(chan struct{})
			f.onCall = func(c *fakeConn, m *flarefsv1.ClientMessage) {
				if m.GetLookup().GetPath()[0] != "held" {
					answerLookups(c, m)
					return
				}
				<-hold
				if tt.code != flarefsv1.Code_CODE_UNSPECIFIED {
					c.reply(&flarefsv1.Reply{Id: m.GetId(), Result: &flarefsv1.Reply_Error{Error: &flarefsv1.Error{Code: tt.code}}})
					return
				}
				answerLookups(c, m)
			}
			s := open(t, testConfig(f))

			wait, err := s.Send(t.Context(), lookup("held"))
			if err != nil {
				t.Fatalf("Send: %v", err)
			}
			if _, err := s.Call(t.Context(), lookup("after")); err != nil {
				t.Fatalf("the call after Send: %v", err)
			}
			if got, want := f.writtenLookups(), []string{"held", "after"}; !slices.Equal(got, want) {
				t.Errorf("written in the order %q, want %q", got, want)
			}
			close(hold)
			r, err := wait(t.Context())
			var refusal *RefusalError
			switch {
			case tt.wantErr && (!errors.As(err, &refusal) || refusal.Code != tt.code):
				t.Errorf("wait: err = %v, want a refusal with %s", err, tt.code)
			case !tt.wantErr && (err != nil || r.GetLookup().GetEntry().GetName() != "held"):
				t.Errorf("wait = %v, %v, want the reply to the held call", r, err)
			}
		})
	}
}

// TestSendDoesntWaitForAConnection sends while the connection is down: it
// fails at once, rather than waiting for a reconnect as Call does.
func TestSendDoesntWaitForAConnection(t *testing.T) {
	f := newFakeServer()
	s := open(t, testConfig(f))
	f.setDialErr(errors.New("connection refused"))
	nextConn(t, f).drop()

	start := time.Now()
	if _, err := s.Send(t.Context(), lookup("x")); !errors.Is(err, ErrDisconnected) {
		t.Fatalf("err = %v, want ErrDisconnected", err)
	}
	if d := time.Since(start); d > 100*time.Millisecond {
		t.Errorf("Send waited %v", d)
	}
}

func TestCallFailsAfterReconnectTimeout(t *testing.T) {
	f := newFakeServer()
	cfg := testConfig(f)
	cfg.ReconnectTimeout = 50 * time.Millisecond
	s := open(t, cfg)
	f.setDialErr(errors.New("connection refused"))
	nextConn(t, f).drop()

	start := time.Now()
	_, err := s.Call(context.Background(), lookup("x"))
	if !errors.Is(err, ErrDisconnected) {
		t.Fatalf("err = %v, want ErrDisconnected", err)
	}
	if time.Since(start) > 2*time.Second {
		t.Errorf("took %v", time.Since(start))
	}
	// Past the timeout, calls fail at once rather than waiting again.
	start = time.Now()
	if _, err := s.Call(context.Background(), lookup("y")); !errors.Is(err, ErrDisconnected) {
		t.Fatalf("second call: err = %v", err)
	}
	if d := time.Since(start); d > 25*time.Millisecond {
		t.Errorf("the second call waited %v", d)
	}
}

// TestCallsWhoseConnectionDrops drops the connection as each kind of call
// reaches the server. Calls that only read are sent again on the next
// connection; the others fail with ErrConnectionLost, since the server may
// have applied them.
func TestCallsWhoseConnectionDrops(t *testing.T) {
	tests := []struct {
		name   string
		msg    *flarefsv1.ClientMessage
		resent bool
	}{
		{"lookup", lookup("x"), true},
		{"read_dir", &flarefsv1.ClientMessage{Call: &flarefsv1.ClientMessage_ReadDir{ReadDir: &flarefsv1.ReadDir{}}}, true},
		{"get_extents", &flarefsv1.ClientMessage{Call: &flarefsv1.ClientMessage_GetExtents{GetExtents: &flarefsv1.GetExtents{}}}, true},
		{"missing_chunks", &flarefsv1.ClientMessage{Call: &flarefsv1.ClientMessage_MissingChunks{MissingChunks: &flarefsv1.MissingChunks{}}}, true},
		{"open", openCall, false},
		{"set_info", &flarefsv1.ClientMessage{Call: &flarefsv1.ClientMessage_SetInfo{SetInfo: &flarefsv1.SetInfo{}}}, false},
		{"release", &flarefsv1.ClientMessage{Call: &flarefsv1.ClientMessage_Release{Release: &flarefsv1.Release{}}}, false},
		{"set_delete", &flarefsv1.ClientMessage{Call: &flarefsv1.ClientMessage_SetDelete{SetDelete: &flarefsv1.SetDelete{}}}, false},
		{"rename", &flarefsv1.ClientMessage{Call: &flarefsv1.ClientMessage_Rename{Rename: &flarefsv1.Rename{}}}, false},
		{"posix_rename", &flarefsv1.ClientMessage{Call: &flarefsv1.ClientMessage_PosixRename{PosixRename: &flarefsv1.PosixRename{}}}, false},
		{"unlink", unlinkCall, false},
		{"commit", commitCall, false},
		{"list_generations", &flarefsv1.ClientMessage{Call: &flarefsv1.ClientMessage_ListGenerations{ListGenerations: &flarefsv1.ListGenerations{}}}, true},
		{"restore", &flarefsv1.ClientMessage{Call: &flarefsv1.ClientMessage_Restore{Restore: &flarefsv1.Restore{}}}, false},
		{"list_deleted", &flarefsv1.ClientMessage{Call: &flarefsv1.ClientMessage_ListDeleted{ListDeleted: &flarefsv1.ListDeleted{}}}, true},
		{"restore_folder", &flarefsv1.ClientMessage{Call: &flarefsv1.ClientMessage_RestoreFolder{RestoreFolder: &flarefsv1.RestoreFolder{}}}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := CallKind(tt.msg); got != tt.name {
				t.Fatalf("CallKind = %q, want %q", got, tt.name)
			}
			f := newFakeServer()
			// The first connection drops each call as it arrives; the next
			// ones answer.
			f.onCall = func(c *fakeConn, m *flarefsv1.ClientMessage) {
				if c.n == 1 {
					c.drop()
					return
				}
				answerAll(c, m)
			}
			s := open(t, testConfig(f))
			_, err := s.Call(t.Context(), tt.msg)
			f.mu.Lock()
			calls := f.calls
			f.mu.Unlock()
			switch {
			case tt.resent && err != nil:
				t.Fatalf("err = %v, want the call sent again and answered", err)
			case tt.resent && calls != 2:
				t.Errorf("the server got %d calls, want 2", calls)
			case !tt.resent && !errors.Is(err, ErrConnectionLost):
				t.Fatalf("err = %v, want ErrConnectionLost", err)
			case !tt.resent && calls != 1:
				t.Errorf("the server got %d calls, want 1: the call was sent again", calls)
			}
		})
	}
}

// TestResentCallWaitsForTheReconnect checks that a call that only reads,
// whose connection drops, waits for the reconnect as a call made while the
// connection is down does, and fails with ErrDisconnected once the
// reconnect timeout has passed.
func TestResentCallWaitsForTheReconnect(t *testing.T) {
	f := newFakeServer()
	f.onCall = func(c *fakeConn, _ *flarefsv1.ClientMessage) {
		f.setDialErr(errors.New("connection refused"))
		c.drop()
	}
	cfg := testConfig(f)
	cfg.ReconnectTimeout = 50 * time.Millisecond
	s := open(t, cfg)
	start := time.Now()
	_, err := s.Call(t.Context(), lookup("x"))
	if !errors.Is(err, ErrDisconnected) {
		t.Fatalf("err = %v, want ErrDisconnected", err)
	}
	if d := time.Since(start); d < 50*time.Millisecond || d > 2*time.Second {
		t.Errorf("the call failed after %v, want about the reconnect timeout", d)
	}
}

func TestRejectedReconnectEndsSession(t *testing.T) {
	f := newFakeServer()
	s := open(t, testConfig(f))
	f.setDialErr(fmt.Errorf("%w: 401 Unauthorized", ErrRejected))
	nextConn(t, f).drop()
	_, err := s.Call(context.Background(), lookup("x"))
	if !errors.Is(err, ErrRejected) {
		t.Fatalf("err = %v, want ErrRejected", err)
	}
}

// TestOnEnd checks that Config.OnEnd is told why, once, when the server's
// refusal ends a Session, before the calls that were waiting fail, and isn't
// for a Close or a failure that may pass.
func TestOnEnd(t *testing.T) {
	for _, tt := range []struct {
		name string
		// fail has every connection after the first fail.
		fail  func(f *fakeServer)
		ended func(error) bool
	}{
		{"rejected", func(f *fakeServer) { f.setDialErr(fmt.Errorf("%w: 404 Not Found", ErrRejected)) }, func(err error) bool { return errors.Is(err, ErrRejected) }},
		{"the protocol isn't supported", func(f *fakeServer) {
			f.mu.Lock()
			defer f.mu.Unlock()
			f.helloCode = flarefsv1.Code_CODE_UNSUPPORTED_PROTOCOL
		}, func(err error) bool {
			var r *RefusalError
			return errors.As(err, &r) && r.Code == flarefsv1.Code_CODE_UNSUPPORTED_PROTOCOL
		}},
		{"no cache key", func(f *fakeServer) {
			f.mu.Lock()
			defer f.mu.Unlock()
			f.sendsCacheKey = false
		}, func(err error) bool { return errors.Is(err, ErrNoCacheKey) }},
		{"unreachable", func(f *fakeServer) { f.setDialErr(errors.New("unreachable")) }, nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := newFakeServer()
			f.sendsCacheKey = true
			cfg := testConfig(f)
			cfg.DeviceID = "0123456789abcdef0123456789abcdef"
			cfg.ReconnectTimeout = 50 * time.Millisecond
			if tt.ended != nil {
				cfg.ReconnectTimeout = 10 * time.Second
			}
			var mu sync.Mutex
			var ends []error
			told := func() []error {
				mu.Lock()
				defer mu.Unlock()
				return slices.Clone(ends)
			}
			opened := make(chan *Session, 1)
			cfg.OnEnd = func(err error) {
				// What a waiting call fails by.
				s := <-opened
				s.mu.Lock()
				over, up := s.err, s.up
				s.mu.Unlock()
				select {
				case <-up:
					t.Error("OnEnd was called after the calls waiting were let go")
				default:
				}
				if over != nil {
					t.Errorf("OnEnd was called once calls fail with %v", over)
				}
				mu.Lock()
				defer mu.Unlock()
				ends = append(ends, err)
			}
			s := open(t, cfg)
			opened <- s
			tt.fail(f)
			nextConn(t, f).drop()
			_, err := s.Call(t.Context(), lookup("x"))
			if err == nil {
				t.Error("the call succeeded")
			}
			got := told()
			_ = s.Close()
			if tt.ended == nil {
				if got = told(); len(got) != 0 {
					t.Errorf("OnEnd was given %v, want no call", got)
				}
				return
			}
			if len(got) != 1 || !tt.ended(got[0]) || !tt.ended(err) || !Permanent(got[0]) {
				t.Errorf("OnEnd was given %v by the time the call failed with %v; want the refusal, once", got, err)
			}
		})
	}
}

// TestOnOpenComesBeforeAReconnect checks that a Session whose connection drops
// as it's opened connects again only once OnOpen has returned.
func TestOnOpenComesBeforeAReconnect(t *testing.T) {
	f := newFakeServer()
	cfg := testConfig(f)
	reconnected := make(chan struct{})
	cfg.OnReconnect = func(bool) { close(reconnected) }
	var given *Session
	cfg.OnOpen = func(s *Session) {
		given = s
		nextConn(t, f).drop()
		select {
		case <-reconnected:
			t.Error("OnReconnect was called before OnOpen returned")
		case <-time.After(50 * time.Millisecond): // only a wrong order ends it sooner
		}
	}
	if s := open(t, cfg); s != given {
		t.Error("OnOpen was given another Session than Open returned")
	}
	select {
	case <-reconnected:
	case <-time.After(10 * time.Second):
		t.Error("no reconnect 10 s after OnOpen returned")
	}
}

// TestOpenResumes checks that Open resumes the Session Config.Resume describes,
// with the Handles still held, once the server that refused its reconnect
// lets it in.
func TestOpenResumes(t *testing.T) {
	f := newFakeServer()
	f.resumes = true
	cfg := testConfig(f)
	cfg.Handles = func() []uint64 { return []uint64{4, 7} }
	ended := make(chan struct{})
	cfg.OnEnd = func(error) { close(ended) }
	old := open(t, cfg)
	f.setDialErr(ErrRejected)
	nextConn(t, f).drop()
	<-ended
	_ = old.Close()
	f.setDialErr(nil)

	was := old.Info()
	cfg.Resume = &was
	s := open(t, cfg)
	if info := s.Info(); !info.Resumed || info.SessionID != was.SessionID {
		t.Errorf("Info = %+v, want Session %s resumed", info, was.SessionID)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if got := f.hellos[len(f.hellos)-1].GetResume().GetHandles(); !slices.Equal(got, []uint64{4, 7}) {
		t.Errorf("the Hello listed Handles %v, want 4 and 7", got)
	}
}

// TestOpenSingleTry checks that Open with Config.SingleTry makes one try,
// even if the failure may pass.
func TestOpenSingleTry(t *testing.T) {
	f := newFakeServer()
	tries := 0
	cfg := testConfig(f)
	cfg.Dialer = dialFunc(func(ctx context.Context) (Transport, error) {
		tries++
		if tries == 1 {
			return nil, errors.New("503 Service Unavailable")
		}
		return f.Dial(ctx)
	})
	cfg.SingleTry = true
	if s, err := Open(t.Context(), cfg); err == nil || Permanent(err) || tries != 1 {
		if s != nil {
			_ = s.Close()
		}
		t.Errorf("Open = %v after %d tries, want an error that may pass after one", err, tries)
	}
}

type dialFunc func(context.Context) (Transport, error)

func (d dialFunc) Dial(ctx context.Context) (Transport, error) { return d(ctx) }

func TestCacheKey(t *testing.T) {
	const device = "0123456789abcdef0123456789abcdef"
	tests := []struct {
		name          string
		deviceID      string
		sendsCacheKey bool
		wantKey       []byte
		wantErr       error
	}{
		{name: "given at Hello for a device ID", deviceID: device, sendsCacheKey: true, wantKey: cacheKeyFor(device)},
		{name: "refused from a server that sends none", deviceID: device, wantErr: ErrNoCacheKey},
		{name: "not asked for without a device ID", sendsCacheKey: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFakeServer()
			f.sendsCacheKey = tt.sendsCacheKey
			cfg := testConfig(f)
			cfg.DeviceID = tt.deviceID
			s, err := Open(context.Background(), cfg)
			if s != nil {
				t.Cleanup(func() { _ = s.Close() })
			}
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("Open: err = %v, want %v", err, tt.wantErr)
			}
			if got := f.hellos[0].GetDeviceId(); got != tt.deviceID {
				t.Errorf("Hello carried device ID %q, want %q", got, tt.deviceID)
			}
			if err != nil {
				return
			}
			if got := s.Info().CacheKey; !bytes.Equal(got, tt.wantKey) {
				t.Errorf("CacheKey = %x, want %x", got, tt.wantKey)
			}
		})
	}
}

func TestDeviceSettingsAtHello(t *testing.T) {
	traces := true
	tests := []struct {
		name     string
		settings *flarefsv1.DeviceSettings
	}{
		{name: "none"},
		{name: "given", settings: &flarefsv1.DeviceSettings{Telemetry: &flarefsv1.TelemetrySettings{Traces: &traces}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFakeServer()
			f.deviceSettings = tt.settings
			cfg := testConfig(f)
			var hello Info
			cfg.OnHello = func(info Info) { hello = info }
			s := open(t, cfg)
			if got := s.Info().DeviceSettings; !proto.Equal(got, tt.settings) {
				t.Errorf("Info().DeviceSettings = %v, want %v", got, tt.settings)
			}
			if !proto.Equal(hello.DeviceSettings, tt.settings) {
				t.Errorf("OnHello's DeviceSettings = %v, want %v", hello.DeviceSettings, tt.settings)
			}
		})
	}
}

func TestReconnectWithoutCacheKeyEndsSession(t *testing.T) {
	f := newFakeServer()
	f.sendsCacheKey = true
	cfg := testConfig(f)
	cfg.DeviceID = "0123456789abcdef0123456789abcdef"
	s := open(t, cfg)
	// The server is replaced by one from before ADR 0024.
	f.mu.Lock()
	f.sendsCacheKey = false
	f.mu.Unlock()
	nextConn(t, f).drop()
	_, err := s.Call(context.Background(), lookup("x"))
	if !errors.Is(err, ErrNoCacheKey) {
		t.Fatalf("err = %v, want ErrNoCacheKey", err)
	}
}

func TestCloseFailsWaitingCalls(t *testing.T) {
	f := newFakeServer()
	cfg := testConfig(f)
	cfg.ReconnectTimeout = time.Hour
	s := open(t, cfg)
	f.setDialErr(errors.New("connection refused"))
	nextConn(t, f).drop()

	errs := make(chan error, 1)
	go func() {
		_, err := s.Call(context.Background(), lookup("x"))
		errs <- err
	}()
	time.Sleep(20 * time.Millisecond)
	_ = s.Close()
	select {
	case err := <-errs:
		if !errors.Is(err, ErrClosed) {
			t.Fatalf("err = %v, want ErrClosed", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the call kept waiting after Close")
	}
	if _, err := s.Call(context.Background(), lookup("y")); !errors.Is(err, ErrClosed) {
		t.Errorf("after Close: err = %v", err)
	}
}

// TestCallGivesUpAfterReplyTimeout checks that a call the server never
// answers fails after the reply timeout, whatever its context says.
func TestCallGivesUpAfterReplyTimeout(t *testing.T) {
	f := newFakeServer() // onCall is nil, so calls are never answered
	cfg := testConfig(f)
	cfg.ReplyTimeout = 20 * time.Millisecond
	s := open(t, cfg)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	_, err := s.Call(ctx, lookup("x"))
	if !errors.Is(err, ErrNoReply) || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v, want ErrNoReply wrapping context.DeadlineExceeded", err)
	}
}

func TestFailedPingReconnects(t *testing.T) {
	f := newFakeServer()
	reconnected := make(chan struct{}, 1)
	cfg := testConfig(f)
	cfg.PingInterval = 5 * time.Millisecond
	cfg.OnReconnect = func(bool) { reconnected <- struct{}{} }
	open(t, cfg)
	pingErr := errors.New("no pong")
	nextConn(t, f).pingErr.Store(&pingErr)
	select {
	case <-reconnected:
	case <-time.After(5 * time.Second):
		t.Fatal("a failed ping didn't lead to a reconnect")
	}
}

// TestStalledPingDropsTheConnection checks that a connection whose pings
// go unanswered, as on one that has silently died, is dropped within the
// ping timeout, and the Session reconnects.
func TestStalledPingDropsTheConnection(t *testing.T) {
	f := newFakeServer()
	reconnected := make(chan struct{}, 1)
	cfg := testConfig(f)
	cfg.PingInterval = 20 * time.Millisecond
	cfg.OnReconnect = func(bool) { reconnected <- struct{}{} }
	open(t, cfg)
	start := time.Now()
	nextConn(t, f).stallPing.Store(true)
	select {
	case <-reconnected:
	case <-time.After(5 * time.Second):
		t.Fatal("a stalled ping didn't lead to a reconnect")
	}
	// One interval to the next ping, one for its timeout, and slack.
	if d := time.Since(start); d > time.Second {
		t.Errorf("the stall was noticed after %v", d)
	}
}

// TestLatePingWithRepliesKeepsTheConnection checks that a connection stays up
// when the server answers pings only after the calls sent before them, which
// takes longer than the ping timeout, and that those calls succeed.
func TestLatePingWithRepliesKeepsTheConnection(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const calls = 15 // answered one a second, so past two ping timeouts
		f := newFakeServer()
		queue := make(chan *flarefsv1.ClientMessage, calls)
		f.onCall = func(_ *fakeConn, m *flarefsv1.ClientMessage) { queue <- m }
		cfg := testConfig(f)
		cfg.PingInterval = 5 * time.Second
		var logs bytes.Buffer
		cfg.Logger = slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
		s := open(t, cfg)
		c := nextConn(t, f)
		c.stallPing.Store(true)

		errs := make(chan error, calls)
		for range calls {
			go func() {
				_, err := s.Call(t.Context(), setInfo())
				errs <- err
			}()
		}
		for range calls {
			time.Sleep(time.Second)
			answerAll(c, <-queue)
		}
		c.stallPing.Store(false)
		for range calls {
			if err := <-errs; err != nil {
				t.Errorf("Call: %v", err)
			}
		}
		time.Sleep(time.Minute) // the pings are answered in time again
		if n := f.helloCount(); n != 1 {
			t.Errorf("the client connected %d times, want 1", n)
		}
		_ = s.Close()
		synctest.Wait()
		if want := `level=DEBUG msg="ping timed out, but the server is answering calls, so pinging again"`; !strings.Contains(logs.String(), want) {
			t.Errorf("the log doesn't say the connection was kept:\n%s", &logs)
		}
	})
}

// TestPingDropsTheConnection checks when a connection is dropped whose pings
// fail from the start. The first ping is sent after 5 s, and times out 5 s
// later.
func TestPingDropsTheConnection(t *testing.T) {
	call := func(t *testing.T, s *Session) {
		if _, err := s.Call(t.Context(), setInfo()); err != nil {
			t.Errorf("Call: %v", err)
		}
	}
	for _, tt := range []struct {
		name string
		// pingErr is how each ping fails, 3 s after it's sent, or nil to
		// never answer one.
		pingErr error
		// traffic is what goes on meanwhile.
		traffic func(*testing.T, *Session, *fakeConn)
		want    time.Duration
	}{
		{name: "nothing arrives", want: 10 * time.Second},
		{
			name: "only pushes arrive",
			traffic: func(_ *testing.T, _ *Session, c *fakeConn) {
				for range 20 {
					time.Sleep(time.Second)
					c.push(&flarefsv1.Change{Seq: 1})
					c.send(&flarefsv1.ServerMessage{Kind: &flarefsv1.ServerMessage_Usage{Usage: &flarefsv1.Usage{}}})
					c.send(&flarefsv1.ServerMessage{Kind: &flarefsv1.ServerMessage_LostChunks{LostChunks: &flarefsv1.LostChunks{}}})
				}
			},
			want: 10 * time.Second,
		},
		{
			name: "a reply arrives only before the ping",
			traffic: func(t *testing.T, s *Session, _ *fakeConn) {
				time.Sleep(4 * time.Second)
				call(t, s)
			},
			want: 10 * time.Second,
		},
		{
			// The ping sent at 10 s, once the first times out, times out too.
			name: "replies stop",
			traffic: func(t *testing.T, s *Session, _ *fakeConn) {
				for range 9 {
					time.Sleep(time.Second)
					call(t, s)
				}
			},
			want: 15 * time.Second,
		},
		{
			name:    "a ping fails while replies arrive",
			pingErr: errors.New("no pong"),
			traffic: func(t *testing.T, s *Session, _ *fakeConn) {
				for range 7 {
					time.Sleep(time.Second)
					call(t, s)
				}
			},
			want: 8 * time.Second,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newFakeServer()
				f.onCall = answerAll
				cfg := testConfig(f)
				cfg.PingInterval = 5 * time.Second
				start := time.Now()
				s := open(t, cfg)
				c := nextConn(t, f)
				if tt.pingErr != nil {
					c.pingDelay.Store(int64(3 * time.Second))
					c.pingErr.Store(&tt.pingErr)
				} else {
					c.stallPing.Store(true)
				}
				if tt.traffic != nil {
					go tt.traffic(t, s, c)
				}
				<-c.closed
				if d := time.Since(start); d != tt.want {
					t.Errorf("the connection was dropped after %s, want %s", d, tt.want)
				}
				time.Sleep(time.Minute) // for the traffic to end
			})
		})
	}
}

// TestSlowReplyPingsAtOnce checks that a call still waiting for its reply
// after SlowReply has its connection pinged at once, not at the next
// interval: here the ping fails, and the call, a lookup, is answered on the
// next connection.
func TestSlowReplyPingsAtOnce(t *testing.T) {
	f := newFakeServer()
	f.onCall = func(c *fakeConn, m *flarefsv1.ClientMessage) {
		if c.n > 1 {
			answerLookups(c, m)
		} // the first connection never answers
	}
	cfg := testConfig(f) // pings every hour
	cfg.SlowReply = 20 * time.Millisecond
	s := open(t, cfg)
	first := nextConn(t, f)
	pingErr := errors.New("no pong")
	first.pingErr.Store(&pingErr)
	reply, err := s.Call(t.Context(), lookup("x"))
	if err != nil {
		t.Fatalf("Call: %v", err)
	}
	if got := reply.GetLookup().GetEntry().GetName(); got != "x" {
		t.Errorf("reply for %q, want x", got)
	}
	if n := first.pings.Load(); n != 1 {
		t.Errorf("the first connection was pinged %d times, want 1", n)
	}
}

// TestPromptReplyDoesntPing checks that a call answered within SlowReply
// doesn't ping its connection.
func TestPromptReplyDoesntPing(t *testing.T) {
	f := newFakeServer()
	f.onCall = answerLookups
	cfg := testConfig(f) // pings every hour
	cfg.SlowReply = 50 * time.Millisecond
	s := open(t, cfg)
	c := nextConn(t, f)
	for range 5 {
		if _, err := s.Call(t.Context(), lookup("x")); err != nil {
			t.Fatalf("Call: %v", err)
		}
	}
	time.Sleep(100 * time.Millisecond) // past SlowReply after the last call
	if n := c.pings.Load(); n != 0 {
		t.Errorf("pinged %d times, want 0", n)
	}
}

// answerAll replies to every call with an empty Reply.
func answerAll(c *fakeConn, m *flarefsv1.ClientMessage) {
	c.reply(&flarefsv1.Reply{Id: m.GetId()})
}

// The calls the tests below cancel: one that changes nothing, and some that
// change the Volume.
var (
	lookupCall = lookup("x")
	openCall   = &flarefsv1.ClientMessage{Call: &flarefsv1.ClientMessage_Open{Open: &flarefsv1.Open{}}}
	unlinkCall = &flarefsv1.ClientMessage{Call: &flarefsv1.ClientMessage_Unlink{Unlink: &flarefsv1.Unlink{}}}
	commitCall = &flarefsv1.ClientMessage{Call: &flarefsv1.ClientMessage_Commit{Commit: &flarefsv1.Commit{}}}
)

// TestCancelDuringWriteKeepsTheConnection cancels a call while it's being
// written, as an interrupted file system call does. The connection stays
// up, and the call is answered.
func TestCancelDuringWriteKeepsTheConnection(t *testing.T) {
	for _, msg := range []*flarefsv1.ClientMessage{lookupCall, unlinkCall} {
		t.Run(CallKind(msg), func(t *testing.T) {
			f := newFakeServer()
			f.onCall = answerAll
			s := open(t, testConfig(f))
			conn := nextConn(t, f)
			gate, writing := make(chan struct{}), make(chan struct{}, 1)
			f.mu.Lock()
			f.writeGate, f.writing = gate, writing
			f.mu.Unlock()

			ctx, cancel := context.WithCancel(t.Context())
			done := make(chan error, 1)
			go func() {
				_, err := s.Call(ctx, msg)
				done <- err
			}()
			<-writing
			cancel()
			select {
			case <-conn.closed:
				t.Fatal("cancelling the call closed the connection")
			case <-time.After(50 * time.Millisecond):
			}
			f.mu.Lock()
			f.writeGate = nil
			f.mu.Unlock()
			close(gate)
			if err := <-done; err != nil {
				t.Errorf("the cancelled call = %v, want its reply", err)
			}
			if _, err := s.Call(t.Context(), lookup("after")); err != nil {
				t.Errorf("the next call = %v", err)
			}
			f.mu.Lock()
			dials := f.dials
			f.mu.Unlock()
			if dials != 1 {
				t.Errorf("%d connections, want 1", dials)
			}
		})
	}
}

// TestCancelledCallWaitsForItsReply cancels calls once they're written. A
// call waits for the server's answer, which the server acts on whether
// the caller waits or not: a create the server made must not be reported
// as failed, or the caller's retry finds the file there. And a lookup
// that gave up would be made again by the caller's retry.
func TestCancelledCallWaitsForItsReply(t *testing.T) {
	for _, msg := range []*flarefsv1.ClientMessage{lookupCall, openCall, unlinkCall, commitCall} {
		t.Run(CallKind(msg), func(t *testing.T) {
			f := newFakeServer()
			written, release := make(chan struct{}, 1), make(chan struct{})
			f.onCall = func(c *fakeConn, m *flarefsv1.ClientMessage) {
				written <- struct{}{}
				<-release
				answerAll(c, m)
			}
			s := open(t, testConfig(f))
			ctx, cancel := context.WithCancel(t.Context())
			done := make(chan error, 1)
			go func() {
				_, err := s.Call(ctx, msg)
				done <- err
			}()
			<-written
			cancel()
			select {
			case err := <-done:
				t.Fatalf("the call returned %v before its reply", err)
			case <-time.After(50 * time.Millisecond):
			}
			close(release)
			if err := <-done; err != nil {
				t.Errorf("err = %v, want the server's reply", err)
			}
		})
	}
}

// TestCancelledCallEndsWithTheConnection checks that a call waiting for
// its reply despite its context still ends when the connection drops.
func TestCancelledCallEndsWithTheConnection(t *testing.T) {
	f := newFakeServer()
	written := make(chan struct{}, 1)
	f.onCall = func(*fakeConn, *flarefsv1.ClientMessage) { written <- struct{}{} }
	s := open(t, testConfig(f))
	conn := nextConn(t, f)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() {
		_, err := s.Call(ctx, unlinkCall)
		done <- err
	}()
	<-written
	cancel()
	conn.drop()
	select {
	case err := <-done:
		if !errors.Is(err, ErrConnectionLost) {
			t.Errorf("err = %v, want ErrConnectionLost", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the call didn't end when the connection dropped")
	}
}

// TestCallCancelledBeforeSendingIsntSent checks that a call whose context
// is already done isn't written: only a call already being written goes
// on regardless.
func TestCallCancelledBeforeSendingIsntSent(t *testing.T) {
	for _, msg := range []*flarefsv1.ClientMessage{lookupCall, unlinkCall} {
		t.Run(CallKind(msg), func(t *testing.T) {
			f := newFakeServer()
			f.onCall = answerAll
			s := open(t, testConfig(f))
			ctx, cancel := context.WithCancel(t.Context())
			cancel()
			if _, err := s.Call(ctx, msg); !errors.Is(err, context.Canceled) {
				t.Errorf("Call = %v, want context.Canceled", err)
			}
			if _, err := s.Send(ctx, msg); !errors.Is(err, context.Canceled) {
				t.Errorf("Send = %v, want context.Canceled", err)
			}
			f.mu.Lock()
			calls := f.calls
			f.mu.Unlock()
			if calls != 0 {
				t.Errorf("%d calls written, want none", calls)
			}
		})
	}
}

// TestStalledHelloEndsWithItsContext checks that Open returns once its
// context is done, even when the server never reads the Hello: the
// Session's pings, which end other stalled writes, start only after it.
func TestStalledHelloEndsWithItsContext(t *testing.T) {
	f := newFakeServer()
	f.holdHello = true
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		s, err := Open(ctx, testConfig(f))
		if err == nil {
			_ = s.Close()
		}
		done <- err
	}()
	select {
	case err := <-done:
		if err == nil {
			t.Error("Open succeeded without a Hello")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Open didn't return after its context was done")
	}
}

// TestRefusalErrorText checks that a refusal's text includes the server's
// description, which often quotes a file's name, only when names are
// allowed (#185).
func TestRefusalErrorText(t *testing.T) {
	tests := []struct {
		name  string
		err   RefusalError
		names bool
		want  string
	}{
		{"without names", RefusalError{Code: flarefsv1.Code_CODE_EXISTS, Detail: `"Q3 report.docx" already exists`}, false,
			"refused with CODE_EXISTS"},
		{"with names", RefusalError{Code: flarefsv1.Code_CODE_EXISTS, Detail: `"Q3 report.docx" already exists`}, true,
			`refused with CODE_EXISTS: "Q3 report.docx" already exists`},
		{"with names, no description", RefusalError{Code: flarefsv1.Code_CODE_NOT_FOUND}, true, "refused with CODE_NOT_FOUND"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			was := tracing.Names()
			tracing.SetNames(tt.names)
			t.Cleanup(func() { tracing.SetNames(was) })
			if got := tt.err.Error(); got != tt.want {
				t.Errorf("Error() = %q, want %q", got, tt.want)
			}
		})
	}
}

// dropAndWait drops conn from the server's side, and waits for s to have
// reconnected `reconnects` times in all.
func dropAndWait(t *testing.T, s *Session, conn *fakeConn, reconnects uint64) {
	t.Helper()
	conn.drop()
	for deadline := time.Now().Add(5 * time.Second); s.Stats().Reconnects < reconnects || !s.Stats().Connected; {
		if time.Now().After(deadline) {
			t.Fatal("didn't reconnect after the drop")
		}
		time.Sleep(time.Millisecond)
	}
}

func TestReconnectResumesTheSession(t *testing.T) {
	tests := []struct {
		name string
		// resumes is whether the server resumes Sessions.
		resumes bool
		// handles is the Handles the client gives, if it gives them.
		handles []uint64
		// wantResume is whether the reconnect's Hello carries a resume.
		wantResume bool
		wantID     string
	}{
		{name: "a server that resumes", resumes: true, handles: []uint64{7, 9}, wantResume: true, wantID: "s1"},
		{name: "a server from before ADR 0040", resumes: false, handles: []uint64{7, 9}, wantResume: true, wantID: "s2"},
		{name: "a client that keeps no Handles", resumes: true, wantResume: false, wantID: "s2"},
		// The server would refuse the resume at every try.
		{name: "more Handles than a resume can list", resumes: true, handles: make([]uint64, maxResumeHandles+1), wantResume: false, wantID: "s2"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFakeServer()
			f.resumes = tt.resumes
			f.onCall = answerLookups
			resumed := make(chan bool, 1)
			cfg := testConfig(f)
			if tt.handles != nil {
				cfg.Handles = func() []uint64 { return tt.handles }
			}
			cfg.OnReconnect = func(r bool) { resumed <- r }
			s := open(t, cfg)
			dropAndWait(t, s, nextConn(t, f), 1)
			if _, err := s.Call(context.Background(), lookup("after")); err != nil {
				t.Fatalf("Call: %v", err)
			}
			wantResumed := tt.wantID == "s1"
			select {
			case r := <-resumed:
				if r != wantResumed {
					t.Errorf("OnReconnect(%v), want %v", r, wantResumed)
				}
			default:
				t.Error("OnReconnect wasn't called before the call went through")
			}
			if info := s.Info(); info.SessionID != tt.wantID || info.Resumed != wantResumed {
				t.Errorf("Info() = %q, resumed %v; want %q, %v", info.SessionID, info.Resumed, tt.wantID, wantResumed)
			}
			f.mu.Lock()
			hellos := slices.Clone(f.hellos)
			f.mu.Unlock()
			if len(hellos) != 2 {
				t.Fatalf("%d Hellos, want 2", len(hellos))
			}
			if r := hellos[0].GetResume(); r != nil {
				t.Errorf("the first Hello resumes %v: there's nothing to resume", r)
			}
			r := hellos[1].GetResume()
			if !tt.wantResume {
				if r != nil {
					t.Errorf("the reconnect's Hello resumes %q with %d Handles, want none", r.GetSession(), len(r.GetHandles()))
				}
				return
			}
			if r.GetSession() != "s1" || string(r.GetSecret()) != "secret-1" || !slices.Equal(r.GetHandles(), []uint64{7, 9}) {
				t.Errorf("the reconnect's Hello resumes %q with %d Handles, want s1 with its secret and Handles 7 and 9", r.GetSession(), len(r.GetHandles()))
			}
		})
	}
}

func TestResumeUsesTheLatestSecret(t *testing.T) {
	f := newFakeServer()
	f.resumes = true
	f.onCall = answerLookups
	cfg := testConfig(f)
	cfg.Handles = func() []uint64 { return nil }
	s := open(t, cfg)
	dropAndWait(t, s, nextConn(t, f), 1)
	if _, err := s.Call(context.Background(), lookup("one")); err != nil {
		t.Fatalf("Call: %v", err)
	}
	dropAndWait(t, s, nextConn(t, f), 2)
	if _, err := s.Call(context.Background(), lookup("two")); err != nil {
		t.Fatalf("Call: %v", err)
	}
	f.mu.Lock()
	last := f.hellos[len(f.hellos)-1].GetResume()
	f.mu.Unlock()
	// The first resume's HelloResult gave a new secret, on connection 2.
	if last.GetSession() != "s1" || string(last.GetSecret()) != "secret-2" {
		t.Errorf("the second resume is %v, want s1 with the secret the first resume gave", last)
	}
	if info := s.Info(); info.SessionID != "s1" || !info.Resumed {
		t.Errorf("Info() = %+v, want s1, resumed", info)
	}
}

func TestCloseEndsTheSessionWithCode1000(t *testing.T) {
	// The code-1000 close takes a while to write, long enough for the
	// supervisor to close the connection first, if it's told to stop then.
	for range 5 {
		f := newFakeServer()
		s := open(t, testConfig(f))
		conn := nextConn(t, f)
		conn.normalDelay.Store(int64(50 * time.Millisecond))
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
		if !conn.closedNormally.Load() {
			t.Fatal("Close dropped the connection: it should close it with code 1000, so the server releases the Handles at once (ADR 0040)")
		}
	}
}

// TestRepliedFoldersInOrder checks a reply's folders reach OnFolders in the
// order the server sent them among the pushes, before the reply is
// delivered, so a push read after the reply isn't overwritten by them
// (#406).
func TestRepliedFoldersInOrder(t *testing.T) {
	ctx := context.Background()
	f := newFakeServer()
	var mu sync.Mutex
	var seen []string
	note := func(s string) {
		mu.Lock()
		defer mu.Unlock()
		seen = append(seen, s)
	}
	push := func(c *fakeConn, id uint64) {
		c.send(&flarefsv1.ServerMessage{Kind: &flarefsv1.ServerMessage_Changes{Changes: &flarefsv1.Changes{
			Changes: []*flarefsv1.Change{{Id: id, Kind: flarefsv1.ChangeKind_CHANGE_KIND_INFO}},
		}}})
	}
	f.onCall = func(c *fakeConn, m *flarefsv1.ClientMessage) {
		push(c, 1)
		c.reply(&flarefsv1.Reply{Id: m.GetId(), Folders: []*flarefsv1.Entry{{Id: 2, Kind: flarefsv1.Kind_KIND_FOLDER}}})
		push(c, 3)
	}
	cfg := testConfig(f)
	cfg.OnChanges = func(cs []*flarefsv1.Change) { note(fmt.Sprintf("push %d", cs[0].GetId())) }
	cfg.OnFolders = func(fs []*flarefsv1.Entry) { note(fmt.Sprintf("folder %d", fs[0].GetId())) }
	s := open(t, cfg)
	if _, err := s.Call(ctx, lookup("a")); err != nil {
		t.Fatal(err)
	}
	note("delivered")
	waitFor(t, func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(seen) == 4
	}, "the second push")
	mu.Lock()
	defer mu.Unlock()
	if seen[0] != "push 1" || seen[1] != "folder 2" || !slices.Contains(seen[2:], "push 3") || !slices.Contains(seen[2:], "delivered") {
		t.Errorf("seen %q, want push 1, then folder 2, then the reply and push 3", seen)
	}
}
