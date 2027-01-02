package session

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	flarefsv1 "github.com/andrewheberle/flarefs/client/internal/gen/flarefs/v1"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"
	"google.golang.org/protobuf/proto"
)

// errNotSent is returned by connection.call when the connection had already
// gone before the call was written, so the call can safely go on the next.
var errNotSent = errors.New("the connection is gone")

// pushes receives what the server pushes, each kind with its own function,
// which may be nil.
type pushes struct {
	changes func([]*flarefsv1.Change)
	// applied is told the seq of the last change of a push, once changes
	// has it, and everything the server sent before it has been handled.
	applied func(seq uint64)
	// unanswered is called when a call that may have changed the Volume
	// got no reply within the reply timeout.
	unanswered func()
	lost       func([][]byte)
	usage      func(Usage)
	// hello receives a Hello's answer, before anything read after it is
	// handled, and before the answer is delivered, with the changes sent
	// ahead of it to catch the caches up (ADR 0048).
	hello func(h *flarefsv1.HelloResult, ahead []*flarefsv1.Change)
	// folders receives the folders a reply says its call changed the
	// names of, before the reply is delivered.
	folders func([]*flarefsv1.Entry)
	// stale is called when a Renew's reply says the server couldn't send
	// every change withheld while the sign-in was expired.
	stale func()
	// pass receives the Chunk pass a Hello's or a Renew's answer gives,
	// or "" for none (ADR 0046), before the answer is delivered.
	pass func(string)
	// expires receives when the sign-in expires, in milliseconds since the
	// epoch or nil for never, from a Hello's answer, and renewed from a
	// Renew's, before the answer is delivered.
	expires, renewed func(ms *uint64)
}

// connection is one Transport, with the calls waiting for replies on it.
type connection struct {
	t      Transport
	pushes pushes
	// onFail is called once, as the connection fails, before any call can
	// see that it has.
	onFail func(*connection)
	// replyTimeout bounds the wait for a reply once a call is written.
	replyTimeout time.Duration
	// slowReply is how long a call waits for its reply before it asks for
	// a ping at once, on slow.
	slowReply time.Duration
	slow      chan struct{}
	log       *slog.Logger

	// renewMu orders Renews with the calls behind them, and guards sent,
	// the credential the server last had for this connection: the one it
	// was opened with, or the last Renew's.
	renewMu sync.Mutex
	sent    string
	// renewAnswered is closed once the last Renew sent has been answered, or
	// won't be. It's nil before the first, and guarded by renewMu.
	renewAnswered chan struct{}
	// renews counts the Renews sent, each counted before it's written.
	renews atomic.Int64
	// replies counts the replies read, so a ping that times out can tell a
	// server that is behind from a dead connection.
	replies atomic.Int64

	mu      sync.Mutex
	pending map[uint64]waiting
	failErr error
	// done is closed once the connection has failed.
	done chan struct{}
	// readErr is why reading ended, such as the server's close code, which
	// a failed write can beat to failErr. It's set before readDone closes.
	readErr  error
	readDone chan struct{}
}

// waiting is a call waiting for its reply: ch takes it, once record, if not
// nil, has it (WithRecord).
type waiting struct {
	ch     chan *flarefsv1.Reply
	record func(*flarefsv1.Reply)
}

func newConnection(t Transport, p pushes, onFail func(*connection), replyTimeout, slowReply time.Duration, log *slog.Logger) *connection {
	c := &connection{
		t:            t,
		pushes:       p,
		onFail:       onFail,
		replyTimeout: replyTimeout,
		slowReply:    slowReply,
		slow:         make(chan struct{}, 1),
		log:          log,
		pending:      make(map[uint64]waiting),
		done:         make(chan struct{}),
		readDone:     make(chan struct{}),
	}
	go c.read()
	return c
}

// call sends msg, whose id is set, and waits for its reply, as send does.
func (c *connection) call(ctx context.Context, msg *flarefsv1.ClientMessage, record func(*flarefsv1.Reply)) (*flarefsv1.Reply, error) {
	await, err := c.send(ctx, msg, record)
	if err != nil {
		return nil, err
	}
	return await(ctx)
}

