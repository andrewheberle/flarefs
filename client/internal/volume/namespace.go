package volume

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"sync"
	"time"

	flarefsv1 "github.com/andrewheberle/flarefs/client/internal/gen/flarefs/v1"
	"github.com/andrewheberle/flarefs/client/internal/meta"
	"github.com/andrewheberle/flarefs/client/internal/session"
	"github.com/andrewheberle/flarefs/client/internal/tracing"
	"github.com/andrewheberle/flarefs/client/internal/vfs"
	"github.com/andrewheberle/flarefs/client/internal/work"
	"google.golang.org/protobuf/proto"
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
	opened := f.beginOpen()
	defer f.endOpen()
	r, err := f.openContent(ctx, o, id, func(e vfs.Entry, _ *flarefsv1.OpenResult) { f.Updated(e) })
	if err != nil {
		f.refusedWriter(ctx, err, id, path)
		return nil, fmt.Errorf("opening %d for writing: %w", id, err)
	}
	e := meta.EntryOf(r.GetEntry())
	h := f.newHandle(ctx, e, r.GetHandle(), false, o, opened, shareMode{})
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
	opened := f.beginOpen()
	defer f.endOpen()
	// The kernel found no file of the name, so there's none to know the
	// extents of; but another Session may have made one since.
	r, err := f.openContent(ctx, o, 0, func(e vfs.Entry, _ *flarefsv1.OpenResult) { f.Created(e) })
	if err != nil {
		f.refusedWriter(ctx, err, 0, path)
		return vfs.Entry{}, nil, fmt.Errorf("creating %s: %w", tracing.Quote(name), err)
	}
	e := meta.EntryOf(r.GetEntry())
	return e, f.newHandle(ctx, e, r.GetHandle(), r.GetCreated(), o, opened, shareMode{}), nil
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
	}, func(e vfs.Entry, _ *flarefsv1.OpenResult) { f.Created(e) })
	if err != nil {
		return vfs.Entry{}, fmt.Errorf("creating folder %s: %w", tracing.Quote(name), err)
	}
	e := meta.EntryOf(r.GetEntry())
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
	reply, err := f.callRecording(ctx, &flarefsv1.ClientMessage{Call: &flarefsv1.ClientMessage_Unlink{Unlink: &flarefsv1.Unlink{
		Folder: parent, Name: name, IsFolder: folder,
	}}}, func(reply *flarefsv1.Reply) {
		f.Removed(parent, name)
		// Now rather than once the call returns, or a save as the file is
		// closed meanwhile could make a Conflicted copy (#727). abandon does
		// the rest, which can block.
		f.markGone(ctx, reply.GetRemoved(), func() []string { return f.cachedChild(ctx, parent, name) })
	})
	if err != nil {
		return fmt.Errorf("removing %s: %w", tracing.Quote(name), err)
	}
	f.abandon(ctx, reply.GetRemoved())
	return nil
}

// abandon gives up the unsaved changes of the file the server says a call
// removed or replaced: nobody can open it again, so uploading them is waste,
// and saving them as a Conflicted or Recovered copy would bring back what
// the user deleted (#402). What a view goes on writing to it is dropped as
// well (handle.WriteAt). It goes by the ID in the reply, as the cache can
// be behind the server and give the name to another file, whose changes must
// be kept. A server older than that field, or than its use for the call, gives 0, and the changes are then
// saved as ever, as they are when another Session takes the name.
func (f *FS) abandon(ctx context.Context, removed uint64) {
	if removed == 0 {
		return
	}
	f.noteAbandoned(ctx, removed, f.work.Abandon(ctx, removed))
	f.dropped(removed)
	f.unconfirmed.forget(removed)
	// Its changes aren't unsaved any more, so its list can age out.
	f.extents.Closed(removed)
}

// markGone gives up the Working copies of the file id at once, for abandon to
// finish, as the reply says this machine removed or replaced it. If that drops
// unsaved changes, it's logged, once, with the path the file had.
func (f *FS) markGone(ctx context.Context, id uint64, path func() []string) {
	if f.work.MarkGone(id) {
		f.logDropped(ctx, path())
	}
}

// logDropped logs that unsaved changes to the file at path were dropped on
// purpose.
func (f *FS) logDropped(ctx context.Context, path []string) {
	f.log.InfoContext(ctx, "a file was deleted or replaced on this machine before its changes were saved: dropped them", tracing.LogPath("file", path))
}

