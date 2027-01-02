package data

import (
	"context"
	"encoding/hex"

	"github.com/andrewheberle/flarefs/client/internal/logattr"
)

// PrefetchTransfers is how many of the ReadaheadTransfers downloads
// Store.Prefetch may use at once, across every file (#645). What another
// Session's save changed may never be read here, so they leave readahead for a
// program that is reading the other 12. They count towards YieldingTransfers
// while readahead gives way, as its own downloads do.
const PrefetchTransfers = 4

// PrefetchQueue is the most bytes of chunks Store.Prefetch may have waiting
// or downloading at once, across every file (#645). It's four files' full
// prefetches, and half the smallest cache.
const PrefetchQueue = 32 << 20

// prefetcher shares the PrefetchTransfers and the PrefetchQueue among the
// chunks Store.Prefetch is asked for, first come, first served. Store.mu
// guards it.
type prefetcher struct {
	// waiting holds the chunks not yet given a transfer, oldest first.
	waiting []prefetchChunk
	// transfers is how many chunks have one, and bytes the length of those
	// and of the waiting ones.
	transfers int
	bytes     int64
}

// prefetchChunk is a chunk to prefetch, for the Prefetching of that asked.
type prefetchChunk struct {
	of   *Prefetching
	key  *sealer
	name [32]byte
	e    Extent
}

// Prefetching is the chunks one call of Store.Prefetch asked for.
type Prefetching struct {
	store *Store
	// ctx carries the values of the call's, for traces.
	ctx context.Context
	// dropped is closed by Drop, and done once no chunk is left.
	dropped, done chan struct{}

	// These are guarded by Store.mu. left is how many chunks are waiting or
	// have a transfer, downloaded the bytes Downloaded returns, and short
	// what Short does.
	left       int
	downloaded int64
	short      bool
}

// Prefetch fetches the extents' chunks that aren't cached in the background,
// in order, for a file that may be opened soon: at most PrefetchTransfers at
// once across the mount, each in one of the ReadaheadTransfers places. As no
// reader is known to want them, they give way to any read waiting on a
// download, and for YieldFor after: one then starts only with fewer than
// YieldingTransfers places taken. A read that needs a chunk that's
// downloading joins its download.
//
// It never waits. It skips the chunks from the first that would take what's
// waiting or downloading past PrefetchQueue. The downloads carry on after ctx
// ends, until Close, but are traced as part of its span.
func (s *Store) Prefetch(ctx context.Context, extents []Extent) *Prefetching {
	p := &Prefetching{store: s, ctx: context.WithoutCancel(ctx), dropped: make(chan struct{}), done: make(chan struct{})}
	s.mu.Lock()
	defer s.mu.Unlock()
	if k, err := s.key(); err == nil && !s.closed {
		for _, e := range extents {
			name := k.name(e.Hash)
			if s.ready(name) {
				continue
			}
			if s.prefetches.bytes+int64(e.Length) > PrefetchQueue {
				p.short = true
				break
			}
			s.prefetches.bytes += int64(e.Length)
			s.prefetches.waiting = append(s.prefetches.waiting, prefetchChunk{of: p, key: k, name: name, e: e})
			p.left++
		}
	}
	if p.left == 0 {
		close(p.done)
	}
	s.startPrefetches()
	return p
}

// Done is closed once every chunk is downloaded, failed or dropped.
func (p *Prefetching) Done() <-chan struct{} { return p.done }

// Drop drops the chunks that aren't downloading yet. Those that are carry on,
// as a chunk cancelled would be downloaded, and billed, twice. Call it at most
// once.
func (p *Prefetching) Drop() {
	s := p.store
	s.mu.Lock()
	defer s.mu.Unlock()
	close(p.dropped)
	kept := s.prefetches.waiting[:0]
	for _, c := range s.prefetches.waiting {
		if c.of == p {
			s.leavePrefetch(c)
		} else {
			kept = append(kept, c)
		}
	}
	clear(s.prefetches.waiting[len(kept):])
	s.prefetches.waiting = kept
}

// Downloaded returns the bytes of the chunks it downloaded, or tried to,
// among them those whose download it joined. It's final once Done is closed.
func (p *Prefetching) Downloaded() int64 {
	p.store.mu.Lock()
	defer p.store.mu.Unlock()
	return p.downloaded
}

// Short reports whether any chunk failed to download, or was skipped as it
// would have gone past PrefetchQueue. Those dropped don't count. It's final
// once Done is closed.
func (p *Prefetching) Short() bool {
	p.store.mu.Lock()
	defer p.store.mu.Unlock()
	return p.short
}

// startPrefetches gives the free transfers to the chunks waiting. Once the
// Store is closed, it drops them instead. The caller holds s.mu.
func (s *Store) startPrefetches() {
	pf := &s.prefetches
	for len(pf.waiting) > 0 && (pf.transfers < PrefetchTransfers || s.closed) {
		c := pf.waiting[0]
		pf.waiting[0] = prefetchChunk{}
		pf.waiting = pf.waiting[1:]
		if !s.goBackground(c.of.ctx, func(ctx context.Context) {
			s.prefetch(ctx, c)
			s.mu.Lock()
			defer s.mu.Unlock()
			pf.transfers--
			s.leavePrefetch(c)
			s.startPrefetches()
		}) {
			s.leavePrefetch(c)
			continue
		}
		pf.transfers++
	}
}

// leavePrefetch counts a chunk as no longer waiting or downloading. The
// caller holds s.mu.
func (s *Store) leavePrefetch(c prefetchChunk) {
	s.prefetches.bytes -= int64(c.e.Length)
	if c.of.left--; c.of.left == 0 {
		close(c.of.done)
	}
}

// prefetch downloads a chunk that has a transfer, once it has one of
// readahead's places too, unless it's dropped or cached first.
func (s *Store) prefetch(ctx context.Context, c prefetchChunk) {
	place := s.ahead.ask(fileKey{}, nil)
	defer s.ahead.leave(place)
	select {
	case <-place.ready:
	case <-c.of.dropped:
		return
	case <-ctx.Done():
		return
	}
	if !s.stillWanted(c) {
		return
	}
	_, downloaded, err := s.ensure(ctx, c.key, c.name, c.e, true, nil)
	s.mu.Lock()
	if downloaded {
		c.of.downloaded += int64(c.e.Length)
	}
	if err != nil {
		c.of.short = true
	}
	s.mu.Unlock()
	if err != nil {
		s.log.DebugContext(ctx, "prefetching a chunk another Session saved", logattr.Local("chunk", hex.EncodeToString(c.e.Hash[:])), logattr.Local("err", err))
	}
}

// stillWanted reports whether the chunk is still to be downloaded: it's
// neither dropped nor cached.
func (s *Store) stillWanted(c prefetchChunk) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	select {
	case <-c.of.dropped:
		return false
	default:
	}
	return !s.ready(c.name)
}
