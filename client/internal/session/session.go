// Package session holds the client's Session with a Volume: one WebSocket
// carrying the flarefs.v1 envelope, with calls matched to their replies,
// pushed changes handed to a subscriber, and reconnecting after a drop.
package session

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"sync"
	"sync/atomic"
	"time"

	flarefsv1 "github.com/andrewheberle/flarefs/client/internal/gen/flarefs/v1"
	"github.com/andrewheberle/flarefs/client/internal/logattr"
	"github.com/andrewheberle/flarefs/client/internal/printable"
	"github.com/andrewheberle/flarefs/client/internal/tracing"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
)

// ProtocolVersion is the protocol version the client speaks in Hello.
const ProtocolVersion = 1

// Defaults for the zero values in Config.
const (
	DefaultReconnectTimeout = 30 * time.Second
	// DefaultPingInterval is also each ping's timeout, so a connection that
	// has silently died is noticed within about twice this. A server can
	// answer a ping only after the calls sent before it, so a ping that
	// times out while replies to calls arrive is sent again instead of
	// dropping the connection. Cloudflare answers protocol pings without
	// waking the Volume's Durable Object, so they cost the server nothing.
	DefaultPingInterval = 5 * time.Second
	// DefaultSlowReply is how long a call waits for its reply before its
	// connection is pinged at once.
	DefaultSlowReply  = 2 * time.Second
	DefaultMinBackoff = 250 * time.Millisecond
	DefaultMaxBackoff = 10 * time.Second
	// DefaultReplyTimeout is longer than any call should take, such as a
	// Commit the server holds for its chunks (ADR 0021, at most 60 s).
	DefaultReplyTimeout = 2 * time.Minute
)

var (
	// ErrNoReply is returned by a call the server didn't answer within the
	// reply timeout. It wraps context.DeadlineExceeded.
	ErrNoReply = errors.New("the server didn't reply")

	// ErrDisconnected is returned by calls made while the Session has been
	// disconnected for longer than its reconnect timeout.
	ErrDisconnected = errors.New("disconnected from the server")

	// ErrConnectionLost is returned by a call whose connection dropped after
	// the call was sent and before its reply arrived, so whether the server
	// applied it is unknown.
	ErrConnectionLost = errors.New("the connection dropped before the server replied")

	// ErrRejected marks a connection the server refused outright, such as
	// for a wrong token or an unknown Volume. The Session stops trying.
	ErrRejected = errors.New("the server rejected the connection")

	// ErrNoCacheKey is a server that answered a Hello carrying a device ID
	// with no cache key: one from before ADR 0024. The Session stops
	// trying, so the client fails closed rather than mount without one.
	ErrNoCacheKey = errors.New("the server sent no cache key for this Device: it needs upgrading")

	// ErrClosed is returned by calls made after Close.
	ErrClosed = errors.New("the session is closed")
)

// RefusalError is a call the server refused, with the refusal's code.
type RefusalError struct {
	Code flarefsv1.Code
	// Detail is the server's description, which often quotes a file's
	// name, so Error includes it only if tracing.SetNames allowed names.
	Detail string
}

func (e *RefusalError) Error() string {
	if !tracing.Names() || e.Detail == "" {
		return fmt.Sprintf("refused with %s", e.Code)
	}
	return fmt.Sprintf("refused with %s: %s", e.Code, printable.Line(e.Detail))
}

// Transport is one connection to the server, carrying binary messages.
type Transport interface {
	// Read returns the next message.
	Read(ctx context.Context) ([]byte, error)
	// Write sends one message. It may be called concurrently with Read and
	// with other Writes.
	Write(ctx context.Context, msg []byte) error
	// Ping checks that the other end still answers. If ctx ends before the
	// answer comes, the error wraps ctx's, and the connection stays usable
	// unless the ping was still being written.
	Ping(ctx context.Context) error
	// Close closes the connection, ending any Read.
	Close() error
}

// Dialer opens a Transport to a Volume's Session endpoint. An error
// wrapping ErrRejected is permanent.
type Dialer interface {
	Dial(ctx context.Context) (Transport, error)
}

