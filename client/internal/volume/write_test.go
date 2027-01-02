package volume

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/andrewheberle/flarefs/client/internal/data"
	flarefsv1 "github.com/andrewheberle/flarefs/client/internal/gen/flarefs/v1"
	"github.com/andrewheberle/flarefs/client/internal/session"
	"github.com/andrewheberle/flarefs/client/internal/tracing"
	"github.com/andrewheberle/flarefs/client/internal/vfs"
	"github.com/andrewheberle/flarefs/client/internal/work"
	"google.golang.org/protobuf/proto"
)

// server is a Volume in memory that checks Commits as the real one does:
// through a Handle, against the base Generation, with every chunk present.
type server struct {
	// reading is held while record records a reply or applyPush applies a
	// push. It stands in for a Session's one reading goroutine, which handles
	// each message in full before the next. mu guards the files instead, and
	// isn't held then, as either can lead to another call.
	reading sync.Mutex

	mu      sync.Mutex
	files   map[uint64]*sfile
	chunks  map[[32]byte][]byte
	handles map[uint64]uint64 // Handle -> file ID
	// deleters are the Handles with delete access.
	deleters map[uint64]bool
	// heldElsewhere are the files another Session has a Handle on, by ID:
	// one Delete pending stays at this Session's last release.
	heldElsewhere map[uint64]bool
	nextID        uint64
	nextH         uint64
	// noOpenExtents has Open give no extents, as a server before #512
	// doesn't.
	noOpenExtents bool
	// hideMissing has the next MissingChunks report nothing missing.
	hideMissing bool
	// alsoMissing, if set, is a chunk MissingChunks reports missing though it
	// wasn't asked about.
	alsoMissing []byte
	// hideRemoved leaves out of replies which file a call removed.
	hideRemoved bool
	commits     int
	uploads     int
	fetches     int
	// fetchErr, if set, is what every Fetch fails with.
	fetchErr error
	// fetchedBy counts each chunk's downloads.
	fetchedBy map[[32]byte]int
	releases  int
	calls     int
	opens     []*flarefsv1.Open
	// onOpen, if set, runs before each Open, outside the lock; an error
	// it returns is the Open's.
	onOpen func(*flarefsv1.Open) error
	// onCreate, if set, runs before each CreateFile, outside the lock; an
	// error it returns is the call's.
	onCreate func(*flarefsv1.CreateFile) error
	// releaseErrs fails that many Release calls, as the Session would
	// while its connection is down.
	releaseErrs int
	// afterOpen, if set, runs after each Open the server applied, outside
	// the lock, before its reply is returned.
	afterOpen func(*flarefsv1.OpenResult)
	// holders answers ListHolders, by file ID.
	holders map[uint64][]*flarefsv1.Holder
	// onListHolders, if set, runs before each ListHolders, outside the
	// lock; an error it returns is the call's.
	onListHolders func(context.Context) error
	// onUpload, if set, runs once, before the next upload, outside the
	// lock.
	onUpload func()
	// onFetch, if set, runs before each Fetch, outside the lock.
	onFetch func()
	// uploadGate, if set, holds every upload until it's closed.
	// inUpload counts the uploads under way, and mostInUpload the most at
	// once.
	uploadGate             chan struct{}
	inUpload, mostInUpload atomic.Int32
	// uploadErr, if set, fails every upload.
	uploadErr error
	// refuseCommits, if set, refuses every Commit with that code, and
	// refuseCreates every CreateFile whose name is free. With noCreateFile
	// the server doesn't know CreateFile, as one before ADR 0050 doesn't.
	// creates counts the files CreateFile made.
	refuseCommits flarefsv1.Code
	refuseCreates flarefsv1.Code
	noCreateFile  bool
	creates       int
	// readDirErr, if set, fails every ReadDir.
	readDirErr error
	// onReadDir, if set, runs before each ReadDir, outside the lock.
	onReadDir func()
	// afterReadDir, if set, runs after each ReadDir the server answered,
	// outside the lock, before its reply is returned.
	afterReadDir func()
	// ignoreAttributes has a Commit leave the file's attributes, as a server
	// before #557 does.
	ignoreAttributes bool
	// kinds lists the calls made, by kind, in order.
	kinds []string
	// asked lists how many chunks each MissingChunks asked about.
	asked []int
	// sendErr, if set, fails every Send, as a Session whose connection is
	// down does. holdReplies, if set, holds the replies to sent calls
	// until it's closed, and replyErr, if set, is their error.
	sendErr     error
	holdReplies chan struct{}
	replyErr    error
	// holdReleases, if set, holds the reply to each Release, made by Call
	// or Send, until it's closed. The Release takes effect at once.
	holdReleases chan struct{}
	// releaseErr, if set, fails each Release made by Call before it
	// reaches the server, as while the connection is down.
	releaseErr error
	// sends counts the calls made by Send.
	sends int
	// awaits lists each Commit's await_chunks, in the order they arrived,
	// and commitArrived is closed when the first one does. A Commit marked
	// await_chunks is held until its chunks are uploaded, for up to
	// holdFor (default 5 s), as the real server holds it (ADR 0021). One
	// that lists the chunks uploading alongside it is held only for those,
	// and refused at once if another is missing (ADR 0022). uploading
	// lists each Commit's list.
	awaits    []bool
	uploading [][][32]byte
	// deltas lists each Commit's delta, nil for a whole list, in the order
	// they arrived. With ignoreDeltas the server doesn't know the field, as
	// an older one doesn't.
	deltas        []*flarefsv1.Delta
	ignoreDeltas  bool
	commitArrived chan struct{}
	holdFor       time.Duration
	// stored is closed and replaced by each upload.
	stored chan struct{}
	// storeThenFail, if set, is the error of every upload, after it has
	// stored its chunk, as when an upload's response is lost.
	storeThenFail error
	// loseHeld, if set, loses the reply to the next Commit marked
	// await_chunks, as when the connection drops while the server holds
	// it: dropped, or landed just before the drop.
	loseHeld lostReply
}

// lostReply is how the reply to a held Commit is lost.
type lostReply int

const (
	keptReply lostReply = iota
	// droppedHeld: the server dropped the Commit with the connection.
	droppedHeld
	// landedThenLost: the Commit landed, and only its reply was lost.
	landedThenLost
)

// arrive records a Commit's arrival, and holds one marked await_chunks
// until its chunks are uploaded or holdFor passes. If it lists the chunks
// uploading alongside it, it's held only for those, and not at all if
// another is missing, so the Commit is refused at once.
func (s *server) arrive(ctx context.Context, cm *flarefsv1.Commit) {
	listed := map[[32]byte]bool{}
	var uploading [][32]byte
	for _, h := range cm.GetUploading() {
		listed[[32]byte(h)] = true
		uploading = append(uploading, [32]byte(h))
	}
	s.mu.Lock()
	s.awaits = append(s.awaits, cm.GetAwaitChunks())
	s.uploading = append(s.uploading, uploading)
	s.deltas = append(s.deltas, cm.GetDelta())
	given := givenBy(cm)
	if len(s.awaits) == 1 {
		close(s.commitArrived)
	}
	hold := cmp.Or(s.holdFor, 5*time.Second)
	unlisted := len(listed) > 0 && slices.ContainsFunc(given, func(e *flarefsv1.Extent) bool {
		_, ok := s.chunks[[32]byte(e.GetSha256())]
		return !ok && !listed[[32]byte(e.GetSha256())]
	})
	s.mu.Unlock()
	if !cm.GetAwaitChunks() || unlisted {
		return
	}
	deadline := time.After(hold)
	for {
		s.mu.Lock()
		missing := slices.ContainsFunc(given, func(e *flarefsv1.Extent) bool {
			_, ok := s.chunks[[32]byte(e.GetSha256())]
			return !ok
		})
		stored := s.stored
		s.mu.Unlock()
		if !missing {
			return
		}
		select {
		case <-stored:
		case <-deadline:
			return
		case <-ctx.Done():
			return
		}
	}
}

// givenBy returns the extents cm carries, whole or in a delta.
func givenBy(cm *flarefsv1.Commit) []*flarefsv1.Extent {
	given := slices.Clone(cm.GetExtents())
	for _, sp := range cm.GetDelta().GetSplices() {
		given = append(given, sp.GetInsert()...)
	}
	return given
}

// applyDelta returns base with d's splices made, or false if the server
// would refuse them.
func applyDelta(base []*flarefsv1.Extent, d *flarefsv1.Delta) ([]*flarefsv1.Extent, bool) {
	var out []*flarefsv1.Extent
	pos := 0
	for _, sp := range d.GetSplices() {
		at, end := int(sp.GetAt()), int(sp.GetAt())+int(sp.GetRemove())
		if at < pos || end > len(base) || (sp.GetRemove() == 0 && len(sp.GetInsert()) == 0) {
			return nil, false
		}
		out = append(append(out, base[pos:at]...), sp.GetInsert()...)
		pos = end
	}
	out = append(out, base[pos:]...)
	return out, len(out) == int(d.GetExtents())
}

// commitDeltas returns each Commit's delta, nil for a whole list, in the
// order they arrived.
func (s *server) commitDeltas() []*flarefsv1.Delta {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.deltas)
}

// commitUploading returns the chunks each Commit listed as uploading
// alongside it, in the order they arrived.
func (s *server) commitUploading() [][][32]byte {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.uploading)
}

// commitAwaits returns each Commit's await_chunks, in the order they
// arrived.
func (s *server) commitAwaits() []bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.awaits)
}

// Send makes the call at once, as the server would once it's written, and
// gives its reply when wait is called, unless holdReplies holds it.
func (s *server) Send(ctx context.Context, m *flarefsv1.ClientMessage) (func(context.Context) (*flarefsv1.Reply, error), error) {
	s.mu.Lock()
	sendErr, hold, replyErr := s.sendErr, s.holdReplies, s.replyErr
	s.sends++
	s.mu.Unlock()
	if sendErr != nil {
		return nil, sendErr
	}
	r, err := s.call(session.WithRecord(ctx, nil), m)
	sent := ctx
	return func(ctx context.Context) (*flarefsv1.Reply, error) {
		s.holdRelease(ctx, m)
		if hold != nil {
			select {
			case <-hold:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		if replyErr != nil {
			return nil, replyErr
		}
		if err == nil {
			s.record(sent, r)
		}
		return r, err
	}, nil
}

// takesAttributes is what the server's Hello says of a Commit's attributes.
func (s *server) takesAttributes() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return !s.ignoreAttributes
}

// callKinds returns the kinds of the calls made, in order.
func (s *server) callKinds() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.kinds)
}

// missingAsks returns how many chunks each MissingChunks asked about, in
// order.
func (s *server) missingAsks() []int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.asked)
}

type sfile struct {
	parent  uint64
	name    string
	folder  bool
	gen     uint64
	content []byte
	extents []*flarefsv1.Extent
	// deletePending is set by SetDelete: the file goes when its last
	// Handle does.
	deletePending bool
	attributes    uint32
	// The times, in nanoseconds since the Unix epoch.
	created, written, changed int64
}

// serverNow is the time the server stamps on a Commit or a SetInfo that
// isn't given one, unlike the client's testTime.
var serverNow = time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC).UnixNano()

// timesOf returns the file's times.
func (s *server) timesOf(id uint64) (created, written, changed int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	f := s.files[id]
	return f.created, f.written, f.changed
}

func newServer() *server {
	s := &server{
		files:     map[uint64]*sfile{1: {folder: true}},
		chunks:    map[[32]byte][]byte{},
		fetchedBy: map[[32]byte]int{},
		handles:   map[uint64]uint64{},
		deleters:  map[uint64]bool{},
		nextID:    10,

		commitArrived: make(chan struct{}),
		stored:        make(chan struct{}),
	}
	s.files[2] = &sfile{parent: 1, name: "Docs", folder: true}
	s.files[3] = &sfile{parent: 2, name: "a.txt", gen: 1}
	s.put(3, []byte("original"))
	return s
}

// holdElsewhere has another Session hold a Handle on the file id.
func (s *server) holdElsewhere(id uint64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.heldElsewhere == nil {
		s.heldElsewhere = map[uint64]bool{}
	}
	s.heldElsewhere[id] = true
}

// put sets a file's content, as a Commit from elsewhere would, without
// changing its Generation.
func (s *server) put(id uint64, b []byte) {
	f := s.files[id]
	f.content = slices.Clone(b)
	f.extents = nil
	for c := range slices.Chunk(b, work.ChunkMax) {
		h := sha256.Sum256(c)
		s.chunks[h] = slices.Clone(c)
		f.extents = append(f.extents, &flarefsv1.Extent{Sha256: h[:], Length: uint32(len(c))})
	}
}

// commitElsewhere is another Session's Commit.
func (s *server) commitElsewhere(id uint64, b []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.put(id, b)
	s.files[id].gen++
}

func (s *server) entry(id uint64) *flarefsv1.Entry {
	f := s.files[id]
	kind := flarefsv1.Kind_KIND_FILE
	if f.folder {
		kind = flarefsv1.Kind_KIND_FOLDER
	}
	return &flarefsv1.Entry{
		Id: id, Parent: f.parent, Name: f.name, Kind: kind, Size: uint64(len(f.content)), Generation: f.gen,
		DeletePending: f.deletePending, Attributes: f.attributes,
		CreatedNs: f.created, WrittenNs: f.written, ChangedNs: f.changed,
	}
}

func (s *server) find(path []string) (uint64, bool) {
	cur := uint64(1)
	for _, name := range path {
		found := false
		for id, f := range s.files {
			if f.parent == cur && strings.EqualFold(f.name, name) {
				cur, found = id, true
				break
			}
		}
		if !found {
			return 0, false
		}
	}
	return cur, true
}

func refusal(c flarefsv1.Code) error { return &session.RefusalError{Code: c} }

func (s *server) Call(ctx context.Context, m *flarefsv1.ClientMessage) (*flarefsv1.Reply, error) {
	s.mu.Lock()
	releaseErr := s.releaseErr
	s.mu.Unlock()
	if releaseErr != nil && m.GetRelease() != nil {
		return nil, releaseErr
	}
	r, err := s.call(ctx, m)
	s.holdRelease(ctx, m)
	return r, err
}

// holdRelease waits, if m is a Release and holdReleases is set, until it's
// closed or ctx ends.
func (s *server) holdRelease(ctx context.Context, m *flarefsv1.ClientMessage) {
	s.mu.Lock()
	hold := s.holdReleases
	s.mu.Unlock()
	if hold == nil || m.GetRelease() == nil {
		return
	}
	select {
	case <-hold:
	case <-ctx.Done():
	}
}

func (s *server) call(ctx context.Context, m *flarefsv1.ClientMessage) (*flarefsv1.Reply, error) {
	if cm := m.GetCommit(); cm != nil {
		s.arrive(ctx, cm)
		s.mu.Lock()
		lose := s.loseHeld
		if cm.GetAwaitChunks() {
			s.loseHeld = keptReply
		} else {
			lose = keptReply
		}
		s.mu.Unlock()
		switch lose {
		case droppedHeld:
			return nil, session.ErrConnectionLost
		case landedThenLost:
			if _, err := s.answer(ctx, m); err != nil {
				return nil, err
			}
			return nil, session.ErrConnectionLost
		}
	}
	if m.GetRelease() != nil {
		s.mu.Lock()
		fail := s.releaseErrs > 0
		if fail {
			s.releaseErrs--
		}
		s.mu.Unlock()
		if fail {
			return nil, fmt.Errorf("the reconnect timeout has passed: %w", session.ErrDisconnected)
		}
	}
	r, err := s.answer(ctx, m)
	if err == nil {
		s.record(ctx, r)
	}
	if err == nil && r.GetOpen() != nil {
		s.mu.Lock()
		hook := s.afterOpen
		s.mu.Unlock()
		if hook != nil {
			hook(r.GetOpen())
		}
	}
	if err == nil && r.GetReadDir() != nil {
		s.mu.Lock()
		hook := s.afterReadDir
		s.mu.Unlock()
		if hook != nil {
			hook()
		}
	}
	return r, err
}

// record records the reply r to the call made with ctx, as a Session does.
func (s *server) record(ctx context.Context, r *flarefsv1.Reply) {
	s.reading.Lock()
	defer s.reading.Unlock()
	session.Record(ctx, r)
}

// applyPush applies a push of changes to v, as a Session does.
func (s *server) applyPush(v *Volume, changes ...*flarefsv1.Change) {
	s.reading.Lock()
	defer s.reading.Unlock()
	v.Apply(changes)
}

