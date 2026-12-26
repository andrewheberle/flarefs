package volume

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"

	flarefsv1 "github.com/andrewheberle/flarefs/client/internal/gen/flarefs/v1"
	"github.com/andrewheberle/flarefs/client/internal/meta"
	"github.com/andrewheberle/flarefs/client/internal/session"
	"github.com/andrewheberle/flarefs/client/internal/tracing"
	"google.golang.org/protobuf/proto"
)

// regState is where a Handle stands with the server after reconnects.
type regState int

const (
	// registered: the server holds the Handle.
	registered regState = iota
	// pending: a reconnect's round is registering it again.
	pending
	// unregistered: the round stopped before it got to it, because the
	// connection dropped again; the next reconnect tries again.
	unregistered
	// lost: it can't be registered again, because the server refused or
	// the file has gone from its path.
	lost
)

// registration is a handle's standing with the server, guarded by the
// handle's mu.
type registration struct {
	handle uint64 // the server's Handle; 0 for none
	state  regState
	// round is the reconnect round that last set state pending, and done
	// is closed when that round has finished with it.
	round uint64
	done  chan struct{}
}

// errLost says a Handle couldn't be registered again after a reconnect.
var errLost = errors.New("the Handle couldn't be registered again after a reconnect")

// registered returns the handle's server Handle, waiting while a reconnect
// registers it again. It returns errLost if that failed, and an error
// wrapping session.ErrDisconnected if the connection dropped before it
// got to it.
func (h *handle) registered(ctx context.Context) (uint64, error) {
	for {
		h.mu.Lock()
		reg := h.reg
		h.mu.Unlock()
		switch reg.state {
		case registered:
			return reg.handle, nil
		case lost:
			return 0, errLost
		case unregistered:
			return 0, fmt.Errorf("the Handle isn't registered again after a reconnect yet: %w", session.ErrDisconnected)
		}
		select {
		case <-reg.done:
		case <-ctx.Done():
			return 0, ctx.Err()
		}
	}
}

// ResumeHandles is for the Session's Handles: the server Handles a
// reconnect's resume keeps (ADR 0040). They're those registered with the
// server, but not closed, released by Cleanup, or lost. One a reconnect's
// round hasn't registered again yet belongs to an older Session. It
// records them, as the server releases the rest: a Handle registered
// after this, by an older round or an Open, isn't among them.
func (f *FS) ResumeHandles() []uint64 {
	f.hmu.Lock()
	var handles []*handle
	for _, hs := range f.handles {
		handles = append(handles, hs...)
	}
	f.hmu.Unlock()
	ids := []uint64{}
	for _, h := range handles {
		h.mu.Lock()
		if !h.closed && !h.cleaned && h.reg.state == registered && h.reg.handle != 0 {
			ids = append(ids, h.reg.handle)
		}
		h.mu.Unlock()
	}
	offered := make(map[uint64]bool, len(ids))
	for _, id := range ids {
		offered[id] = true
	}
	f.rmu.Lock()
	f.offered = offered
	f.rmu.Unlock()
	return ids
}

// Reconnected is for the Session's OnReconnect: it starts registering
// Handles again in the background. The caches were caught up or reset at the
// Hello. If the reconnect resumed the Session (ADR 0040), the server
// kept every Handle ResumeHandles gave, so only the others are registered;
// otherwise the server released them all, so every one is. An Open
// answered before this but added after it is registered by addHandle. It makes no calls
// itself, because none can be sent until it returns. Until a Handle is
// registered again, a Commit through it waits.
func (f *FS) Reconnected(resumed bool) {
	// The snapshot and the new round together, under hmu, so a handle added
	// meanwhile is either in the snapshot or sees the new round.
	f.hmu.Lock()
	var handles []*handle
	for _, hs := range f.handles {
		handles = append(handles, hs...)
	}
	f.rmu.Lock()
	if f.cancelRound != nil {
		f.cancelRound()
	}
	f.round++
	round := f.round
	ctx, cancel := context.WithCancel(context.Background())
	f.cancelRound, f.roundCtx = cancel, ctx
	offered := f.offered
	f.offered = nil
	f.rmu.Unlock()
	if !resumed {
		// The old Session's Handles stay for its grace (ADR 0040), and to
		// the new one they're another Session's.
		clear(f.soleHolder)
	}
	f.hmu.Unlock()

	var mine []*handle
	var dones []chan struct{}
	for _, h := range handles {
		h.mu.Lock()
		// A Handle that's lost, released by Cleanup, or that the open never
		// had, isn't registered again, nor one the resumed Session kept.
		kept := resumed && h.reg.state == registered && offered[h.reg.handle]
		if !h.closed && !h.cleaned && h.reg.state != lost && h.reg.handle != 0 && !kept {
			done := make(chan struct{})
			h.reg.state, h.reg.round, h.reg.done = pending, round, done
			mine = append(mine, h)
			dones = append(dones, done)
		}
		h.mu.Unlock()
	}
	go f.registerAgain(ctx, round, mine, dones)
}

// fenceLateOpen registers h again if a reconnect's round began after its
// Open did: the Open may have been answered on the connection before, so
// its Handle went with that Session, or wasn't among those a resume listed,
// and the server released it. As it may instead have been answered on the
// new connection, what it got is released first, then it's opened again.
// It's called with f.hmu held, so a newer round takes h over.
func (f *FS) fenceLateOpen(h *handle, opened uint64) {
	f.rmu.Lock()
	round, ctx := f.round, f.roundCtx
	f.rmu.Unlock()
	h.mu.Lock()
	old := h.reg.handle
	if old == 0 || round == opened {
		h.mu.Unlock()
		return
	}
	done := make(chan struct{})
	h.reg.state, h.reg.round, h.reg.done = pending, round, done
	h.mu.Unlock()
	go func() {
		f.releaseQuietly(ctx, old)
		f.registerAgain(ctx, round, []*handle{h}, []chan struct{}{done})
	}()
}