// noteAbandoned logs err, if it isn't nil, from abandoning Working copies of
// the deleted file id.
func (f *FS) noteAbandoned(ctx context.Context, id uint64, err error) {
	if err != nil {
		f.log.WarnContext(ctx, "can't note yet that a deleted file's changes aren't to be saved: a crash before it's closed could leave a Recovered copy",
			slog.Uint64("id", id), slog.Any("err", err))
	}
}

// Rename implements vfs.FileSystem.
func (f *FS) Rename(ctx context.Context, parent uint64, name string, newParent uint64, newName string) (vfs.Entry, error) {
	reply, err := f.callRecording(ctx, &flarefsv1.ClientMessage{Call: &flarefsv1.ClientMessage_PosixRename{PosixRename: &flarefsv1.PosixRename{
		Folder: parent, Name: name, ToFolder: newParent, ToName: newName,
	}}}, func(reply *flarefsv1.Reply) {
		if r := reply.GetPosixRename(); r != nil {
			f.Moved(parent, name, meta.EntryOf(r))
			// Now, as in Unlink.
			f.markGone(ctx, reply.GetRemoved(), func() []string { return f.cachedChild(ctx, newParent, newName) })
		}
	})
	if err != nil {
		return vfs.Entry{}, fmt.Errorf("renaming %s to %s: %w", tracing.Quote(name), tracing.Quote(newName), err)
	}
	r := reply.GetPosixRename()
	if r == nil {
		return vfs.Entry{}, errors.New("the server answered PosixRename with something else")
	}
	e := meta.EntryOf(r)
	f.abandon(ctx, reply.GetRemoved())
	return e, nil
}

// SetInfo implements vfs.FileSystem. Times set on a file with changes not
// yet committed are held for its Commit, with no call, and win over later
// writes (#135). Other times, set alone, are sent without waiting for the
// reply. Attributes wait for it, and replace any that an overwrite left for
// the file's Commit (Copy.SetAttributes).
func (f *FS) SetInfo(ctx context.Context, id uint64, info vfs.Info) (vfs.Entry, error) {
	times := work.Times{Created: valueOf(info.Created), Written: valueOf(info.Written), Changed: valueOf(info.Changed)}
	c := f.work.Peek(id)
	if c != nil {
		defer f.work.Release(c)
	}
	hold := func() bool { return !times.IsZero() && c != nil && c.HoldTimes(times) }
	if info.Attributes == nil {
		switch {
		case hold():
			return f.GetInfo(ctx, id)
		case !times.IsZero():
			return f.setTimesLater(ctx, id, info)
		}
		e, err := f.setInfoCall(ctx, id, info)
		if err != nil {
			return vfs.Entry{}, err
		}
		return f.withWorkingCopy(e), nil
	}
	var e vfs.Entry
	set := func() error {
		// Once any wait for a Commit is over: times that it's too late for go
		// with the attributes, as the server stamps a change time on a
		// SetInfo that gives none.
		if hold() {
			info = vfs.Info{Attributes: info.Attributes}
		}
		return f.unconfirmed.replace(id, func() (err error) {
			e, err = f.setInfoCall(ctx, id, info)
			return err
		})
	}
	if c != nil {
		outer := set
		set = func() error { return c.SetAttributes(*info.Attributes&settableAttributes, outer) }
	}
	if err := set(); err != nil {
		return vfs.Entry{}, err
	}
	return f.withWorkingCopy(e), nil
}

// Touch sets a file's written and change times to now, as a change to its
// content that leaves it as it is would, such as a truncation to the same
// size (#407). A file with uncommitted writes notes it as a write of its
// Working copy, so later writes still move the times, and the Commit sets
// them; any other file gets a SetInfo of the times, sent without waiting.
func (f *FS) Touch(ctx context.Context, id uint64) (vfs.Entry, error) {
	if c := f.work.Peek(id); c != nil {
		touched := c.Touch()
		f.work.Release(c)
		if touched {
			return f.GetInfo(ctx, id)
		}
	}
	now := f.now()
	return f.setTimesLater(ctx, id, vfs.Info{Written: &now, Changed: &now})
}

// setInfoCall makes a SetInfo call, and records its result.
func (f *FS) setInfoCall(ctx context.Context, id uint64, info vfs.Info) (vfs.Entry, error) {
	reply, err := f.callRecording(ctx, setInfoMessage(id, info), func(reply *flarefsv1.Reply) {
		if r := reply.GetSetInfo(); r != nil {
			f.Updated(meta.EntryOf(r))
		}
	})
	if err != nil {
		return vfs.Entry{}, fmt.Errorf("changing the attributes of %d: %w", id, err)
	}
	r := reply.GetSetInfo()
	if r == nil {
		return vfs.Entry{}, errors.New("the server answered SetInfo with something else")
	}
	return meta.EntryOf(r), nil
}