// answer makes the call m.
func (s *server) answer(ctx context.Context, m *flarefsv1.ClientMessage) (*flarefsv1.Reply, error) {
	if m.GetReadDir() != nil {
		s.mu.Lock()
		hook := s.onReadDir
		s.mu.Unlock()
		if hook != nil {
			hook()
		}
	}
	if o := m.GetOpen(); o != nil {
		s.mu.Lock()
		hook := s.onOpen
		s.mu.Unlock()
		if hook != nil {
			if err := hook(o); err != nil {
				return nil, err
			}
		}
	}
	if cf := m.GetCreateFile(); cf != nil {
		s.mu.Lock()
		hook := s.onCreate
		s.mu.Unlock()
		if hook != nil {
			if err := hook(cf); err != nil {
				return nil, err
			}
		}
	}
	if m.GetListHolders() != nil {
		s.mu.Lock()
		hook := s.onListHolders
		s.mu.Unlock()
		if hook != nil {
			if err := hook(ctx); err != nil {
				return nil, err
			}
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls++
	s.kinds = append(s.kinds, session.CallKind(m))
	switch c := m.GetCall().(type) {
	case *flarefsv1.ClientMessage_ReadDir:
		if s.readDirErr != nil {
			return nil, s.readDirErr
		}
		var entries []*flarefsv1.Entry
		for id, f := range s.files {
			if f.parent == c.ReadDir.GetFolder() && id != 1 {
				entries = append(entries, s.entry(id))
			}
		}
		slices.SortFunc(entries, func(a, b *flarefsv1.Entry) int { return int(a.GetId()) - int(b.GetId()) })
		return &flarefsv1.Reply{Result: &flarefsv1.Reply_ReadDir{ReadDir: &flarefsv1.ReadDirResult{Entries: entries}}}, nil
	case *flarefsv1.ClientMessage_Lookup:
		path := c.Lookup.GetPath()
		id, ok := s.find(path)
		if !ok {
			if _, ok := s.find(path[:len(path)-1]); !ok {
				return nil, refusal(flarefsv1.Code_CODE_PATH_NOT_FOUND)
			}
			return nil, refusal(flarefsv1.Code_CODE_NOT_FOUND)
		}
		return &flarefsv1.Reply{Result: &flarefsv1.Reply_Lookup{Lookup: &flarefsv1.LookupResult{Entry: s.entry(id)}}}, nil
	case *flarefsv1.ClientMessage_CreateFile:
		return s.createFile(c.CreateFile)
	case *flarefsv1.ClientMessage_Open:
		o := c.Open
		s.opens = append(s.opens, proto.CloneOf(o))
		path := o.GetPath()
		id, exists := s.find(path)
		created := false
		d := o.GetDisposition()
		if exists {
			f := s.files[id]
			switch {
			case f.deletePending:
				return nil, refusal(flarefsv1.Code_CODE_DELETE_PENDING)
			case f.folder && o.GetWant() == flarefsv1.Want_WANT_FILE:
				return nil, refusal(flarefsv1.Code_CODE_IS_A_FOLDER)
			case !f.folder && o.GetWant() == flarefsv1.Want_WANT_FOLDER:
				return nil, refusal(flarefsv1.Code_CODE_NOT_A_FOLDER)
			}
		}
		switch {
		case exists && d == flarefsv1.Disposition_DISPOSITION_CREATE:
			return nil, refusal(flarefsv1.Code_CODE_EXISTS)
		case !exists && (d == flarefsv1.Disposition_DISPOSITION_OPEN || d == flarefsv1.Disposition_DISPOSITION_OVERWRITE):
			return nil, refusal(flarefsv1.Code_CODE_NOT_FOUND)
		case exists && (d == flarefsv1.Disposition_DISPOSITION_OVERWRITE || d == flarefsv1.Disposition_DISPOSITION_OVERWRITE_IF ||
			d == flarefsv1.Disposition_DISPOSITION_SUPERSEDE):
			s.put(id, nil)
			s.files[id].gen++
			s.files[id].attributes = o.GetAttributes()
		case !exists:
			parent, ok := s.find(path[:len(path)-1])
			if !ok {
				return nil, refusal(flarefsv1.Code_CODE_PATH_NOT_FOUND)
			}
			s.nextID++
			id, created = s.nextID, true
			s.files[id] = &sfile{parent: parent, name: path[len(path)-1], folder: o.GetWant() == flarefsv1.Want_WANT_FOLDER}
		}
		var h uint64
		if registers(o) {
			s.nextH++
			h = s.nextH
			s.handles[h] = id
			s.deleters[h] = o.GetAccess().GetDelete() || d == flarefsv1.Disposition_DISPOSITION_SUPERSEDE
		}
		r := &flarefsv1.OpenResult{Entry: s.entry(id), Created: created, Handle: h}
		if f := s.files[id]; o.ExtentsSince != nil && !s.noOpenExtents && !created && !f.folder {
			r.Extents = &flarefsv1.GetExtentsResult{Generation: f.gen, Size: uint64(len(f.content)), Extents: f.extents}
			// All but what's changed since is a delta's to leave out: here,
			// only for a client that holds the current Generation.
			if o.GetExtentsSince() == f.gen && len(f.extents) > 0 {
				r.Extents.Extents, r.Extents.Delta = nil, &flarefsv1.Delta{Extents: uint32(len(f.extents))}
			}
		}
		return &flarefsv1.Reply{Result: &flarefsv1.Reply_Open{Open: r}}, nil
	case *flarefsv1.ClientMessage_Release:
		id, held := s.handles[c.Release.GetHandle()]
		delete(s.handles, c.Release.GetHandle())
		delete(s.deleters, c.Release.GetHandle())
		s.releases++
		if f := s.files[id]; held && f != nil && (f.deletePending || f.parent == 0 && id != 1) && !slices.Contains(slices.Collect(maps.Values(s.handles)), id) && !s.heldElsewhere[id] {
			delete(s.files, id)
		}
		return &flarefsv1.Reply{Result: &flarefsv1.Reply_Release{Release: &flarefsv1.ReleaseResult{}}}, nil
	case *flarefsv1.ClientMessage_Unlink:
		for id, f := range s.files {
			if f.parent == c.Unlink.GetFolder() && f.name == c.Unlink.GetName() && id != 1 {
				s.loseName(id)
				return &flarefsv1.Reply{Removed: s.told(id), Result: &flarefsv1.Reply_Unlink{Unlink: &flarefsv1.UnlinkResult{}}}, nil
			}
		}
		return nil, refusal(flarefsv1.Code_CODE_NOT_FOUND)
	case *flarefsv1.ClientMessage_PosixRename:
		r := c.PosixRename
		from, to := uint64(0), uint64(0)
		for id, f := range s.files {
			switch {
			case id == 1:
			case f.parent == r.GetFolder() && f.name == r.GetName():
				from = id
			case f.parent == r.GetToFolder() && f.name == r.GetToName():
				to = id
			}
		}
		if from == 0 {
			return nil, refusal(flarefsv1.Code_CODE_NOT_FOUND)
		}
		if to != 0 {
			s.loseName(to)
		}
		s.files[from].parent, s.files[from].name = r.GetToFolder(), r.GetToName()
		return &flarefsv1.Reply{Removed: s.told(to), Result: &flarefsv1.Reply_PosixRename{PosixRename: s.entry(from)}}, nil
	case *flarefsv1.ClientMessage_SetInfo:
		si := c.SetInfo
		f := s.files[si.GetId()]
		if f == nil {
			return nil, refusal(flarefsv1.Code_CODE_NOT_FOUND)
		}
		if si.Attributes != nil {
			f.attributes = si.GetAttributes()
		}
		f.created = cmp.Or(si.GetCreatedNs(), f.created)
		f.written = cmp.Or(si.GetWrittenNs(), f.written)
		f.changed = cmp.Or(si.GetChangedNs(), serverNow)
		return &flarefsv1.Reply{Result: &flarefsv1.Reply_SetInfo{SetInfo: s.entry(si.GetId())}}, nil
	case *flarefsv1.ClientMessage_SetDelete:
		sd := c.SetDelete
		if err := s.requireDelete(sd.GetHandle(), sd.GetId()); err != nil {
			return nil, err
		}
		f := s.files[sd.GetId()]
		f.deletePending = sd.GetDeletePending()
		return &flarefsv1.Reply{
			Result:     &flarefsv1.Reply_SetDelete{SetDelete: s.entry(sd.GetId())},
			SoleHolder: f.deletePending && !s.heldElsewhere[sd.GetId()],
		}, nil
	case *flarefsv1.ClientMessage_Rename:
		r := c.Rename
		if err := s.requireDelete(r.GetHandle(), r.GetId()); err != nil {
			return nil, err
		}
		to := r.GetTo()
		folder, ok := s.find(to[:len(to)-1])
		if !ok {
			return nil, refusal(flarefsv1.Code_CODE_PATH_NOT_FOUND)
		}
		var replaced uint64
		if target, exists := s.find(to); exists && target != r.GetId() {
			if !r.GetReplace() {
				return nil, refusal(flarefsv1.Code_CODE_EXISTS)
			}
			s.loseName(target)
			replaced = target
		}
		f := s.files[r.GetId()]
		f.parent, f.name = folder, to[len(to)-1]
		return &flarefsv1.Reply{Removed: s.told(replaced), Result: &flarefsv1.Reply_Rename{Rename: s.entry(r.GetId())}}, nil
	case *flarefsv1.ClientMessage_ListHolders:
		return &flarefsv1.Reply{Result: &flarefsv1.Reply_ListHolders{ListHolders: &flarefsv1.ListHoldersResult{
			Holders: s.holders[c.ListHolders.GetId()],
		}}}, nil
	case *flarefsv1.ClientMessage_GetExtents:
		f := s.files[c.GetExtents.GetId()]
		if f == nil {
			return nil, refusal(flarefsv1.Code_CODE_NOT_FOUND)
		}
		return &flarefsv1.Reply{Result: &flarefsv1.Reply_GetExtents{GetExtents: &flarefsv1.GetExtentsResult{
			Generation: f.gen, Size: uint64(len(f.content)), Extents: f.extents,
		}}}, nil
	case *flarefsv1.ClientMessage_MissingChunks:
		s.asked = append(s.asked, len(c.MissingChunks.GetHashes()))
		var missing [][]byte
		for _, h := range c.MissingChunks.GetHashes() {
			if _, ok := s.chunks[[32]byte(h)]; !ok && !s.hideMissing {
				missing = append(missing, h)
			}
		}
		s.hideMissing = false
		if s.alsoMissing != nil {
			missing = append(missing, s.alsoMissing)
		}
		return &flarefsv1.Reply{Result: &flarefsv1.Reply_MissingChunks{MissingChunks: &flarefsv1.MissingChunksResult{Missing: missing}}}, nil
	case *flarefsv1.ClientMessage_Commit:
		cm := c.Commit
		if s.refuseCommits != flarefsv1.Code_CODE_UNSPECIFIED {
			return nil, refusal(s.refuseCommits)
		}
		if s.handles[cm.GetHandle()] != cm.GetId() {
			return nil, refusal(flarefsv1.Code_CODE_NO_HANDLE)
		}
		f := s.files[cm.GetId()]
		if cm.GetBaseGeneration() != f.gen {
			return nil, refusal(flarefsv1.Code_CODE_STALE_GENERATION)
		}
		extents := cm.GetExtents()
		if d := cm.GetDelta(); d != nil && !s.ignoreDeltas {
			var ok bool
			if extents, ok = applyDelta(f.extents, d); !ok {
				return nil, refusal(flarefsv1.Code_CODE_INVALID_ARGUMENT)
			}
		}
		var sum uint64
		for _, e := range extents {
			sum += uint64(e.GetLength())
		}
		if sum != cm.GetSize() {
			return nil, refusal(flarefsv1.Code_CODE_INVALID_ARGUMENT)
		}
		var content []byte
		for _, e := range extents {
			b, ok := s.chunks[[32]byte(e.GetSha256())]
			if !ok {
				return nil, refusal(flarefsv1.Code_CODE_MISSING_CHUNK)
			}
			content = append(content, b...)
		}
		f.content, f.extents = content, extents
		f.gen++
		f.written, f.changed = cmp.Or(cm.GetWrittenNs(), serverNow), cmp.Or(cm.GetChangedNs(), serverNow)
		f.created = cmp.Or(cm.GetCreatedNs(), f.created)
		if cm.Attributes != nil && !s.ignoreAttributes {
			f.attributes = f.attributes&^settableAttributes | cm.GetAttributes()&settableAttributes
		}
		f.attributes |= archive // as the server sets with every Commit
		s.commits++
		return &flarefsv1.Reply{Result: &flarefsv1.Reply_Commit{Commit: s.entry(cm.GetId())}}, nil
	}
	return nil, errors.New("unexpected call")
}

// createFile makes a CreateFile, checked as the real server checks it
// (ADR 0050): refused, leaving nothing, if the name is taken, the folder
// has gone, a chunk is missing or refuseCreates says so. s.mu is held.
func (s *server) createFile(cf *flarefsv1.CreateFile) (*flarefsv1.Reply, error) {
	if s.noCreateFile {
		return nil, refusal(flarefsv1.Code_CODE_INVALID_ARGUMENT)
	}
	path := cf.GetPath()
	if _, exists := s.find(path); exists {
		return nil, refusal(flarefsv1.Code_CODE_EXISTS)
	}
	parent, ok := s.find(path[:len(path)-1])
	if !ok {
		return nil, refusal(flarefsv1.Code_CODE_PATH_NOT_FOUND)
	}
	if s.refuseCreates != flarefsv1.Code_CODE_UNSPECIFIED {
		return nil, refusal(s.refuseCreates)
	}
	var content []byte
	var sum uint64
	for _, e := range cf.GetExtents() {
		b, ok := s.chunks[[32]byte(e.GetSha256())]
		if !ok {
			return nil, refusal(flarefsv1.Code_CODE_MISSING_CHUNK)
		}
		content = append(content, b...)
		sum += uint64(e.GetLength())
	}
	if sum != cf.GetSize() {
		return nil, refusal(flarefsv1.Code_CODE_INVALID_ARGUMENT)
	}
	s.nextID++
	id := s.nextID
	s.files[id] = &sfile{parent: parent, name: path[len(path)-1], gen: 1, content: content, extents: cf.GetExtents(),
		written: cmp.Or(cf.GetWrittenNs(), serverNow), changed: cmp.Or(cf.GetChangedNs(), serverNow), created: cmp.Or(cf.GetCreatedNs(), serverNow)}
	s.creates++
	return &flarefsv1.Reply{Result: &flarefsv1.Reply_CreateFile{CreateFile: s.entry(id)}}, nil
}

// told is the ID a reply gives of the file a call removed: none from a server
// older than that field. s.mu is held.
func (s *server) told(id uint64) uint64 {
	if s.hideRemoved {
		return 0
	}
	return id
}

// loseName takes a file's name, as a POSIX delete does: it stays, by its ID,
// while a Handle refers to it. s.mu is held.
func (s *server) loseName(id uint64) {
	s.files[id].parent, s.files[id].name = 0, ""
	if !slices.Contains(slices.Collect(maps.Values(s.handles)), id) && !s.heldElsewhere[id] {
		delete(s.files, id)
	}
}

// registers is the server's rule for whether an open registers a Handle
// (ADR 0006), with overwrite asking for write and supersede for delete.
func registers(o *flarefsv1.Open) bool {
	a := o.GetAccess()
	read, write, del := a.GetRead(), a.GetWrite(), a.GetDelete()
	switch o.GetDisposition() {
	case flarefsv1.Disposition_DISPOSITION_OVERWRITE, flarefsv1.Disposition_DISPOSITION_OVERWRITE_IF:
		write = true
	case flarefsv1.Disposition_DISPOSITION_SUPERSEDE:
		del = true
	}
	sh := o.GetShare()
	shareAll := o.GetPosix() || (sh.GetRead() && sh.GetWrite() && sh.GetDelete())
	readsOnly := read && !write && !del
	return (read || write || del) && (!readsOnly || !shareAll)
}

// requireDelete checks that the Handle is on the file, with delete
// access. s.mu is held.
func (s *server) requireDelete(handle, id uint64) error {
	if s.handles[handle] != id {
		return refusal(flarefsv1.Code_CODE_NO_HANDLE)
	}
	if !s.deleters[handle] {
		return refusal(flarefsv1.Code_CODE_ACCESS_DENIED)
	}
	return nil
}

// stats are the server's counts of calls and Opens.
func (s *server) stats() (calls int, opens []*flarefsv1.Open) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.calls, slices.Clone(s.opens)
}

func (s *server) Fetch(_ context.Context, hash [32]byte) ([]byte, error) {
	s.mu.Lock()
	hook := s.onFetch
	s.mu.Unlock()
	if hook != nil {
		hook()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.fetches++
	s.fetchedBy[hash]++
	if s.fetchErr != nil {
		return nil, s.fetchErr
	}
	b, ok := s.chunks[hash]
	if !ok {
		return nil, data.ErrNoChunk
	}
	return slices.Clone(b), nil
}

func (s *server) Upload(ctx context.Context, hash [32]byte, b []byte) error {
	n := s.inUpload.Add(1)
	defer s.inUpload.Add(-1)
	for {
		most := s.mostInUpload.Load()
		if n <= most || s.mostInUpload.CompareAndSwap(most, n) {
			break
		}
	}
	if s.uploadGate != nil {
		select {
		case <-s.uploadGate:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	s.mu.Lock()
	hook := s.onUpload
	s.onUpload = nil
	s.mu.Unlock()
	if hook != nil {
		hook()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.uploadErr != nil {
		return s.uploadErr
	}
	if sha256.Sum256(b) != hash {
		return errors.New("hash mismatch")
	}
	s.chunks[hash] = slices.Clone(b)
	s.uploads++
	close(s.stored)
	s.stored = make(chan struct{})
	return s.storeThenFail
}

func (s *server) content(id uint64) (string, uint64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	f := s.files[id]
	return string(f.content), f.gen
}

func (s *server) counts() (commits, uploads, handles int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.commits, s.uploads, len(s.handles)
}

// named returns the file named name in parent.
func (s *server) named(parent uint64, name string) (string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, f := range s.files {
		if f.parent == parent && f.name == name {
			return string(f.content), true
		}
	}
	return "", false
}

// copies returns the names of the files whose names have what in them,
// sorted.
func (s *server) copies(what string) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var names []string
	for _, f := range s.files {
		if strings.Contains(f.name, what) {
			names = append(names, f.name)
		}
	}
	slices.Sort(names)
	return names
}

var testTime = time.Date(2026, 12, 3, 9, 5, 7, 0, time.Local)

func newWriteFS(t *testing.T, s *server, workRoot string, opts ...func(*Options)) *FS {
	t.Helper()
	store, err := data.OpenStore(t.Context(), t.TempDir(), 64<<20, s, nil)
	if err != nil {
		t.Fatal(err)
	}
	// Close stops the prefetches a push starts, before the folder goes.
	t.Cleanup(store.Close)
	if err := store.SetKey(make([]byte, data.KeyLength)); err != nil {
		t.Fatal(err)
	}
	wd, err := work.OpenDir(workRoot)
	if err != nil {
		t.Fatal(err)
	}
	if err := wd.SetKey(make([]byte, work.KeyLength)); err != nil {
		t.Fatal(err)
	}
	// Windows can't remove the folder while a dirty Working copy is open.
	t.Cleanup(wd.Close)
	o := Options{Chunks: store, Uploader: s, Work: wd, Machine: "test-host", Now: func() time.Time { return testTime },
		AcceptsCommitAttributes: s.takesAttributes}
	for _, opt := range opts {
		opt(&o)
	}
	fsys := New(s, o)
	if _, err := fsys.Lookup(t.Context(), 1, "Docs"); err != nil {
		t.Fatal(err)
	}
	if _, err := fsys.Lookup(t.Context(), 2, "a.txt"); err != nil {
		t.Fatal(err)
	}
	return fsys
}

// serviceToken is a data.TokenSource with one token.
type serviceToken string

func (s serviceToken) Token(context.Context) (string, error)           { return string(s), nil }
func (s serviceToken) Refresh(context.Context, string) (string, error) { return string(s), nil }

// TestCommitRefusedWhileItsUploadIsStalled checks that a save returns once
// the server has refused its Commit for a chunk whose upload is never
// answered, rather than waiting for the upload forever (#589).
func TestCommitRefusedWhileItsUploadIsStalled(t *testing.T) {
	var puts atomic.Int32
	release := make(chan struct{})
	chunks := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		puts.Add(1)
		_, _ = io.Copy(io.Discard, r.Body)
		<-release
	}))
	t.Cleanup(chunks.Close)
	t.Cleanup(func() { close(release) })
	u, err := url.Parse(chunks.URL)
	if err != nil {
		t.Fatal(err)
	}
	s := newServer()
	s.holdFor = 50 * time.Millisecond
	fsys := newWriteFS(t, s, t.TempDir(), func(o *Options) {
		holding(o)
		o.Uploader = data.HTTPFetcher{
			Server: u, Volume: "vol", Tokens: serviceToken("secret"),
			RetryFor: 200 * time.Millisecond, StallAfter: 200 * time.Millisecond,
		}
	})
	f, err := fsys.OpenWrite(t.Context(), 3, true)
	if err != nil {
		t.Fatal(err)
	}
	mustWrite(t, f, "new", 0)
	flushed := make(chan error, 1)
	go func() { flushed <- f.Flush(t.Context()) }()
	select {
	case err := <-flushed:
		if !errors.Is(err, data.ErrTransferFailed) {
			t.Errorf("Flush = %v, want ErrTransferFailed", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the save is still waiting for its upload")
	}
	if n := puts.Load(); n != 2 {
		t.Errorf("%d uploads, want the first and its retry", n)
	}
	if got := readAll(t, f); got != "newginal" {
		t.Errorf("the Working copy holds %q, want the change kept", got)
	}
	if got, _ := s.content(3); got != "original" {
		t.Errorf("the Volume holds %q", got)
	}
}

func readAll(t *testing.T, f vfs.File) string {
	t.Helper()
	var out []byte
	p := make([]byte, 1<<20)
	for off := int64(0); ; {
		n, err := f.ReadAt(t.Context(), p, off)
		out = append(out, p[:n]...)
		off += int64(n)
		if errors.Is(err, io.EOF) || n == 0 {
			return string(out)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
}

func mustWrite(t *testing.T, f vfs.File, s string, off int64) {
	t.Helper()
	if _, err := f.WriteAt(t.Context(), []byte(s), off); err != nil {
		t.Fatal(err)
	}
}

func TestTwoHandlesShareOneWorkingCopy(t *testing.T) {
	s := newServer()
	fsys := newWriteFS(t, s, t.TempDir())
	ctx := t.Context()
	a, err := fsys.OpenWrite(ctx, 3, true)
	if err != nil {
		t.Fatal(err)
	}
	b, err := fsys.OpenWrite(ctx, 3, true)
	if err != nil {
		t.Fatal(err)
	}
	mustWrite(t, a, "O", 0)
	mustWrite(t, b, "!", 8)
	if got := readAll(t, a); got != "Original!" {
		t.Errorf("a reads %q: want both Handles' writes", got)
	}
	if e, err := fsys.GetInfo(ctx, 3); err != nil || e.Size != 9 {
		t.Errorf("GetInfo = %v, %v: want the Working copy's size", e, err)
	}
	r, err := fsys.OpenRead(ctx, 3)
	if err != nil {
		t.Fatal(err)
	}
	if got := readAll(t, r); got != "Original!" {
		t.Errorf("a reader on this machine reads %q", got)
	}
	_ = r.Close()

	// Flushing either commits the shared copy once; the other is then clean.
	if err := b.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	if err := a.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	if got, gen := s.content(3); got != "Original!" || gen != 2 {
		t.Errorf("server has %q at generation %d", got, gen)
	}
	if commits, _, _ := s.counts(); commits != 1 {
		t.Errorf("%d Commits, want 1", commits)
	}
	// After the Commit, a second write and close commits on the new
	// Generation.
	mustWrite(t, a, "?", 8)
	if err := a.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	if got, gen := s.content(3); got != "Original?" || gen != 3 {
		t.Errorf("server has %q at generation %d", got, gen)
	}
	_ = a.Close()
	_ = b.Close()
	if _, _, handles := s.counts(); handles != 0 {
		t.Errorf("%d Handles still held", handles)
	}
}

func TestCleanCloseCommitsNothing(t *testing.T) {
	s := newServer()
	fsys := newWriteFS(t, s, t.TempDir())
	h, err := fsys.OpenWrite(t.Context(), 3, true)
	if err != nil {
		t.Fatal(err)
	}
	if got := readAll(t, h); got != "original" {
		t.Errorf("read %q", got)
	}
	if err := h.Flush(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := h.Close(); err != nil {
		t.Fatal(err)
	}
	if commits, uploads, _ := s.counts(); commits != 0 || uploads != 0 {
		t.Errorf("%d Commits and %d uploads, want none", commits, uploads)
	}
}

func TestStaleGenerationMakesAConflictedCopyAndFails(t *testing.T) {
	s := newServer()
	fsys := newWriteFS(t, s, t.TempDir())
	ctx := t.Context()
	h, err := fsys.OpenWrite(ctx, 3, true)
	if err != nil {
		t.Fatal(err)
	}
	mustWrite(t, h, "mine", 0)
	s.commitElsewhere(3, []byte("theirs"))

	// The changes are saved beside the file, but the application is told
	// the save failed, rather than believe its data is in the file (#434).
	if err := h.Flush(ctx); !errors.Is(err, vfs.ErrChangedElsewhere) {
		t.Fatalf("Flush = %v, want vfs.ErrChangedElsewhere", err)
	}
	if got, _ := s.content(3); got != "theirs" {
		t.Errorf("the original now has %q: it should keep the other version", got)
	}
	const name = "a (test-host's conflicted copy 2026-12-03 090507).txt"
	if got, ok := s.named(2, name); !ok || got != "mineinal" {
		t.Errorf("Conflicted copy %q has %q, %v", name, got, ok)
	}
	if e, err := fsys.Lookup(ctx, 2, name); err != nil || e.Size != 8 {
		t.Errorf("the cache has the Conflicted copy as %v, %v", e, err)
	}
	// From then on the open file fails, rather than show the application
	// the other version under its feet, or build its writes on it.
	expectChangedElsewhere(t, h)
	if err := h.Flush(ctx); err != nil {
		t.Errorf("a second Flush, with nothing to save, = %v", err)
	}
	_ = h.Close()
	if got, gen := s.content(3); got != "theirs" || gen != 2 {
		t.Errorf("server has %q at generation %d, want the other Session's", got, gen)
	}

	// Opened again, it reads the current Generation, and saves on it.
	again, err := fsys.OpenWrite(ctx, 3, true)
	if err != nil {
		t.Fatal(err)
	}
	if got := readAll(t, again); got != "theirs" {
		t.Errorf("opened again, the file reads %q", got)
	}
	mustWrite(t, again, "T", 0)
	if err := again.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	if got, gen := s.content(3); got != "Theirs" || gen != 3 {
		t.Errorf("server has %q at generation %d", got, gen)
	}
	_ = again.Close()
}

// expectChangedElsewhere checks that reading, writing and truncating
// through f fail with vfs.ErrChangedElsewhere.
func expectChangedElsewhere(t *testing.T, f vfs.File) {
	t.Helper()
	ctx := t.Context()
	if _, err := f.ReadAt(ctx, make([]byte, 8), 0); !errors.Is(err, vfs.ErrChangedElsewhere) {
		t.Errorf("ReadAt = %v, want vfs.ErrChangedElsewhere", err)
	}
	if _, err := f.WriteAt(ctx, []byte("x"), 0); !errors.Is(err, vfs.ErrChangedElsewhere) {
		t.Errorf("WriteAt = %v, want vfs.ErrChangedElsewhere", err)
	}
	if err := f.Truncate(ctx, 0); !errors.Is(err, vfs.ErrChangedElsewhere) {
		t.Errorf("Truncate = %v, want vfs.ErrChangedElsewhere", err)
	}
}

// pushContent hands fsys the push another Session's change to the content
// of the file id sends.
func pushContent(s *server, fsys *FS, id uint64) {
	s.mu.Lock()
	e := s.entry(id)
	s.mu.Unlock()
	fsys.Apply([]*flarefsv1.Change{{Id: id, Kind: flarefsv1.ChangeKind_CHANGE_KIND_CONTENT, Entry: e}})
}

// TestFirstWriteAfterAnotherSessionsCommit checks that a file open for
// writing, with nothing written yet, isn't written on another Session's
// Commit made since it was opened, whether this Session heard of the
// Commit or not (#434).
func TestFirstWriteAfterAnotherSessionsCommit(t *testing.T) {
	for _, tt := range []struct {
		name string
		// read reads the file before the other Commit, caching its extents.
		read, push bool
	}{
		{name: "pushed", push: true},
		{name: "pushed, after a read", read: true, push: true},
		{name: "not pushed"},
		{name: "not pushed, after a read", read: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s := newServer()
			fsys := newWriteFS(t, s, t.TempDir())
			ctx := t.Context()
			h, err := fsys.OpenWrite(ctx, 3, true)
			if err != nil {
				t.Fatal(err)
			}
			if tt.read {
				if got := readAll(t, h); got != "original" {
					t.Fatalf("reads %q", got)
				}
			}
			s.commitElsewhere(3, []byte("theirs"))
			if tt.push {
				pushContent(s, fsys, 3)
				expectChangedElsewhere(t, h)
			} else {
				// Not told yet, so at worst the write lands in the
				// Working copy, and the flush finds the Commit.
				if _, err := h.WriteAt(ctx, []byte("mine"), 0); err != nil && !errors.Is(err, vfs.ErrChangedElsewhere) {
					t.Fatalf("WriteAt = %v", err)
				}
				if err := h.Flush(ctx); err != nil && !errors.Is(err, vfs.ErrChangedElsewhere) {
					t.Fatalf("Flush = %v", err)
				}
				expectChangedElsewhere(t, h)
			}
			_ = h.Close()
			if got, gen := s.content(3); got != "theirs" || gen != 2 {
				t.Errorf("server has %q at generation %d, want the other Session's Commit", got, gen)
			}
		})
	}
}

// TestReadOnlyOpensCarryOn checks that another Session's change fails only
// opens for writing.
func TestReadOnlyOpensCarryOn(t *testing.T) {
	s := newServer()
	fsys := newWriteFS(t, s, t.TempDir())
	ctx := t.Context()
	r, err := fsys.OpenRead(ctx, 3)
	if err != nil {
		t.Fatal(err)
	}
	s.commitElsewhere(3, []byte("theirs"))
	pushContent(s, fsys, 3)
	if _, err := r.ReadAt(ctx, make([]byte, 8), 0); err != nil && !errors.Is(err, io.EOF) {
		t.Errorf("a read-only open fails: %v", err)
	}
	_ = r.Close()
}

// TestOwnSessionsChangesDontCount checks that a Commit through one of this
// Session's Handles doesn't fail its others on the file (#434).
func TestOwnSessionsChangesDontCount(t *testing.T) {
	s := newServer()
	fsys := newWriteFS(t, s, t.TempDir())
	ctx := t.Context()
	a, err := fsys.OpenWrite(ctx, 3, true)
	if err != nil {
		t.Fatal(err)
	}
	if got := readAll(t, a); got != "original" {
		t.Fatalf("a reads %q", got)
	}
	b, err := fsys.OpenWrite(ctx, 3, true)
	if err != nil {
		t.Fatal(err)
	}
	mustWrite(t, b, "B", 0)
	if err := b.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	_ = b.Close()
	// Truncating without a Handle of its own goes through a's.
	c, err := fsys.OpenWrite(ctx, 3, true)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Truncate(ctx, 4); err != nil {
		t.Fatal(err)
	}
	if err := c.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	_ = c.Close()
	mustWrite(t, a, "!", 4)
	if err := a.Flush(ctx); err != nil {
		t.Fatalf("a's Flush after this Session's own Commits = %v", err)
	}
	if got, gen := s.content(3); got != "Brig!" || gen != 4 {
		t.Errorf("server has %q at generation %d", got, gen)
	}
	_ = a.Close()
}

// TestOpenJoiningAStaleWorkingCopy checks that a file opened again while
// an earlier open holds unsaved changes on a Generation another Session has
// since replaced fails too, rather than read and build on those changes.
func TestOpenJoiningAStaleWorkingCopy(t *testing.T) {
	s := newServer()
	fsys := newWriteFS(t, s, t.TempDir())
	ctx := t.Context()
	a, err := fsys.OpenWrite(ctx, 3, true)
	if err != nil {
		t.Fatal(err)
	}
	mustWrite(t, a, "mine", 0)
	s.commitElsewhere(3, []byte("theirs"))
	b, err := fsys.OpenWrite(ctx, 3, true)
	if err != nil {
		t.Fatal(err)
	}
	expectChangedElsewhere(t, b)
	if err := a.Flush(ctx); !errors.Is(err, vfs.ErrChangedElsewhere) {
		t.Errorf("a's Flush = %v, want vfs.ErrChangedElsewhere", err)
	}
	_ = a.Close()
	_ = b.Close()
	if got, _ := s.content(3); got != "theirs" {
		t.Errorf("server has %q", got)
	}
}

// randomBytes returns n bytes that chunk into chunks of their own.
func randomBytes(seed uint64, n int) []byte {
	r := rand.New(rand.NewPCG(seed, seed))
	b := make([]byte, n)
	for i := range b {
		b[i] = byte(r.Uint32())
	}
	return b
}

// saveNew creates a file named name in Docs with content b, commits it and
// closes it, returning its ID.
func saveNew(t *testing.T, fsys *FS, name string, b []byte) uint64 {
	t.Helper()
	e, h, err := fsys.Create(t.Context(), 2, name, vfs.CreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	for off := 0; off < len(b); off += 128 << 10 {
		mustWrite(t, h, string(b[off:min(off+128<<10, len(b))]), int64(off))
	}
	if err := h.Flush(t.Context()); err != nil {
		t.Fatal(err)
	}
	_ = h.Close()
	return e.ID
}

// countOf returns how many of kinds are kind.
func countOf(kinds []string, kind string) int {
	n := 0
	for _, k := range kinds {
		if k == kind {
			n++
		}
	}
	return n
}

// TestChunkNotAskedAbout checks that a save fails if the server lists a
// missing chunk it wasn't asked about, without naming it: a chunk's hash
// would confirm a known file.
func TestChunkNotAskedAbout(t *testing.T) {
	s := newServer()
	hash := sha256.Sum256([]byte("another chunk"))
	s.alsoMissing = hash[:]
	_, h, err := newWriteFS(t, s, t.TempDir()).Create(t.Context(), 2, "new.bin", vfs.CreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	mustWrite(t, h, string(randomBytes(1, askAbove+1)), 0)
	err = h.Flush(t.Context())
	if err == nil || !strings.Contains(err.Error(), "wasn't asked about") {
		t.Fatalf("Flush = %v, want it to say the chunk wasn't asked about", err)
	}
	if strings.Contains(err.Error(), fmt.Sprintf("%x", hash)) {
		t.Errorf("the error names the chunk: %v", err)
	}
}

// TestUnseenChunksAreAskedAboutAboveALimit checks that a Commit uploads
// unseen chunks totalling up to askAbove without asking which the Volume
// lacks, and asks first above that.
func TestUnseenChunksAreAskedAboutAboveALimit(t *testing.T) {
	tests := []struct {
		name    string
		size    int
		wantAsk bool
	}{
		{"small", 100 << 10, false},
		{"at the limit", askAbove, false},
		{"large", 3 << 20, true},
	}
	for i, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := newServer()
			fsys := newWriteFS(t, s, t.TempDir())
			id := saveNew(t, fsys, "new.bin", randomBytes(uint64(i), tt.size))
			_, uploads, _ := s.counts()
			asks := s.missingAsks()
			if tt.wantAsk {
				if len(asks) != 1 || asks[0] != uploads {
					t.Errorf("MissingChunks asked about %v chunks, want one call asking about the %d uploaded", asks, uploads)
				}
			} else if len(asks) != 0 {
				t.Errorf("MissingChunks asked about %v chunks, want no call", asks)
			}
			if got, _ := s.content(id); len(got) != tt.size {
				t.Errorf("the server has %d bytes, want %d", len(got), tt.size)
			}
		})
	}
}

// TestSeenChunksAreSkipped checks that a Commit neither asks about nor
// uploads chunks seen in the Volume: in the chunk cache, or in the file's
// cached extents when the cache has dropped them.
func TestSeenChunksAreSkipped(t *testing.T) {
	tests := []struct {
		name  string
		cache int64
	}{
		{"in the chunk cache", 64 << 20},
		// The cache holds a few chunks of the 12 MiB file, so most are
		// known only from its extents.
		{"in the file's extents", 2 << 20},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := newServer()
			store, err := data.OpenStore(t.Context(), t.TempDir(), tt.cache, s, nil)
			if err != nil {
				t.Fatal(err)
			}
			// Close stops the prefetches a push starts, before the folder goes.
			t.Cleanup(store.Close)
			if err := store.SetKey(make([]byte, data.KeyLength)); err != nil {
				t.Fatal(err)
			}
			fsys := newWriteFS(t, s, t.TempDir(), func(o *Options) { o.Chunks = store })
			ctx := t.Context()
			big := randomBytes(1, 12<<20)
			id := saveNew(t, fsys, "big.bin", big)
			asked := len(s.missingAsks())
			_, uploaded, _ := s.counts()

			// An edit in the middle changes a chunk or two.
			h, err := fsys.OpenWrite(ctx, id, true)
			if err != nil {
				t.Fatal(err)
			}
			mustWrite(t, h, "an edit", 6<<20)
			if err := h.Flush(ctx); err != nil {
				t.Fatal(err)
			}
			_ = h.Close()
			for _, n := range s.missingAsks()[asked:] {
				if n > 2 {
					t.Errorf("MissingChunks asked about %d chunks after an edit, want at most 2", n)
				}
			}
			if _, uploads, _ := s.counts(); uploads-uploaded > 2 {
				t.Errorf("an edit uploaded %d chunks, want at most 2", uploads-uploaded)
			}

			// Saving the same content again asks about and uploads nothing.
			asked = len(s.missingAsks())
			_, uploaded, _ = s.counts()
			h, err = fsys.OpenWrite(ctx, id, true)
			if err != nil {
				t.Fatal(err)
			}
			mustWrite(t, h, "an edit", 6<<20)
			if err := h.Flush(ctx); err != nil {
				t.Fatal(err)
			}
			_ = h.Close()
			if got := s.missingAsks()[asked:]; len(got) != 0 {
				t.Errorf("MissingChunks asked about %v chunks after saving seen content, want no call", got)
			}
			if _, uploads, _ := s.counts(); uploads != uploaded {
				t.Errorf("saving seen content uploaded %d chunks, want none", uploads-uploaded)
			}
			copy(big[6<<20:], "an edit")
			if got, _ := s.content(id); got != string(big) {
				t.Error("the server's content differs")
			}
		})
	}
}

// TestSaveWithoutAChunkCache checks that a small change to a file saves when
// the chunks around it, which the save reads, can't be cached (#682), and
// that they're downloaded once each.
func TestSaveWithoutAChunkCache(t *testing.T) {
	s := newServer()
	want := randomBytes(1, 8<<20)
	id := saveNew(t, newWriteFS(t, s, t.TempDir()), "big.bin", want)

	dir := t.TempDir()
	store, err := data.OpenStore(t.Context(), dir, 64<<20, s, nil)
	if err != nil {
		t.Fatal(err)
	}
	// Close stops the prefetches a push starts, before the folder goes.
	t.Cleanup(store.Close)
	if err := store.SetKey(make([]byte, data.KeyLength)); err != nil {
		t.Fatal(err)
	}
	// A file where the cache's folder for temporary files goes.
	tmp := filepath.Join(dir, "sealed", "tmp")
	if err := os.Remove(tmp); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(tmp, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	fsys := newWriteFS(t, s, t.TempDir(), func(o *Options) { o.Chunks = store })
	h, err := fsys.OpenWrite(t.Context(), id, true)
	if err != nil {
		t.Fatal(err)
	}
	mustWrite(t, h, "an edit", 4<<20)
	if err := h.Flush(t.Context()); err != nil {
		t.Fatalf("saving = %v", err)
	}
	if err := h.Close(); err != nil {
		t.Errorf("closing = %v", err)
	}
	copy(want[4<<20:], "an edit")
	if got, _ := s.content(id); got != string(want) {
		t.Error("the server's content differs")
	}
	if used := store.Stats().Used; used != 0 {
		t.Errorf("%d bytes were cached, so the save didn't need the chunks from memory", used)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.fetches == 0 {
		t.Error("nothing was downloaded, want the chunks around the change")
	}
	for hash, n := range s.fetchedBy {
		if n != 1 {
			t.Errorf("chunk %x was downloaded %d times, want 1", hash[:4], n)
		}
	}
}

// TestMissingChunkIsUploadedAndRetried checks that a Commit refused for a
// missing chunk asks about every chunk, uploads what's missing and commits
// again: whether the chunk was seen in the Volume and has gone from it, or
// MissingChunks didn't list it.
func TestMissingChunkIsUploadedAndRetried(t *testing.T) {
	small := []byte("new content")
	large := randomBytes(1, 3<<20)
	tests := []struct {
		name    string
		content []byte
		// lose prepares the server to refuse the next Commit.
		lose func(s *server)
	}{
		{"a seen chunk gone from the Volume", small, func(s *server) {
			delete(s.chunks, sha256.Sum256(small))
		}},
		{"a chunk MissingChunks didn't list", large, func(s *server) {
			s.hideMissing = true
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := newServer()
			fsys := newWriteFS(t, s, t.TempDir())
			h, err := fsys.OpenWrite(t.Context(), 3, false)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = h.Close() }()
			save := func() {
				t.Helper()
				mustWrite(t, h, string(tt.content), 0)
				if err := h.Flush(t.Context()); err != nil {
					t.Fatal(err)
				}
			}
			if bytes.Equal(tt.content, small) {
				save() // now seen in the Volume
			}
			s.mu.Lock()
			tt.lose(s)
			s.mu.Unlock()
			before := len(s.callKinds())
			save()
			if got, _ := s.content(3); got != string(tt.content) {
				t.Errorf("the server has %d bytes, want %d", len(got), len(tt.content))
			}
			kinds := s.callKinds()[before:]
			if n := countOf(kinds, "commit"); n != 2 {
				t.Errorf("calls %v, want two Commits", kinds)
			}
			if !slices.Contains(kinds, "missing_chunks") {
				t.Errorf("calls %v, want a MissingChunks after the refusal", kinds)
			}
		})
	}
}

// holding has the file system send Commits alongside their uploads, as
// for a server that holds them (ADR 0021).
func holding(o *Options) { o.HoldsCommits = func() bool { return true } }

// TestCommitGoesAlongsideItsUploads checks that, when the server holds
// Commits, a Commit with chunks to upload is sent marked await_chunks
// before its uploads finish: straight away for a small save, and after
// MissingChunks for a large one.
func TestCommitGoesAlongsideItsUploads(t *testing.T) {
	tests := []struct {
		name    string
		size    int
		wantAsk bool
	}{
		{"small", 100 << 10, false},
		{"large", 3 << 20, true},
	}
	for i, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := newServer()
			waited := make(chan bool, 1)
			// The first upload waits for the Commit, which can only arrive
			// first if it was sent alongside.
			s.onUpload = func() {
				select {
				case <-s.commitArrived:
					waited <- true
				case <-time.After(5 * time.Second):
					waited <- false
				}
			}
			fsys := newWriteFS(t, s, t.TempDir(), holding)
			content := randomBytes(uint64(i), tt.size)
			id := saveNew(t, fsys, "new.bin", content)
			if !<-waited {
				t.Error("the Commit didn't arrive before the first upload finished")
			}
			if got := s.commitAwaits(); !slices.Equal(got, []bool{true}) {
				t.Errorf("Commits' await_chunks %v, want one marked", got)
			}
			if asked := len(s.missingAsks()) > 0; asked != tt.wantAsk {
				t.Errorf("asked MissingChunks %v, want %v", asked, tt.wantAsk)
			}
			if got, _ := s.content(id); got != string(content) {
				t.Errorf("the server has %d bytes, want %d", len(got), len(content))
			}
		})
	}
}

