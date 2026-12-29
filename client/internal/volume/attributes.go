package volume

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"maps"
	"slices"
	"sync"

	flarefsv1 "github.com/andrewheberle/flarefs/client/internal/gen/flarefs/v1"
	"github.com/andrewheberle/flarefs/client/internal/meta"
	"github.com/andrewheberle/flarefs/client/internal/session"
	"github.com/andrewheberle/flarefs/client/internal/vfs"
	"github.com/andrewheberle/flarefs/client/internal/work"
)

// unconfirmed are the attributes that overwrites left for their Commits, by
// file ID, where the content is saved but the server's answer didn't show that
// the attributes are: the answer was lost, or came from an older server, which
// doesn't apply them. They're kept until the server has them, or something else
// has set the file's, which wins. They aren't saved, so they go if the machine
// stops.
type unconfirmed struct {
	mu    sync.Mutex
	files map[uint64]*work.Attributes
	// sending is held while a file's are sent, and while a program here sets
	// those of a file that has some, so that neither undoes the other.
	sending sync.Mutex
}

func (u *unconfirmed) of(id uint64) *work.Attributes {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.files[id]
}

func (u *unconfirmed) keep(id uint64, a *work.Attributes) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.files == nil {
		u.files = make(map[uint64]*work.Attributes)
	}
	u.files[id] = a
}

func (u *unconfirmed) forget(id uint64) {
	u.mu.Lock()
	defer u.mu.Unlock()
	delete(u.files, id)
}

// take forgets the file's and returns them, or nil, once none are being sent.
func (u *unconfirmed) take(id uint64) *work.Attributes {
	if u.of(id) == nil {
		return nil
	}
	u.sending.Lock()
	defer u.sending.Unlock()
	a := u.of(id)
	u.forget(id)
	return a
}

// replace runs set, which gives the file other attributes than any it has
// here, and forgets those if it succeeds.
func (u *unconfirmed) replace(id uint64, set func() error) error {
	if u.of(id) == nil {
		return set()
	}
	u.sending.Lock()
	defer u.sending.Unlock()
	if err := set(); err != nil {
		return err
	}
	u.forget(id)
	return nil
}

// sameAttributes reports whether a file with the attributes a needs nothing to
// have b. Archive doesn't count, as the server sets it with every Commit.
func sameAttributes(a, b uint32) bool { return (a^b)&settableAttributes&^archive == 0 }

// confirmAttributes sends the attributes kept for the file, if there are any
// and it still has those from before them. If something else has set them
// since, they stay as they are. A failure is only logged, as the content is
// saved, and leaves them kept for the next save, close or reconnect. ask makes
// the first call: sendNow, or f.call.Call to wait for the connection.
func (f *FS) confirmAttributes(ctx context.Context, id uint64, ask caller) {
	if f.unconfirmed.of(id) == nil {
		return
	}
	if err := f.sendUnconfirmed(ctx, id, ask); err != nil {
		f.log.WarnContext(ctx, "can't check or send the attributes of a file that was overwritten: its content is saved, and they're tried again when it's next saved or closed, or after a reconnect",
			slog.Uint64("id", id), slog.Any("err", err))
	}
}

// sendUnconfirmed is confirmAttributes, returning the error.
//
// The server is asked what the file has first, rather than the cache, and the
// SetInfo doesn't wait for a reconnect, so that what's set elsewhere meanwhile
// is missed only if it comes between the two. Nothing in the protocol makes a
// SetInfo depend on what it replaces, which that would take.
func (f *FS) sendUnconfirmed(ctx context.Context, id uint64, ask caller) error {
	// Path can list a folder, which waits for a reconnect, so it's before the
	// lock, and ask finds out first whether the connection is up.
	if !f.PathCached(id) {
		if _, err := ask(ctx, lookupMessage(nil)); err != nil {
			return fmt.Errorf("finding the path of %d: %w", id, err)
		}
	}
	path, err := f.Path(ctx, id)
	if errors.Is(err, fs.ErrNotExist) {
		f.unconfirmed.forget(id)
		return nil
	}
	if err != nil {
		return err
	}
	f.unconfirmed.sending.Lock()
	defer f.unconfirmed.sending.Unlock()
	a := f.unconfirmed.of(id)
	if a == nil {
		return nil
	}
	reply, err := ask(ctx, lookupMessage(path))
	if err != nil {
		return fmt.Errorf("looking up %d: %w", id, err)
	}
	if reply.GetLookup().GetEntry().GetId() != id {
		return fmt.Errorf("looking up %d: another file has its name", id)
	}
	e := meta.EntryOf(reply.GetLookup().GetEntry())
	has := e.Attributes
	fromBefore := slices.ContainsFunc(a.Before, func(b uint32) bool { return sameAttributes(has, b) })
	if !sameAttributes(has, a.Set) && fromBefore {
		set := a.Set | archive
		// With the change time it has, as the server stamps its own otherwise,
		// over one that a program set.
		if _, err := f.sendNow(session.WithRecord(ctx, func(reply *flarefsv1.Reply) {
			if r := reply.GetSetInfo(); r != nil {
				f.Updated(meta.EntryOf(r))
			}
		}), setInfoMessage(id, vfs.Info{Attributes: &set, Changed: &e.Changed})); err != nil {
			return fmt.Errorf("sending the attributes of %d again: %w", id, err)
		}
	}
	f.unconfirmed.forget(id)
	return nil
}

func lookupMessage(path []string) *flarefsv1.ClientMessage {
	return &flarefsv1.ClientMessage{Call: &flarefsv1.ClientMessage_Lookup{Lookup: &flarefsv1.Lookup{Path: path}}}
}

// caller makes a call, as sendNow or a Session's Call does.
type caller func(context.Context, *flarefsv1.ClientMessage) (*flarefsv1.Reply, error)

// sendNow makes a call that fails, rather than waits, if the connection is
// down.
func (f *FS) sendNow(ctx context.Context, msg *flarefsv1.ClientMessage) (*flarefsv1.Reply, error) {
	wait, err := f.call.Send(ctx, msg)
	if err != nil {
		return nil, err
	}
	return wait(ctx)
}

// confirmAllAttributes is confirmAttributes for every file with some, for a
// reconnect. It starts before calls can be sent, so it waits for that.
func (f *FS) confirmAllAttributes(ctx context.Context) {
	f.unconfirmed.mu.Lock()
	ids := slices.Sorted(maps.Keys(f.unconfirmed.files))
	f.unconfirmed.mu.Unlock()
	for _, id := range ids {
		f.confirmAttributes(ctx, id, f.call.Call)
	}
}
