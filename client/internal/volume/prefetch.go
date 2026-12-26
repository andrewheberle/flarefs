package volume

import (
	"context"
	"log/slog"
	"time"

	"github.com/andrewheberle/flarefs/client/internal/data"
	flarefsv1 "github.com/andrewheberle/flarefs/client/internal/gen/flarefs/v1"
	"github.com/andrewheberle/flarefs/client/internal/tracing"
)

// prefetchLimit is the most bytes of new chunks one prefetch of a file open
// here downloads ahead of a read, once another Session saves it (#508), and
// whatever newer versions it goes on to. Past it, or past what the mount may
// prefetch at once (data.PrefetchLimit), the rest are fetched when they're
// read.
const prefetchLimit = 8 << 20

// refreshTimeout bounds a refresh's GetExtents call.
const refreshTimeout = 30 * time.Second

// prefetching is a file's prefetch under way.
type prefetching struct {
	// newer has a value once a push says there's a newer version than the
	// one being prefetched. It's sent to with FS.hmu held.
	newer chan struct{}
}

// prefetchOpen starts, for each file open here whose content changes say
// another Session changed, unless to empty, a prefetch in the background: a
// refresh of its extents, asking only for what changed (ADR 0039), then
// downloads of the new chunks, which give way to reads (data.Store.Prefetch).
// A read of the file again then makes no call, and finds the chunks cached or
// on their way, as the server pushes no extents: it doesn't know who has a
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
		// There's nothing to prefetch of an empty file, as when Windows
		// truncates one it overwrites, a push before the one of the content
		// written.
		e := c.GetEntry()
		if p := f.beginPrefetch(c.GetId(), e != nil && e.GetSize() == 0); p != nil {
			f.refreshes.Go(func() { f.prefetch(c.GetId(), p, held[i]) })
		}
	}
}

// beginPrefetch returns a new prefetch for a file that another Session has
// changed, or nil if it needs none. It tells one under way of the change.
func (f *FS) beginPrefetch(id uint64, empty bool) *prefetching {
	f.hmu.Lock()
	defer f.hmu.Unlock()
	open := len(f.handles[id]) > 0
	p := f.prefetching[id]
	if p == nil && (empty || !open || f.prefetched[id]) {
		return nil
	}
	if open {
		// Even for one under way: an open since it began was of a version
		// before this one.
		f.prefetched[id] = true
	}
	if p != nil {
		select {
		case p.newer <- struct{}{}:
		default: // It hasn't got to the last one yet.
		}
		return nil
	}
	p = &prefetching{newer: make(chan struct{}, 1)}
	f.prefetching[id] = p
	return p
}

// endPrefetch ends the file's prefetch p, unless there's a newer version for
// it to go on to: it then returns false. failed is set if p learned nothing of
// the file, so that the next save starts another.
func (f *FS) endPrefetch(id uint64, p *prefetching, failed bool) bool {
	f.hmu.Lock()
	defer f.hmu.Unlock()
	select {
	case <-p.newer:
		return false
	default:
	}
	delete(f.prefetching, id)
	if failed {
		delete(f.prefetched, id)
	}
	return true
}

// prefetch does the prefetch p of the file id, whose content before the push
// that started it was before. When a newer version comes, it drops the chunks
// still waiting, lets those downloading finish, and starts again from that
// version, within the same prefetchLimit. It always compares with before, so
// that chunks of a version in between that it dropped are still downloaded if
// the newest has them.
func (f *FS) prefetch(id uint64, p *prefetching, before data.Content) {
	left := int64(prefetchLimit)
	for {
		chunks, err := f.refresh(id, p, before, left)
		if err != nil {
			if f.endPrefetch(id, p, true) {
				return
			}
			continue
		}
		select {
		case <-p.newer:
			chunks.Drop()
		case <-chunks.Done():
			if f.endPrefetch(id, p, false) {
				return
			}
		}
		<-chunks.Done()
		left -= chunks.Started()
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
// the chunks that before didn't have, up to limit bytes, or none if there's a
// newer version for p already.
func (f *FS) refresh(id uint64, p *prefetching, before data.Content, limit int64) (_ *data.Prefetching, err error) {
	// Apply has no context: a push isn't any call's.
	ctx, cancel := context.WithTimeout(context.Background(), refreshTimeout)
	defer cancel()
	ctx, span := tracing.Start(ctx, "refresh pushed extents")
	tracing.SetID(span, id)
	defer tracing.End(span, &err)
	_, fresh, err := f.extents.Refresh(ctx, id, before)
	if err != nil {
		f.log.DebugContext(ctx, "refreshing the extents of a file another Session changed", slog.Uint64("id", id), slog.Any("err", err))
		return nil, err
	}
	if len(p.newer) > 0 {
		fresh = nil
	}
	return f.chunks.Prefetch(ctx, toPrefetch(fresh, f.chunks.Has, limit)), nil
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