// TestCommitUploadsEightAtOnce checks that a Commit uploads up to 8
// chunks at once, and no more: a mount downloads more at once (#505), but
// more uploads haven't been measured, and could crowd out an office's
// uplink (#563). synctest.Wait returns once every upload that can start
// has, so the count is exact.
func TestCommitUploadsEightAtOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const want = 8
		s := newServer()
		s.uploadGate = make(chan struct{})
		fsys := newWriteFS(t, s, t.TempDir())
		content := randomBytes(9, 12<<20)
		e, h, err := fsys.Create(t.Context(), 2, "big.bin", vfs.CreateOptions{})
		if err != nil {
			t.Fatal(err)
		}
		for off := 0; off < len(content); off += 128 << 10 {
			mustWrite(t, h, string(content[off:off+128<<10]), int64(off))
		}
		flushed := make(chan error, 1)
		go func() { flushed <- h.Flush(t.Context()) }()
		synctest.Wait()
		if got := s.inUpload.Load(); got != want {
			t.Errorf("%d uploads at once, want %d", got, want)
		}
		close(s.uploadGate)
		if err := <-flushed; err != nil {
			t.Fatal(err)
		}
		_ = h.Close()
		if got := s.mostInUpload.Load(); got != want {
			t.Errorf("%d uploads at once, want %d", got, want)
		}
		if _, uploads, _ := s.counts(); uploads <= want {
			t.Errorf("%d chunks uploaded, want more than %d, so they had to wait", uploads, want)
		}
		if got, _ := s.content(e.ID); got != string(content) {
			t.Error("the server's content differs")
		}
	})
}