// send writes msg, whose id is set, and returns a function that waits for
// its reply. Whatever is written after send returns reaches the server
// after msg. record, if not nil, is given the reply first, as WithRecord
// says.
//
// A call whose ctx is already done isn't sent. Once msg is being written,
// the server may act on it, so ctx no longer stops it:
//   - The write ignores ctx. coder/websocket closes the connection when a
//     write's context is cancelled, which would fail every call on it.
//   - The wait for the reply ignores ctx too. It ends with the reply, the
//     connection failing, or the reply timeout. A file system call that a
//     signal interrupts then returns what the server did: a create the
//     server made isn't reported as failed, which the caller's retry
//     would find, and a lookup isn't thrown away, to be made again.
//
// Hello is the exception, ending with ctx: the Session's pings, which end
// a write the server never reads, start only after it, and its connection
// is failed if it isn't answered.
func (c *connection) send(ctx context.Context, msg *flarefsv1.ClientMessage, record func(*flarefsv1.Reply)) (func(context.Context) (*flarefsv1.Reply, error), error) {
	b, err := proto.Marshal(msg)
	if err != nil {
		return nil, fmt.Errorf("encoding the call: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	id := msg.GetId()
	ch := make(chan *flarefsv1.Reply, 1)
	c.mu.Lock()
	if c.failErr != nil {
		c.mu.Unlock()
		return nil, errNotSent
	}
	c.pending[id] = waiting{ch: ch, record: record}
	c.mu.Unlock()
	forget := func() {
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
	}

	kind := CallKind(msg)
	if kind == "commit" {
		trace.SpanFromContext(ctx).SetAttributes(attribute.Int("flarefs.message_bytes", len(b)))
	}
	if kind == "renew" {
		c.renews.Add(1)
	}
	wctx := context.WithoutCancel(ctx)
	if kind == "hello" {
		wctx = ctx
	}
	if err := c.t.Write(wctx, b); err != nil {
		forget()
		c.fail(fmt.Errorf("writing: %w", err))
		if kind == "hello" && ctx.Err() != nil {
			return nil, ctx.Err()
		}
		// A WebSocket message whose write failed never arrives whole, and
		// the server acts only on whole messages, so the call can go on the
		// next connection.
		return nil, errNotSent
	}
	span := trace.SpanFromContext(ctx)
	return func(ctx context.Context) (*flarefsv1.Reply, error) {
		defer forget()
		if kind == "hello" {
			return c.await(ctx, ch)
		}
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), c.replyTimeout)
		defer cancel()
		slow := time.AfterFunc(c.slowReply, c.pingSoon)
		defer slow.Stop()
		reply, err := c.await(ctx, ch)
		if errors.Is(err, context.DeadlineExceeded) {
			if !changesNothing(kind) && c.pushes.unanswered != nil {
				c.pushes.unanswered()
			}
			return nil, fmt.Errorf("%w within %s: %w", ErrNoReply, c.replyTimeout, err)
		}
		if err == nil && (kind == "get_extents" || kind == "open") && span.IsRecording() {
			span.SetAttributes(attribute.Int("flarefs.reply_bytes", proto.Size(reply)))
		}
		return reply, err
	}, nil
}

// pingSoon asks for a ping at once, because a call has waited slowReply
// for its reply: a connection that has silently died is then noticed within
// the ping timeout, rather than at the next ping.
func (c *connection) pingSoon() {
	select {
	case c.slow <- struct{}{}:
	default: // a ping is asked for already
	}
}

