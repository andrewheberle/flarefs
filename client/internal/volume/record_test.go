package volume

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	flarefsv1 "github.com/andrewheberle/flarefs/client/internal/gen/flarefs/v1"
	"github.com/andrewheberle/flarefs/client/internal/session"
	"github.com/andrewheberle/flarefs/client/internal/vfs"
)

// pushedBehind is the server, with a push that arrives right behind the
// reply to a call of a kind: after the reply is recorded, and before the
// call returns. Calls can come at once, as a push starts a refresh of a file
// open here in the background, so each callback is claimed under mu and run
// without it.
type pushedBehind struct {
	*server
	kind string

	mu sync.Mutex
	// push reports whether it pushed. Until it has, it's tried behind each
	// reply of the kind. Any changes it applies go through server.applyPush, so
	// not while a reply is being recorded.
	push func() bool
	// next, if set, runs before the call after the push.
	next func()
}

// arm sets the push, and next, if not nil, to run before the call after it.
func (p *pushedBehind) arm(push func() bool, next func()) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.push, p.next = push, next
}

// pending reports whether the push hasn't been made, and takes next if it
// hasn't run.
func (p *pushedBehind) pending() (push bool, next func()) {
	p.mu.Lock()
	defer p.mu.Unlock()
	next, p.next = p.next, nil
	return p.push != nil, next
}

func (p *pushedBehind) Call(ctx context.Context, m *flarefsv1.ClientMessage) (*flarefsv1.Reply, error) {
	p.mu.Lock()
	var next func()
	if p.push == nil {
		next, p.next = p.next, nil
	}
	p.mu.Unlock()
	if next != nil {
		next()
	}
	reply, err := p.server.Call(ctx, m)
	if err != nil || session.CallKind(m) != p.kind {
		return reply, err
	}
	p.mu.Lock()
	push := p.push
	p.push = nil
	p.mu.Unlock()
	if push != nil && !push() {
		p.mu.Lock()
		if p.push == nil {
			p.push = push
		}
		p.mu.Unlock()
	}
	return reply, err
}

// idOf returns the ID of the file or folder at path on the server.
func (s *server) idOf(t *testing.T, path ...string) uint64 {
	t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	id, ok := s.find(path)
	if !ok {
		t.Fatalf("the server has no %v", path)
	}
	return id
}

// infoElsewhere is another Session's change to the attributes of the file
// or folder at path, and returns the push of it.
func (s *server) infoElsewhere(t *testing.T, attributes uint32, path ...string) []*flarefsv1.Change {
	t.Helper()
	id := s.idOf(t, path...)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.files[id].attributes = attributes
	return []*flarefsv1.Change{{Id: id, Parent: s.files[id].parent, Kind: flarefsv1.ChangeKind_CHANGE_KIND_INFO, Entry: s.entry(id)}}
}

