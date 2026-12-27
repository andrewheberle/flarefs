package volume

import (
	"context"
	"log/slog"
	"slices"
	"time"

	"github.com/andrewheberle/flarefs/client/internal/data"
	flarefsv1 "github.com/andrewheberle/flarefs/client/internal/gen/flarefs/v1"
	"github.com/andrewheberle/flarefs/client/internal/tracing"
)

// prefetchLimit is the most bytes of new chunks one prefetch of a file open
// here downloads ahead of a read, once another Session saves it (#508), and
// whatever newer versions it goes on to. Past it, or past what the mount may
// prefetch at once (data.PrefetchQueue), the rest are fetched when they're
// read.
const prefetchLimit = 8 << 20

// refreshTimeout bounds a refresh's GetExtents call.
const refreshTimeout = 30 * time.Second

// prefetching is a file's prefetch, from the push that starts it until a
// program here opens the file again. FS.hmu guards it, but for before, left
// and empty, which are its goroutine's while it runs.
type prefetching struct {
	// newer has a value once a push says there's a newer version than the
	// one being prefetched.
	newer chan struct{}
	// before is the content that what's prefetched is new to: the file's
	// before the push that started it. Compared with that, chunks of a
	// version in between that were dropped are still downloaded if the newest
	// has them.
	before data.Content
	// left is how much of prefetchLimit it may still download.
	left int64
	// running is set while its goroutine runs, and done once it has
	// prefetched a version that isn't empty. If it stops short of that, the
	// next push has it carry on.
	running, done bool
	// empty is set if the version it last asked for is empty.
	empty bool
	// forget is set if it's to be forgotten once it stops running.
	forget bool
}

// prefetchOpen starts, for each file open here whose content changes say
// another Session changed, unless to empty, a prefetch in the background: a
// refresh of its extents, asking only for what changed (ADR 0039), then
// downloads of the new chunks, which give way to reads (data.Store.Prefetch).
// Opening the file again then makes no call, and its reads find the chunks
// cached or on their way, as the server pushes no extents: it doesn't know who has a
// file open to read (ADR 0006).
//
// A file has at most one prefetch under way, which goes on to the newest
// version. After it, the file isn't prefetched again until a program here has
// opened it (addOpen), as only an open reads the new version (ADR 0043), so
// one saved often and never opened again costs one prefetch, not one a save
// (#645). held is the content each change found cached, from heldBefore.
func (f *FS) prefetchOpen(changes []*flarefsv1.Change, held []data.Content) {
	if f.chunks == nil {
		return
	}
	for i, c := range changes {
		if c.GetKind() != flarefsv1.ChangeKind_CHANGE_KIND_CONTENT {
			continue
		}
		if p := f.beginPrefetch(c.GetId(), c.GetEntry(), held[i]); p != nil {
			f.refreshes.Go(func() { f.prefetch(c.GetId(), p) })
		}
	}
}

// beginPrefetch returns the prefetch to run for a file that another Session
// has changed from the content before, or nil if there's none to. It tells one
// that's running of the change. e is the entry the push gave, or nil.
func (f *FS) beginPrefetch(id uint64, e *flarefsv1.Entry, before data.Content) *prefetching {
	// There's nothing to prefetch of an empty file, as when Windows truncates
	// one it overwrites, a push before the one of the content written.
	empty := e != nil && e.GetSize() == 0
	f.hmu.Lock()
	defer f.hmu.Unlock()
	open := len(f.handles[id]) > 0
	// An open can get a version before the push of it comes. It's then an open
	// since this change, so the next save is prefetched too.
	opened := e != nil && slices.ContainsFunc(f.handles[id], func(h *handle) bool { return h.newest() >= e.GetGeneration() })
	p := f.prefetches[id]
	if p != nil && p.running {
		// Another open since it began was of a version before this one. Once
		// the file is closed, it's forgotten all the same.
		p.forget = !open || opened
		select {
		case p.newer <- struct{}{}:
		default: // It hasn't got to the last one yet.
		}
		return nil
	}
	if empty || !open || p != nil && p.done {
		return nil
	}
	if p == nil {
		p = &prefetching{newer: make(chan struct{}, 1), before: before, left: prefetchLimit}
		f.prefetches[id] = p
	}
	p.running, p.forget = true, opened
	return p
}