// TestCommitGoesAfterItsUploads checks that a Commit isn't marked
// await_chunks, and goes after its uploads, when the server doesn't hold
// Commits, or there's nothing to upload.
func TestCommitGoesAfterItsUploads(t *testing.T) {
	t.Run("the server doesn't hold Commits", func(t *testing.T) {
		s := newServer()
		fsys := newWriteFS(t, s, t.TempDir())
		id := saveNew(t, fsys, "new.bin", []byte("new content"))
		if got := s.commitAwaits(); !slices.Equal(got, []bool{false}) {
			t.Errorf("Commits' await_chunks %v, want one unmarked", got)
		}
		if got, _ := s.content(id); got != "new content" {
			t.Errorf("the server has %q", got)
		}
	})
	t.Run("nothing to upload", func(t *testing.T) {
		s := newServer()
		fsys := newWriteFS(t, s, t.TempDir(), holding)
		saveNew(t, fsys, "one.bin", []byte("same content"))
		saveNew(t, fsys, "two.bin", []byte("same content"))
		if got := s.commitAwaits(); !slices.Equal(got, []bool{true, false}) {
			t.Errorf("Commits' await_chunks %v, want the second unmarked, as its chunk was seen", got)
		}
	})
}

// TestCommitAlongsideListsItsUploads checks that a Commit sent alongside
// its uploads lists exactly the chunks it uploads (ADR 0022): every chunk
// of a new file, and only the new ones after an edit.
func TestCommitAlongsideListsItsUploads(t *testing.T) {
	s := newServer()
	fsys := newWriteFS(t, s, t.TempDir(), holding)
	big := randomBytes(7, 3<<20)
	id := saveNew(t, fsys, "big.bin", big)
	s.mu.Lock()
	first := map[[32]byte]bool{}
	for _, e := range s.files[id].extents {
		first[[32]byte(e.GetSha256())] = true
	}
	s.mu.Unlock()

	h, err := fsys.OpenWrite(t.Context(), id, true)
	if err != nil {
		t.Fatal(err)
	}
	mustWrite(t, h, "an edit", 2<<20)
	if err := h.Flush(t.Context()); err != nil {
		t.Fatal(err)
	}
	_ = h.Close()
	s.mu.Lock()
	edited := map[[32]byte]bool{}
	for _, e := range s.files[id].extents {
		if h := [32]byte(e.GetSha256()); !first[h] {
			edited[h] = true
		}
	}
	s.mu.Unlock()

	got := s.commitUploading()
	if len(got) != 2 {
		t.Fatalf("%d Commits, want 2", len(got))
	}
	for i, want := range []map[[32]byte]bool{first, edited} {
		listed := map[[32]byte]bool{}
		for _, h := range got[i] {
			listed[h] = true
		}
		if len(got[i]) != len(want) || !maps.Equal(listed, want) {
			t.Errorf("Commit %d listed %d chunks uploading, want the %d it uploaded", i+1, len(got[i]), len(want))
		}
	}
}

// TestSeenChunkGoneFromTheVolumeRecoversAtOnce checks that a save whose
// chunk the chunk cache says the Volume has, but which the Volume lacks,
// such as after garbage collection condemned it, is refused at once
// rather than held, and recovers by uploading it (ADR 0022).
func TestSeenChunkGoneFromTheVolumeRecoversAtOnce(t *testing.T) {
	s := newServer()
	// Long enough that a held Commit would fail the time check below.
	s.holdFor = 30 * time.Second
	fsys := newWriteFS(t, s, t.TempDir(), holding)
	big := randomBytes(8, 3<<20)
	id := saveNew(t, fsys, "big.bin", big)
	s.mu.Lock()
	gone := [32]byte(s.files[id].extents[0].GetSha256())
	delete(s.chunks, gone)
	s.mu.Unlock()
	before := len(s.callKinds())

	// An edit at the end makes a new chunk to upload alongside the Commit,
	// and leaves the first chunk, which the chunk cache has, as it was.
	start := time.Now()
	h, err := fsys.OpenWrite(t.Context(), id, true)
	if err != nil {
		t.Fatal(err)
	}
	mustWrite(t, h, "an edit", int64(len(big)))
	if err := h.Flush(t.Context()); err != nil {
		t.Fatal(err)
	}
	_ = h.Close()
	if took := time.Since(start); took > s.holdFor/2 {
		t.Errorf("the save took %v, as if the Commit were held for the chunk the Volume lacked", took)
	}
	if got, _ := s.content(id); got != string(big)+"an edit" {
		t.Errorf("the server has %d bytes, want %d", len(got), len(big)+len("an edit"))
	}
	kinds := s.callKinds()[before:]
	if n := countOf(kinds, "commit"); n != 2 {
		t.Errorf("calls %v, want two Commits", kinds)
	}
	uploading := s.commitUploading()
	if last := uploading[len(uploading)-1]; !slices.Contains(last, gone) {
		t.Errorf("the second Commit listed %d chunks uploading, without the one the Volume lacked", len(last))
	}

	// The chunk cache is right again: saving the same content asks about
	// and uploads nothing.
	asked := len(s.missingAsks())
	_, uploaded, _ := s.counts()
	h, err = fsys.OpenWrite(t.Context(), id, true)
	if err != nil {
		t.Fatal(err)
	}
	mustWrite(t, h, "an edit", int64(len(big)))
	if err := h.Flush(t.Context()); err != nil {
		t.Fatal(err)
	}
	_ = h.Close()
	if _, uploads, _ := s.counts(); len(s.missingAsks()) != asked || uploads != uploaded {
		t.Error("saving seen content again asked about or uploaded chunks")
	}
}

// TestCommitAlongsideBelievesItsReply checks that a Commit sent alongside
// its uploads stands on its own reply: it lands when an upload reports
// failure after storing its chunk, and the save fails with the upload's
// error when the chunk never arrives.
func TestCommitAlongsideBelievesItsReply(t *testing.T) {
	lost := errors.New("the upload's response was lost")
	failed := errors.New("the upload failed")
	tests := []struct {
		name string
		// fail sets how the uploads fail.
		fail    func(s *server)
		wantErr error
	}{
		{"an upload reports failure after storing its chunk", func(s *server) { s.storeThenFail = lost }, nil},
		{"an upload fails", func(s *server) { s.uploadErr = failed }, failed},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := newServer()
			s.holdFor = 50 * time.Millisecond
			tt.fail(s)
			fsys := newWriteFS(t, s, t.TempDir(), holding)
			e, h, err := fsys.Create(t.Context(), 2, "new.bin", vfs.CreateOptions{})
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = h.Close() }()
			mustWrite(t, h, "new content", 0)
			err = h.Flush(t.Context())
			if !errors.Is(err, tt.wantErr) {
				t.Errorf("Flush = %v, want %v", err, tt.wantErr)
			}
			if got := s.commitAwaits(); len(got) != 1 {
				t.Errorf("%d Commits, want one", len(got))
			}
			want := ""
			if tt.wantErr == nil {
				want = "new content"
			}
			if got, _ := s.content(e.ID); got != want {
				t.Errorf("the server has %q, want %q", got, want)
			}
		})
	}
}

// TestCommitAlongsideOutlivesALostReply checks that a save survives the
// connection dropping while the server holds its Commit: it commits again
// if the server dropped the Commit and the uploads finished, and doesn't
// if the Commit landed first, even when an upload reported failure, so
// neither makes a Conflicted copy. If the Commit didn't land and an
// upload failed, the save fails with the upload's error.
func TestCommitAlongsideOutlivesALostReply(t *testing.T) {
	lostUpload := errors.New("the upload's response was lost")
	failed := errors.New("the upload failed")
	tests := []struct {
		name string
		lose lostReply
		// fail, if set, sets how the uploads fail.
		fail        func(s *server)
		wantErr     error
		wantAwaits  []bool
		wantCommits int
	}{
		{"the server dropped the Commit", droppedHeld, nil, nil, []bool{true, false}, 1},
		{"the Commit landed before the drop", landedThenLost, nil, nil, []bool{true}, 1},
		{"the Commit landed, and an upload reported failure after storing its chunk", landedThenLost,
			func(s *server) { s.storeThenFail = lostUpload }, nil, []bool{true}, 1},
		{"the server dropped the Commit, and an upload failed", droppedHeld,
			func(s *server) { s.uploadErr = failed }, failed, []bool{true}, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := newServer()
			s.holdFor = 50 * time.Millisecond
			s.loseHeld = tt.lose
			if tt.fail != nil {
				tt.fail(s)
			}
			fsys := newWriteFS(t, s, t.TempDir(), holding)
			e, h, err := fsys.Create(t.Context(), 2, "new.bin", vfs.CreateOptions{})
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = h.Close() }()
			mustWrite(t, h, "new content", 0)
			if err := h.Flush(t.Context()); !errors.Is(err, tt.wantErr) {
				t.Fatalf("Flush = %v, want %v", err, tt.wantErr)
			}
			if got := s.commitAwaits(); !slices.Equal(got, tt.wantAwaits) {
				t.Errorf("Commits' await_chunks %v, want %v", got, tt.wantAwaits)
			}
			s.mu.Lock()
			commits := s.commits
			s.mu.Unlock()
			if commits != tt.wantCommits {
				t.Errorf("%d Commits landed, want %d and no Conflicted copy", commits, tt.wantCommits)
			}
			if tt.wantErr != nil {
				return
			}
			if got, _ := s.content(e.ID); got != "new content" {
				t.Errorf("the server has %q", got)
			}
			got, err := fsys.GetInfo(t.Context(), e.ID)
			if err != nil {
				t.Fatal(err)
			}
			if got.Size != uint64(len("new content")) {
				t.Errorf("the file's size is %d after the save, want %d", got.Size, len("new content"))
			}
		})
	}
}

func TestCommitIsTraced(t *testing.T) {
	var out bytes.Buffer
	shutdown, err := tracing.Setup(t.Context(), tracing.Options{File: "-", Stdout: &out})
	if err != nil {
		t.Fatal(err)
	}
	s := newServer()
	fsys := newWriteFS(t, s, t.TempDir())
	h, err := fsys.OpenWrite(t.Context(), 3, false)
	if err != nil {
		t.Fatal(err)
	}
	wctx, write := tracing.Start(t.Context(), "Write")
	_, err = h.WriteAt(wctx, []byte("new content"), 0)
	write.End()
	if err != nil {
		t.Fatal(err)
	}
	ctx, root := tracing.Start(t.Context(), "Flush")
	err = h.Flush(ctx)
	root.End()
	if err != nil {
		t.Fatal(err)
	}
	_ = h.Close()
	if err := shutdown(t.Context()); err != nil {
		t.Fatal(err)
	}

	// span is the part of the exporter's JSON this test reads.
	type span struct {
		Name                string
		SpanContext, Parent struct{ SpanID string }
	}
	parents := map[string]string{} // span name to its parent's name
	byID := map[string]string{}
	var spans []span
	for line := range strings.Lines(out.String()) {
		var sp span
		if err := json.Unmarshal([]byte(line), &sp); err != nil {
			t.Fatalf("decoding %q: %v", line, err)
		}
		spans = append(spans, sp)
		byID[sp.SpanContext.SpanID] = sp.Name
	}
	for _, sp := range spans {
		parents[sp.Name] = byID[sp.Parent.SpanID]
	}
	for name, parent := range map[string]string{
		"fill":                  "Write",
		"commit":                "Flush",
		"snapshot":              "commit",
		"chunking":              "commit",
		"upload missing chunks": "commit",
	} {
		if got, ok := parents[name]; !ok || got != parent {
			t.Errorf("span %q has parent %q (present %v), want %q; spans: %v", name, got, ok, parent, parents)
		}
	}
}

// TestFirstCommitAfterAFill checks a Working copy filled from the server
// takes the file's extents as its base, so its first Commit cuts only
// what changed (#370).
func TestFirstCommitAfterAFill(t *testing.T) {
	const size = 8 << 20
	s := newServer()
	fsys := newWriteFS(t, s, t.TempDir())
	id := saveNew(t, fsys, "large.pst", randomBytes(1, size))

	var out bytes.Buffer
	shutdown, err := tracing.Setup(t.Context(), tracing.Options{File: "-", Stdout: &out})
	if err != nil {
		t.Fatal(err)
	}
	h, err := fsys.OpenWrite(t.Context(), id, true)
	if err != nil {
		t.Fatal(err)
	}
	mustWrite(t, h, "a small change", size/2)
	if err := h.Flush(t.Context()); err != nil {
		t.Fatal(err)
	}
	_ = h.Close()
	if err := shutdown(t.Context()); err != nil {
		t.Fatal(err)
	}

	// span is the part of the exporter's JSON this test reads.
	type span struct {
		Name       string
		Attributes []map[string]any
	}
	var cuts []map[string]any
	for line := range strings.Lines(out.String()) {
		var sp span
		if err := json.Unmarshal([]byte(line), &sp); err != nil {
			t.Fatalf("decoding %q: %v", line, err)
		}
		if sp.Name == "chunking" {
			cut := map[string]any{}
			for _, a := range sp.Attributes {
				maps.Copy(cut, a)
			}
			cuts = append(cuts, cut)
		}
	}
	if len(cuts) != 1 {
		t.Fatalf("%d chunking spans, want 1", len(cuts))
	}
	// JSON numbers decode as float64.
	if cut := cuts[0]; cut["flarefs.partial"] != true || cut["flarefs.bytes"].(float64) >= size/2 {
		t.Errorf("the first Commit after the fill cut %v", cut)
	}
	if got := s.files[id].content; len(got) != size || string(got[size/2:size/2+14]) != "a small change" {
		t.Errorf("the server holds %d bytes, without the change", len(got))
	}
}

// TestFirstWriteFetchesWhatItTouches checks the first write to a file the
// cache doesn't hold fetches only the chunk it writes into, not the whole
// file, and reads and saves the rest as it was (#371).
func TestFirstWriteFetchesWhatItTouches(t *testing.T) {
	const size = 8 << 20
	s := newServer()
	content := randomBytes(1, size)
	id := saveNew(t, newWriteFS(t, s, t.TempDir()), "large.pst", content)
	// Another machine, whose cache holds none of it.
	fsys := newWriteFS(t, s, t.TempDir())
	h, err := fsys.OpenWrite(t.Context(), id, true)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = h.Close() }()
	mustWrite(t, h, "a small change", size/2)
	s.mu.Lock()
	fetched := s.fetches
	s.mu.Unlock()
	if fetched > 2 {
		t.Errorf("the first write fetched %d chunks", fetched)
	}
	want := slices.Clone(content)
	copy(want[size/2:], "a small change")
	if got := readAll(t, h); got != string(want) {
		t.Errorf("the Working copy reads %d bytes, as the file with the change: %v", len(got), got == string(want))
	}
	if err := h.Flush(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.content(id); got != string(want) {
		t.Errorf("the server holds %d bytes, as the file with the change: %v", len(got), got == string(want))
	}
}

// TestListingDoesntWaitForAFetch checks a listing, a lookup, a GetInfo and a
// change of the attributes of a file being written answer at once, with its
// size before it's committed, while a write to it waits on the network for the
// chunk it writes into (#380).
func TestListingDoesntWaitForAFetch(t *testing.T) {
	const size = 8 << 20
	s := newServer()
	id := saveNew(t, newWriteFS(t, s, t.TempDir()), "large.pst", randomBytes(1, size))
	// Another machine, whose cache holds none of it.
	fsys := newWriteFS(t, s, t.TempDir())
	h, err := fsys.OpenWrite(t.Context(), id, true)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = h.Close() }()
	// Past the end, in a block of its own: it fetches nothing.
	mustWrite(t, h, "tail", size)
	started, release := make(chan struct{}, 64), make(chan struct{})
	s.mu.Lock()
	s.onFetch = func() {
		started <- struct{}{}
		<-release
	}
	s.mu.Unlock()
	wrote := make(chan error, 1)
	go func() {
		// Part of a block never written.
		_, err := h.WriteAt(context.Background(), []byte("x"), size/2+1)
		wrote <- err
	}()
	<-started

	for _, tc := range []struct {
		name string
		info func() (vfs.Entry, error)
	}{
		{"ReadDir", func() (vfs.Entry, error) {
			entries, err := fsys.ReadDir(t.Context(), 2)
			for _, e := range entries {
				if e.ID == id {
					return e, err
				}
			}
			if err == nil {
				err = errors.New("no entry for the file")
			}
			return vfs.Entry{}, err
		}},
		{"Lookup", func() (vfs.Entry, error) { return fsys.Lookup(t.Context(), 2, "large.pst") }},
		{"GetInfo", func() (vfs.Entry, error) { return fsys.GetInfo(t.Context(), id) }},
		{"SetInfo of attributes", func() (vfs.Entry, error) {
			return fsys.SetInfo(t.Context(), id, vfs.Info{Attributes: new(uint32(archive))})
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			type result struct {
				e   vfs.Entry
				err error
			}
			got := make(chan result, 1)
			go func() {
				e, err := tc.info()
				got <- result{e, err}
			}()
			select {
			case r := <-got:
				if r.err != nil {
					t.Fatal(r.err)
				}
				if r.e.Size != size+4 {
					t.Errorf("the entry's size is %d, want %d, as written", r.e.Size, size+4)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("waited for a write's fetch")
			}
		})
	}
	close(release)
	if err := <-wrote; err != nil {
		t.Fatal(err)
	}
}

// sizeRequest is a request that answers with a file's size and times.
type sizeRequest struct {
	name string
	ask  func(ctx context.Context, fsys *FS) (vfs.Entry, error)
}

// sizeRequests are the requests that answer with the size and times of
// a.txt, the file 3 in the folder 2.
func sizeRequests() []sizeRequest {
	return []sizeRequest{
		{"GetInfo", func(ctx context.Context, fsys *FS) (vfs.Entry, error) { return fsys.GetInfo(ctx, 3) }},
		{"Lookup", func(ctx context.Context, fsys *FS) (vfs.Entry, error) { return fsys.Lookup(ctx, 2, "a.txt") }},
		{"Resolve", func(ctx context.Context, fsys *FS) (vfs.Entry, error) { return fsys.Resolve(ctx, aPath) }},
		{"ReadDir", func(ctx context.Context, fsys *FS) (vfs.Entry, error) {
			entries, err := fsys.ReadDir(ctx, 2)
			if err != nil {
				return vfs.Entry{}, err
			}
			i := slices.IndexFunc(entries, func(e vfs.Entry) bool { return e.ID == 3 })
			if i < 0 {
				return vfs.Entry{}, errors.New("no entry for the file")
			}
			return entries[i], nil
		}},
	}
}

// TestSizeAsASaveFinishes has a save finish once a request has read the
// file's entry, from before the save, and before it looks for unsaved
// changes. The request answers with the saved size and times, not with the
// size the file had before a write already seen here (#817).
func TestSizeAsASaveFinishes(t *testing.T) {
	saves := []struct {
		name string
		// closes has the save's open closed too, which lets the Working copy
		// go.
		closes bool
		// lost has the save's reply lost, so the cache has no entry for what
		// it saved.
		lost bool
	}{
		{"the Working copy is kept", false, false},
		{"the Working copy is let go", true, false},
		{"the Working copy is kept, and the reply lost", false, true},
		{"the Working copy is let go, and the reply lost", true, true},
	}
	for _, r := range sizeRequests() {
		for _, tt := range saves {
			t.Run(r.name+"/"+tt.name, func(t *testing.T) {
				s := newServer()
				fsys := newWriteFS(t, s, t.TempDir())
				h, err := fsys.OpenWrite(t.Context(), 3, true)
				if err != nil {
					t.Fatal(err)
				}
				defer func() { _ = h.Close() }()
				mustWrite(t, h, strings.Repeat("x", 100), 0)
				if e, err := r.ask(t.Context(), fsys); err != nil || e.Size != 100 {
					t.Fatalf("before the save, %+v, %v: want the 100 bytes written", e, err)
				}
				if tt.lost {
					losing(fsys, s, lose{"commit", true, nil})
				}
				// The cache fetches a listing again when a change crosses it,
				// and returns the last it tries. So the request has the entry
				// of that one, from before the save.
				fetches := 0
				s.mu.Lock()
				s.afterReadDir = func() {
					switch fetches++; {
					case fetches < 3:
						fsys.Apply(nil)
					case fetches == 3:
						if err := h.Flush(t.Context()); err != nil {
							t.Errorf("Flush: %v", err)
						}
						if tt.closes {
							if err := h.Close(); err != nil {
								t.Errorf("Close: %v", err)
							}
						}
					}
				}
				s.mu.Unlock()
				fsys.Stale(3)
				e, err := r.ask(t.Context(), fsys)
				if err != nil {
					t.Fatal(err)
				}
				if fetches < 3 {
					t.Fatalf("%d listings fetched, so nothing was saved", fetches)
				}
				if tt.closes != (fsys.work.Len() == 0) {
					t.Errorf("%d Working copies left", fsys.work.Len())
				}
				if e.Size != 100 {
					t.Errorf("the size is %d, want 100, as saved", e.Size)
				}
				if e.Written.UnixNano() != serverNow || e.Changed.UnixNano() != serverNow {
					t.Errorf("the times are %v and %v, want those of the save, %v", e.Written, e.Changed, time.Unix(0, serverNow))
				}
			})
		}
	}
}