// TestPushBehindAReplyWins has another Session change what each call
// changed, with the push arriving right behind the call's reply. The caches
// must end with the push, as the newer (#611).
func TestPushBehindAReplyWins(t *testing.T) {
	const theirs = 0x22
	all := vfs.Access{Read: true, Write: true, Delete: true}
	open := func(t *testing.T, v *Volume, d vfs.Disposition, name string) (vfs.Handle, error) {
		t.Helper()
		_, h, err := v.Open(t.Context(), vfs.OpenRequest{Path: []string{"Docs", name}, Disposition: d, Want: vfs.WantFile, Access: all, Share: all})
		if err == nil {
			t.Cleanup(func() { _ = h.Close() })
		}
		return h, err
	}
	docs := func(t *testing.T, v *Volume) uint64 { t.Helper(); return find(t, v, "Docs").ID }
	aTxt := func(t *testing.T, v *Volume) uint64 { t.Helper(); return find(t, v, "Docs", "a.txt").ID }
	// conflicted has a save go to a Conflicted copy.
	conflicted := func(t *testing.T, v *Volume, s *server) func() error {
		h, err := v.OpenWrite(t.Context(), aTxt(t, v), true)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = h.Close() })
		mustWrite(t, h, "mine", 0)
		s.commitElsewhere(3, []byte("theirs"))
		return func() error {
			if err := h.Flush(t.Context()); !errors.Is(err, vfs.ErrChangedElsewhere) {
				return fmt.Errorf("Flush = %w, want vfs.ErrChangedElsewhere", err)
			}
			return nil
		}
	}
	tests := []struct {
		name string
		// kind is the call the push arrives behind.
		kind string
		// path is where the file or folder the push is about ends.
		path []string
		// call returns what makes the call, once anything it needs is
		// done.
		call func(t *testing.T, v *Volume, s *server) func() error
	}{
		{"open for writing", "open", []string{"Docs", "a.txt"}, func(t *testing.T, v *Volume, _ *server) func() error {
			id := aTxt(t, v)
			return func() error {
				h, err := v.OpenWrite(t.Context(), id, true)
				if err == nil {
					t.Cleanup(func() { _ = h.Close() })
				}
				return err
			}
		}},
		{"create", "open", []string{"Docs", "new.txt"}, func(t *testing.T, v *Volume, _ *server) func() error {
			id := docs(t, v)
			return func() error {
				_, h, err := v.Create(t.Context(), id, "new.txt", vfs.CreateOptions{Read: true})
				if err == nil {
					t.Cleanup(func() { _ = h.Close() })
				}
				return err
			}
		}},
		{"make a folder", "open", []string{"Docs", "New"}, func(t *testing.T, v *Volume, _ *server) func() error {
			id := docs(t, v)
			return func() error { _, err := v.Mkdir(t.Context(), id, "New"); return err }
		}},
		{"classic open", "open", []string{"Docs", "a.txt"}, func(t *testing.T, v *Volume, _ *server) func() error {
			return func() error { _, err := open(t, v, vfs.DispositionOpen, "a.txt"); return err }
		}},
		{"classic create", "open", []string{"Docs", "new.txt"}, func(t *testing.T, v *Volume, _ *server) func() error {
			return func() error { _, err := open(t, v, vfs.DispositionCreate, "new.txt"); return err }
		}},
		{"classic overwrite", "open", []string{"Docs", "a.txt"}, func(t *testing.T, v *Volume, _ *server) func() error {
			return func() error { _, err := open(t, v, vfs.DispositionOverwrite, "a.txt"); return err }
		}},
		{"overwrite through an open", "open", []string{"Docs", "a.txt"}, func(t *testing.T, v *Volume, _ *server) func() error {
			h, err := open(t, v, vfs.DispositionOpen, "a.txt")
			if err != nil {
				t.Fatal(err)
			}
			return func() error { _, err := h.Overwrite(t.Context(), false, 0); return err }
		}},
		{"set attributes", "set_info", []string{"Docs", "a.txt"}, func(t *testing.T, v *Volume, _ *server) func() error {
			id, mine := aTxt(t, v), uint32(1)
			return func() error { _, err := v.SetInfo(t.Context(), id, vfs.Info{Attributes: &mine}); return err }
		}},
		{"mark for deletion", "set_delete", []string{"Docs", "a.txt"}, func(t *testing.T, v *Volume, _ *server) func() error {
			h, err := open(t, v, vfs.DispositionOpen, "a.txt")
			if err != nil {
				t.Fatal(err)
			}
			return func() error { _, err := h.SetDelete(t.Context(), true); return err }
		}},
		{"classic rename", "rename", []string{"Docs", "b.txt"}, func(t *testing.T, v *Volume, _ *server) func() error {
			h, err := open(t, v, vfs.DispositionOpen, "a.txt")
			if err != nil {
				t.Fatal(err)
			}
			return func() error { _, err := h.Rename(t.Context(), []string{"Docs", "b.txt"}, false); return err }
		}},
		{"rename", "posix_rename", []string{"Docs", "b.txt"}, func(t *testing.T, v *Volume, _ *server) func() error {
			id := docs(t, v)
			return func() error { _, err := v.Rename(t.Context(), id, "a.txt", id, "b.txt"); return err }
		}},
		{"save", "commit", []string{"Docs", "a.txt"}, func(t *testing.T, v *Volume, _ *server) func() error {
			h, err := v.OpenWrite(t.Context(), aTxt(t, v), true)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = h.Close() })
			mustWrite(t, h, "mine", 0)
			return func() error { return h.Flush(t.Context()) }
		}},
		{"save a Conflicted copy", "create_file", []string{"Docs", conflictedA}, conflicted},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := newServer()
			c := &pushedBehind{server: s, kind: tt.kind}
			v := testVolumeOn(t, c, s, t.TempDir())
			id := docs(t, v)
			call := tt.call(t, v, s)
			if _, err := v.ReadDir(t.Context(), id); err != nil {
				t.Fatal(err)
			}
			push := func() bool {
				s.mu.Lock()
				_, ok := s.find(tt.path)
				s.mu.Unlock()
				if ok {
					s.applyPush(v, s.infoElsewhere(t, theirs, tt.path...)...)
				}
				return ok
			}
			// Checked before the next call, whose reply has the push's
			// attributes too.
			check := func() {
				if e := find(t, v, tt.path...); e.Attributes != theirs {
					t.Errorf("the cache has attributes %#x, want the push's %#x", e.Attributes, theirs)
				}
			}
			c.arm(push, check)
			if err := call(); err != nil {
				t.Fatal(err)
			}
			pushing, next := c.pending()
			if pushing {
				t.Fatalf("no %s call was made", tt.kind)
			}
			if next != nil {
				next()
			}
		})
	}
}