// setTimesLater sends a SetInfo of times alone without waiting for the
// reply, which would cost a round trip (#135), and records the times in
// the cache as the server will: a change time not given is now. The reply
// then says how they ended, as a push of an older change can arrive before
// it and be recorded over them. The SetInfo is written before it returns,
// so this Session's later calls reach the server after it. A refusal is
// logged, and drops the cached entry so the next lookup asks the server.
// One that can't be sent, as while the connection is down, leaves the entry,
// unless a reply was skipped for it.
func (f *FS) setTimesLater(ctx context.Context, id uint64, info vfs.Info) (vfs.Entry, error) {
	e, err := f.Cache.GetInfo(ctx, id)
	if err != nil {
		return vfs.Entry{}, err
	}
	ctx = context.WithoutCancel(ctx)
	sent := f.times.sending(id)
	wait, err := f.call.Send(session.WithRecord(ctx, func(reply *flarefsv1.Reply) {
		sent.answered(func() {
			if r := reply.GetSetInfo(); r != nil {
				f.Updated(meta.EntryOf(r))
			}
		})
	}), setInfoMessage(id, info))
	if err != nil {
		if sent.failed() {
			f.Apply([]*flarefsv1.Change{{Id: id, Kind: flarefsv1.ChangeKind_CHANGE_KIND_INFO}})
		}
		return vfs.Entry{}, fmt.Errorf("changing the times of %d: %w", id, err)
	}
	changed := f.now()
	if info.Changed != nil {
		changed = *info.Changed
	}
	set := func(e *vfs.Entry) {
		if info.Created != nil {
			e.Created = *info.Created
		}
		if info.Written != nil {
			e.Written = *info.Written
		}
		e.Changed = changed
	}
	set(&e)
	// Not e, as the file may have changed since it was read (#817).
	sent.unanswered(func() { f.Amend(id, set) })
	f.timesAnswered.Go(func() {
		if _, err := wait(ctx); err != nil {
			sent.failed()
			f.log.WarnContext(ctx, "changing a file's times", slog.Uint64("id", id), slog.Any("err", err))
			f.Apply([]*flarefsv1.Change{{Id: id, Kind: flarefsv1.ChangeKind_CHANGE_KIND_INFO}})
		}
	})
	return f.withWorkingCopy(e), nil
}

// sentTimes tracks the SetInfos of times sent and not yet answered, by
// file, so their replies and the times recorded ahead of them end as the
// server has them.
type sentTimes struct {
	mu    sync.Mutex
	files map[uint64]*fileTimes
}

// fileTimes are one file's.
type fileTimes struct {
	pending int
	// skipped is set if a reply wasn't recorded, as a later SetInfo was
	// still to be answered.
	skipped bool
}

// sentTime is one of them.
type sentTime struct {
	of   *sentTimes
	id   uint64
	done bool
}

// sending notes a SetInfo of the file id's times, about to be sent.
func (t *sentTimes) sending(id uint64) *sentTime {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.files == nil {
		t.files = map[uint64]*fileTimes{}
	}
	if t.files[id] == nil {
		t.files[id] = &fileTimes{}
	}
	t.files[id].pending++
	return &sentTime{of: t, id: id}
}

// answered notes the reply, and runs record unless a later SetInfo of the
// file's times is still to be answered: this reply is from before it, and
// would undo its times until then.
func (s *sentTime) answered(record func()) {
	s.of.mu.Lock()
	defer s.of.mu.Unlock()
	if last, _ := s.end(); last {
		record()
	} else if f := s.of.files[s.id]; f != nil {
		f.skipped = true
	}
}

// failed notes that there will be no reply, and reports whether the file's
// cached entry must be dropped for it: an earlier SetInfo's reply was
// skipped for this one's, and there's no other to come. Only the first of
// answered and failed counts.
func (s *sentTime) failed() (drop bool) {
	s.of.mu.Lock()
	defer s.of.mu.Unlock()
	last, skipped := s.end()
	return last && skipped
}

// end takes s off its file's, and reports whether it was the last of them,
// and whether a reply was skipped meanwhile. s.of.mu is held.
func (s *sentTime) end() (last, skipped bool) {
	if s.done {
		return false, false
	}
	s.done = true
	f := s.of.files[s.id]
	f.pending--
	if f.pending > 0 {
		return false, false
	}
	delete(s.of.files, s.id)
	return true, f.skipped
}