// Config sets up a Session.
type Config struct {
	Dialer Dialer
	// Machine is sent in Hello, for display. The server refuses one that
	// breaks the rule for Hello's machine in the schema.
	Machine string
	// DeviceID is sent in Hello, for the Device's cache key (ADR 0024).
	// With one, a server that sends no key fails with ErrNoCacheKey.
	DeviceID string
	// ReconnectTimeout is how long calls wait for a dropped connection to
	// come back before failing with ErrDisconnected.
	ReconnectTimeout time.Duration
	// SingleTry has Open try to connect once, for up to the reconnect
	// timeout, rather than again after a failure that may pass. Reconnects
	// still try until they succeed.
	SingleTry bool
	// PingInterval is how often a connection is pinged, and how long each
	// ping may take before the connection is dropped, unless a reply to a
	// call arrived meanwhile.
	PingInterval time.Duration
	// SlowReply is how long a call waits for its reply before its
	// connection is pinged at once, rather than at the next interval.
	SlowReply time.Duration
	// ReplyTimeout is how long a call waits for its reply once it's
	// written, whatever its context says, before failing with ErrNoReply.
	ReplyTimeout time.Duration
	// MinBackoff and MaxBackoff bound the wait between reconnect attempts.
	MinBackoff time.Duration
	MaxBackoff time.Duration
	Logger     *slog.Logger
	// OnChanges receives each push of changes made by other Sessions, in
	// order, on one goroutine. It must not block for long or make calls.
	OnChanges func(changes []*flarefsv1.Change)
	// OnCatchUp receives the changes made while the Session was
	// disconnected (ADR 0048), all at once and in order, right after an
	// OnHello whose Info has CaughtUp set, on the same goroutine. Unlike
	// OnChanges', they can include the client's own, such as a call's whose
	// reply was lost. It must not block for long or make calls.
	OnCatchUp func(changes []*flarefsv1.Change)
	// OnLostChunks receives each list of the chunks the Volume has lost, as
	// their SHA-256, which the server pushes after a garbage collection run
	// (ADR 0030), on the same goroutine as OnChanges. It must not block for
	// long or make calls.
	OnLostChunks func(hashes [][]byte)
	// OnUsage receives the Volume's size and Used space (ADR 0037): from
	// each connection's Hello, before any call is sent on it, and from each
	// Usage push, on the same goroutine as OnChanges. It must not block for
	// long or make calls.
	OnUsage func(Usage)
	// OnFolders receives the folders a reply says its call added a name to
	// or took one from, as they are after it (#406), on the same goroutine
	// as OnChanges, in order with the pushes, before the reply is
	// delivered. It must not block for long or make calls.
	OnFolders func(folders []*flarefsv1.Entry)
	// Handles, if set, gives the server Handles the client still holds, for
	// a reconnect to resume the Session with (ADR 0040). It's called during
	// each reconnect, before its Hello, and must not block for long or make
	// calls. Without it, a reconnect starts a new Session.
	Handles func() []uint64
	// Resume, if set, is the Info of a Session that ended for good, as the
	// server refused its reconnect. Open's Hello offers to resume it, as a
	// reconnect's does with Handles, so one let back in within its grace keeps
	// them, rather than finding its files held by its old self. The Info then
	// says whether it was resumed.
	Resume *Info
	// OnHello receives what each connection's Hello was answered with: the
	// first before Open returns, and each reconnect's before OnReconnect.
	// It's called before anything else the connection brings is handled,
	// its pushes included, and after everything the one before it did.
	// If the Volume's Incarnation has changed (ADR 0027), calls made before
	// must not go out on the new connection, as their IDs may now be other
	// files': one whose context ends before OnHello returns doesn't, as no
	// call is sent once its context has ended. Unless the Info has CaughtUp
	// set, everything cached before may be stale, as pushes were missed. It
	// must not block for long or make calls.
	OnHello func(Info)
	// OnOpen is called once, before Open returns, with the Session it then
	// returns, which can make calls. However soon the connection drops, the
	// Session connects again, and calls OnReconnect, only after OnOpen has
	// returned. It must not call Close, or wait for a call: that could wait
	// for a reconnect.
	OnOpen func(*Session)
	// OnReconnect is called after the Session has connected again, before
	// any call is sent on the new connection. resumed says the
	// reconnect resumed the Session (ADR 0040), keeping every Handle that
	// Handles gave; otherwise it's a new Session, and the server released
	// them all.
	OnReconnect func(resumed bool)
	// OnEnd is called once, with the reason, if the Session ends for good by
	// itself rather than by Close: the server refused a reconnect in a way
	// that Permanent reports, or the sign-in ended (Tokens). A refused
	// reconnect is told of before any call fails because of it. It must not
	// block for long, make calls or call Close, which waits for it.
	OnEnd func(err error)
	// Tokens, if set, is where the Dialer's credential comes from. The
	// Session then renews its sign-in in place as the credential changes
	// (ADR 0041), rather than being closed when it expires. It should be
	// the source the Dialer uses.
	Tokens TokenSource
	// ExpiredLimit is how long after the sign-in expired, without being
	// renewed, Lapsed reports that it has lapsed, or 0 for never.
	ExpiredLimit time.Duration
	// OnRenewed is called when a sign-in that had expired has been renewed
	// with no reconnect, once what the server withheld has been handled. That
	// can be long after the call that had it renewed stopped waiting. It must
	// not block for long or make calls.
	OnRenewed func()
	// OnCachesStale is called when a renewal finds the server couldn't send
	// every change made while the sign-in was expired, before any reply to
	// a call sent after the renewal is delivered, on the same goroutine as
	// OnChanges. Everything cached may be stale, as after a reconnect that
	// didn't catch up. It must not block for long or make calls.
	OnCachesStale func()
	// Now is the clock that says how old the caches are and whether the
	// sign-in has expired, time.Now if nil.
	Now func() time.Time
	// Kept, if set, is the Cursor of the caches an earlier mount kept on
	// disk (ADR 0048), which the first Hello asks to catch them up from.
	Kept *Cursor
	// Restore, if set, loads the caches kept on disk, unsealing them with
	// the Device's cache key, when the first Hello answered catches them up
	// from Kept. It's called before that Hello's OnHello. If it fails, the
	// caches start empty: the Info has no CaughtUp, and the changes are
	// dropped. It must not block for long or make calls.
	Restore func(cacheKey []byte) error
}

