package volume

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"time"

	flarefsv1 "github.com/andrewheberle/flarefs/client/internal/gen/flarefs/v1"
	"github.com/andrewheberle/flarefs/client/internal/meta"
	"github.com/andrewheberle/flarefs/client/internal/tracing"
	"github.com/andrewheberle/flarefs/client/internal/vfs"
	"github.com/andrewheberle/flarefs/client/internal/work"
)

// OpenWrite implements vfs.FileSystem. The open goes by path (ADR 0010); if
// the path now names another file, the one with this ID is gone from it.
func (f *FS) OpenWrite(ctx context.Context, id uint64, read bool) (vfs.File, error) {
	path, err := f.Path(ctx, id)
	if err != nil {
		return nil, err
	}
	o := &flarefsv1.Open{
		Path:        path,
		Disposition: flarefsv1.Disposition_DISPOSITION_OPEN,
		Want:        flarefsv1.Want_WANT_FILE,
		Access:      &flarefsv1.Access{Read: read, Write: true},
		Posix:       true,
	}
	r, err := f.open(ctx, o)
	if err != nil {
		return nil, fmt.Errorf("opening %d for writing: %w", id, err)
	}
	e := meta.EntryOf(r.GetEntry())
	f.Updated(e)
	h := f.newHandle(e, r.GetHandle(), false, o)
	if e.ID != id {
		_ = h.Close()
		return nil, fmt.Errorf("opening %d for writing: another file has its name: %w", id, fs.ErrNotExist)
	}
	return h, nil
}

// Create implements vfs.FileSystem.
func (f *FS) Create(ctx context.Context, parent uint64, name string, opts vfs.CreateOptions) (vfs.Entry, vfs.File, error) {
	path, err := f.childPath(ctx, parent, name)
	if err != nil {
		return vfs.Entry{}, nil, err
	}
	disposition := flarefsv1.Disposition_DISPOSITION_OPEN_IF
	if opts.Exclusive {
		disposition = flarefsv1.Disposition_DISPOSITION_CREATE
	}
	o := &flarefsv1.Open{
		Path:        path,
		Disposition: disposition,
		Want:        flarefsv1.Want_WANT_FILE,
		Attributes:  opts.Attributes,
		Access:      &flarefsv1.Access{Read: opts.Read, Write: true},
		Posix:       true,
	}
	r, err := f.open(ctx, o)
	if err != nil {
		return vfs.Entry{}, nil, fmt.Errorf("creating %s: %w", tracing.Quote(name), err)
	}
	e := meta.EntryOf(r.GetEntry())
	f.Created(e)
	return e, f.newHandle(e, r.GetHandle(), r.GetCreated(), o), nil
}

// Mkdir implements vfs.FileSystem.
func (f *FS) Mkdir(ctx context.Context, parent uint64, name string) (vfs.Entry, error) {
	path, err := f.childPath(ctx, parent, name)
	if err != nil {
		return vfs.Entry{}, err
	}
	r, err := f.open(ctx, &flarefsv1.Open{
		Path:        path,
		Disposition: flarefsv1.Disposition_DISPOSITION_CREATE,
		Want:        flarefsv1.Want_WANT_FOLDER,
		Access:      &flarefsv1.Access{},
		Posix:       true,
	})
	if err != nil {
		return vfs.Entry{}, fmt.Errorf("creating folder %s: %w", tracing.Quote(name), err)
	}
	e := meta.EntryOf(r.GetEntry())
	f.Created(e)
	// An open asking for no access registers no Handle; release one if it
	// did all the same.
	if h := r.GetHandle(); h != 0 {
		_ = f.release(context.Background(), h)
	}
	return e, nil
}