// TestTimesAsADoubtSettles is TestSizeAsASaveFinishes for a save that landed
// with its reply lost, and times set after it. The next save finds that it
// landed, and sets those times, at the Generation the request had already
// read. The request answers with them (#817).
func TestTimesAsADoubtSettles(t *testing.T) {
	held := testTime.Add(-time.Hour)
	for _, r := range sizeRequests() {
		t.Run(r.name, func(t *testing.T) {
			s := newServer()
			fsys := newWriteFS(t, s, t.TempDir())
			h, err := fsys.OpenWrite(t.Context(), 3, true)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = h.Close() }()
			mustWrite(t, h, strings.Repeat("x", 100), 0)
			losing(fsys, s, lose{"commit", true, nil}, lose{"get_extents", false, errPastReconnect})
			if err := h.Flush(t.Context()); err == nil {
				t.Fatal("the first save succeeded, though its reply was lost")
			}
			if _, err := fsys.SetInfo(t.Context(), 3, vfs.Info{Written: &held}); err != nil {
				t.Fatal(err)
			}
			s.mu.Lock()
			fetches := 0
			s.afterReadDir = func() {
				switch fetches++; {
				case fetches < 3:
					fsys.Apply(nil)
				case fetches == 3:
					if err := h.Flush(t.Context()); err != nil {
						t.Errorf("Flush: %v", err)
					}
				}
			}
			s.mu.Unlock()
			fsys.Stale(3)
			e, err := r.ask(t.Context(), fsys)
			if err != nil {
				t.Fatal(err)
			}
			if e.Size != 100 || !e.Written.Equal(held) {
				t.Errorf("size %d, written %v: want 100, %v, as set since", e.Size, e.Written, held)
			}
		})
	}
}

// TestSizeDuringSaves asks for a file's size over and over while a program
// makes it longer and saves it. Each answer is a size the file had while it
// was asked for (#817).
func TestSizeDuringSaves(t *testing.T) {
	const saves = 300
	for _, closes := range []bool{false, true} {
		t.Run(fmt.Sprintf("closed after each save %t", closes), func(t *testing.T) {
			s := newServer()
			fsys := newWriteFS(t, s, t.TempDir())
			// The file has at least least bytes, and at most most.
			var least, most atomic.Uint64
			least.Store(8)
			most.Store(8)
			done := make(chan struct{})
			var asking sync.WaitGroup
			for _, r := range sizeRequests() {
				asking.Go(func() {
					for {
						select {
						case <-done:
							return
						default:
						}
						low := least.Load()
						e, err := r.ask(t.Context(), fsys)
						if high := most.Load(); err != nil || e.Size < low || e.Size > high {
							t.Errorf("%s = size %d, %v: want from %d to %d", r.name, e.Size, err, low, high)
							return
						}
					}
				})
			}
			defer asking.Wait()
			defer close(done)
			var h vfs.File
			for i := range saves {
				if h == nil {
					var err error
					if h, err = fsys.OpenWrite(t.Context(), 3, true); err != nil {
						t.Fatal(err)
					}
				}
				size := uint64(8 + i)
				most.Store(size + 1)
				mustWrite(t, h, "x", int64(size))
				least.Store(size + 1)
				if err := h.Flush(t.Context()); err != nil {
					t.Fatal(err)
				}
				if closes || i == saves-1 {
					if err := h.Close(); err != nil {
						t.Fatal(err)
					}
					h = nil
				}
			}
		})
	}
}

// TestLostChunksFetchedOnce checks reading a sparse Working copy's base,
// block by block as a recovery does, asks the Volume for each chunk gone
// from it about once, not once a block.
func TestLostChunksFetchedOnce(t *testing.T) {
	const size = 8 << 20
	s := newServer()
	id := saveNew(t, newWriteFS(t, s, t.TempDir()), "large.pst", randomBytes(1, size))
	fsys := newWriteFS(t, s, t.TempDir())
	c, err := fsys.extents.Get(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	pieces := make([]work.Piece, len(c.Extents))
	for i, e := range c.Extents {
		pieces[i] = work.Piece{Hash: e.Hash, Offset: e.Offset, Length: e.Length}
	}
	s.mu.Lock()
	saved := maps.Clone(s.chunks)
	clear(s.chunks)
	s.fetches = 0
	s.mu.Unlock()
	src := fsys.source(pieces, size, work.ForCopy)
	for off := int64(0); off < size; off += 4096 {
		if _, err := src.ReadAt(t.Context(), make([]byte, 4096), off); !errors.Is(err, work.ErrLostChunk) {
			t.Fatalf("reading at %d = %v, want ErrLostChunk", off, err)
		}
	}
	s.mu.Lock()
	fetched := s.fetches
	s.mu.Unlock()
	if limit := 4 * len(pieces); fetched > limit {
		t.Errorf("%d fetches for %d lost chunks", fetched, len(pieces))
	}
	// Restored, as healing does (#249): asked again once they've been lost
	// for long enough, not before.
	s.mu.Lock()
	maps.Copy(s.chunks, saved)
	s.mu.Unlock()
	if _, err := src.ReadAt(t.Context(), make([]byte, 4096), 0); !errors.Is(err, work.ErrLostChunk) {
		t.Errorf("reading a chunk just found lost = %v, want ErrLostChunk", err)
	}
	src.(*chunkSource).ttl = 0
	if _, err := src.ReadAt(t.Context(), make([]byte, 4096), 0); err != nil {
		t.Errorf("reading a restored chunk = %v", err)
	}
	readThrough(t, src, size)
}

// readThrough reads src to its end, which waits for the downloads its
// readahead started, so none writes to the cache after the test.
func readThrough(t *testing.T, src work.Source, size int64) {
	t.Helper()
	for off := int64(0); off < size; off += 1 << 16 {
		if _, err := src.ReadAt(t.Context(), make([]byte, 1<<16), off); err != nil {
			t.Fatal(err)
		}
	}
}

// TestChunkRestoredBeforeProbe checks a chunk restored between a read that
// found it lost and the probe for which chunk it was reads as its bytes,
// then and later, not as lost once and as its bytes after.
func TestChunkRestoredBeforeProbe(t *testing.T) {
	const size = 1 << 20
	content := randomBytes(1, size)
	s := newServer()
	id := saveNew(t, newWriteFS(t, s, t.TempDir()), "large.pst", content)
	fsys := newWriteFS(t, s, t.TempDir())
	c, err := fsys.extents.Get(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	pieces := make([]work.Piece, len(c.Extents))
	for i, e := range c.Extents {
		pieces[i] = work.Piece{Hash: e.Hash, Offset: e.Offset, Length: e.Length}
	}
	s.mu.Lock()
	saved := maps.Clone(s.chunks)
	clear(s.chunks)
	s.mu.Unlock()
	src := fsys.source(pieces, size, work.ForRecovery)
	src.(*chunkSource).beforeProbe = func() {
		s.mu.Lock()
		maps.Copy(s.chunks, saved)
		s.mu.Unlock()
	}
	for range 2 {
		got := make([]byte, 4096)
		if _, err := src.ReadAt(t.Context(), got, 0); err != nil {
			t.Fatalf("reading a chunk restored before the probe = %v", err)
		}
		if !bytes.Equal(got, content[:4096]) {
			t.Fatal("reading a chunk restored before the probe gave other bytes")
		}
	}
	readThrough(t, src, size)
}

// TestRecoveryChunkGoneSinceRead checks a recovery whose chunk, read
// once, is evicted from the cache and then gone from the Volume fails,
// rather than reading zeros where it read the chunk's bytes before.
func TestRecoveryChunkGoneSinceRead(t *testing.T) {
	const size = 8 << 20
	s := newServer()
	id := saveNew(t, newWriteFS(t, s, t.TempDir()), "large.pst", randomBytes(1, size))
	// A cache that keeps the chunks read last, not the whole file.
	tiny, err := data.OpenStore(t.Context(), t.TempDir(), 3<<19, s, nil)
	if err != nil {
		t.Fatal(err)
	}
	// Close stops the prefetches a push starts, before the folder goes.
	t.Cleanup(tiny.Close)
	if err := tiny.SetKey(make([]byte, data.KeyLength)); err != nil {
		t.Fatal(err)
	}
	fsys := newWriteFS(t, s, t.TempDir(), func(o *Options) { o.Chunks = tiny })
	c, err := fsys.extents.Get(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	pieces := make([]work.Piece, len(c.Extents))
	for i, e := range c.Extents {
		pieces[i] = work.Piece{Hash: e.Hash, Offset: e.Offset, Length: e.Length}
	}
	src := fsys.source(pieces, size, work.ForRecovery)
	// As a recovery's cut reads it all, which evicts the first chunks.
	for off := int64(0); off < size; off += 1 << 16 {
		if _, err := src.ReadAt(t.Context(), make([]byte, 1<<16), off); err != nil {
			t.Fatal(err)
		}
	}
	s.mu.Lock()
	clear(s.chunks)
	s.mu.Unlock()
	_, err = src.ReadAt(t.Context(), make([]byte, 4096), 0)
	if err == nil || errors.Is(err, work.ErrLostChunk) {
		t.Errorf("reading a chunk read before and gone since = %v, want an error other than ErrLostChunk", err)
	}
}

// TestRecoveryLostChunksStayLost checks a recovery's source, unlike a
// Working copy's, goes on reading a chunk it found lost as lost after it's
// restored: a recovery cuts the leftover and then uploads its chunks, and
// the two reads must agree, or the upload fails its hash check.
func TestRecoveryLostChunksStayLost(t *testing.T) {
	const size = 1 << 20
	s := newServer()
	id := saveNew(t, newWriteFS(t, s, t.TempDir()), "large.pst", randomBytes(1, size))
	fsys := newWriteFS(t, s, t.TempDir())
	c, err := fsys.extents.Get(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	pieces := make([]work.Piece, len(c.Extents))
	for i, e := range c.Extents {
		pieces[i] = work.Piece{Hash: e.Hash, Offset: e.Offset, Length: e.Length}
	}
	s.mu.Lock()
	saved := maps.Clone(s.chunks)
	clear(s.chunks)
	s.mu.Unlock()
	src := fsys.source(pieces, size, work.ForRecovery)
	if _, err := src.ReadAt(t.Context(), make([]byte, 4096), 0); !errors.Is(err, work.ErrLostChunk) {
		t.Fatalf("reading a lost chunk = %v, want ErrLostChunk", err)
	}
	s.mu.Lock()
	maps.Copy(s.chunks, saved)
	s.mu.Unlock()
	// However long the recovery takes.
	src.(*chunkSource).lost[pieces[0].Hash] = time.Now().Add(-time.Hour)
	if _, err := src.ReadAt(t.Context(), make([]byte, 4096), 0); !errors.Is(err, work.ErrLostChunk) {
		t.Errorf("reading a restored chunk during a recovery = %v, want ErrLostChunk", err)
	}
	// The first read's readahead may still be downloading the chunks
	// restored since, into the cache in a TempDir: forget the lost one, and
	// read through, which waits for them.
	cs := src.(*chunkSource)
	cs.mu.Lock()
	delete(cs.lost, pieces[0].Hash)
	cs.mu.Unlock()
	readThrough(t, src, size)
}

// unreadable is content whose every read fails.
type unreadable struct{}

func (unreadable) ReadAt([]byte, int64) (int, error) { return 0, errors.New("unreadable") }

// TestSaveBesideUploadsFirst checks a Conflicted copy uploads what the
// Volume lacks before it's made, so content that can't be read, as a
// partial snapshot's past a change can't be (#370), leaves no empty file.
func TestSaveBesideUploadsFirst(t *testing.T) {
	s := newServer()
	fsys := newWriteFS(t, s, t.TempDir())
	b := randomBytes(2, 100_000)
	pieces, err := work.Chunk(bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	s.mu.Lock()
	before := len(s.files)
	s.mu.Unlock()
	st := work.State{ID: 3, Path: []string{"Docs", "a.txt"}}
	if _, err := fsys.saveBeside(t.Context(), st, false, body{content: unreadable{}, size: int64(len(b)), pieces: pieces}, nil, func(*work.Beside) error { return nil }); err == nil {
		t.Fatal("saved a Conflicted copy of content that can't be read")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.files) != before {
		t.Errorf("%d files after the failed save, want %d: it left one behind", len(s.files), before)
	}
}

// commitObserver records the errors of the Commits it's told of, and
// counts the chunkings.
type commitObserver struct {
	mu       sync.Mutex
	errs     []error
	chunking int
}

func (o *commitObserver) ObserveChunking(_ context.Context, d time.Duration) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if d >= 0 {
		o.chunking++
	}
}

func (o *commitObserver) ObserveCommit(_ context.Context, d time.Duration, err error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	// A quick Commit can take no measurable time on Windows, whose clock
	// moves in coarse steps, so only a negative duration is wrong.
	if d < 0 {
		err = errors.New("a negative duration")
	}
	o.errs = append(o.errs, err)
}

func TestCommitsAreCountedAndObserved(t *testing.T) {
	s := newServer()
	obs := &commitObserver{}
	fsys := newWriteFS(t, s, t.TempDir(), func(o *Options) { o.Observer = obs })
	ctx := t.Context()
	h, err := fsys.OpenWrite(ctx, 3, true)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = h.Close() }()
	save := func(content string) {
		t.Helper()
		mustWrite(t, h, content, 0)
		if err := h.Flush(ctx); err != nil {
			t.Fatal(err)
		}
	}
	save("new content")
	if got, want := fsys.CommitStats(), (CommitStats{Uploaded: 1}); got != want {
		t.Errorf("after a new chunk, CommitStats() = %+v, want %+v", got, want)
	}
	save("new content") // the same chunk, which the server has
	if got, want := fsys.CommitStats(), (CommitStats{Uploaded: 1, Reused: 1}); got != want {
		t.Errorf("after a known chunk, CommitStats() = %+v, want %+v", got, want)
	}
	s.commitElsewhere(3, []byte("theirs"))
	mustWrite(t, h, "mine", 0)
	if err := h.Flush(ctx); !errors.Is(err, vfs.ErrChangedElsewhere) {
		t.Fatalf("Flush = %v, want vfs.ErrChangedElsewhere", err)
	}

	obs.mu.Lock()
	defer obs.mu.Unlock()
	if len(obs.errs) != 3 {
		t.Fatalf("told of %d Commits, want 3", len(obs.errs))
	}
	if obs.chunking != 3 {
		t.Errorf("told of %d chunkings, want 3, one for each Commit", obs.chunking)
	}
	for i, err := range obs.errs[:2] {
		if err != nil {
			t.Errorf("Commit %d observed with %v, want no error", i, err)
		}
	}
	if !errors.Is(obs.errs[2], work.ErrSavedElsewhere) {
		t.Errorf("the conflicted Commit was observed with %v, want one wrapping work.ErrSavedElsewhere", obs.errs[2])
	}
}

func TestTruncateThroughAnOpenWriter(t *testing.T) {
	s := newServer()
	fsys := newWriteFS(t, s, t.TempDir())
	ctx := t.Context()
	h, err := fsys.OpenWrite(ctx, 3, false)
	if err != nil {
		t.Fatal(err)
	}
	// As the kernel does for open with O_TRUNC: no file handle, so by ID.
	if err := fsys.Truncate(ctx, 3, 0); err != nil {
		t.Fatal(err)
	}
	if commits, _, _ := s.counts(); commits != 0 {
		t.Fatalf("%d Commits at the truncation, want none until close", commits)
	}
	mustWrite(t, h, "bye", 0)
	if err := h.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	_ = h.Close()
	if got, gen := s.content(3); got != "bye" || gen != 2 {
		t.Errorf("server has %q at generation %d", got, gen)
	}
	// Without an open writer, truncation commits at once.
	if err := fsys.Truncate(ctx, 3, 1); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.content(3); got != "b" {
		t.Errorf("server has %q", got)
	}
}

func TestLargeFileUploadsOnlyNewChunks(t *testing.T) {
	s := newServer()
	fsys := newWriteFS(t, s, t.TempDir())
	ctx := t.Context()
	r := rand.New(rand.NewPCG(1, 2))
	big := make([]byte, 12<<20)
	for i := range big {
		big[i] = byte(r.Uint32())
	}
	e, h, err := fsys.Create(ctx, 2, "big.bin", vfs.CreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	for off := 0; off < len(big); off += 128 << 10 {
		mustWrite(t, h, string(big[off:off+128<<10]), int64(off))
	}
	if err := h.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	_ = h.Close()
	_, first, _ := s.counts()
	if first < 4 {
		t.Errorf("%d chunks uploaded for 12 MiB", first)
	}
	if got, _ := s.content(e.ID); got != string(big) {
		t.Fatal("the server's content differs")
	}

	// An edit in the middle uploads a chunk or two.
	h2, err := fsys.OpenWrite(ctx, e.ID, true)
	if err != nil {
		t.Fatal(err)
	}
	mustWrite(t, h2, "an edit", 6<<20)
	if err := h2.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	_ = h2.Close()
	if _, uploads, _ := s.counts(); uploads-first > 2 {
		t.Errorf("an edit uploaded %d chunks, want at most 2", uploads-first)
	}
	copy(big[6<<20:], "an edit")
	_, edited, _ := s.counts()

	// An append chunks the whole file again, but uploads only the new tail:
	// the cut points before the old last chunk stay where they were.
	tail := make([]byte, 100<<10)
	for i := range tail {
		tail[i] = byte(r.Uint32())
	}
	h3, err := fsys.OpenWrite(ctx, e.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	mustWrite(t, h3, string(tail), int64(len(big)))
	if err := h3.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	_ = h3.Close()
	if _, uploads, _ := s.counts(); uploads-edited == 0 || uploads-edited > 2 {
		t.Errorf("an append uploaded %d chunks, want 1 or 2", uploads-edited)
	}
	big = append(big, tail...)
	if got, _ := s.content(e.ID); got != string(big) {
		t.Fatal("the server's content differs after the append")
	}
	rd, err := fsys.OpenRead(ctx, e.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got := readAll(t, rd); got != string(big) {
		t.Error("reading back differs")
	}
}

func TestRecoverLeftovers(t *testing.T) {
	tests := []struct {
		name       string
		path       []string
		dirty      bool
		wantFolder uint64
		wantName   string
		// torn is a leftover whose block the crash tore, so it doesn't
		// open, and wantContent what its Recovered copy holds.
		torn        bool
		wantContent string
	}{
		{"beside its file", []string{"Docs", "a.txt"}, true, 2, "a (test-host's unsaved changes 2026-12-03 090507).txt", false, ""},
		{"at the root when its folder has gone", []string{"Gone", "b.txt"}, true, 1, "b (test-host's unsaved changes 2026-12-03 090507).txt", false, ""},
		{"nothing to commit", []string{"Docs", "a.txt"}, false, 0, "", false, ""},
		{"torn by the crash", []string{"Docs", "a.txt"}, true, 2, "a (test-host's unsaved changes 2026-12-03 090507).txt", true, "\x00\x00\x00\x00\x00\x00\x00"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			// A Working copy left by a crash: written, never committed.
			wd, err := work.OpenDir(root)
			if err != nil {
				t.Fatal(err)
			}
			if err := wd.SetKey(make([]byte, work.KeyLength)); err != nil {
				t.Fatal(err)
			}
			c := wd.Acquire(3)
			if err := c.Fill(work.State{Generation: 1, Path: tt.path}, nil); err != nil {
				t.Fatal(err)
			}
			if tt.dirty {
				if _, err := c.WriteAt(t.Context(), []byte("unsaved"), 0); err != nil {
					t.Fatal(err)
				}
			}
			// The crashed client's files are closed, as its exit does:
			// Windows can't remove them otherwise.
			wd.Close()
			if tt.torn {
				raw, err := os.ReadFile(filepath.Join(root, "3"))
				if err != nil {
					t.Fatal(err)
				}
				raw[len(raw)-1] ^= 1 // in the only block's tag
				if err := os.WriteFile(filepath.Join(root, "3"), raw, 0o600); err != nil {
					t.Fatal(err)
				}
			}

			s := newServer()
			fsys := newWriteFS(t, s, root)
			if err := fsys.Recover(t.Context()); err != nil {
				t.Fatal(err)
			}
			if tt.wantName != "" {
				want := "unsaved"
				if tt.torn {
					want = tt.wantContent
				}
				if got, ok := s.named(tt.wantFolder, tt.wantName); !ok || got != want {
					t.Errorf("Recovered copy %q has %q, %v", tt.wantName, got, ok)
				}
			}
			if got, _ := s.content(3); got != "original" {
				t.Errorf("the original now has %q", got)
			}
			if got, want := fsys.CommitStats().Recovered, map[bool]uint64{true: 1}[tt.dirty]; got != want {
				t.Errorf("%d Recovered copies counted, want %d", got, want)
			}
			s.mu.Lock()
			creates, commits, handles := s.creates, s.commits, len(s.handles)
			s.mu.Unlock()
			if handles != 0 || commits != 0 || (creates != 0) != tt.dirty {
				t.Errorf("%d files created, %d Commits, %d Handles held", creates, commits, handles)
			}
			check, err := work.OpenDir(root)
			if err != nil {
				t.Fatal(err)
			}
			if err := check.SetKey(make([]byte, work.KeyLength)); err != nil {
				t.Fatal(err)
			}
			if left, _, err := check.Leftovers(t.Context()); err != nil || len(left) != 0 {
				t.Errorf("leftovers after recovery: %+v, %v", left, err)
			}
			if files, err := os.ReadDir(root); err != nil || len(files) != 0 {
				t.Errorf("files left after recovery: %v, %v", files, err)
			}
		})
	}
}

// TestUnsealedLeftoversAreKept checks that a leftover whose State or content
// isn't sealed, as v0.1.0 left them, isn't recovered: nothing goes to the
// server, the log says it was kept, and its files stay as they are.
func TestUnsealedLeftoversAreKept(t *testing.T) {
	for _, sealedState := range []bool{false, true} {
		t.Run(map[bool]string{false: "State and content", true: "content only"}[sealedState], func(t *testing.T) {
			root := t.TempDir()
			st := work.State{Generation: 1, Path: []string{"Docs", "a.txt"}, Dirty: true}
			want := map[string][]byte{"3": []byte("unsaved")}
			if sealedState {
				wd, err := work.OpenDir(root)
				if err != nil {
					t.Fatal(err)
				}
				if err := wd.SetKey(make([]byte, work.KeyLength)); err != nil {
					t.Fatal(err)
				}
				c := wd.Acquire(3)
				if err := c.Fill(st, nil); err != nil {
					t.Fatal(err)
				}
				if _, err := c.WriteAt(t.Context(), []byte("sealed"), 0); err != nil {
					t.Fatal(err)
				}
				wd.Close()
				if want["3.json"], err = os.ReadFile(filepath.Join(root, "3.json")); err != nil {
					t.Fatal(err)
				}
			} else {
				st.ID = 3
				b, err := json.Marshal(st)
				if err != nil {
					t.Fatal(err)
				}
				want["3.json"] = b
			}
			for name, b := range want {
				if err := os.WriteFile(filepath.Join(root, name), b, 0o600); err != nil {
					t.Fatal(err)
				}
			}

			s := newServer()
			var logged bytes.Buffer
			fsys := newWriteFS(t, s, root, func(o *Options) { o.Logger = slog.New(slog.NewTextHandler(&logged, nil)) })
			if err := fsys.Recover(t.Context()); err != nil {
				t.Fatal(err)
			}
			if n := strings.Count(logged.String(), "kept Working copies left by a crash that can't be read: sealed with another key than this Device's, not sealed, or damaged"); n != 1 || !strings.Contains(logged.String(), "count=1") {
				t.Errorf("logged %q, want one warning that a Working copy was kept", logged.String())
			}
			s.mu.Lock()
			creates := s.creates
			s.mu.Unlock()
			if commits, uploads, _ := s.counts(); creates != 0 || commits != 0 || uploads != 0 {
				t.Errorf("%d files created, %d Commits, %d chunks uploaded; want none", creates, commits, uploads)
			}
			if n := fsys.CommitStats().Recovered; n != 0 {
				t.Errorf("%d Recovered copies counted, want none", n)
			}
			entries, err := os.ReadDir(root)
			if err != nil || len(entries) != len(want) {
				t.Errorf("files left: %v, %v; want the two there were", entries, err)
			}
			for name, b := range want {
				if got, err := os.ReadFile(filepath.Join(root, name)); err != nil || !bytes.Equal(got, b) {
					t.Errorf("%s is now %q, %v; want it as it was", name, got, err)
				}
			}
		})
	}
}

// withoutWaiting runs f, which a Commit is waiting on, and fails the test
// if f doesn't finish within a second, as when it waits for the Commit.
func withoutWaiting(t *testing.T, what string, f func()) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		defer close(done)
		f()
	}()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Errorf("%s waited for the Commit", what)
	}
}

func TestReadsAndWritesGoOnDuringACommit(t *testing.T) {
	s := newServer()
	fsys := newWriteFS(t, s, t.TempDir())
	ctx := t.Context()
	a, err := fsys.OpenWrite(ctx, 3, true)
	if err != nil {
		t.Fatal(err)
	}
	b, err := fsys.OpenWrite(ctx, 3, true)
	if err != nil {
		t.Fatal(err)
	}
	mustWrite(t, a, "O", 0)

	// While a's Commit uploads, b reads and writes the file.
	var read string
	s.onUpload = func() {
		withoutWaiting(t, "a read and a write through another Handle", func() {
			p := make([]byte, 8)
			n, err := b.ReadAt(ctx, p, 0)
			read = string(p[:n])
			if err != nil && !errors.Is(err, io.EOF) {
				t.Error(err)
			}
			if _, err := b.WriteAt(ctx, []byte("!"), 8); err != nil {
				t.Error(err)
			}
		})
	}
	if err := a.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	if read != "Original" {
		t.Errorf("b read %q during the Commit", read)
	}
	if got, gen := s.content(3); got != "Original" || gen != 2 {
		t.Errorf("server has %q at generation %d: want the content when the Commit started", got, gen)
	}
	// b's write is committed by the next flush, on the new Generation.
	if err := b.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	if got, gen := s.content(3); got != "Original!" || gen != 3 {
		t.Errorf("server has %q at generation %d", got, gen)
	}
	_ = a.Close()
	_ = b.Close()
}

func TestConflictKeepsWritesMadeDuringTheCommit(t *testing.T) {
	s := newServer()
	fsys := newWriteFS(t, s, t.TempDir())
	ctx := t.Context()
	fsys.SetUsage(session.Usage{Limited: true, Size: 1000})
	a, err := fsys.OpenWrite(ctx, 3, true)
	if err != nil {
		t.Fatal(err)
	}
	b, err := fsys.OpenWrite(ctx, 3, true)
	if err != nil {
		t.Fatal(err)
	}
	mustWrite(t, a, "mine", 0)
	s.commitElsewhere(3, []byte("theirs"))
	// The Conflicted copy's chunk uploads while b writes on.
	s.onUpload = func() {
		withoutWaiting(t, "a write through another Handle", func() {
			if _, err := b.WriteAt(ctx, []byte("!"), 8); err != nil {
				t.Error(err)
			}
		})
	}
	if err := a.Flush(ctx); !errors.Is(err, vfs.ErrChangedElsewhere) {
		t.Fatalf("Flush = %v, want vfs.ErrChangedElsewhere", err)
	}
	if got, ok := s.named(2, conflictedA); !ok || got != "mineinal" {
		t.Errorf("first Conflicted copy has %q, %v", got, ok)
	}
	// b's write isn't lost: the Working copy still holds it, still based on
	// the Generation the Commit was refused at, so its next flush saves it
	// as a Conflicted copy too. Meanwhile b fails, as a does (#434).
	expectChangedElsewhere(t, b)
	if st := b.(*handle).copy.State(); !st.Dirty || st.Generation != 1 {
		t.Errorf("Working copy state %+v, want dirty at Generation 1", st)
	}
	if got, _ := s.content(3); got != "theirs" {
		t.Errorf("the original has %q", got)
	}
	// The kept Working copy's 9 bytes still count, past the 6 the file
	// now has (ADR 0037).
	if got := fsys.Space().Free; got != 997 {
		t.Errorf("%d bytes free, want 997: the kept changes' growth should count", got)
	}
	_ = a.Close()
	_ = b.Close()
}

// TestReopenWithACleanCopyKeptOpen checks that a file opened again for
// writing after another Session's save reads that save, though a read-only
// open on this machine keeps the Working copy of an earlier, saved one.
func TestReopenWithACleanCopyKeptOpen(t *testing.T) {
	s := newServer()
	fsys := newWriteFS(t, s, t.TempDir())
	ctx := t.Context()
	w, err := fsys.OpenWrite(ctx, 3, true)
	if err != nil {
		t.Fatal(err)
	}
	mustWrite(t, w, "mine", 0)
	if err := w.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	r, err := fsys.OpenRead(ctx, 3)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Close() }()
	_ = w.Close()
	s.commitElsewhere(3, []byte("theirs"))
	pushContent(s, fsys, 3)
	again, err := fsys.OpenWrite(ctx, 3, true)
	if err != nil {
		t.Fatal(err)
	}
	if got := readAll(t, again); got != "theirs" {
		t.Errorf("opened again, the file reads %q", got)
	}
	mustWrite(t, again, "T", 0)
	if err := again.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.content(3); got != "Theirs" {
		t.Errorf("server has %q", got)
	}
	_ = again.Close()
}

// TestConflictLeavesALaterOpenAlone checks that a save that goes to a
// Conflicted copy fails only the opens of the Generation it was based on,
// not one this Session made since, which overwrote the file meanwhile, on an
// older server.
func TestConflictLeavesALaterOpenAlone(t *testing.T) {
	s := newServer()
	s.ignoreAttributes = true
	fsys := newWriteFS(t, s, t.TempDir())
	ctx := t.Context()
	a, err := fsys.OpenWrite(ctx, 3, true)
	if err != nil {
		t.Fatal(err)
	}
	mustWrite(t, a, "mine", 0)
	var b vfs.Handle
	s.onUpload = func() {
		_, b = mustOpen(t, fsys, vfs.OpenRequest{Path: aPath, Disposition: vfs.DispositionOpen,
			Access: vfs.Access{Read: true, Write: true}, Share: vfs.ShareAll})
		if _, err := b.Overwrite(ctx, false, 0); err != nil {
			t.Error(err)
		}
	}
	if err := a.Flush(ctx); !errors.Is(err, vfs.ErrChangedElsewhere) {
		t.Fatalf("a's Flush = %v, want vfs.ErrChangedElsewhere", err)
	}
	if b == nil {
		t.Fatal("b wasn't opened during the Commit")
	}
	mustWrite(t, b, "new", 0)
	if err := b.Cleanup(ctx, false); err != nil {
		t.Fatalf("b's Cleanup = %v: b opened after the Generation the conflict was based on", err)
	}
	if got, _ := s.content(3); got != "new" {
		t.Errorf("server has %q", got)
	}
	_ = a.Close()
	_ = b.Close()
}

// TestOverwriteOfAStaleOpen checks that overwriting the file through a
// stale open starts it afresh, as nothing of the old content is left.
func TestOverwriteOfAStaleOpen(t *testing.T) {
	s := newServer()
	fsys := newWriteFS(t, s, t.TempDir())
	ctx := t.Context()
	_, h := mustOpen(t, fsys, vfs.OpenRequest{Path: aPath, Disposition: vfs.DispositionOpen,
		Access: vfs.Access{Read: true, Write: true}, Share: shareRead})
	s.commitElsewhere(3, []byte("theirs"))
	pushContent(s, fsys, 3)
	expectChangedElsewhere(t, h)
	if _, err := h.Overwrite(ctx, false, 0); err != nil {
		t.Fatal(err)
	}
	mustWrite(t, h, "new", 0)
	if err := h.Cleanup(ctx, false); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.content(3); got != "new" {
		t.Errorf("server has %q", got)
	}
	_ = h.Close()
}

// TestTruncateSkipsAStaleOpen checks that truncating a file by its path,
// which reads nothing, isn't refused for another open being stale.
func TestTruncateSkipsAStaleOpen(t *testing.T) {
	s := newServer()
	fsys := newWriteFS(t, s, t.TempDir())
	ctx := t.Context()
	w, err := fsys.OpenWrite(ctx, 3, true)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = w.Close() }()
	s.commitElsewhere(3, []byte("theirs"))
	pushContent(s, fsys, 3)
	if err := fsys.Truncate(ctx, 3, 2); err != nil {
		t.Fatalf("Truncate = %v", err)
	}
	if got, _ := s.content(3); got != "th" {
		t.Errorf("server has %q", got)
	}
}