// Info describes the server's side of the current connection.
type Info struct {
	// SessionID identifies the Session for diagnostics. A reconnect keeps it
	// if it resumes the Session (ADR 0040), and otherwise starts a new one.
	SessionID   string
	VolumeLabel string
	// HoldsCommits says the server holds a Commit marked await_chunks
	// until its chunks are recorded (ADR 0021).
	HoldsCommits bool
	// AcceptsDeltas says the server takes a Commit that carries a delta in
	// place of its extents (ADR 0039).
	AcceptsDeltas bool
	// AcceptsCommitAttributes says the server applies a Commit's attributes
	// (ADR 0010).
	AcceptsCommitAttributes bool
	// CacheKey is the Device's cache key for the Volume (ADR 0024), when
	// Config.DeviceID is set: 32 bytes, held only in memory.
	CacheKey []byte
	// Resumed says the connection's Hello resumed the Session the last one
	// had (ADR 0040).
	Resumed bool
	// CaughtUp says the caches kept from the last connection can be, once
	// OnCatchUp has any changes made since (ADR 0048). For the first
	// connection, it says Config.Restore restored those kept on disk.
	CaughtUp bool
	// Incarnation is the Volume's, which only a Rollback changes (ADR
	// 0027), or empty from a server that has none.
	Incarnation []byte
	// DeviceSettings are the telemetry settings the Volume gives the Device
	// (ADR 0029), or nil for none. Their header values are credentials,
	// never to be logged.
	DeviceSettings *flarefsv1.DeviceSettings
	// resumeSecret resumes the Session after a drop, held only in memory.
	resumeSecret []byte
	// caught is how many changes the connection was caught up on.
	caught int
}

// Usage is a Volume's size and Used space (ADR 0037).
type Usage struct {
	// Limited is set when the Volume has a size; without one it's
	// unlimited, and Size is 0.
	Limited bool
	Size    uint64
	// Used is the total size of the Volume's live files, which can be more
	// than Size when the size was set below it.
	Used uint64
}

// usageOf reads a Usage from what a Hello reply or a Usage push carries.
func usageOf(m interface {
	GetUsed() uint64
	GetSize() uint64
}, limited bool) Usage {
	return Usage{Limited: limited, Size: m.GetSize(), Used: m.GetUsed()}
}

// CacheKeyLength is the length of a Device's cache key, in bytes.
const CacheKeyLength = 32

// Session is a client's Session with a Volume. Its methods are safe for
// concurrent use.
type Session struct {
	cfg    Config
	log    *slog.Logger
	nextID atomic.Uint64

	reconnects, changes atomic.Uint64
	renewals            renewals
	cursor              cursor
	// restore is Config.Restore until the first Hello is answered.
	restore atomic.Pointer[func([]byte) error]
	// chunkPass is the Chunk pass the last Hello or Renew answered with
	// (ADR 0046), held only in memory.
	chunkPass atomic.Pointer[string]
	expiry    expiry

	mu sync.Mutex
	// conn is the live connection, or nil while reconnecting.
	conn *connection
	info Info
	// up is closed when a connection comes up or the Session ends.
	up chan struct{}
	// downSince is when the last connection dropped.
	downSince time.Time
	// reconnectTried is set once a try to reconnect after that has failed,
	// and reconnectFailed is closed, and replaced, as the next one does.
	reconnectTried  bool
	reconnectFailed chan struct{}
	// err ends the Session: ErrClosed, or a permanent failure.
	err error

	closeOnce sync.Once
	closed    chan struct{}
	done      chan struct{}
}

// Open connects and says Hello. A failure to connect, such as at a sign-in
// or boot that runs before the network is up, or a 5xx or 429 from the
// server, is retried with backoff for up to the reconnect timeout, counted
// from the call (ADR 0032). A permanent failure, such as a refused token or
// an unknown Volume, is returned at once, as is any with Config.SingleTry.
// After that, the Session reconnects by itself until Close.
func Open(ctx context.Context, cfg Config) (*Session, error) {
	if cfg.Dialer == nil {
		return nil, errors.New("session: no Dialer")
	}
	if cfg.ReconnectTimeout <= 0 {
		cfg.ReconnectTimeout = DefaultReconnectTimeout
	}
	if cfg.PingInterval <= 0 {
		cfg.PingInterval = DefaultPingInterval
	}
	if cfg.ReplyTimeout <= 0 {
		cfg.ReplyTimeout = DefaultReplyTimeout
	}
	if cfg.SlowReply <= 0 {
		cfg.SlowReply = DefaultSlowReply
	}
	if cfg.MinBackoff <= 0 {
		cfg.MinBackoff = DefaultMinBackoff
	}
	if cfg.MaxBackoff < cfg.MinBackoff {
		cfg.MaxBackoff = max(DefaultMaxBackoff, cfg.MinBackoff)
	}
	s := &Session{
		cfg:    cfg,
		log:    cfg.Logger,
		up:     make(chan struct{}),
		closed: make(chan struct{}),
		done:   make(chan struct{}),

		reconnectFailed: make(chan struct{}),
	}
	if s.log == nil {
		s.log = slog.New(slog.DiscardHandler)
	}
	s.cursor.now = cfg.Now
	if s.cursor.now == nil {
		s.cursor.now = time.Now
	}
	if cfg.Kept != nil {
		s.cursor.start(*cfg.Kept)
	}
	if cfg.Restore != nil {
		s.restore.Store(&cfg.Restore)
	}
	onCachesStale := cfg.OnCachesStale
	s.cfg.OnCachesStale = func() {
		if onCachesStale != nil {
			onCachesStale()
		}
		s.cursor.restarted()
	}
	onChanges := cfg.OnChanges
	s.cfg.OnChanges = func(changes []*flarefsv1.Change) {
		s.changes.Add(uint64(len(changes)))
		if onChanges != nil {
			onChanges(changes)
		}
	}
	conn, info, err := s.open(ctx)
	if err != nil {
		return nil, err
	}
	s.goLive(conn, info)
	if cfg.OnOpen != nil {
		cfg.OnOpen(s)
	}
	go s.supervise(conn)
	return s, nil
}