// Unlink implements vfs.FileSystem. A file still open keeps working, but its
// changes are no longer saved.
func (f *FS) Unlink(ctx context.Context, parent uint64, name string, folder bool) error {
	lost := f.losing(parent, name)
	_, err := f.call.Call(ctx, &flarefsv1.ClientMessage{Call: &flarefsv1.ClientMessage_Unlink{Unlink: &flarefsv1.Unlink{
		Folder: parent, Name: name, IsFolder: folder,
	}}})
	if err != nil {
		return fmt.Errorf("removing %s: %w", tracing.Quote(name), err)
	}
	lost(ctx)
	f.Removed(parent, name)
	return nil
}

// losing is called before a call that takes the name from whatever file has
// it, and returns what to call once it has, before the cache is told. That
// abandons the file's Working copy: nobody can open the file again, so
// uploading its changes is waste, and saving them as a Conflicted or
// Recovered copy would bring back what the user deleted (#402).
//
// It does so only if the cache named the same file before and after the
// call. Pushes come in order with replies, so the server then had that name
// on that file too. Otherwise the changes are saved as ever, as they are
// when another Session takes the name.
func (f *FS) losing(parent uint64, name string) func(context.Context) {
	before, ok := f.Named(parent, name)
	if !ok {
		return func(context.Context) {}
	}
	return func(ctx context.Context) {
		if after, ok := f.Named(parent, name); !ok || after != before {
			return
		}
		if err := f.work.Abandon(before); err != nil {
			f.log.WarnContext(ctx, "can't note that a deleted file's changes aren't to be saved: a crash before it's closed would leave a Recovered copy",
				slog.Uint64("id", before), slog.Any("err", err))
		}
		f.dropped(before)
	}
}

// Rename implements vfs.FileSystem.
func (f *FS) Rename(ctx context.Context, parent uint64, name string, newParent uint64, newName string) (vfs.Entry, error) {
	source, sourceKnown := f.Named(parent, name)
	target, _ := f.Named(newParent, newName)
	lost := f.losing(newParent, newName)
	reply, err := f.call.Call(ctx, &flarefsv1.ClientMessage{Call: &flarefsv1.ClientMessage_PosixRename{PosixRename: &flarefsv1.PosixRename{
		Folder: parent, Name: name, ToFolder: newParent, ToName: newName,
	}}})
	if err != nil {
		return vfs.Entry{}, fmt.Errorf("renaming %s to %s: %w", tracing.Quote(name), tracing.Quote(newName), err)
	}
	r := reply.GetPosixRename()
	if r == nil {
		return vfs.Entry{}, errors.New("the server answered PosixRename with something else")
	}
	e := meta.EntryOf(r)
	// A rename onto itself, as to change its case, replaces nothing.
	if sourceKnown && source == e.ID && target != e.ID {
		lost(ctx)
	}
	f.Moved(parent, name, e)
	return e, nil
}

// SetInfo implements vfs.FileSystem. Times set on a file with changes not
// yet committed are held for its Commit, with no call, and win over later
// writes (#135). Other times, set alone, are sent without waiting for the
// reply. Attributes wait for it.
func (f *FS) SetInfo(ctx context.Context, id uint64, info vfs.Info) (vfs.Entry, error) {
	times := work.Times{Created: valueOf(info.Created), Written: valueOf(info.Written), Changed: valueOf(info.Changed)}
	if !times.IsZero() {
		if c := f.work.Peek(id); c != nil {
			held := c.HoldTimes(times)
			f.work.Release(c)
			if held {
				if info.Attributes == nil {
					return f.GetInfo(ctx, id)
				}
				info = vfs.Info{Attributes: info.Attributes}
			}
		}
		if info.Attributes == nil {
			return f.setTimesLater(ctx, id, info)
		}
	}
	e, err := f.setInfoCall(ctx, id, info)
	if err != nil {
		return vfs.Entry{}, err
	}
	return f.overlay(e), nil
}