// TestCleanupAfterAConflictedSave checks that Cleanup releases the Handle
// and reports nothing once a save went to a Conflicted copy: WinFsp can't
// report it then, and an error would make Close commit again.
func TestCleanupAfterAConflictedSave(t *testing.T) {
	s := newServer()
	fsys := newWriteFS(t, s, t.TempDir())
	ctx := t.Context()
	_, h := mustOpen(t, fsys, vfs.OpenRequest{Path: aPath, Disposition: vfs.DispositionOpen,
		Access: vfs.Access{Read: true, Write: true}, Share: shareRead})
	mustWrite(t, h, "mine", 0)
	s.commitElsewhere(3, []byte("theirs"))
	if err := h.Cleanup(ctx, false); err != nil {
		t.Errorf("Cleanup = %v", err)
	}
	if _, ok := s.named(2, conflictedA); !ok {
		t.Error("no Conflicted copy")
	}
	if _, _, handles := s.counts(); handles != 0 {
		t.Errorf("%d Handles left after Cleanup", handles)
	}
	_ = h.Close()
}

// TestPushBeforeTheOpenIsAdded checks that an open is marked stale by a
// push of another Session's newer change that was applied while the Open
// was under way, before its handle was added, however many pushes of other
// files followed it.
func TestPushBeforeTheOpenIsAdded(t *testing.T) {
	s := newServer()
	fsys := newWriteFS(t, s, t.TempDir())
	ctx := t.Context()
	s.mu.Lock()
	e := s.entry(3)
	s.mu.Unlock()
	s.setOnOpen(func(*flarefsv1.Open) error {
		s.setOnOpen(nil)
		newer := proto.Clone(e).(*flarefsv1.Entry)
		newer.Generation++
		changes := []*flarefsv1.Change{{Id: 3, Kind: flarefsv1.ChangeKind_CHANGE_KIND_CONTENT, Entry: newer}}
		for id := uint64(1000); id < 1100; id++ {
			changes = append(changes, &flarefsv1.Change{Id: id, Kind: flarefsv1.ChangeKind_CHANGE_KIND_CONTENT, Entry: &flarefsv1.Entry{Id: id, Generation: 5}})
		}
		fsys.Apply(changes)
		return nil
	})
	// The server answers the open at the Generation before the push.
	h, err := fsys.OpenWrite(ctx, 3, true)
	if err != nil {
		t.Fatal(err)
	}
	expectChangedElsewhere(t, h)
	_ = h.Close()
}

// TestOverwriteKeepsANewerChangeElsewhere checks that overwriting through
// an open doesn't clear its stale mark when another Session's change is
// newer than the overwrite.
func TestOverwriteKeepsANewerChangeElsewhere(t *testing.T) {
	s := newServer()
	fsys := newWriteFS(t, s, t.TempDir())
	ctx := t.Context()
	_, h := mustOpen(t, fsys, vfs.OpenRequest{Path: aPath, Disposition: vfs.DispositionOpen,
		Access: vfs.Access{Read: true, Write: true}, Share: shareRead})
	// A push that names a Generation past the one the overwrite makes.
	fsys.changedElsewhere(3, 10, nil)
	if _, err := h.Overwrite(ctx, false, 0); err != nil {
		t.Fatal(err)
	}
	expectChangedElsewhere(t, h)
	_ = h.Close()
}

// TestOpenDuringAConflictedCommit checks that an open made while this
// Session commits older unsaved changes waits for the Commit, and then,
// as it went to a Conflicted copy, reads the other machine's version
// rather than those changes.
func TestOpenDuringAConflictedCommit(t *testing.T) {
	s := newServer()
	fsys := newWriteFS(t, s, t.TempDir())
	ctx := t.Context()
	a, err := fsys.OpenWrite(ctx, 3, true)
	if err != nil {
		t.Fatal(err)
	}
	mustWrite(t, a, "mine", 0)
	read := make(chan string, 1)
	s.onUpload = func() {
		s.commitElsewhere(3, []byte("theirs"))
		go func() {
			b, err := fsys.OpenWrite(ctx, 3, true)
			if err != nil {
				t.Error(err)
				read <- ""
				return
			}
			defer func() { _ = b.Close() }()
			buf := make([]byte, 16)
			n, err := b.ReadAt(ctx, buf, 0)
			if err != nil && !errors.Is(err, io.EOF) {
				t.Error(err)
			}
			read <- string(buf[:n])
		}()
		// Long enough for the open to reach the Working copy.
		time.Sleep(50 * time.Millisecond)
	}
	if err := a.Flush(ctx); !errors.Is(err, vfs.ErrChangedElsewhere) {
		t.Fatalf("a's Flush = %v, want vfs.ErrChangedElsewhere", err)
	}
	if got := <-read; got != "theirs" {
		t.Errorf("opened during the Commit, the file reads %q", got)
	}
	_ = a.Close()
}

// commitsOf is how many of this Session's Commits of the file id are under
// way.
func (f *FS) commitsOf(id uint64) int {
	f.hmu.Lock()
	defer f.hmu.Unlock()
	return f.commits[id]
}

// TestFlushWaitingOnAConflictedCommit checks that a flush of the same
// unsaved changes, waiting while another flush's Commit of them went to a
// Conflicted copy, fails too, rather than find nothing left and succeed.
func TestFlushWaitingOnAConflictedCommit(t *testing.T) {
	s := newServer()
	fsys := newWriteFS(t, s, t.TempDir())
	ctx := t.Context()
	a, err := fsys.OpenWrite(ctx, 3, true)
	if err != nil {
		t.Fatal(err)
	}
	b, err := fsys.OpenWrite(ctx, 3, true)
	if err != nil {
		t.Fatal(err)
	}
	mustWrite(t, a, "mine", 0)
	flushed := make(chan error, 1)
	s.onUpload = func() {
		s.commitElsewhere(3, []byte("theirs"))
		go func() { flushed <- b.Flush(ctx) }()
		// Until b's flush has its own Commit under way, which then waits on
		// a's. A flush started after a's Commit ended would find nothing
		// left to commit and nothing to wait on.
		waitFor(t, func() bool { return fsys.commitsOf(3) == 2 }, "b's flush to start its Commit")
	}
	if err := a.Flush(ctx); !errors.Is(err, vfs.ErrChangedElsewhere) {
		t.Fatalf("a's Flush = %v, want vfs.ErrChangedElsewhere", err)
	}
	if err := <-flushed; !errors.Is(err, vfs.ErrChangedElsewhere) {
		t.Errorf("b's Flush = %v, want vfs.ErrChangedElsewhere", err)
	}
	_ = a.Close()
	_ = b.Close()
}

// attrRecorder is a vfs.Invalidator that records attribute invalidations.
type attrRecorder struct {
	mu    sync.Mutex
	attrs []uint64
}

func (r *attrRecorder) InvalidateEntry(uint64, string) {}
func (r *attrRecorder) InvalidateInode(uint64)         {}
func (r *attrRecorder) InvalidateAttributes(id uint64) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.attrs = append(r.attrs, id)
}