// unanswered runs record unless the SetInfo has been answered.
func (s *sentTime) unanswered(record func()) {
	s.of.mu.Lock()
	defer s.of.mu.Unlock()
	if !s.done {
		record()
	}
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

// callRecording makes a call, and has record put what the reply says in the
// caches as it arrives, so it can't overwrite a newer push (#611). record
// runs on the Session's reading goroutine: it must not block for long or
// make calls. It isn't run for a refusal.
func (f *FS) callRecording(ctx context.Context, msg *flarefsv1.ClientMessage, record func(*flarefsv1.Reply)) (*flarefsv1.Reply, error) {
	return f.call.Call(session.WithRecord(ctx, record), msg)
}

// open makes an Open call. record, if not nil, puts what the reply says in
// the caches, as callRecording's does. A POSIX open, from Linux, has no
// Share mode: it shares read, write and delete (ADR 0007).
func (f *FS) open(ctx context.Context, o *flarefsv1.Open, record func(vfs.Entry, *flarefsv1.OpenResult)) (*flarefsv1.OpenResult, error) {
	reply, err := f.callRecording(ctx, &flarefsv1.ClientMessage{Call: &flarefsv1.ClientMessage_Open{Open: o}}, func(reply *flarefsv1.Reply) {
		r := reply.GetOpen()
		if r == nil || r.GetEntry() == nil {
			return
		}
		e := meta.EntryOf(r.GetEntry())
		// A folder it made is empty, which saves listing it at the first
		// lookup in it (#514).
		if r.GetCreated() && e.Folder {
			f.CreatedFolder(e)
		}
		if record != nil {
			record(e, r)
		}
	})
	if err != nil {
		return nil, err
	}
	r := reply.GetOpen()
	if r == nil || r.GetEntry() == nil {
		return nil, errors.New("the server answered Open with something else")
	}
	return r, nil
}

// openContent makes a program's Open call, as open does. If it can find a
// file and read or write it, it also asks for the file's extents, so the
// first read or write needn't wait for a GetExtents (#512), and puts them in
// the cache. id is the file expected at the path, or 0 if that isn't known:
// if the cache holds its extents, only what changed since is asked for (ADR
// 0039). A server that gives none leaves them to be asked for when needed.
func (f *FS) openContent(ctx context.Context, o *flarefsv1.Open, id uint64, record func(vfs.Entry, *flarefsv1.OpenResult)) (*flarefsv1.OpenResult, error) {
	if !opensContent(o) {
		return f.open(ctx, o, record)
	}
	held := f.extents.Opening(id)
	o = proto.CloneOf(o)
	o.ExtentsSince = proto.Uint64(held.Since())
	return f.open(ctx, o, func(e vfs.Entry, r *flarefsv1.OpenResult) {
		record(e, r)
		if x := r.GetExtents(); x != nil {
			f.extents.Opened(e.ID, held, x)
		}
	})
}

// opensContent reports whether an Open can find a file, leave its content as
// it is, and read or write it.
func opensContent(o *flarefsv1.Open) bool {
	switch o.GetDisposition() {
	case flarefsv1.Disposition_DISPOSITION_OPEN, flarefsv1.Disposition_DISPOSITION_OPEN_IF:
		return o.GetWant() != flarefsv1.Want_WANT_FOLDER && (o.GetAccess().GetRead() || o.GetAccess().GetWrite())
	default:
		return false
	}
}

// childPath is the path of name in the folder parent.
func (f *FS) childPath(ctx context.Context, parent uint64, name string) ([]string, error) {
	path, err := f.Path(ctx, parent)
	if err != nil {
		return nil, fmt.Errorf("finding folder %d: %w", parent, err)
	}
	return append(path, name), nil
}

// cachedChild is childPath from what's cached, for a log line: no more than
// the name if the folder's path isn't.
func (f *FS) cachedChild(ctx context.Context, parent uint64, name string) []string {
	path, _ := f.cachedPath(ctx, parent)
	return append(path, name)
}

// cachedPath is Path from what's cached: it makes no call, which could wait
// for a reconnect.
func (f *FS) cachedPath(ctx context.Context, id uint64) ([]string, error) {
	return f.PathWith(ctx, id, func(context.Context, *flarefsv1.ClientMessage) (*flarefsv1.Reply, error) {
		return nil, errNotCached
	})
}