// await waits for the reply sent to ch.
func (c *connection) await(ctx context.Context, ch chan *flarefsv1.Reply) (*flarefsv1.Reply, error) {
	select {
	case reply := <-ch:
		return reply, nil
	case <-c.done:
		// A reply that raced with the failure still counts.
		select {
		case reply := <-ch:
			return reply, nil
		default:
		}
		return nil, ErrConnectionLost
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// read delivers replies and pushes until the Transport fails.
func (c *connection) read() {
	defer close(c.readDone)
	// The changes sent before the Hello's answer, which are held until it
	// says whether they catch the caches up. Applying them together also
	// keeps a rename whose halves came apart from hiding the file between.
	greeted := false
	var ahead []*flarefsv1.Change
	// While a Renew is unanswered, a push says nothing about where the
	// caches are: the Renew's answer may yet say that changes before the
	// push were left out. So its seq is held until then.
	var renewed int64
	var held uint64
	applied := func() {
		if held > 0 && renewed >= c.renews.Load() && c.pushes.applied != nil {
			c.pushes.applied(held)
			held = 0
		}
	}
	for {
		b, err := c.t.Read(context.Background())
		if err != nil {
			c.readErr = err
			c.fail(fmt.Errorf("reading: %w", err))
			return
		}
		var msg flarefsv1.ServerMessage
		if err := proto.Unmarshal(b, &msg); err != nil {
			c.fail(fmt.Errorf("decoding a server message: %w", err))
			return
		}
		switch kind := msg.GetKind().(type) {
		case *flarefsv1.ServerMessage_Reply:
			c.replies.Add(1)
			if h := kind.Reply.GetHello(); h != nil {
				if c.pushes.hello != nil {
					c.pushes.hello(h, ahead)
				}
				greeted, ahead = true, nil
			}
			// A Hello's figures are taken here, in the order the server
			// sent them, so a Usage push after it can't be overtaken.
			if h := kind.Reply.GetHello(); h != nil && c.pushes.usage != nil {
				c.pushes.usage(usageOf(h, h.Size != nil))
			}
			// The Chunk pass, so the chunk requests that follow carry it.
			if h := kind.Reply.GetHello(); h != nil && c.pushes.pass != nil {
				c.pushes.pass(h.GetChunkPass())
			}
			if h := kind.Reply.GetHello(); h != nil && c.pushes.expires != nil {
				c.pushes.expires(h.ExpiresMs)
			}
			// So are a Renew's, and its word that the caches are stale,
			// before the calls sent behind it are answered.
			if r := kind.Reply.GetRenew(); r != nil {
				if u := r.GetUsage(); u != nil && c.pushes.usage != nil {
					c.pushes.usage(usageOf(u, u.Size != nil))
				}
				if r.GetCachesStale() && c.pushes.stale != nil {
					c.pushes.stale()
				}
				if c.pushes.pass != nil {
					c.pushes.pass(r.GetChunkPass())
				}
				if c.pushes.renewed != nil {
					c.pushes.renewed(r.ExpiresMs)
				}
				renewed++
				applied()
			}
			// So are the folders a call changed the names of, so a push
			// read after the reply can't be overwritten by them (#406).
			if f := kind.Reply.GetFolders(); len(f) > 0 && c.pushes.folders != nil {
				c.pushes.folders(f)
			}
			c.deliver(kind.Reply)
		case *flarefsv1.ServerMessage_Changes:
			changes := kind.Changes.GetChanges()
			if !greeted {
				ahead = append(ahead, changes...)
				continue
			}
			if c.pushes.changes != nil {
				c.pushes.changes(changes)
			}
			if n := len(changes); n > 0 {
				held = max(held, changes[n-1].GetSeq())
				applied()
			}
		case *flarefsv1.ServerMessage_LostChunks:
			if c.pushes.lost != nil {
				c.pushes.lost(kind.LostChunks.GetHashes())
			}
		case *flarefsv1.ServerMessage_Usage:
			if c.pushes.usage != nil {
				c.pushes.usage(usageOf(kind.Usage, kind.Usage.Size != nil))
			}
		default:
			c.log.Warn("ignoring a server message of an unknown kind")
		}
	}
}

// deliver hands reply to the call waiting for it, once what it says is
// recorded.
func (c *connection) deliver(reply *flarefsv1.Reply) {
	if reply.GetId() == 0 {
		// The server couldn't decode a call. That's a bug in one end or the
		// other, and no call can be matched to it.
		c.log.Error("the server couldn't decode a call", slog.String("detail", reply.GetError().GetDetail()))
		return
	}
	c.mu.Lock()
	w, ok := c.pending[reply.GetId()]
	c.mu.Unlock()
	if !ok {
		return // its call gave up waiting
	}
	if w.record != nil && reply.GetError() == nil {
		w.record(reply)
	}
	select {
	case w.ch <- reply:
	default: // a second reply with the same id: the first one counts
	}
}

// fail closes the connection with err, the first failure's cause.
func (c *connection) fail(err error) {
	c.mu.Lock()
	if c.failErr != nil {
		c.mu.Unlock()
		return
	}
	c.failErr = err
	// Under c.mu, so a call that finds the connection gone also finds the
	// Session marked down, rather than trying this connection again.
	if c.onFail != nil {
		c.onFail(c)
	}
	c.mu.Unlock()
	_ = c.t.Close()
	close(c.done)
}

// abandon fails the connection with err, and waits for reading to end, so
// nothing it brings is handled after abandon returns, such as a Hello's
// answer that moves the cursor (ADR 0048).
func (c *connection) abandon(err error) {
	c.fail(err)
	<-c.readDone
}

// closeNormally closes the connection with err, telling the server it's
// ending (WebSocket close code 1000) where the Transport can, so the server
// ends its Session at once rather than as after a drop.
func (c *connection) closeNormally(err error, reason string) {
	if g, ok := c.t.(gracefulCloser); ok {
		_ = g.CloseNormally(reason)
	}
	c.fail(err)
}

// closeReason waits for reading to end, which follows the connection
// failing, and returns why it ended.
func (c *connection) closeReason() error {
	<-c.readDone
	return c.readErr
}

// err returns why the connection failed.
func (c *connection) err() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.failErr
}