// Cursor returns how far through the Volume's changes the caches reflect
// it, to keep them on disk with (ADR 0048), or nil if they're not to be
// kept: the cursor isn't known, as after a call that may have changed the
// Volume got no reply, or the caches last started empty more than 7 days
// ago. Take it once the Session is closed, and before the caches, so no
// push moves it past them.
func (s *Session) Cursor() *Cursor { return s.cursor.toKeep() }

// Info returns the current connection's Session ID and the Volume's label.
func (s *Session) Info() Info {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.info
}

// ChunkPass returns the Session's Chunk pass (ADR 0046), which its chunk
// requests send beside their bearer token so the Worker checks them
// without KV, or "" if the server gave none. It's the one the last Hello
// or Renew answered with, so it expires with the sign-in that Renew
// carried. An expired one costs nothing: the Worker falls back to the
// bearer token.
func (s *Session) ChunkPass() string {
	if p := s.chunkPass.Load(); p != nil {
		return *p
	}
	return ""
}

func (s *Session) setChunkPass(pass string) {
	s.chunkPass.Store(&pass)
}

// Stats describes a Session's connection since it was opened.
type Stats struct {
	// Connected is set while a connection is up.
	Connected bool
	// Reconnects counts the times the Session connected again after a
	// drop.
	Reconnects uint64
	// Changes counts the changes by other Sessions pushed to this one.
	Changes uint64
	// Renewals counts the Session's renewals of its sign-in.
	Renewals Renewals
}

// Stats returns the Session's state and counts.
func (s *Session) Stats() Stats {
	s.mu.Lock()
	connected := s.conn != nil
	s.mu.Unlock()
	return Stats{Connected: connected, Reconnects: s.reconnects.Load(), Changes: s.changes.Load(), Renewals: s.renewals.stats()}
}

// Close ends the Session. Calls waiting for a reconnect fail with
// ErrClosed, and so do later calls. It returns once nothing a connection
// brought is still being handled, so Cursor then gives where the caches
// are.
func (s *Session) Close() error {
	s.closeOnce.Do(func() {
		s.mu.Lock()
		if s.err == nil {
			s.err = ErrClosed
		}
		conn := s.conn
		s.mu.Unlock()
		if conn != nil {
			// Code 1000 ends the Session at once, releasing its Handles,
			// rather than leaving them for the grace a drop gets (ADR 0040).
			// It's sent before closed is, so supervise can't close the
			// connection first, without a code.
			conn.closeNormally(ErrClosed, "unmounting")
		}
		close(s.closed)
	})
	<-s.done
	return nil
}

// callOneof is the ClientMessage field that holds the call.
var callOneof = (&flarefsv1.ClientMessage{}).ProtoReflect().Descriptor().Oneofs().ByName("call")

// spanNames names the span of each kind of call, such as "call open".
var spanNames = func() map[protoreflect.Name]string {
	fields := callOneof.Fields()
	names := make(map[protoreflect.Name]string, fields.Len())
	for i := range fields.Len() {
		names[fields.Get(i).Name()] = "call " + string(fields.Get(i).Name())
	}
	return names
}()

// CallKind names the kind of call msg carries, such as "open" or
// "commit", or returns "unknown".
func CallKind(msg *flarefsv1.ClientMessage) string {
	if f := msg.ProtoReflect().WhichOneof(callOneof); f != nil {
		return string(f.Name())
	}
	return "unknown"
}

