package metrics

import (
	"context"
	"errors"
	"time"

	"github.com/andrewheberle/flarefs/client/internal/data"
	flarefsv1 "github.com/andrewheberle/flarefs/client/internal/gen/flarefs/v1"
	"github.com/andrewheberle/flarefs/client/internal/session"
	"github.com/prometheus/client_golang/prometheus"
)

// Caller makes calls on the Session, as volume.Caller does: Send writes a
// call, and returns a function that waits for its reply.
type Caller interface {
	Call(ctx context.Context, msg *flarefsv1.ClientMessage) (*flarefsv1.Reply, error)
	Send(ctx context.Context, msg *flarefsv1.ClientMessage) (func(context.Context) (*flarefsv1.Reply, error), error)
}

// Calls returns next, with each call's duration and outcome recorded, and
// each refusal counted by its code. A call is in flight until it's recorded,
// so what Send returns must be called, and only once, even if its reply
// isn't needed.
func (m *Metrics) Calls(next Caller) Caller { return calls{next: next, m: m} }

type calls struct {
	next Caller
	m    *Metrics
}

func (c calls) Call(ctx context.Context, msg *flarefsv1.ClientMessage) (*flarefsv1.Reply, error) {
	defer c.m.callsInFlight.begin("")()
	start := time.Now()
	reply, err := c.next.Call(ctx, msg)
	c.record(ctx, msg, start, err)
	return reply, err
}

// Send records the call when its reply arrives, or when it can't be sent.
func (c calls) Send(ctx context.Context, msg *flarefsv1.ClientMessage) (func(context.Context) (*flarefsv1.Reply, error), error) {
	end := c.m.callsInFlight.begin("")
	start := time.Now()
	wait, err := c.next.Send(ctx, msg)
	if err != nil {
		c.record(ctx, msg, start, err)
		end()
		return nil, err
	}
	return func(wctx context.Context) (*flarefsv1.Reply, error) {
		defer end()
		reply, err := wait(wctx)
		c.record(ctx, msg, start, err)
		return reply, err
	}, nil
}

// record records a call that started at start and ended with err.
func (c calls) record(ctx context.Context, msg *flarefsv1.ClientMessage, start time.Time, err error) {
	kind := session.CallKind(msg)
	outcome := outcomeOK
	var r *session.RefusalError
	switch {
	case errors.As(err, &r):
		outcome = outcomeRefused
		c.m.refusals.WithLabelValues(kind, r.Code.String()).Inc()
	case err != nil:
		outcome = outcomeError
	}
	c.m.observe(ctx, c.m.calls.WithLabelValues(kind, outcome), time.Since(start))
}

// Transferer downloads and uploads chunks.
type Transferer interface {
	data.Fetcher
	data.Uploader
}

// Transfers returns next, with each transfer's duration, and the bytes of
// each that succeeded, recorded.
func (m *Metrics) Transfers(next Transferer) Transferer {
	return transfers{
		m:         m,
		next:      next,
		downTime:  m.transfers.WithLabelValues(download),
		upTime:    m.transfers.WithLabelValues(upload),
		downBytes: m.transferBytes.WithLabelValues(download),
		upBytes:   m.transferBytes.WithLabelValues(upload),
	}
}

type transfers struct {
	m                  *Metrics
	next               Transferer
	downTime, upTime   prometheus.Observer
	downBytes, upBytes prometheus.Counter
}

func (t transfers) Fetch(ctx context.Context, hash [32]byte) ([]byte, error) {
	defer t.m.transfersInFlight.begin(download)()
	start := time.Now()
	b, err := t.next.Fetch(ctx, hash)
	t.m.observe(ctx, t.downTime, time.Since(start))
	if err == nil {
		t.downBytes.Add(float64(len(b)))
	}
	return b, err
}

func (t transfers) Upload(ctx context.Context, hash [32]byte, chunk []byte) error {
	defer t.m.transfersInFlight.begin(upload)()
	start := time.Now()
	err := t.next.Upload(ctx, hash, chunk)
	t.m.observe(ctx, t.upTime, time.Since(start))
	if err == nil {
		t.upBytes.Add(float64(len(chunk)))
	}
	return err
}