// endPrefetch stops the file's prefetch p, unless there's a newer version for
// it to go on to: it then returns false. err is why it couldn't prefetch the
// version it had, if it couldn't.
func (f *FS) endPrefetch(id uint64, p *prefetching, err error) bool {
	f.hmu.Lock()
	defer f.hmu.Unlock()
	select {
	case <-p.newer:
		return false
	default:
	}
	p.running, p.done = false, err == nil && !p.empty
	if p.done {
		p.before = data.Content{} // Not needed again, and it may be long.
	}
	if p.forget {
		delete(f.prefetches, id)
	}
	return true
}

// forgetPrefetch forgets the file's prefetch, as a program has opened the file
// again or its last handle here has gone, so that the next save of it once
// it's open is prefetched. One that's running carries on, and is forgotten as
// it stops. The caller holds f.hmu.
func (f *FS) forgetPrefetch(id uint64) {
	switch p := f.prefetches[id]; {
	case p == nil:
	case p.running:
		p.forget = true
	default:
		delete(f.prefetches, id)
	}
}

// prefetch runs the prefetch p of the file id. When a newer version comes, it
// drops the chunks still waiting, lets those downloading finish, and starts
// again from that version, within the same prefetchLimit.
func (f *FS) prefetch(id uint64, p *prefetching) {
	for {
		chunks, err := f.refresh(id, p)
		if err != nil {
			if f.endPrefetch(id, p, err) {
				return
			}
			continue
		}
		select {
		case <-p.newer:
			chunks.Drop()
		case <-chunks.Done():
			p.left -= chunks.Downloaded()
			if f.endPrefetch(id, p, nil) {
				return
			}
			continue
		}
		<-chunks.Done()
		p.left -= chunks.Downloaded()
	}
}

// heldBefore returns, for each change, the content of the file it's about
// as cached before the push is applied: what the push's new chunks are new
// to, though a read may bring them before its refresh runs.
func (f *FS) heldBefore(changes []*flarefsv1.Change) []data.Content {
	held := make([]data.Content, len(changes))
	for i, c := range changes {
		if c.GetKind() == flarefsv1.ChangeKind_CHANGE_KIND_CONTENT {
			held[i] = f.extents.Held(c.GetId())
		}
	}
	return held
}

// refresh brings the extents of the file id up to date, and starts to download
// the chunks p.before didn't have, up to what p has left, or none if there's a
// newer version for it already.
func (f *FS) refresh(id uint64, p *prefetching) (_ *data.Prefetching, err error) {
	// Apply has no context: a push isn't any call's.
	ctx, cancel := context.WithTimeout(context.Background(), refreshTimeout)
	defer cancel()
	ctx, span := tracing.Start(ctx, "refresh pushed extents")
	tracing.SetID(span, id)
	defer tracing.End(span, &err)
	content, fresh, err := f.extents.Refresh(ctx, id, p.before)
	if err != nil {
		f.log.DebugContext(ctx, "refreshing the extents of a file another Session changed", slog.Uint64("id", id), slog.Any("err", err))
		return nil, err
	}
	// Asked of the content, as a push needn't say the size.
	p.empty = content.Size == 0
	if len(p.newer) > 0 {
		fresh = nil
	}
	return f.chunks.Prefetch(ctx, toPrefetch(fresh, f.chunks.Has, p.left)), nil
}

// toPrefetch returns the first of the new extents whose chunks aren't
// cached, up to limit bytes.
func toPrefetch(fresh []data.Extent, cached func([32]byte) bool, limit int64) []data.Extent {
	var out []data.Extent
	var n int64
	for _, e := range fresh {
		if cached(e.Hash) {
			continue
		}
		if n += int64(e.Length); n > limit {
			break
		}
		out = append(out, e)
	}
	return out
}