// Call sends msg, which must carry a call and no id, and returns the reply.
// A refusal is returned as a *RefusalError. While the connection is down,
// Call waits for it to come back, for up to the reconnect timeout counted
// from the drop.
//
// A call that only reads (see resent) whose connection drops before
// its reply arrives is sent again on the next connection. Any other call
// then fails with ErrConnectionLost, since whether the server applied it is
// unknown.
//
// With Config.Tokens set, a renewed token is sent ahead of the call, and a
// call the server refused because the sign-in had expired is renewed and
// sent once more, as the server didn't apply it.
//
// What the reply says is recorded in a cache through WithRecord, not once
// Call returns: a newer push may have been applied by then.
func (s *Session) Call(ctx context.Context, msg *flarefsv1.ClientMessage) (reply *flarefsv1.Reply, err error) {
	ctx, span := tracing.Start(ctx, spanName(msg))
	defer endCall(span, &err)
	renewedAfterExpiry := false
	for {
		s.mu.Lock()
		err, conn, up := s.err, s.conn, s.up
		deadline := s.downSince.Add(s.cfg.ReconnectTimeout)
		s.mu.Unlock()
		if err != nil {
			return nil, err
		}
		if conn != nil {
			if err := s.renewAhead(ctx, conn); err != nil && !releaseThrough(msg, err) {
				if errors.Is(err, errNotSent) {
					continue // the connection had already gone: wait for the next
				}
				return nil, err
			}
			reply, err := s.callOn(ctx, conn, msg, recordOf(ctx))
			if errors.Is(err, errNotSent) {
				continue // the connection had already gone: wait for the next
			}
			if expiredRefusal(err) && s.cfg.Tokens != nil && !renewedAfterExpiry {
				renewedAfterExpiry = true
				if err := s.renewAfterExpiry(ctx, conn); err != nil && !errors.Is(err, errNotSent) {
					return nil, err
				}
				s.renewals.expired.Add(1)
				continue
			}
			if errors.Is(err, ErrConnectionLost) && resent[CallKind(msg)] {
				s.log.DebugContext(ctx, "sending a call again after the connection dropped", slog.String("call", CallKind(msg)))
				continue
			}
			return reply, err
		}
		wait := time.Until(deadline)
		if wait <= 0 {
			return nil, ErrDisconnected
		}
		timer := time.NewTimer(wait)
		select {
		case <-up:
		case <-timer.C:
		case <-s.closed:
		case <-ctx.Done():
			timer.Stop()
			return nil, ctx.Err()
		}
		timer.Stop()
	}
}

// resent holds the kinds of call that Call sends again when their
// connection drops before the reply: those that change nothing on the
// server, so sending one twice does no harm.
var resent = map[string]bool{
	"lookup":           true,
	"read_dir":         true,
	"get_extents":      true,
	"missing_chunks":   true,
	"list_generations": true,
	"list_deleted":     true,
}

// callOn sends msg on conn and maps a refusal to a *RefusalError.
func (s *Session) callOn(ctx context.Context, conn *connection, msg *flarefsv1.ClientMessage, record func(*flarefsv1.Reply)) (*flarefsv1.Reply, error) {
	m := proto.CloneOf(msg)
	m.Id = s.nextID.Add(1)
	reply, err := conn.call(ctx, m, record)
	if err != nil {
		return nil, err
	}
	return s.result(ctx, reply)
}

// result returns reply, or a refusal in it as a *RefusalError.
func (s *Session) result(ctx context.Context, reply *flarefsv1.Reply) (*flarefsv1.Reply, error) {
	if e := reply.GetError(); e != nil {
		s.log.DebugContext(ctx, "call refused", slog.String("code", e.GetCode().String()), slog.String("detail", e.GetDetail()))
		return nil, &RefusalError{Code: e.GetCode(), Detail: e.GetDetail()}
	}
	return reply, nil
}

// spanName names the span of msg's call.
func spanName(msg *flarefsv1.ClientMessage) string {
	if f := msg.ProtoReflect().WhichOneof(callOneof); f != nil {
		return spanNames[f.Name()]
	}
	return "call"
}

// endCall ends a call's span, with the code of a refusal.
func endCall(span trace.Span, err *error) {
	var r *RefusalError
	if span.IsRecording() && errors.As(*err, &r) {
		span.SetAttributes(attribute.String("flarefs.refusal", r.Code.String()))
	}
	tracing.End(span, err)
}

// Send sends msg, which must carry a call and no id, as Call does, but
// returns once it's written, with a function that waits for the reply and
// returns it as Call would. Calls made after Send returns reach the server
// after msg. wait must be called, from any goroutine.
//
// Unlike Call, Send doesn't wait for a connection that's down: it returns
// an error wrapping ErrDisconnected at once. It's for calls that don't
// matter once the Session's connection has gone, such as a Release: the
// server releases a Session's Handles as it ends the Session.
//
// With Config.Tokens set, a renewed token is sent ahead of msg, as Call
// does. If the server refuses msg because the sign-in had expired, wait
// renews it and sends msg once more, which then reaches the server after
// any call sent between Send and wait.
func (s *Session) Send(ctx context.Context, msg *flarefsv1.ClientMessage) (wait func(context.Context) (*flarefsv1.Reply, error), err error) {
	ctx, span := tracing.Start(ctx, spanName(msg))
	defer func() {
		if err != nil {
			endCall(span, &err)
		}
	}()
	s.mu.Lock()
	serr, conn := s.err, s.conn
	s.mu.Unlock()
	switch {
	case serr != nil:
		return nil, serr
	case conn == nil:
		return nil, fmt.Errorf("sending while the connection is down: %w", ErrDisconnected)
	}
	if err := s.renewAhead(ctx, conn); err != nil && !releaseThrough(msg, err) {
		if errors.Is(err, errNotSent) {
			return nil, fmt.Errorf("the connection had gone when sending: %w", ErrDisconnected)
		}
		return nil, err
	}
	m := proto.CloneOf(msg)
	m.Id = s.nextID.Add(1)
	await, err := conn.send(ctx, m, recordOf(ctx))
	if errors.Is(err, errNotSent) {
		return nil, fmt.Errorf("the connection had gone when sending: %w", ErrDisconnected)
	}
	if err != nil {
		return nil, err
	}
	return func(wctx context.Context) (reply *flarefsv1.Reply, err error) {
		defer endCall(span, &err)
		reply, err = await(wctx)
		if err != nil {
			return nil, err
		}
		reply, err = s.result(ctx, reply)
		if expiredRefusal(err) && s.cfg.Tokens != nil {
			// Renewed for the calls that follow, but not sent again: a
			// later message, such as a newer change of the same times, may
			// have landed since (ADR 0041). The renewal ends with the
			// Session, as it can wait for another process's lock on the
			// credentials, and unmounting waits for this (ADR 0048).
			rctx, stop := s.untilClosed(wctx)
			defer stop()
			if rerr := s.renewAfterExpiry(rctx, conn); rerr != nil && !errors.Is(rerr, errNotSent) {
				s.log.DebugContext(ctx, "renewing after a message was refused as expired", slog.Any("err", rerr))
			}
		}
		return reply, err
	}, nil
}