// TestPushedNameBehindARemovalStays has another Session give a name to a new
// file right after this one removed what had it.
func TestPushedNameBehindARemovalStays(t *testing.T) {
	s := newServer()
	c := &pushedBehind{server: s, kind: "unlink"}
	v := testVolumeOn(t, c, s, t.TempDir())
	docs := find(t, v, "Docs").ID
	if _, err := v.ReadDir(t.Context(), docs); err != nil {
		t.Fatal(err)
	}
	c.arm(func() bool {
		s.mu.Lock()
		s.files[50] = &sfile{parent: 2, name: "a.txt", gen: 1}
		e := s.entry(50)
		s.mu.Unlock()
		s.applyPush(v, &flarefsv1.Change{Id: 50, Parent: 2, Kind: flarefsv1.ChangeKind_CHANGE_KIND_CREATED, Entry: e})
		return true
	}, nil)
	if err := v.Unlink(t.Context(), docs, "a.txt", false); err != nil {
		t.Fatal(err)
	}
	entries, err := v.ReadDir(t.Context(), docs)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(entries, func(e vfs.Entry) bool { return e.Name == "a.txt" }) {
		t.Errorf("the listing has no a.txt: %v", entries)
	}
}

// TestFolderRemovedElsewhereBehindItsCreateGoes has another Session remove a
// folder right after this one made it.
func TestFolderRemovedElsewhereBehindItsCreateGoes(t *testing.T) {
	s := newServer()
	c := &pushedBehind{server: s, kind: "open"}
	v := testVolumeOn(t, c, s, t.TempDir())
	docs := find(t, v, "Docs").ID
	if _, err := v.ReadDir(t.Context(), docs); err != nil {
		t.Fatal(err)
	}
	c.arm(func() bool {
		id := s.idOf(t, "Docs", "New")
		s.mu.Lock()
		delete(s.files, id)
		s.mu.Unlock()
		s.applyPush(v, &flarefsv1.Change{Id: id, Parent: 2, Kind: flarefsv1.ChangeKind_CHANGE_KIND_UNLINKED})
		return true
	}, nil)
	if _, err := v.Mkdir(t.Context(), docs, "New"); err != nil {
		t.Fatal(err)
	}
	entries, err := v.ReadDir(t.Context(), docs)
	if err != nil {
		t.Fatal(err)
	}
	if slices.ContainsFunc(entries, func(e vfs.Entry) bool { return e.Name == "New" }) {
		t.Errorf("the listing still has the folder: %v", entries)
	}
}

