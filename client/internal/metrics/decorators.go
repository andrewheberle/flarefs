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

// Caller makes calls on the Session.
type Caller interface {
	Call(ctx context.Context, msg *flarefsv1.ClientMessage) (*flarefsv1.Reply, error)
}

// Calls returns next, with each call's duration and outcome recorded, and
// each refusal counted by its code.
func (m *Metrics) Calls(next Caller) Caller { return calls{next: next, m: m} }

type calls struct {
	next Caller
	m    *Metrics
}

func (c calls) Call(ctx context.Context, msg *flarefsv1.ClientMessage) (*flarefsv1.Reply, error) {
	start := time.Now()
	reply, err := c.next.Call(ctx, msg)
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
	observe(ctx, c.m.calls.WithLabelValues(kind, outcome), time.Since(start))
	return reply, err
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
		next:      next,
		downTime:  m.transfers.WithLabelValues(download),
		upTime:    m.transfers.WithLabelValues(upload),
		downBytes: m.transferBytes.WithLabelValues(download),
		upBytes:   m.transferBytes.WithLabelValues(upload),
	}
}

type transfers struct {
	next               Transferer
	downTime, upTime   prometheus.Observer
	downBytes, upBytes prometheus.Counter
}

func (t transfers) Fetch(ctx context.Context, hash [32]byte) ([]byte, error) {
	start := time.Now()
	b, err := t.next.Fetch(ctx, hash)
	observe(ctx, t.downTime, time.Since(start))
	if err == nil {
		t.downBytes.Add(float64(len(b)))
	}
	return b, err
}

func (t transfers) Upload(ctx context.Context, hash [32]byte, chunk []byte) error {
	start := time.Now()
	err := t.next.Upload(ctx, hash, chunk)
	observe(ctx, t.upTime, time.Since(start))
	if err == nil {
		t.upBytes.Add(float64(len(chunk)))
	}
	return err
}