// untilClosed returns ctx, cancelled once the Session closes too. Call
// stop once done with it.
func (s *Session) untilClosed(ctx context.Context) (context.Context, func()) {
	ctx, cancel := context.WithCancel(ctx)
	go func() {
		select {
		case <-s.closed:
			cancel()
		case <-ctx.Done():
		}
	}()
	return ctx, cancel
}

// connect dials and says Hello, resuming the Session `prev` describes if
// it's set and there's one to resume (ADR 0040).
func (s *Session) connect(ctx context.Context, prev *Info) (*connection, Info, error) {
	t, err := s.cfg.Dialer.Dial(ctx)
	if err != nil {
		return nil, Info{}, fmt.Errorf("connecting: %w", err)
	}
	since := s.cursor.since()
	// Set on the connection's reading goroutine, before the Hello's answer
	// is delivered.
	var caughtUp bool
	var caught int
	greet := func(h *flarefsv1.HelloResult, ahead []*flarefsv1.Change) {
		if caughtUp = s.hello(h, since, ahead); caughtUp {
			caught = len(ahead)
		}
	}
	conn := newConnection(t, pushes{hello: greet, changes: s.cfg.OnChanges, applied: s.cursor.applied, unanswered: s.cursor.forget, lost: s.cfg.OnLostChunks, usage: s.cfg.OnUsage, folders: s.cfg.OnFolders, stale: s.cfg.OnCachesStale, pass: s.setChunkPass, expires: s.signedInUntil, renewed: s.renewedUntil},
		s.markDown, s.cfg.ReplyTimeout, s.cfg.SlowReply, s.log)
	if c, ok := t.(credentialed); ok {
		conn.sent = c.Credential()
	}
	hello := &flarefsv1.Hello{
		ProtocolVersion: ProtocolVersion,
		Machine:         s.cfg.Machine,
		DeviceId:        s.cfg.DeviceID,
		RenewsSignIn:    s.cfg.Tokens != nil,
		Resume:          s.resumeOf(prev),
	}
	if since != nil {
		hello.SinceSeq, hello.Incarnation = &since.seq, since.incarnation
	}
	reply, err := s.callOn(ctx, conn, &flarefsv1.ClientMessage{Call: &flarefsv1.ClientMessage_Hello{Hello: hello}}, nil)
	if err != nil {
		conn.abandon(err)
		return nil, Info{}, fmt.Errorf("saying hello: %w", err)
	}
	h := reply.GetHello()
	if h == nil {
		err := errors.New("the server answered Hello with something else")
		conn.abandon(err)
		return nil, Info{}, err
	}
	info, err := s.infoOf(h)
	if err != nil {
		conn.abandon(err)
		return nil, Info{}, err
	}
	info.CaughtUp, info.caught = caughtUp, caught
	if info.Resumed {
		s.log.Info("session resumed", slog.String("session", info.SessionID))
	} else {
		attrs := []any{slog.String("session", info.SessionID), slog.String("volume_label", info.VolumeLabel),
			slog.Bool("holds_commits", info.HoldsCommits), slog.Bool("accepts_deltas", info.AcceptsDeltas),
			slog.Bool("accepts_commit_attributes", info.AcceptsCommitAttributes)}
		if prev == nil || prev == s.cfg.Resume { // Open's
			// Whether the caches kept on disk were caught up, as the
			// reconnected line says for a reconnect.
			attrs = append(attrs, slog.Bool("caught_up", info.CaughtUp), slog.Int("changes", caught))
		}
		s.log.Info("session started", attrs...)
	}
	go s.ping(conn)
	return conn, info, nil
}