// setInfoCall makes a SetInfo call, and records its result.
func (f *FS) setInfoCall(ctx context.Context, id uint64, info vfs.Info) (vfs.Entry, error) {
	reply, err := f.call.Call(ctx, setInfoMessage(id, info))
	if err != nil {
		return vfs.Entry{}, fmt.Errorf("changing the attributes of %d: %w", id, err)
	}
	r := reply.GetSetInfo()
	if r == nil {
		return vfs.Entry{}, errors.New("the server answered SetInfo with something else")
	}
	e := meta.EntryOf(r)
	f.Updated(e)
	return e, nil
}

// setTimesLater sends a SetInfo of times alone without waiting for the
// reply, which would cost a round trip (#135), and records the times in
// the cache as the server will: a change time not given is now. The
// SetInfo is written before it returns, so this Session's later calls
// reach the server after it. A refusal is logged, and drops the cached
// entry so the next lookup asks the server.
func (f *FS) setTimesLater(ctx context.Context, id uint64, info vfs.Info) (vfs.Entry, error) {
	e, err := f.Cache.GetInfo(ctx, id)
	if err != nil {
		return vfs.Entry{}, err
	}
	ctx = context.WithoutCancel(ctx)
	wait, err := f.call.Send(ctx, setInfoMessage(id, info))
	if err != nil {
		return vfs.Entry{}, fmt.Errorf("changing the times of %d: %w", id, err)
	}
	if info.Created != nil {
		e.Created = *info.Created
	}
	if info.Written != nil {
		e.Written = *info.Written
	}
	e.Changed = f.now()
	if info.Changed != nil {
		e.Changed = *info.Changed
	}
	f.Updated(e)
	go func() {
		if _, err := wait(ctx); err != nil {
			f.log.WarnContext(ctx, "changing a file's times", slog.Uint64("id", id), slog.Any("err", err))
			f.Apply([]*flarefsv1.Change{{Id: id, Kind: flarefsv1.ChangeKind_CHANGE_KIND_INFO}})
		}
	}()
	return f.overlay(e), nil
}

// setInfoMessage is a SetInfo call of info.
func setInfoMessage(id uint64, info vfs.Info) *flarefsv1.ClientMessage {
	msg := &flarefsv1.SetInfo{Id: id, Attributes: info.Attributes}
	if info.Created != nil {
		msg.CreatedNs = nsOf(*info.Created)
	}
	if info.Written != nil {
		msg.WrittenNs = nsOf(*info.Written)
	}
	if info.Changed != nil {
		msg.ChangedNs = nsOf(*info.Changed)
	}
	return &flarefsv1.ClientMessage{Call: &flarefsv1.ClientMessage_SetInfo{SetInfo: msg}}
}

// nsOf returns t in nanoseconds since the Unix epoch, or nil if t is zero.
func nsOf(t time.Time) *int64 {
	if t.IsZero() {
		return nil
	}
	ns := t.UnixNano()
	return &ns
}

// valueOf returns *t, or the zero time if t is nil.
func valueOf(t *time.Time) time.Time {
	if t == nil {
		return time.Time{}
	}
	return *t
}

// timeOf returns a pointer to t, or nil if t is zero.
func timeOf(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	return &t
}

// open makes an Open call. A POSIX open, from Linux, has no Share mode: it
// shares read, write and delete (ADR 0007).
func (f *FS) open(ctx context.Context, o *flarefsv1.Open) (*flarefsv1.OpenResult, error) {
	reply, err := f.call.Call(ctx, &flarefsv1.ClientMessage{Call: &flarefsv1.ClientMessage_Open{Open: o}})
	if err != nil {
		return nil, err
	}
	r := reply.GetOpen()
	if r == nil || r.GetEntry() == nil {
		return nil, errors.New("the server answered Open with something else")
	}
	return r, nil
}

// childPath is the path of name in the folder parent.
func (f *FS) childPath(ctx context.Context, parent uint64, name string) ([]string, error) {
	path, err := f.Path(ctx, parent)
	if err != nil {
		return nil, fmt.Errorf("finding folder %d: %w", parent, err)
	}
	return append(path, name), nil
}