// TestTruncationSetsTimes checks truncating a file with content to zero
// through an open writer moves its written and change times before the
// Commit, and the Commit tells the kernel to forget the attributes it
// cached meanwhile (#407).
func TestTruncationSetsTimes(t *testing.T) {
	s := newServer()
	fsys := newWriteFS(t, s, t.TempDir())
	rec := &attrRecorder{}
	fsys.SetInvalidator(rec)
	ctx := t.Context()
	before, err := fsys.GetInfo(ctx, 3)
	if err != nil {
		t.Fatal(err)
	}
	if before.Size == 0 {
		t.Fatal("the file is empty already")
	}
	h, err := fsys.OpenWrite(ctx, 3, false)
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(20 * time.Millisecond)
	start := time.Now()
	if err := fsys.Truncate(ctx, 3, 0); err != nil {
		t.Fatal(err)
	}
	e, err := fsys.GetInfo(ctx, 3)
	if err != nil {
		t.Fatal(err)
	}
	if e.Written.Before(start) || e.Changed.Before(e.Written) {
		t.Errorf("before the Commit: written %v, changed %v; want both from %v", e.Written, e.Changed, start)
	}
	if err := h.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	_ = h.Close()
	rec.mu.Lock()
	defer rec.mu.Unlock()
	if !slices.Contains(rec.attrs, 3) {
		t.Errorf("attributes invalidated for %v, want 3 after its Commit", rec.attrs)
	}
}

// TestWriteMovesChangeTime checks a file with uncommitted writes reports
// a change time no earlier than its written time (#407).
func TestWriteMovesChangeTime(t *testing.T) {
	s := newServer()
	fsys := newWriteFS(t, s, t.TempDir())
	ctx := t.Context()
	h, err := fsys.OpenWrite(ctx, 3, false)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = h.Close() }()
	time.Sleep(20 * time.Millisecond)
	start := time.Now()
	mustWrite(t, h, "x", 0)
	e, err := fsys.GetInfo(ctx, 3)
	if err != nil {
		t.Fatal(err)
	}
	if e.Written.Before(start) || e.Changed.Before(e.Written) {
		t.Errorf("written %v, changed %v; want both from %v", e.Written, e.Changed, start)
	}
}

// TestTouchDoesntHoldTimes checks a same-size truncation of a file with
// uncommitted writes counts as a write, so a later write still moves its
// times, where times held for the Commit would win over it (#407).
func TestTouchDoesntHoldTimes(t *testing.T) {
	s := newServer()
	fsys := newWriteFS(t, s, t.TempDir())
	ctx := t.Context()
	h, err := fsys.OpenWrite(ctx, 3, false)
	if err != nil {
		t.Fatal(err)
	}
	mustWrite(t, h, "x", 0)
	time.Sleep(20 * time.Millisecond)
	touched := time.Now()
	e, err := fsys.Touch(ctx, 3)
	if err != nil {
		t.Fatal(err)
	}
	if e.Written.Before(touched) || e.Changed.Before(touched) {
		t.Errorf("Touch gave written %v, changed %v; want both from %v", e.Written, e.Changed, touched)
	}
	time.Sleep(20 * time.Millisecond)
	wrote := time.Now()
	mustWrite(t, h, "y", 1)
	if e, err = fsys.GetInfo(ctx, 3); err != nil {
		t.Fatal(err)
	}
	if e.Written.Before(wrote) || e.Changed.Before(wrote) {
		t.Errorf("after a later write: written %v, changed %v; want both from %v", e.Written, e.Changed, wrote)
	}
	_ = h.Close()
}

// TestCopiesSavedInOneSecond saves two copies beside one file within a
// second, the time their names give: a Conflicted copy each for two versions
// of the file, or a Recovered copy each for what a crash left of them. Both
// are saved, under names of their own.
func TestCopiesSavedInOneSecond(t *testing.T) {
	root := t.TempDir()
	d, err := work.OpenDir(root)
	if err != nil {
		t.Fatal(err)
	}
	if err := d.SetKey(make([]byte, work.KeyLength)); err != nil {
		t.Fatal(err)
	}
	for gen, content := range []string{"older", "newer"} {
		c, _ := d.AcquireAt(3, uint64(gen+1))
		if err := c.Fill(work.State{Generation: uint64(gen + 1), Path: []string{"Docs", "a.txt"}}, nil); err != nil {
			t.Fatal(err)
		}
		// The next version's open leaves it, as it has nothing unsaved yet.
		d.Renew(3, uint64(gen+2))
		if _, err := c.WriteAt(t.Context(), []byte(content), 0); err != nil {
			t.Fatal(err)
		}
	}
	d.Close()

	s := newServer()
	fsys := newWriteFS(t, s, root)
	if err := fsys.Recover(t.Context()); err != nil {
		t.Fatal(err)
	}
	first, _ := s.named(2, "a (test-host's unsaved changes 2026-12-03 090507).txt")
	second, _ := s.named(2, "a (test-host's unsaved changes 2026-12-03 090508).txt")
	if got := []string{first, second}; !slices.Contains(got, "older") || !slices.Contains(got, "newer") {
		t.Errorf("the Recovered copies have %q, want both versions' changes", got)
	}
	if left, _, err := d.Leftovers(t.Context()); err != nil || len(left) != 0 {
		t.Errorf("leftovers after recovery: %+v, %v", left, err)
	}
}

// lose is a call whose reply is lost, by its kind, made first if landed.
// Nothing it says is recorded. Its error is session.ErrConnectionLost,
// unless err is set.
type lose struct {
	kind   string
	landed bool
	err    error
}

// losing makes fsys's calls through s, losing the replies to the calls in
// order, and returns those not lost yet.
func losing(fsys *FS, s *server, order ...lose) (left func() []lose) {
	var mu sync.Mutex
	fsys.call = &interceptor{s, func(ctx context.Context, m *flarefsv1.ClientMessage) (bool, error) {
		mu.Lock()
		defer mu.Unlock()
		if len(order) == 0 || session.CallKind(m) != order[0].kind {
			return false, nil
		}
		l := order[0]
		if l.landed {
			_, _ = s.Call(session.WithRecord(ctx, nil), m)
		}
		order = order[1:]
		return true, cmp.Or(l.err, session.ErrConnectionLost)
	}}
	return func() []lose {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(order)
	}
}

// conflicting opens a.txt through fsys, writes "mine" at its start, and has
// another Session commit it first, so that the next Flush saves a
// Conflicted copy.
func conflicting(t *testing.T, fsys *FS, s *server) vfs.File {
	t.Helper()
	h, err := fsys.OpenWrite(t.Context(), 3, true)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = h.Close() })
	mustWrite(t, h, "mine", 0)
	s.commitElsewhere(3, []byte("theirs"))
	return h
}

// flushUntilSaved flushes h until it says the changes went to a Conflicted
// copy, at most tries times.
func flushUntilSaved(t *testing.T, h vfs.File, tries int) {
	t.Helper()
	for i := range tries {
		err := h.Flush(t.Context())
		if errors.Is(err, vfs.ErrChangedElsewhere) {
			return
		}
		if err == nil {
			t.Fatalf("Flush %d succeeded, as if the changes were in the file", i+1)
		}
	}
	t.Fatalf("not saved in %d Flushes", tries)
}

// wantOneCopy checks that s has one file whose name has what in it, in
// Docs, holding want, and no empty file.
func wantOneCopy(t *testing.T, s *server, what, want string) {
	t.Helper()
	copies := s.copies(what)
	if len(copies) != 1 {
		t.Fatalf("copies %q, want one", copies)
	}
	if got, ok := s.named(2, copies[0]); !ok || got != want {
		t.Errorf("%q holds %q, %v; want %q", copies[0], got, ok, want)
	}
	wantNoEmptyFile(t, s)
}

// wantNoEmptyFile checks that s has no empty file but those it starts with.
func wantNoEmptyFile(t *testing.T, s *server) {
	t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, f := range s.files {
		if id > 3 && !f.folder && len(f.content) == 0 {
			t.Errorf("an empty file %q is left", f.name)
		}
	}
}

// TestConflictedCopySavedOnceThoughRepliesAreLost loses the replies to a
// Conflicted copy's calls, before and after they take effect, and checks
// that the saves that follow leave one whole copy (#629). The clock stands
// still, so each try would make the same name first: only the name kept
// from the try before tells the copy it made from another's.
func TestConflictedCopySavedOnceThoughRepliesAreLost(t *testing.T) {
	tests := []struct {
		name string
		lose []lose
	}{
		{"the CreateFile's, which landed", []lose{{"create_file", true, nil}}},
		{"the CreateFile's, which didn't", []lose{{"create_file", false, nil}}},
		// As when the drop outlasts the reconnect timeout, or no reply
		// comes on a live connection: the save fails, and the next tries
		// again.
		{"the CreateFile's, which landed, and the one sent again", []lose{{"create_file", true, nil}, {"create_file", true, nil}}},
		{"the CreateFile's, which didn't, and the one sent again", []lose{{"create_file", false, nil}, {"create_file", false, nil}}},
		{"the CreateFile's, which landed, and the check's", []lose{{"create_file", true, nil}, {"lookup", false, nil}}},
		// No reply on a live connection, within the reply timeout.
		{"the CreateFile's, which landed, on a live connection", []lose{{"create_file", true, session.ErrNoReply}}},
		{"the CreateFile's, which landed, on a live connection, and the one sent again", []lose{{"create_file", true, session.ErrNoReply}, {"create_file", true, session.ErrNoReply}}},
		{"the CreateFile's, which landed, and the check of its content", []lose{{"create_file", true, nil}, {"get_extents", false, nil}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := newServer()
			fsys := newWriteFS(t, s, t.TempDir())
			left := losing(fsys, s, tt.lose...)
			h := conflicting(t, fsys, s)
			flushUntilSaved(t, h, 3)
			if l := left(); len(l) != 0 {
				t.Errorf("not lost: %v", l)
			}
			wantOneCopy(t, s, "conflicted copy", "mineinal")
		})
	}
}

// TestConflictedCopyAfterARestart loses the reply to a Conflicted copy's
// CreateFile, which landed, and the next one's, and stops the client before
// it finds out. The next start leaves one copy, still a Conflicted copy.
func TestConflictedCopyAfterARestart(t *testing.T) {
	for _, landed := range []bool{true, false} {
		t.Run(fmt.Sprintf("landed %v", landed), func(t *testing.T) {
			s := newServer()
			root := t.TempDir()
			fsys := newWriteFS(t, s, root)
			losing(fsys, s, lose{"create_file", landed, nil}, lose{"create_file", landed, nil})
			h := conflicting(t, fsys, s)
			if err := h.Flush(t.Context()); err == nil || errors.Is(err, vfs.ErrChangedElsewhere) {
				t.Fatalf("Flush = %v, want it to fail unsure", err)
			}
			fsys.work.Close() // as the client stops

			again := newWriteFS(t, s, root)
			if err := again.Recover(t.Context()); err != nil {
				t.Fatal(err)
			}
			wantOneCopy(t, s, " (test-host's ", "mineinal")
			if copies := s.copies("conflicted copy"); len(copies) != 1 {
				t.Errorf("the copy is %q, want it a Conflicted copy as first tried", s.copies(" (test-host's "))
			}
		})
	}
}

// TestRecoveredCopyAfterARestart loses the reply to a Recovered copy's
// CreateFile, and the next one's, so that the start fails to recover the
// changes. The next start leaves one copy.
func TestRecoveredCopyAfterARestart(t *testing.T) {
	for _, landed := range []bool{true, false} {
		t.Run(fmt.Sprintf("landed %v", landed), func(t *testing.T) {
			root := t.TempDir()
			leaveDirty(t, root, nil)
			s := newServer()
			fsys := newWriteFS(t, s, root)
			losing(fsys, s, lose{"create_file", landed, nil}, lose{"create_file", landed, nil})
			if err := fsys.Recover(t.Context()); err != nil {
				t.Fatal(err)
			}
			if got := fsys.CommitStats().Recovered; got != 0 {
				t.Fatalf("%d recovered, though every reply was lost", got)
			}
			fsys.work.Close()

			again := newWriteFS(t, s, root)
			if err := again.Recover(t.Context()); err != nil {
				t.Fatal(err)
			}
			wantOneCopy(t, s, "unsaved changes", "unsaved")
		})
	}
}

// leaveDirty leaves a Working copy of a.txt in root that has "unsaved" in
// it, never committed, as a crash would, with beside as where an earlier
// try was saving it.
func leaveDirty(t *testing.T, root string, beside *work.Beside) {
	t.Helper()
	wd, err := work.OpenDir(root)
	if err != nil {
		t.Fatal(err)
	}
	if err := wd.SetKey(make([]byte, work.KeyLength)); err != nil {
		t.Fatal(err)
	}
	c := wd.Acquire(3)
	if err := c.Fill(work.State{Generation: 1, Path: []string{"Docs", "a.txt"}}, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := c.WriteAt(t.Context(), []byte("unsaved"), 0); err != nil {
		t.Fatal(err)
	}
	if beside != nil {
		if err := c.SetBeside(beside); err != nil {
			t.Fatal(err)
		}
	}
	wd.Close()
}

// TestCopyAtAPathTaken checks what saving a copy does when the path it
// tries first is taken: by its own copy, someone else's with the same
// content, or another file.
func TestCopyAtAPathTaken(t *testing.T) {
	const earlier = "a (test-host's unsaved changes 2026-12-01 120000).txt"
	tests := []struct {
		name string
		// tried says an earlier try used the path, and there is what's
		// at it.
		tried bool
		there string
		// want is the copies left, and checked whether what's there was
		// compared with the copy.
		want    map[string]string
		checked bool
	}{
		{"one a try used, with the same content", true, "unsaved",
			map[string]string{earlier: "unsaved"}, true},
		{"one a try used, with other content", true, "other",
			map[string]string{earlier: "other", recoveredA: "unsaved"}, true},
		{"one a try used, with the same size", true, "unsaveD",
			map[string]string{earlier: "unsaveD", recoveredA: "unsaved"}, true},
		{"one no try used, with the same content", false, "unsaved",
			map[string]string{recoveredA: "unsaved", "a (test-host's unsaved changes 2026-12-03 090508).txt": "unsaved"}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			at := earlier
			var beside *work.Beside
			if tt.tried {
				beside = &work.Beside{Path: []string{"Docs", earlier}, Recovered: true}
			} else {
				at = recoveredA
			}
			leaveDirty(t, root, beside)
			s := newServer()
			s.files[50] = &sfile{parent: 2, name: at, gen: 1}
			s.put(50, []byte(tt.there))
			fsys := newWriteFS(t, s, root)
			// Whether what's at a copy's path is looked up, rather than the
			// file's own, which recovery compares the changes with first.
			var checked atomic.Bool
			fsys.call = &interceptor{s, func(_ context.Context, m *flarefsv1.ClientMessage) (bool, error) {
				if p := m.GetLookup().GetPath(); len(p) > 0 && p[len(p)-1] != "a.txt" {
					checked.Store(true)
				}
				return false, nil
			}}
			if err := fsys.Recover(t.Context()); err != nil {
				t.Fatal(err)
			}
			if got := fsys.CommitStats().Recovered; got != 1 {
				t.Fatalf("%d recovered, want 1", got)
			}
			got := map[string]string{}
			for _, name := range s.copies("unsaved changes") {
				got[name], _ = s.named(2, name)
			}
			if !maps.Equal(got, tt.want) {
				t.Errorf("copies %q, want %q", got, tt.want)
			}
			if checked := checked.Load(); checked != tt.checked {
				t.Errorf("what's there checked %v, want %v", checked, tt.checked)
			}
		})
	}
}

// TestMoreWrittenAfterACopyLanded saves a Conflicted copy whose reply is
// lost, writes more, and saves again: both versions are kept, each whole.
func TestMoreWrittenAfterACopyLanded(t *testing.T) {
	s := newServer()
	fsys := newWriteFS(t, s, t.TempDir())
	losing(fsys, s, lose{"create_file", true, nil}, lose{"create_file", true, nil})
	h := conflicting(t, fsys, s)
	if err := h.Flush(t.Context()); err == nil || errors.Is(err, vfs.ErrChangedElsewhere) {
		t.Fatalf("Flush = %v, want it to fail unsure", err)
	}
	mustWrite(t, h, "MORE", 0)
	flushUntilSaved(t, h, 1)
	got := map[string]string{}
	for _, name := range s.copies("conflicted copy") {
		got[name], _ = s.named(2, name)
	}
	want := map[string]string{conflictedA: "mineinal", "a (test-host's conflicted copy 2026-12-03 090508).txt": "MOREinal"}
	if !maps.Equal(got, want) {
		t.Errorf("copies %q, want %q", got, want)
	}
	wantNoEmptyFile(t, s)
}

// TestCopyRefused has the server refuse to save a copy, for a full Volume
// or as one without CreateFile, however often it's tried: it leaves no copy,
// keeps the changes, and saves them once the server takes them.
func TestCopyRefused(t *testing.T) {
	type refusal struct {
		name    string
		refuse  func(s *server, on bool)
		wantErr error
	}
	refusals := []refusal{
		{"the Volume is full", func(s *server, on bool) {
			s.refuseCreates = map[bool]flarefsv1.Code{true: flarefsv1.Code_CODE_NO_SPACE}[on]
		}, vfs.ErrNoSpace},
		{"the server has no CreateFile", func(s *server, on bool) { s.noCreateFile = on }, nil},
	}
	for _, r := range refusals {
		t.Run(r.name+", a Conflicted copy", func(t *testing.T) {
			s := newServer()
			r.refuse(s, true)
			fsys := newWriteFS(t, s, t.TempDir())
			h := conflicting(t, fsys, s)
			for range 3 {
				err := h.Flush(t.Context())
				if err == nil || errors.Is(err, vfs.ErrChangedElsewhere) || (r.wantErr != nil && !errors.Is(err, r.wantErr)) {
					t.Fatalf("Flush = %v, want it refused", err)
				}
			}
			if copies := s.copies(" (test-host's "); len(copies) != 0 {
				t.Errorf("copies %q", copies)
			}
			if !fsys.work.Current(3).State().Dirty {
				t.Error("the Working copy no longer has the changes")
			}
			s.mu.Lock()
			r.refuse(s, false)
			s.mu.Unlock()
			flushUntilSaved(t, h, 1)
			wantOneCopy(t, s, "conflicted copy", "mineinal")
		})
		t.Run(r.name+", a Recovered copy", func(t *testing.T) {
			root := t.TempDir()
			leaveDirty(t, root, nil)
			s := newServer()
			r.refuse(s, true)
			for range 3 { // as at three starts
				fsys := newWriteFS(t, s, root)
				if err := fsys.Recover(t.Context()); err != nil {
					t.Fatal(err)
				}
				fsys.work.Close()
			}
			if copies := s.copies(" (test-host's "); len(copies) != 0 {
				t.Errorf("copies %q", copies)
			}
			r.refuse(s, false)
			if err := newWriteFS(t, s, root).Recover(t.Context()); err != nil {
				t.Fatal(err)
			}
			wantOneCopy(t, s, "unsaved changes", "unsaved")
		})
	}
}

