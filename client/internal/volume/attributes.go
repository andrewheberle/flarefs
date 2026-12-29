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
// since, they stay as they are. An error leaves them kept.
//
// The server is asked what the file has first, rather than the cache, and the
// SetInfo fails rather than wait for a reconnect, so that what's set elsewhere
// meanwhile is missed only if it comes between the two calls. Nothing in the
// protocol makes a SetInfo depend on what it replaces, which that would take.
func (f *FS) confirmAttributes(ctx context.Context, id uint64) error {
	if f.unconfirmed.of(id) == nil {
		return nil
	}
	f.unconfirmed.sending.Lock()
	defer f.unconfirmed.sending.Unlock()
	a := f.unconfirmed.of(id)
	if a == nil {
		return nil
	}
	has, err := f.serverAttributes(ctx, id)
	if errors.Is(err, fs.ErrNotExist) {
		f.unconfirmed.forget(id)
		return nil
	}
	if err != nil {
		return err
	}
	fromBefore := slices.ContainsFunc(a.Before, func(b uint32) bool { return sameAttributes(has, b) })
	if !sameAttributes(has, a.Set) && fromBefore {
		set := a.Set | archive
		wait, err := f.call.Send(ctx, setInfoMessage(id, vfs.Info{Attributes: &set}))
		var reply *flarefsv1.Reply
		if err == nil {
			reply, err = wait(ctx)
		}
		if err != nil {
			return fmt.Errorf("sending an overwrite's attributes of %d again: %w", id, err)
		}
		if r := reply.GetSetInfo(); r != nil {
			f.Updated(meta.EntryOf(r))
		}
	}
	f.unconfirmed.forget(id)
	return nil
}

// serverAttributes asks the server for a file's attributes. The error is
// fs.ErrNotExist if the file has no name.
func (f *FS) serverAttributes(ctx context.Context, id uint64) (uint32, error) {
	path, err := f.Path(ctx, id)
	if err != nil {
		return 0, err
	}
	reply, err := f.call.Call(ctx, &flarefsv1.ClientMessage{Call: &flarefsv1.ClientMessage_Lookup{Lookup: &flarefsv1.Lookup{Path: path}}})
	if err != nil {
		return 0, fmt.Errorf("looking up %d: %w", id, err)
	}
	e := reply.GetLookup().GetEntry()
	if e.GetId() != id {
		return 0, fmt.Errorf("looking up %d: another file has its name", id)
	}
	return meta.EntryOf(e).Attributes, nil
}

// confirmAllAttributes is confirmAttributes for every file with some, for a
// reconnect. Those that fail wait for the next, or for the file's next save.
func (f *FS) confirmAllAttributes(ctx context.Context) {
	f.unconfirmed.mu.Lock()
	ids := slices.Sorted(maps.Keys(f.unconfirmed.files))
	f.unconfirmed.mu.Unlock()
	for _, id := range ids {
		if err := f.confirmAttributes(ctx, id); err != nil && ctx.Err() == nil {
			f.log.WarnContext(ctx, "can't send an overwrite's attributes again after a reconnect", slog.Uint64("id", id), slog.Any("err", err))
		}
	}
}
