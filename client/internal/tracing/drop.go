package tracing

import (
	"context"
	"slices"
	"sync"
	"time"

	"go.opentelemetry.io/otel/attribute"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/trace"
)

// dropProcessor drops root spans that started no child span and ended
// within min, such as lookups the cache answered, and passes every other
// span to next. The next root span it passes on records how many it
// dropped meanwhile, so their number stays visible.
//
// A child span that starts after its root span ended, as work a callback
// left running can, keeps its root only if the root was kept for another
// reason.
type dropProcessor struct {
	next sdktrace.SpanProcessor
	min  time.Duration

	mu      sync.Mutex
	roots   map[trace.TraceID]*root
	dropped int64
}

// root is what's known of a root span's children.
type root struct {
	// children is set once a child span has started.
	children bool
	// live counts the children that haven't ended.
	live  int
	ended bool
}

func newDropProcessor(next sdktrace.SpanProcessor, min time.Duration) *dropProcessor {
	return &dropProcessor{next: next, min: min, roots: map[trace.TraceID]*root{}}
}

// OnStart implements sdktrace.SpanProcessor.
func (p *dropProcessor) OnStart(ctx context.Context, s sdktrace.ReadWriteSpan) {
	id := s.SpanContext().TraceID()
	p.mu.Lock()
	if !s.Parent().IsValid() {
		p.roots[id] = &root{}
	} else if r := p.roots[id]; r != nil {
		r.children = true
		r.live++
	}
	p.mu.Unlock()
	p.next.OnStart(ctx, s)
}

// OnEnd implements sdktrace.SpanProcessor.
func (p *dropProcessor) OnEnd(s sdktrace.ReadOnlySpan) {
	id := s.SpanContext().TraceID()
	p.mu.Lock()
	r := p.roots[id]
	if s.Parent().IsValid() {
		if r != nil {
			r.live--
			if r.ended && r.live == 0 {
				delete(p.roots, id)
			}
		}
		p.mu.Unlock()
		p.next.OnEnd(s)
		return
	}
	keep := r == nil || r.children || s.EndTime().Sub(s.StartTime()) >= p.min
	if r != nil {
		r.ended = true
		if r.live == 0 {
			delete(p.roots, id)
		}
	}
	if !keep {
		p.dropped++
		p.mu.Unlock()
		return
	}
	dropped := p.dropped
	p.dropped = 0
	p.mu.Unlock()
	if dropped > 0 {
		s = withAttribute{s, attribute.Int64("flarefs.dropped_spans", dropped)}
	}
	p.next.OnEnd(s)
}

// Shutdown implements sdktrace.SpanProcessor.
func (p *dropProcessor) Shutdown(ctx context.Context) error {
	return p.next.Shutdown(ctx)
}

// ForceFlush implements sdktrace.SpanProcessor.
func (p *dropProcessor) ForceFlush(ctx context.Context) error {
	return p.next.ForceFlush(ctx)
}

// withAttribute is an ended span with one more attribute. Embedding the
// span keeps it a sdktrace.ReadOnlySpan, which can't otherwise be
// implemented outside the SDK.
type withAttribute struct {
	sdktrace.ReadOnlySpan
	extra attribute.KeyValue
}

func (w withAttribute) Attributes() []attribute.KeyValue {
	return append(slices.Clone(w.ReadOnlySpan.Attributes()), w.extra)
}