// infoOf returns what a Hello was answered with, or ErrNoCacheKey if it
// gave a device ID and got no key.
func (s *Session) infoOf(h *flarefsv1.HelloResult) (Info, error) {
	info := Info{
		SessionID:      h.GetSession(),
		VolumeLabel:    h.GetVolumeLabel(),
		HoldsCommits:   h.GetHoldsCommits(),
		AcceptsDeltas:  h.GetAcceptsDeltas(),
		Resumed:        h.GetResumed(),
		Incarnation:    h.GetIncarnation(),
		resumeSecret:   h.GetResumeSecret(),
		DeviceSettings: h.GetDeviceSettings(),

		AcceptsCommitAttributes: h.GetAcceptsCommitAttributes(),
	}
	if s.cfg.DeviceID != "" {
		if len(h.GetCacheKey()) != CacheKeyLength {
			return Info{}, ErrNoCacheKey
		}
		info.CacheKey = h.GetCacheKey()
	}
	return info, nil
}

// hello hands a Hello's answer to Config.OnHello, unless the answer ends
// the Session, then ahead, the changes sent before it, to Config.OnCatchUp
// if they catch the caches up from since, which the Hello asked for. It
// reports whether they do. The first answered restores the caches kept on
// disk first, if they're caught up.
func (s *Session) hello(h *flarefsv1.HelloResult, since *position, ahead []*flarefsv1.Change) bool {
	info, err := s.infoOf(h)
	if err != nil {
		return false
	}
	info.CaughtUp = s.cursor.greeted(h, since)
	if restore := s.restore.Swap(nil); restore != nil && info.CaughtUp {
		if err := (*restore)(info.CacheKey); err != nil {
			// Its text may hold the cache folder's path.
			s.log.Warn("can't restore the folder listings kept at the last unmount, so they start empty", logattr.Local("err", err))
			info.CaughtUp = false
			s.cursor.restarted()
		}
	}
	if s.cfg.OnHello != nil {
		s.cfg.OnHello(info)
	}
	if info.CaughtUp && len(ahead) > 0 && s.cfg.OnCatchUp != nil {
		s.cfg.OnCatchUp(ahead)
	}
	return info.CaughtUp
}

// resumeOf returns the resume for a Hello after another Session's or
// connection's: the Session `prev`
// describes, its secret, and the Handles the client still holds. It returns
// nil if there's nothing to resume, or the client keeps no Handles.
func (s *Session) resumeOf(prev *Info) *flarefsv1.Resume {
	if prev == nil || s.cfg.Handles == nil || prev.SessionID == "" || len(prev.resumeSecret) == 0 {
		return nil
	}
	handles := s.cfg.Handles()
	if len(handles) > maxResumeHandles {
		// The server would refuse it at every try. Without a resume, a new
		// Session starts, and the Handles are registered again.
		s.log.Warn("not resuming the Session: it holds more Handles than a resume can list",
			slog.Int("handles", len(handles)), slog.Int("max", maxResumeHandles))
		return nil
	}
	return &flarefsv1.Resume{Session: prev.SessionID, Secret: prev.resumeSecret, Handles: handles, Incarnation: prev.Incarnation}
}

// maxResumeHandles is the most Handles a resume may list: the server
// refuses more (MAX_RESUME_HANDLES in server/src/volume/object.ts).
const maxResumeHandles = 100_000

// open connects, with backoff, until it succeeds, the failure is
// permanent, or the reconnect timeout has passed since it was called. It
// logs that it's waiting for the server once, rather than at every try.
func (s *Session) open(parent context.Context) (*connection, Info, error) {
	ctx, cancel := context.WithTimeout(parent, s.cfg.ReconnectTimeout)
	defer cancel()
	backoff := s.cfg.MinBackoff
	// last is the last failure, other than one the timeout cut short, which
	// says less about why.
	var last error
	for attempt := 1; ; attempt++ {
		conn, info, err := s.connect(ctx, s.cfg.Resume)
		if err == nil {
			if attempt > 1 {
				s.log.Info("the server answered", slog.Int("attempt", attempt))
			}
			return conn, info, nil
		}
		if Permanent(err) || s.cfg.SingleTry {
			return nil, Info{}, err
		}
		if last == nil || ctx.Err() == nil {
			last = err
		}
		if attempt == 1 {
			s.log.Warn("waiting for the server", slog.Duration("timeout", s.cfg.ReconnectTimeout), slog.Any("err", err))
		}
		select {
		case <-ctx.Done():
		case <-time.After(jitter(backoff)):
		}
		if ctx.Err() != nil {
			if perr := parent.Err(); perr != nil {
				return nil, Info{}, fmt.Errorf("%w: %w", perr, last)
			}
			return nil, Info{}, fmt.Errorf("the server didn't answer within %v: %w", s.cfg.ReconnectTimeout, last)
		}
		backoff = min(backoff*2, s.cfg.MaxBackoff)
	}
}

// jitter returns up to 20% less than backoff, so many clients don't retry
// in step.
func jitter(backoff time.Duration) time.Duration {
	return backoff - time.Duration(rand.Int64N(int64(backoff)/5+1))
}

// goLive makes conn the live connection. If it has failed meanwhile, which
// markDown ignored, it's down again at once.
func (s *Session) goLive(conn *connection, info Info) {
	s.mu.Lock()
	s.conn, s.info = conn, info
	close(s.up)
	s.mu.Unlock()
	if conn.err() != nil {
		s.markDown(conn)
	}
}

