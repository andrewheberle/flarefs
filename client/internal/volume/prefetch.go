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
// whatever newer versions it goes on to until a program here opens the file
// again. Past it, or past what the mount may
// prefetch at once (data.PrefetchQueue), the rest are fetched when they're
// read.
const prefetchLimit = 8 << 20

// refreshTimeout bounds a refresh's GetExtents call.
const refreshTimeout = 30 * time.Second

// prefetching is a file's prefetch, from the push that starts it until a
// program here opens the file again. FS.hmu guards it, but for before, left
// and empty, which are its goroutine's while it runs.
type prefetching struct {
	// newer has a value once there may be a newer version than the one being
	// prefetched, or the file is gone.
	newer chan struct{}
	// before is the content that what's prefetched is new to: the file's
	// before the push that started it. Compared with that, chunks of a
	// version in between that were dropped are still downloaded if the newest
	// has them.
	before data.Content
	// left is how much of prefetchLimit it may still download.
	left int64
	// running is set while its goroutine runs. done is set once it has
	// prefetched a version that isn't empty, with no chunk failed or skipped
	// (data.Prefetching.Short), or has used up prefetchLimit, or the file is
	// gone. If it stops short of that, the next push has it carry on.
	running, done bool
	// gone is set once a push or a catch-up says the file was deleted.
	gone bool
	// opened is set once a program here opens the file while it runs, until
	// the next save. That save then sets renew, which gives it all of
	// prefetchLimit again.
	opened, renew bool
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
// (#645). One with downloads that failed, or chunks skipped as the mount had
// too many waiting, carries on at the next save, within the same
// prefetchLimit. Another Session deleting the file stops it (#952). held is the
// content each change found cached, from heldBefore.
func (f *FS) prefetchOpen(changes []*flarefsv1.Change, held []data.Content) {
	if f.chunks == nil {
		return
	}
	for i, c := range changes {
		switch c.GetKind() {
		case flarefsv1.ChangeKind_CHANGE_KIND_CONTENT:
			if p := f.beginPrefetch(c.GetId(), c.GetEntry(), held[i]); p != nil {
				f.refreshes.Go(func() { f.prefetch(c.GetId(), p) })
			}
		case flarefsv1.ChangeKind_CHANGE_KIND_UNLINKED:
			f.stopPrefetch(c.GetId())
		}
	}
}

// catchUpPrefetches tells the prefetches that are running of the changes made
// while the Session was disconnected. It starts none: what changed meanwhile
// in other files is downloaded as it's read.
func (f *FS) catchUpPrefetches(changes []*flarefsv1.Change) {
	for _, c := range changes {
		switch c.GetKind() {
		case flarefsv1.ChangeKind_CHANGE_KIND_CONTENT:
			f.hmu.Lock()
			f.updatePrefetch(c.GetId(), c.GetEntry())
			f.hmu.Unlock()
		case flarefsv1.ChangeKind_CHANGE_KIND_UNLINKED:
			f.stopPrefetch(c.GetId())
		}
	}
}

// wakePrefetches has every prefetch that's running ask for the newest version
// of its file, which may have changed. One whose file was opened since the last
// save known of gets all of prefetchLimit for that, and still does at the next
// push, as there may have been no save before it.
func (f *FS) wakePrefetches() {
	f.hmu.Lock()
	defer f.hmu.Unlock()
	for id, p := range f.prefetches {
		if p.running {
			if p.opened && len(f.handles[id]) > 0 {
				p.renew = true
			}
			p.wake()
		}
	}
}

// stopPrefetch has the file's prefetch, as the file was deleted, drop the
// chunks still waiting and stop, or not carry on if it had stopped short.
func (f *FS) stopPrefetch(id uint64) {
	f.hmu.Lock()
	defer f.hmu.Unlock()
	p := f.prefetches[id]
	if p == nil {
		return
	}
	// An open that still holds the file may save it, which nobody here can
	// open: so it's kept as done, unless the file is closed here.
	if !p.running {
		p.done = true
		return
	}
	p.gone, p.forget = true, len(f.handles[id]) == 0
	p.wake()
}

// wake has p, which is running, look for what changed. The caller holds
// FS.hmu.
func (p *prefetching) wake() {
	select {
	case p.newer <- struct{}{}:
	default: // It hasn't got to the last one yet.
	}
}

// updatePrefetch tells the file's prefetch, if it's running, that a push or a
// catch-up says the file's content changed, and reports whether it is. e is the entry the
// change gave, or nil. The caller holds f.hmu.
func (f *FS) updatePrefetch(id uint64, e *flarefsv1.Entry) bool {
	p := f.prefetches[id]
	if p == nil || !p.running {
		return false
	}
	open, opened := len(f.handles[id]) > 0, f.openedSince(id, e)
	if open && p.opened {
		p.renew = true
	}
	p.opened = opened
	// Another open since it began was of a version before this one. Once the
	// file is closed, it's forgotten all the same.
	p.forget = !open || opened
	p.wake()
	return true
}

// openedSince reports whether an open here already has the version the entry
// e of a change gives, as an open can get a version before the push of it
// comes. It's then an open since this change, so the next save is prefetched
// too. The caller holds f.hmu.
func (f *FS) openedSince(id uint64, e *flarefsv1.Entry) bool {
	return e != nil && slices.ContainsFunc(f.handles[id], func(h *handle) bool { return h.newest() >= e.GetGeneration() })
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
	if f.updatePrefetch(id, e) {
		return nil
	}
	p := f.prefetches[id]
	if empty || len(f.handles[id]) == 0 || p != nil && p.done {
		return nil
	}
	if p == nil {
		p = &prefetching{newer: make(chan struct{}, 1), before: before, left: prefetchLimit}
		f.prefetches[id] = p
	}
	p.running = true
	p.opened = f.openedSince(id, e)
	p.forget = p.opened
	return p
}

// nextPrefetch readies the file's prefetch p for the newest version, or stops
// it and returns false if the file is gone.
func (f *FS) nextPrefetch(id uint64, p *prefetching) bool {
	f.hmu.Lock()
	defer f.hmu.Unlock()
	if p.gone {
		f.leavePrefetch(id, p, true)
		return false
	}
	if p.renew {
		p.left, p.renew = prefetchLimit, false
	}
	return true
}

// endPrefetch stops the file's prefetch p, unless there's a newer version for
// it to go on to: it then returns false. whole is whether it prefetched all it
// was to of the version it had.
func (f *FS) endPrefetch(id uint64, p *prefetching, whole bool) bool {
	f.hmu.Lock()
	defer f.hmu.Unlock()
	select {
	case <-p.newer:
		return false
	default:
	}
	f.leavePrefetch(id, p, whole && !p.empty || p.left <= 0)
	return true
}

// leavePrefetch notes that the file's prefetch p has stopped, and whether it's
// done. The caller holds f.hmu.
func (f *FS) leavePrefetch(id uint64, p *prefetching, done bool) {
	p.running, p.done = false, done
	if done {
		p.before = data.Content{} // Not needed again, and it may be long.
	}
	if p.forget {
		delete(f.prefetches, id)
	}
}

// noteOpened notes that a program here has opened the file, so that the next
// save of it has a full prefetch: one that's running gets all of prefetchLimit
// again then, and any other is forgotten. The caller holds f.hmu.
func (f *FS) noteOpened(id uint64) {
	f.forgetPrefetch(id)
	if p := f.prefetches[id]; p != nil {
		p.opened = true
	}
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
// again from that version, within the same prefetchLimit unless a program here
// has opened the file meanwhile.
func (f *FS) prefetch(id uint64, p *prefetching) {
	for f.nextPrefetch(id, p) {
		chunks, err := f.refresh(id, p)
		if err != nil {
			if f.endPrefetch(id, p, false) {
				return
			}
			continue
		}
		select {
		case <-p.newer:
			chunks.Drop()
		case <-chunks.Done():
			p.left -= chunks.Downloaded()
			if f.endPrefetch(id, p, !chunks.Short()) {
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