// registerAgain is a reconnect's round: it registers each handle again, in
// turn, until a newer round replaces it or the connection drops again.
func (f *FS) registerAgain(ctx context.Context, round uint64, handles []*handle, dones []chan struct{}) {
	defer func() {
		for _, d := range dones {
			close(d)
		}
	}()
	for i, h := range handles {
		err := f.registerOne(ctx, round, h)
		if err == nil {
			continue
		}
		if ctx.Err() == nil {
			f.log.Info("stopped registering Handles again: the connection dropped; the next reconnect tries again",
				slog.Any("err", err))
		}
		for _, h := range handles[i:] {
			h.mu.Lock()
			if h.reg.round == round && h.reg.state == pending {
				h.reg.state = unregistered
			}
			h.mu.Unlock()
		}
		return
	}
}

// registerOne registers h again, as it was opened. A refusal, or the file
// gone from its path, loses the Handle; any other error is returned, and
// stops the round.
func (f *FS) registerOne(ctx context.Context, round uint64, h *handle) error {
	path, err := f.Path(ctx, h.id)
	var r *flarefsv1.OpenResult
	if err == nil {
		h.mu.Lock()
		o := proto.CloneOf(h.reopen)
		h.mu.Unlock()
		o.Path = path
		r, err = f.open(ctx, o, nil)
	}
	if err == nil && meta.EntryOf(r.GetEntry()).ID != h.id {
		f.releaseQuietly(ctx, r.GetHandle())
		err = fmt.Errorf("another file has its name: %w", fs.ErrNotExist)
	}
	if err != nil && code(err) == flarefsv1.Code_CODE_UNSPECIFIED && !errors.Is(err, fs.ErrNotExist) {
		return err
	}

	// While the connection was down, another Session may have changed the
	// file, which this one wasn't told of. With unsaved changes, the next
	// Commit finds out, as one of this Session's own may have landed
	// without its reply; without, nothing tells the open but this (#434).
	var unsaved bool
	h.mu.Lock()
	wc := h.copy
	h.mu.Unlock()
	if wc != nil {
		v, ok := wc.View()
		unsaved = ok && v.Dirty
	}
	// A Commit of this Session's under way may have landed the newer
	// Generation; its outcome decides, through advanced.
	committing := f.committing(h.id)
	h.mu.Lock()
	current, closed := h.reg.round == round, h.closed || h.cleaned
	if current && err != nil {
		h.reg.state = lost
		// Another Session may have the file meanwhile, as this one no
		// longer holds it.
		// A file this machine deleted has nothing to save, as today.
		if h.writable && (wc == nil || !wc.Abandoned()) {
			h.stale = true
		}
	}
	if current && err == nil {
		h.reg.state, h.reg.handle = registered, r.GetHandle()
		if closed {
			h.reg.handle = 0 // released below
		}
		// A Working copy already at gen is there by this Session's own
		// change, such as a save whose reply was lost, found to have landed
		// by another open (settleDoubts) before it moved this one on.
		if gen := meta.EntryOf(r.GetEntry()).Generation; h.writable && !unsaved && gen > h.gen && (wc == nil || wc.Generation() < gen) {
			// Recorded either way, so an overwrite under way doesn't clear
			// the mark.
			h.foreign = max(h.foreign, gen)
			if !committing {
				h.stale = true
			}
		}
	}
	h.mu.Unlock()
	if committing {
		// The Commit may have ended meanwhile, after its own handoff ran:
		// settle the Generation recorded here, unless a Commit is under
		// way, whose end will.
		f.settleIfIdle(h)
	}
	switch {
	case !current:
		// A newer round has it. In case this Open still reached the server,
		// release what it registered.
		if err == nil {
			f.releaseQuietly(ctx, r.GetHandle())
		}
	case err != nil && wc != nil && wc.Abandoned():
		// This machine deleted the file, so there's nothing to save.
	case err != nil && code(err) == flarefsv1.Code_CODE_SHARING_VIOLATION && h.writable:
		// Another machine opened it for writing while this one was away
		// (ADR 0043): this open fails, and its unsaved changes go to a
		// Conflicted copy.
		f.log.Warn("can't open a file for writing again after a reconnect, as another machine has it open for writing: reads and writes through it fail until it's opened again, and its next save goes to a Conflicted copy",
			tracing.LogPath("file", path))
		f.logHolders(ctx, h.id, path)
	case err != nil:
		f.log.Warn("can't register a file's Handle again after a reconnect: its next save goes to a Conflicted copy",
			tracing.LogPath("file", path), slog.Any("err", err))
	case closed:
		f.releaseQuietly(ctx, r.GetHandle())
	}
	return nil
}

// releaseQuietly releases a Handle that nothing uses, logging a failure.
// It goes ahead even if a newer round has cancelled ctx.
func (f *FS) releaseQuietly(ctx context.Context, handle uint64) {
	if handle == 0 {
		return
	}
	if err := f.release(context.WithoutCancel(ctx), handle); err != nil {
		f.log.Debug("releasing an unused Handle", slog.Any("err", err))
	}
}