// TestCommitBehindASaveIsRead has another Session commit a file right after
// this one did. Reads must give its content, before and after a reconnect
// that keeps the caches (ADR 0048). With the reply lost, the client finds
// that its own landed from GetExtents, and the other's push is behind that.
func TestCommitBehindASaveIsRead(t *testing.T) {
	for _, tt := range []struct {
		name string
		kind string
		lost bool
	}{
		{"the reply arrives", "commit", false},
		{"the reply is lost", "get_extents", true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ctx := t.Context()
			s := newServer()
			c := &pushedBehind{server: s, kind: tt.kind}
			v := testVolumeOn(t, c, s, t.TempDir())
			v.cur.Load().fs.holdsCommits = func() bool { return true }
			id := find(t, v, "Docs", "a.txt").ID
			h, err := v.OpenWrite(ctx, id, false)
			if err != nil {
				t.Fatal(err)
			}
			if err := h.Truncate(ctx, 0); err != nil {
				t.Fatal(err)
			}
			mustWrite(t, h, "mine", 0)
			if tt.lost {
				s.mu.Lock()
				s.loseHeld = landedThenLost
				s.mu.Unlock()
			}
			pushed := make(chan struct{})
			c.arm(func() bool {
				defer close(pushed)
				s.commitElsewhere(3, []byte("theirs, newer"))
				s.applyPush(v, s.contentChange(3))
				return true
			}, nil)
			// The open is told that another machine changed the file.
			_ = h.Flush(ctx)
			_ = h.Close()
			if pushing, _ := c.pending(); pushing {
				t.Fatalf("no %s call was made", tt.kind)
			}
			// It can be behind the GetExtents of a prefetch, which the save
			// doesn't wait for.
			<-pushed
			check := func(when string) {
				t.Helper()
				if got := readA(t, v); got != "theirs, newer" {
					t.Errorf("read %q %s, want the other Session's", got, when)
				}
				if e := find(t, v, "Docs", "a.txt"); e.Size != uint64(len("theirs, newer")) {
					t.Errorf("the size is %d %s", e.Size, when)
				}
			}
			check("at once")
			v.Hello(caughtUp("one"))
			v.Reconnected(true)
			check("after a reconnect that caught up")
		})
	}
}

// TestTimesSentEndAsTheServerHasThem sets a file's times without waiting for
// the reply, and has a push of an older change arrive first.
func TestTimesSentEndAsTheServerHasThem(t *testing.T) {
	ctx := t.Context()
	s := newServer()
	hold := make(chan struct{})
	s.holdReplies = hold
	v := testVolume(t, s, t.TempDir())
	id := find(t, v, "Docs", "a.txt").ID
	s.mu.Lock()
	older := s.entry(3)
	s.mu.Unlock()
	older.WrittenNs = time.Unix(100, 0).UnixNano()
	mine := time.Unix(500, 0)
	if _, err := v.SetInfo(ctx, id, vfs.Info{Written: &mine}); err != nil {
		t.Fatal(err)
	}
	written := func() time.Time {
		t.Helper()
		e, err := v.GetInfo(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		return e.Written
	}
	if got := written(); !got.Equal(mine) {
		t.Errorf("written %v before the reply, want %v", got, mine)
	}
	v.Apply([]*flarefsv1.Change{{Id: 3, Parent: 2, Kind: flarefsv1.ChangeKind_CHANGE_KIND_INFO, Entry: older}})
	close(hold)
	for deadline := time.Now().Add(5 * time.Second); !written().Equal(mine); time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("written %v once the reply is in, want %v", written(), mine)
		}
	}
}

// failsSecondSend is a server whose second Send fails, once the first's
// reply has been recorded or skipped, and an older push has arrived.
type failsSecondSend struct {
	*server
	push  func()
	sends atomic.Int32
	reply chan struct{}
	taken chan struct{}
}

func (f *failsSecondSend) Send(ctx context.Context, m *flarefsv1.ClientMessage) (func(context.Context) (*flarefsv1.Reply, error), error) {
	if f.sends.Add(1) > 1 {
		f.push()
		close(f.reply)
		<-f.taken
		return nil, session.ErrDisconnected
	}
	wait, err := f.server.Send(ctx, m)
	if err != nil {
		return nil, err
	}
	return func(ctx context.Context) (*flarefsv1.Reply, error) {
		defer close(f.taken)
		<-f.reply
		return wait(ctx)
	}, nil
}