// markDown records that conn, if it's the live connection, has failed.
func (s *Session) markDown(conn *connection) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.conn != conn {
		return // still being set up, or already replaced
	}
	s.conn = nil
	s.up = make(chan struct{})
	s.downSince = time.Now()
	s.reconnectTried = false
}

// supervise waits for each connection to drop and replaces it, until the
// Session ends.
func (s *Session) supervise(conn *connection) {
	defer close(s.done)
	for {
		select {
		case <-conn.done:
		case <-s.closed:
			conn.abandon(ErrClosed)
			return
		}
		// A sign-in that has ended ends the Session (tokenFailed), with
		// no reconnect.
		s.mu.Lock()
		ended := s.err
		s.mu.Unlock()
		var next *connection
		var info Info
		err := ended
		if err == nil {
			s.log.Warn("connection lost", slog.Any("err", conn.err()))
		}
		// So nothing the old connection brought is handled after the new
		// one's Hello, or once the Session has ended.
		<-conn.readDone
		if err == nil {
			next, info, err = s.reconnect()
		}
		if err != nil {
			if s.cfg.OnEnd != nil && !errors.Is(err, ErrClosed) {
				s.cfg.OnEnd(err) // before the calls waiting on up fail
			}
			s.mu.Lock()
			if s.err == nil {
				s.err = err
			}
			close(s.up)
			s.mu.Unlock()
			if !errors.Is(err, ErrClosed) {
				s.log.Error("session ended", slog.Any("err", err))
			}
			return
		}
		s.reconnects.Add(1)
		if s.cfg.OnReconnect != nil {
			s.cfg.OnReconnect(info.Resumed)
		}
		s.goLive(next, info)
		conn = next
	}
}

// reconnect tries to connect, with backoff, until it succeeds, the Session
// is closed, or the failure is permanent. Each try resumes the Session the
// last connection had, if it can (ADR 0040).
func (s *Session) reconnect() (*connection, Info, error) {
	s.mu.Lock()
	prev := s.info
	s.mu.Unlock()
	backoff := s.cfg.MinBackoff
	for attempt := 1; ; attempt++ {
		ctx, cancel := context.WithCancel(context.Background())
		go func() {
			select {
			case <-s.closed:
				cancel()
			case <-ctx.Done():
			}
		}()
		start := time.Now()
		conn, info, err := s.connect(ctx, &prev)
		cancel()
		if err == nil {
			// took is this attempt's alone, catch-up included.
			s.log.Info("reconnected", slog.Int("attempt", attempt), slog.Bool("caught_up", info.CaughtUp), slog.Int("changes", info.caught),
				slog.Duration("took", time.Since(start).Round(time.Millisecond)))
			return conn, info, nil
		}
		select {
		case <-s.closed:
			return nil, Info{}, ErrClosed
		default:
		}
		if Permanent(err) {
			return nil, Info{}, err
		}
		s.mu.Lock()
		s.reconnectTried = true
		close(s.reconnectFailed)
		s.reconnectFailed = make(chan struct{})
		s.mu.Unlock()
		s.log.Warn("reconnect failed", slog.Int("attempt", attempt), slog.Any("err", err))
		select {
		case <-time.After(jitter(backoff)):
		case <-s.closed:
			return nil, Info{}, ErrClosed
		}
		backoff = min(backoff*2, s.cfg.MaxBackoff)
	}
}

// Permanent reports whether err, why a Session ended or couldn't be opened,
// is the server refusing it for good, so that trying again at once can't
// help: ErrRejected, ErrNoCacheKey or a protocol version it doesn't speak.
func Permanent(err error) bool {
	if errors.Is(err, ErrRejected) || errors.Is(err, ErrNoCacheKey) {
		return true
	}
	var r *RefusalError
	return errors.As(err, &r) && r.Code == flarefsv1.Code_CODE_UNSUPPORTED_PROTOCOL
}

// ping checks conn every PingInterval, and at once when a call has waited
// SlowReply for its reply. It drops conn if a ping fails, or takes longer
// than PingInterval with no reply to a call arriving meanwhile, so a dead
// connection is noticed even while no calls are made.
//
// If a reply did arrive, it pings again at once instead: the server can
// answer pings in turn with the calls before them, so it's only behind
// (#693). What the server pushes doesn't count, as it could keep arriving
// after the sending direction alone had died.
func (s *Session) ping(conn *connection) {
	ticker := time.NewTicker(s.cfg.PingInterval)
	defer ticker.Stop()
	for {
		select {
		case <-conn.done:
			return
		case <-ticker.C:
		case <-conn.slow:
		}
		for {
			before := conn.replies.Load()
			ctx, cancel := context.WithTimeout(context.Background(), s.cfg.PingInterval)
			err := conn.t.Ping(ctx)
			cancel()
			if err == nil {
				break
			}
			replies := conn.replies.Load() - before
			if !errors.Is(err, context.DeadlineExceeded) || replies == 0 {
				conn.fail(fmt.Errorf("ping: %w", err))
				return
			}
			s.log.Debug("ping timed out, but the server is answering calls, so pinging again",
				slog.Duration("timeout", s.cfg.PingInterval), slog.Int64("replies", replies))
		}
	}
}