// TestRememberedCopyInAFolderGone recovers changes an earlier try was saving
// in a folder that has gone since: the copy is saved at the root, under the
// name it was given.
func TestRememberedCopyInAFolderGone(t *testing.T) {
	const name = "a (test-host's unsaved changes 2026-12-01 120000).txt"
	root := t.TempDir()
	leaveDirty(t, root, &work.Beside{Path: []string{"Gone", name}, Recovered: true})
	s := newServer()
	if err := newWriteFS(t, s, root).Recover(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got, ok := s.named(1, name); !ok || got != "unsaved" {
		t.Errorf("the root's %q holds %q, %v", name, got, ok)
	}
	if copies := s.copies(" (test-host's "); len(copies) != 1 {
		t.Errorf("copies %q, want one", copies)
	}
}

// TestConflictedCopyWithAChunkGone has the Volume lose the copy's chunk
// after it was uploaded: the copy is saved, with the chunk uploaded again.
func TestConflictedCopyWithAChunkGone(t *testing.T) {
	s := newServer()
	fsys := newWriteFS(t, s, t.TempDir())
	var once sync.Once
	s.setOnCreate(func(*flarefsv1.CreateFile) error {
		once.Do(func() {
			s.mu.Lock()
			defer s.mu.Unlock()
			s.chunks = map[[32]byte][]byte{} // as garbage collection might
		})
		return nil
	})
	h := conflicting(t, fsys, s)
	flushUntilSaved(t, h, 1)
	wantOneCopy(t, s, "conflicted copy", "mineinal")
	if n := countOf(s.callKinds(), "create_file"); n != 2 {
		t.Errorf("%d CreateFiles, want 2", n)
	}
}

// TestCopyAtAPathChangedWhileChecked has the file at the path a try used
// change to the copy's content between the check's Lookup and its
// GetExtents, as one moved away and written would: what was at the path
// didn't hold the copy, so it's saved under another name.
func TestCopyAtAPathChangedWhileChecked(t *testing.T) {
	const earlier = "a (test-host's unsaved changes 2026-12-01 120000).txt"
	root := t.TempDir()
	leaveDirty(t, root, &work.Beside{Path: []string{"Docs", earlier}, Recovered: true})
	s := newServer()
	s.files[50] = &sfile{parent: 2, name: earlier, gen: 1}
	s.put(50, []byte("unsaveX"))
	fsys := newWriteFS(t, s, root)
	var once sync.Once
	fsys.call = &interceptor{s, func(_ context.Context, m *flarefsv1.ClientMessage) (bool, error) {
		if m.GetGetExtents().GetId() == 50 {
			once.Do(func() { s.commitElsewhere(50, []byte("unsaved")) })
		}
		return false, nil
	}}
	if err := fsys.Recover(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got, ok := s.named(2, recoveredA); !ok || got != "unsaved" {
		t.Errorf("%q holds %q, %v: want the copy saved under the next name", recoveredA, got, ok)
	}
}

// errPastReconnect is a call's error once the reconnect timeout has passed.
var errPastReconnect = fmt.Errorf("the reconnect timeout has passed: %w", session.ErrDisconnected)

// wantSavedInTheFile checks that s has want in a.txt, and no Conflicted copy.
func wantSavedInTheFile(t *testing.T, s *server, want string) {
	t.Helper()
	if got, _ := s.content(3); got != want {
		t.Errorf("the file has %q, want %q", got, want)
	}
	if copies := s.copies("conflicted copy"); len(copies) > 0 {
		t.Errorf("Conflicted copies %q", copies)
	}
}

// TestNextSaveAfterALostReply loses the reply to a Commit that landed, in
// each way the triage of #605 found, and checks that the save after it goes
// to the file, not to a Conflicted copy that blames another machine.
func TestNextSaveAfterALostReply(t *testing.T) {
	tests := []struct {
		name string
		// held has the Commit sent alongside its uploads (ADR 0021).
		held bool
		lose []lose
		// unsure says the first save fails, as whether it landed isn't
		// known yet.
		unsure bool
	}{
		{"plain, a short drop", false, []lose{{"commit", true, nil}}, false},
		{"held, a short drop", true, []lose{{"commit", true, nil}}, false},
		{"plain, a drop longer than the reconnect timeout", false, []lose{{"commit", true, nil}, {"get_extents", false, errPastReconnect}}, true},
		{"held, a drop longer than the reconnect timeout", true, []lose{{"commit", true, nil}, {"get_extents", false, errPastReconnect}}, true},
		{"plain, no reply on a live connection", false, []lose{{"commit", true, session.ErrNoReply}}, true},
		{"held, no reply on a live connection", true, []lose{{"commit", true, session.ErrNoReply}}, true},
		{"two in a row", false, []lose{{"commit", true, session.ErrNoReply}, {"commit", true, session.ErrNoReply}}, true},
		{"the check's, too, which a reconnect answers", false, []lose{{"commit", true, nil}, {"get_extents", false, nil}}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := newServer()
			var opts []func(*Options)
			if tt.held {
				opts = append(opts, holding)
			}
			fsys := newWriteFS(t, s, t.TempDir(), opts...)
			left := losing(fsys, s, tt.lose...)
			h, err := fsys.OpenWrite(t.Context(), 3, true)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = h.Close() }()
			mustWrite(t, h, "mine", 0)
			err = h.Flush(t.Context())
			if tt.unsure != (err != nil) {
				t.Errorf("the first save = %v, want it to fail: %v", err, tt.unsure)
			}
			if tt.name == "two in a row" {
				mustWrite(t, h, "!", 8)
				if err := h.Flush(t.Context()); err == nil {
					t.Error("the second save succeeded, though its reply was lost")
				}
			}
			if l := left(); len(l) != 0 {
				t.Fatalf("not lost: %v", l)
			}
			mustWrite(t, h, "more", 9)
			if err := h.Flush(t.Context()); err != nil {
				t.Fatalf("the next save = %v", err)
			}
			want := "mineinal"
			if tt.name == "two in a row" {
				want += "!"
			} else {
				want += "\x00"
			}
			wantSavedInTheFile(t, s, want+"more")
			if _, err := h.ReadAt(t.Context(), make([]byte, 4), 0); err != nil {
				t.Errorf("a read through the open = %v", err)
			}
		})
	}
}

// TestSaveWhoseConnectionFailsOnceRecorded fails a Commit's call just after
// its answer is recorded, with another Session's save behind it or without.
// The Commit landed, so the save isn't tried again, which would make a
// Conflicted copy of what the file already had, and the next goes on from it.
func TestSaveWhoseConnectionFailsOnceRecorded(t *testing.T) {
	for _, held := range []bool{false, true} {
		for _, lost := range []error{session.ErrConnectionLost, session.ErrNoReply} {
			for _, changed := range []bool{false, true} {
				t.Run(fmt.Sprintf("held=%t, %v, changed elsewhere=%t", held, lost, changed), func(t *testing.T) {
					s := newServer()
					var opts []func(*Options)
					if held {
						opts = append(opts, holding)
					}
					fsys := newWriteFS(t, s, t.TempDir(), opts...)
					failed := false
					fsys.call = &interceptor{s, func(ctx context.Context, m *flarefsv1.ClientMessage) (bool, error) {
						if m.GetCommit() == nil || failed {
							return false, nil
						}
						failed = true
						if _, err := s.Call(ctx, m); err != nil {
							return true, err
						}
						if changed {
							s.commitElsewhere(3, []byte("theirs"))
						}
						return true, lost
					}}
					h, err := fsys.OpenWrite(t.Context(), 3, true)
					if err != nil {
						t.Fatal(err)
					}
					defer func() { _ = h.Close() }()
					mustWrite(t, h, "mine", 0)
					if err := h.Flush(t.Context()); err != nil {
						t.Fatalf("the save = %v, though it landed", err)
					}
					if changed {
						wantSavedInTheFile(t, s, "theirs")
						return
					}
					mustWrite(t, h, "more", 8)
					if err := h.Flush(t.Context()); err != nil {
						t.Fatalf("the next save = %v", err)
					}
					wantSavedInTheFile(t, s, "mineinalmore")
				})
			}
		}
	}
}

// TestDoubtOnceTheGenerationIsKnown leaves a save in doubt, though the Working
// copy has gone on to its Generation: its answer is recorded only once its call
// has failed for want of one, as when the two race. The file is then opened to
// write, or written through a view, which finds out that the save landed. So
// the next save goes on from it, and another Session's save meanwhile doesn't
// make a Conflicted copy of what the file already had.
func TestDoubtOnceTheGenerationIsKnown(t *testing.T) {
	for _, view := range []bool{false, true} {
		for _, changed := range []bool{false, true} {
			t.Run(fmt.Sprintf("through a view=%t, changed elsewhere=%t", view, changed), func(t *testing.T) {
				s := newServer()
				fsys := newWriteFS(t, s, t.TempDir())
				var record func()
				fsys.call = &interceptor{s, func(ctx context.Context, m *flarefsv1.ClientMessage) (bool, error) {
					if m.GetCommit() == nil || record != nil {
						return false, nil
					}
					reply, err := s.Call(session.WithRecord(ctx, nil), m)
					if err != nil {
						return true, err
					}
					record = func() { session.Record(ctx, reply) }
					return true, session.ErrNoReply
				}}
				_, first := mustOpen(t, fsys, classicWrite)
				mustWrite(t, first, "mine", 0)
				if err := first.Cleanup(t.Context(), false); err == nil {
					t.Fatal("the save succeeded, though it had no answer")
				}
				record()
				h := first
				if view {
					first.(*handle).leaveIfMovedOn(t.Context())
				} else {
					_, h = mustOpen(t, fsys, classicWrite)
				}
				if v, _ := h.(*handle).copy.View(); v.Dirty {
					t.Error("not found out that the save landed")
				}
				if changed {
					theirs(s, fsys)
				} else {
					mustWrite(t, h, "more", 8)
				}
				if err := h.Flush(t.Context()); err != nil {
					t.Fatalf("the next save = %v", err)
				}
				want := "mineinalmore"
				if changed {
					want = "theirs!!"
				}
				wantSavedInTheFile(t, s, want)
				if err := first.Close(); err != nil {
					t.Error(err)
				}
				if h != first {
					if err := h.Close(); err != nil {
						t.Error(err)
					}
				}
			})
		}
	}
}

// TestLandedSaveCheckedTwice loses a Commit's answer, and then the connection
// just as the check that it landed is answered. Another Session saves the file
// before the check is sent again, which then finds that one's content. The
// Commit had landed all the same.
func TestLandedSaveCheckedTwice(t *testing.T) {
	s := newServer()
	fsys := newWriteFS(t, s, t.TempDir())
	commits, checks := 0, 0
	fsys.call = &interceptor{s, func(ctx context.Context, m *flarefsv1.ClientMessage) (bool, error) {
		switch {
		case m.GetCommit() != nil && commits == 0:
			commits++
			if _, err := s.Call(session.WithRecord(ctx, nil), m); err != nil {
				return true, err
			}
			return true, session.ErrConnectionLost
		case m.GetGetExtents() != nil && commits == 1 && checks == 0:
			// As Session.Call does, which sends a call that only reads again.
			checks++
			if _, err := s.Call(ctx, m); err != nil {
				return true, err
			}
			s.commitElsewhere(3, []byte("theirs"))
		}
		return false, nil
	}}
	h, err := fsys.OpenWrite(t.Context(), 3, true)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = h.Close() }()
	mustWrite(t, h, "mine", 0)
	if err := h.Flush(t.Context()); err != nil {
		t.Fatalf("the save = %v, though it landed", err)
	}
	if checks != 1 {
		t.Errorf("%d checks, want 1", checks)
	}
	wantSavedInTheFile(t, s, "theirs")
}

// newerCopies gives the files a CreateFile makes a high Generation, so that
// one taken for the original's would show.
type newerCopies struct{ *server }

func (n newerCopies) Call(ctx context.Context, m *flarefsv1.ClientMessage) (*flarefsv1.Reply, error) {
	if m.GetCreateFile() == nil {
		return n.server.Call(ctx, m)
	}
	reply, err := n.server.Call(session.WithRecord(ctx, nil), m)
	if err != nil {
		return nil, err
	}
	reply.GetCreateFile().Generation = 100
	session.Record(ctx, reply)
	return reply, nil
}

// TestACopyBesideLeavesTheOriginalsVersion saves a Conflicted and a Recovered
// copy while the original is open here: its Working copy stays on its own
// Generation.
func TestACopyBesideLeavesTheOriginalsVersion(t *testing.T) {
	t.Run("a Conflicted copy", func(t *testing.T) {
		s := newServer()
		fsys := newWriteFS(t, s, t.TempDir())
		fsys.call = newerCopies{s}
		h := conflicting(t, fsys, s)
		flushUntilSaved(t, h, 1)
		wantOneCopy(t, s, "conflicted copy", "mineinal")
		if got := h.(*handle).copy.Generation(); got != 1 {
			t.Errorf("the original's Working copy is on Generation %d, want 1", got)
		}
	})
	t.Run("a Recovered copy", func(t *testing.T) {
		root := t.TempDir()
		leaveDirty(t, root, nil)
		crashed, err := work.OpenDir(root)
		if err != nil {
			t.Fatal(err)
		}
		defer crashed.Close()
		if err := crashed.SetKey(make([]byte, work.KeyLength)); err != nil {
			t.Fatal(err)
		}
		s := newServer()
		fsys := newWriteFS(t, s, t.TempDir())
		fsys.call = newerCopies{s}
		h, err := fsys.OpenRead(t.Context(), 3)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = h.Close() }()
		if err := fsys.recoverCrashed(t.Context(), crashed); err != nil {
			t.Fatal(err)
		}
		wantOneCopy(t, s, "unsaved changes", "unsaved")
		if got := h.(*handle).copy.Generation(); got != 1 {
			t.Errorf("the original's Working copy is on Generation %d, want 1", got)
		}
	})
}

// landsLater loses the reply to the next Commit, which hasn't landed yet,
// and the check of whether it did, and keeps it to land later.
type landsLater struct {
	*server
	mu   sync.Mutex
	held *flarefsv1.ClientMessage
	// checks counts the GetExtents left to lose.
	checks int
}

func (l *landsLater) Call(ctx context.Context, m *flarefsv1.ClientMessage) (*flarefsv1.Reply, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	switch {
	case m.GetCommit() != nil && l.held == nil:
		l.held = m
		return nil, session.ErrConnectionLost
	case m.GetGetExtents() != nil && l.checks > 0:
		l.checks--
		return nil, errPastReconnect
	}
	return l.server.Call(ctx, m)
}

// land lands the Commit kept.
func (l *landsLater) land(t *testing.T) {
	t.Helper()
	l.mu.Lock()
	defer l.mu.Unlock()
	if _, err := l.server.Call(session.WithRecord(t.Context(), nil), l.held); err != nil {
		t.Fatal(err)
	}
}

// TestCommitInDoubtSettled has a Commit in doubt settled by what follows:
// it lands after the client has asked, or another machine changes the file
// after it, which still makes a Conflicted copy.
func TestCommitInDoubtSettled(t *testing.T) {
	tests := []struct {
		name string
		// then runs after the first save fails.
		then          func(t *testing.T, l *landsLater)
		wantConflict  bool
		want, wantCpy string
	}{
		{"it lands after the client asked", func(t *testing.T, l *landsLater) { l.land(t) }, false, "mineinal\x00more", ""},
		{"it lands, then another machine changes the file", func(t *testing.T, l *landsLater) {
			l.land(t)
			l.commitElsewhere(3, []byte("theirs"))
		}, true, "theirs", "mineinal\x00more"},
		{"it never lands, and another machine changes the file", func(t *testing.T, l *landsLater) {
			l.commitElsewhere(3, []byte("theirs"))
		}, true, "theirs", "mineinal\x00more"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := newServer()
			fsys := newWriteFS(t, s, t.TempDir())
			l := &landsLater{server: s, checks: 1}
			fsys.call = l
			h, err := fsys.OpenWrite(t.Context(), 3, true)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = h.Close() }()
			mustWrite(t, h, "mine", 0)
			if err := h.Flush(t.Context()); err == nil {
				t.Fatal("the first save succeeded, though whether it landed isn't known")
			}
			tt.then(t, l)
			mustWrite(t, h, "more", 9)
			err = h.Flush(t.Context())
			if tt.wantConflict != errors.Is(err, vfs.ErrChangedElsewhere) || !tt.wantConflict && err != nil {
				t.Fatalf("the next save = %v, want a Conflicted copy: %v", err, tt.wantConflict)
			}
			if got, _ := s.content(3); got != tt.want {
				t.Errorf("the file has %q, want %q", got, tt.want)
			}
			if !tt.wantConflict {
				wantSavedInTheFile(t, s, tt.want)
				return
			}
			wantOneCopy(t, s, "conflicted copy", tt.wantCpy)
		})
	}
}

// TestOpenAfterAFailedCloseSettlesTheDoubt fails a save at close, as whether
// it landed isn't known, and opens the file for writing again: the open
// finds that the save landed, and its first write works.
func TestOpenAfterAFailedCloseSettlesTheDoubt(t *testing.T) {
	tests := []struct {
		name string
		lose []lose
	}{
		{"it landed", []lose{{"commit", true, session.ErrNoReply}}},
		{"it didn't land", []lose{{"commit", false, session.ErrNoReply}}},
		// The save settles it instead.
		{"it landed, and the open can't check", []lose{{"commit", true, session.ErrNoReply}, {"get_extents", false, errPastReconnect}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := newServer()
			fsys := newWriteFS(t, s, t.TempDir())
			losing(fsys, s, tt.lose...)
			h, err := fsys.OpenWrite(t.Context(), 3, true)
			if err != nil {
				t.Fatal(err)
			}
			mustWrite(t, h, "mine", 0)
			if err := h.Flush(t.Context()); err == nil {
				t.Fatal("the save at close succeeded, though its reply was lost")
			}
			if err := h.Close(); err != nil {
				t.Fatal(err)
			}
			again, err := fsys.OpenWrite(t.Context(), 3, true)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = again.Close() }()
			if _, err := again.WriteAt(t.Context(), []byte("more"), 8); err != nil {
				t.Fatalf("the first write after the open = %v", err)
			}
			if err := again.Flush(t.Context()); err != nil {
				t.Fatalf("the next save = %v", err)
			}
			wantSavedInTheFile(t, s, "mineinalmore")
		})
	}
}

// TestSettledSaveCountedOnce checks the Volume's free space once a save
// whose reply was lost is found to have landed: its growth counts once, in
// the Used space the server gives.
func TestSettledSaveCountedOnce(t *testing.T) {
	s := newServer()
	fsys := newWriteFS(t, s, t.TempDir())
	fsys.SetUsage(session.Usage{Limited: true, Size: 1000, Used: 8})
	losing(fsys, s, lose{"commit", true, session.ErrNoReply})
	h, err := fsys.OpenWrite(t.Context(), 3, true)
	if err != nil {
		t.Fatal(err)
	}
	mustWrite(t, h, "and twelve more", 8)
	if err := h.Flush(t.Context()); err == nil {
		t.Fatal("the save succeeded, though its reply was lost")
	}
	_ = h.Close()
	// The server counts what landed.
	fsys.SetUsage(session.Usage{Limited: true, Size: 1000, Used: 23})
	again, err := fsys.OpenWrite(t.Context(), 3, true)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = again.Close() }()
	if got := fsys.Space().Free; got != 1000-23 {
		t.Errorf("free space %d, want %d", got, 1000-23)
	}
}

// TestRecoveryComparesWithTheFile leaves a Working copy with changes, and
// checks what the next start does with it: nothing, if the file already
// holds them, and a Recovered copy otherwise.
func TestRecoveryComparesWithTheFile(t *testing.T) {
	tests := []struct {
		name string
		// file sets the file's content, or removes it if nil.
		file          []byte
		wantRecovered bool
	}{
		{"the file holds the same", []byte("unsaved"), false},
		{"the file differs", []byte("original"), true},
		{"the file is gone", nil, true},
		// After a Rollback, as its ID can name another file (ADR 0027).
		{"the file holds the same, at another path", []byte("unsaved"), true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			leaveDirty(t, root, nil)
			s := newServer()
			fsys := newWriteFS(t, s, root)
			if tt.file == nil {
				s.mu.Lock()
				delete(s.files, 3)
				s.mu.Unlock()
			} else {
				s.commitElsewhere(3, tt.file)
			}
			if strings.HasSuffix(tt.name, "at another path") {
				s.mu.Lock()
				s.files[3].name = "b.txt"
				s.mu.Unlock()
				fsys.Stale(3)
				fsys.StaleFolder([]string{"Docs"})
			}
			if err := fsys.Recover(t.Context()); err != nil {
				t.Fatal(err)
			}
			if got := len(s.copies("unsaved changes")); got != map[bool]int{true: 1, false: 0}[tt.wantRecovered] {
				t.Errorf("%d Recovered copies, want one: %v", got, tt.wantRecovered)
			}
			if got := fsys.CommitStats().Recovered; got != map[bool]uint64{true: 1, false: 0}[tt.wantRecovered] {
				t.Errorf("%d recovered", got)
			}
			if left, _, err := fsys.work.Leftovers(t.Context()); err != nil || len(left) != 0 {
				t.Errorf("leftovers after recovery: %+v, %v", left, err)
			}
		})
	}
}

// TestSettledOnOpenSendsTheTimesHeld holds times on a Working copy after a
// save whose reply was lost, with nothing written since, and opens the file
// for writing: the open finds the save landed, and sends the times, which no
// Commit will carry now.
func TestSettledOnOpenSendsTheTimesHeld(t *testing.T) {
	s := newServer()
	fsys := newWriteFS(t, s, t.TempDir())
	losing(fsys, s, lose{"commit", true, session.ErrNoReply})
	h, err := fsys.OpenWrite(t.Context(), 3, true)
	if err != nil {
		t.Fatal(err)
	}
	mustWrite(t, h, "mine", 0)
	if err := h.Flush(t.Context()); err == nil {
		t.Fatal("the save succeeded, though its reply was lost")
	}
	written := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	if _, err := fsys.SetInfo(t.Context(), 3, vfs.Info{Written: &written}); err != nil {
		t.Fatal(err)
	}
	_ = h.Close()
	again, err := fsys.OpenWrite(t.Context(), 3, true)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = again.Close() }()
	if _, got, _ := s.timesOf(3); got != written.UnixNano() {
		t.Errorf("the file was written at %v, want %v", time.Unix(0, got).UTC(), written)
	}
	wantSavedInTheFile(t, s, "mineinal")
}