// TestTimesThatCantBeSentLeaveTheServers sets a file's times twice. The
// first reply is skipped as the second is about to be sent, and then the
// second can't be. The cache mustn't keep what an older push left in it.
func TestTimesThatCantBeSentLeaveTheServers(t *testing.T) {
	ctx := t.Context()
	s := newServer()
	c := &failsSecondSend{server: s, reply: make(chan struct{}), taken: make(chan struct{})}
	v := testVolumeOn(t, c, s, t.TempDir())
	id := find(t, v, "Docs", "a.txt").ID
	s.mu.Lock()
	older := s.entry(3)
	s.mu.Unlock()
	older.WrittenNs = time.Unix(100, 0).UnixNano()
	c.push = func() {
		v.Apply([]*flarefsv1.Change{{Id: 3, Parent: 2, Kind: flarefsv1.ChangeKind_CHANGE_KIND_INFO, Entry: older}})
	}
	first, second := time.Unix(500, 0), time.Unix(600, 0)
	if _, err := v.SetInfo(ctx, id, vfs.Info{Written: &first}); err != nil {
		t.Fatal(err)
	}
	if _, err := v.SetInfo(ctx, id, vfs.Info{Written: &second}); !errors.Is(err, session.ErrDisconnected) {
		t.Fatalf("the second SetInfo = %v, want session.ErrDisconnected", err)
	}
	e, err := v.GetInfo(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if !e.Written.Equal(first) {
		t.Errorf("written %v, want the server's %v", e.Written, first)
	}
}

// TestTimesThatCantBeSentKeepTheCachedEntry sets a file's times while the
// connection is down: the cache goes on answering for the file.
func TestTimesThatCantBeSentKeepTheCachedEntry(t *testing.T) {
	ctx := t.Context()
	s := newServer()
	v := testVolume(t, s, t.TempDir())
	id := find(t, v, "Docs", "a.txt").ID
	s.mu.Lock()
	s.sendErr = session.ErrDisconnected
	s.mu.Unlock()
	written := time.Unix(500, 0)
	if _, err := v.SetInfo(ctx, id, vfs.Info{Written: &written}); !errors.Is(err, session.ErrDisconnected) {
		t.Fatalf("SetInfo = %v, want session.ErrDisconnected", err)
	}
	calls := len(s.callKinds())
	if _, err := v.GetInfo(ctx, id); err != nil {
		t.Fatal(err)
	}
	if got := s.callKinds()[calls:]; len(got) > 0 {
		t.Errorf("asked the server with %v, want the cache's answer", got)
	}
}

// TestSentTimes checks which of several SetInfos of a file's times are
// recorded, by the order of what happens to them.
func TestSentTimes(t *testing.T) {
	var got []string
	record := func(what string) func() { return func() { got = append(got, what) } }
	drop := func(s *sentTime) {
		if s.failed() {
			got = append(got, "drop")
		}
	}
	tests := []struct {
		name string
		do   func(times *sentTimes)
		want []string
	}{
		{"recorded ahead, then answered", func(times *sentTimes) {
			a := times.sending(3)
			a.unanswered(record("ahead"))
			a.answered(record("reply"))
		}, []string{"ahead", "reply"}},
		{"answered before it's recorded ahead", func(times *sentTimes) {
			a := times.sending(3)
			a.answered(record("reply"))
			a.unanswered(record("ahead"))
		}, []string{"reply"}},
		{"another sent before the first is answered", func(times *sentTimes) {
			a, b := times.sending(3), times.sending(3)
			a.answered(record("first"))
			b.answered(record("second"))
		}, []string{"second"}},
		{"another file's", func(times *sentTimes) {
			a := times.sending(3)
			times.sending(4)
			a.answered(record("first"))
		}, []string{"first"}},
		{"no reply after all", func(times *sentTimes) {
			a, b := times.sending(3), times.sending(3)
			drop(b)
			drop(b) // counts once
			a.answered(record("first"))
		}, []string{"first"}},
		{"none, after skipping a reply for it", func(times *sentTimes) {
			a, b := times.sending(3), times.sending(3)
			a.answered(record("first"))
			drop(b)
		}, []string{"drop"}},
		{"none, after skipping a reply, with another to come", func(times *sentTimes) {
			a, b, c := times.sending(3), times.sending(3), times.sending(3)
			a.answered(record("first"))
			drop(b)
			c.answered(record("third"))
		}, []string{"third"}},
		{"none for the last two, after skipping a reply", func(times *sentTimes) {
			a, b, c := times.sending(3), times.sending(3), times.sending(3)
			a.answered(record("first"))
			drop(b)
			drop(c)
		}, []string{"drop"}},
		{"none, with nothing skipped", func(times *sentTimes) {
			drop(times.sending(3))
		}, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got = nil
			tt.do(&sentTimes{})
			if !slices.Equal(got, tt.want) {
				t.Errorf("recorded %v, want %v", got, tt.want)
			}
		})
	}
}
