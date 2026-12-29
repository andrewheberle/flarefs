package volume

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	flarefsv1 "github.com/andrewheberle/flarefs/client/internal/gen/flarefs/v1"
	"github.com/andrewheberle/flarefs/client/internal/meta"
	"github.com/andrewheberle/flarefs/client/internal/session"
	"github.com/andrewheberle/flarefs/client/internal/vfs"
)

const (
	testReadOnly = uint32(0x1)
	testHidden   = uint32(0x2)
	testSystem   = uint32(0x4)
)

// flaky is the server, failing the next fail SetInfos, whether or not they
// wait for the reply. Each call goes to on first, if it isn't nil.
type flaky struct {
	*server
	fail int
	on   func(*flarefsv1.ClientMessage) error
}

var errSetInfo = errors.New("the SetInfo failed")

func (f *flaky) refuse(m *flarefsv1.ClientMessage) error {
	if f.on != nil {
		if err := f.on(m); err != nil {
			return err
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if session.CallKind(m) == "set_info" && f.fail > 0 {
		f.fail--
		return errSetInfo
	}
	return nil
}

func (f *flaky) Call(ctx context.Context, m *flarefsv1.ClientMessage) (*flarefsv1.Reply, error) {
	if err := f.refuse(m); err != nil {
		return nil, err
	}
	return f.server.Call(ctx, m)
}

func (f *flaky) Send(ctx context.Context, m *flarefsv1.ClientMessage) (func(context.Context) (*flarefsv1.Reply, error), error) {
	if err := f.refuse(m); err != nil {
		return nil, err
	}
	return f.server.Send(ctx, m)
}

// older makes s a server that doesn't apply a Commit's attributes.
func (s *server) older() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ignoreAttributes = true
}

// setAttributes sets a file's attributes from another Session, which this one
// hasn't been told of.
func (s *server) setAttributes(id uint64, attributes uint32) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.files[id].attributes = attributes
}

// waitsFor waits until a goroutine of t's is waiting in the Copy's method for a
// Commit, or another of its calls that Commits wait for, to end. It fails if
// done, which has room for the goroutine's result, gets that first.
func waitsFor(t *testing.T, method string, done chan error) {
	t.Helper()
	test, _, _ := strings.Cut(t.Name(), "/")
	waiting := regexp.MustCompile(`sync\.\(\*Mutex\)\.Lock\(.*\n.*\n.*/work\.\(\*Copy\)\.` + method + `\(`)
	buf := make([]byte, 1<<22)
	for deadline := time.Now().Add(30 * time.Second); ; time.Sleep(time.Millisecond) {
		for g := range strings.SplitSeq(string(buf[:runtime.Stack(buf, true)]), "\n\n") {
			if waiting.MatchString(g) && strings.Contains(g, "."+test+".") {
				return
			}
		}
		if len(done) > 0 {
			t.Errorf("it didn't wait in %s", method)
			return
		}
		if time.Now().After(deadline) {
			t.Errorf("nothing waits in %s", method)
			return
		}
	}
}

// overwriting opens a.txt, overwrites it as hidden and writes "new" to it, with
// nothing saved yet.
func overwriting(t *testing.T) (*flaky, *FS, vfs.Handle) {
	t.Helper()
	s := &flaky{server: newServer()}
	fsys := newWriteFS(t, s.server, t.TempDir())
	fsys.call = s
	_, h := mustOpen(t, fsys, classicWrite)
	if _, err := h.Overwrite(t.Context(), false, testHidden); err != nil {
		t.Fatal(err)
	}
	mustWrite(t, h, "new", 0)
	return s, fsys, h
}

func (s *server) mustHave(t *testing.T, content string, gen uint64, attributes uint32) {
	t.Helper()
	if got, g := s.content(3); got != content || g != gen || s.attributesOf(3) != attributes {
		t.Errorf("the server has %q at Generation %d, attributes %#x: want %q, %d, %#x", got, g, s.attributesOf(3), content, gen, attributes)
	}
}

// TestAttributesSetBeforeTheCommitReachTheServer checks that attributes a
// program sets on an overwritten file go to the server at once, so that it's
// told if that fails and they outlive this machine, and that the Commit doesn't
// undo them.
func TestAttributesSetBeforeTheCommitReachTheServer(t *testing.T) {
	for _, tt := range []struct {
		name    string
		older   bool
		fail    int
		at      uint32 // the server's before the Commit
		want    uint32 // and after it
		wantErr error
	}{
		{"set", false, 0, testReadOnly, testReadOnly | archive, nil},
		{"set, then an older server", true, 0, testReadOnly, testReadOnly | archive, nil},
		{"refused", false, 1, 0, testHidden | archive, errSetInfo},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s, fsys, h := overwriting(t)
			s.fail = tt.fail
			attributes := testReadOnly
			e, err := fsys.SetInfo(t.Context(), 3, vfs.Info{Attributes: &attributes})
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("SetInfo = %v, want %v", err, tt.wantErr)
			}
			if err == nil && (e.Attributes != testReadOnly || e.Size != 3) {
				t.Errorf("SetInfo gives %+v", e)
			}
			s.mustHave(t, "original", 1, tt.at)
			if tt.older {
				s.older()
			}
			if err := h.Cleanup(t.Context(), false); err != nil {
				t.Fatal(err)
			}
			s.mustHave(t, "new", 2, tt.want)
		})
	}
}

// TestAttributesSetDuringTheCommitWaitForIt checks that attributes set while
// an overwrite's Commit runs are sent after it, which would undo them if it
// landed later, and that the program that set them is told if that fails.
func TestAttributesSetDuringTheCommitWaitForIt(t *testing.T) {
	for _, wantErr := range []error{nil, errSetInfo} {
		s, fsys, h := overwriting(t)
		set := make(chan error, 1)
		s.onUpload = func() {
			if wantErr != nil {
				s.fail = 1
			}
			go func() {
				attributes := testReadOnly
				_, err := fsys.SetInfo(t.Context(), 3, vfs.Info{Attributes: &attributes})
				set <- err
			}()
			waitsFor(t, "SetAttributes", set)
		}
		if err := h.Cleanup(t.Context(), false); err != nil {
			t.Fatal(err)
		}
		if err := <-set; !errors.Is(err, wantErr) {
			t.Errorf("SetInfo = %v, want %v", err, wantErr)
		}
		want := testReadOnly
		if wantErr != nil {
			want = testHidden | archive
		}
		s.mustHave(t, "new", 2, want)
	}
}

// TestUnconfirmedAttributesAreSentAgain checks that an overwrite's attributes
// that an older server didn't take with the Commit, and that couldn't be sent
// after it, are kept until they are.
func TestUnconfirmedAttributesAreSentAgain(t *testing.T) {
	for _, tt := range []struct {
		name  string
		again func(t *testing.T, fsys *FS, h vfs.Handle)
	}{
		{"by the next flush", func(t *testing.T, _ *FS, h vfs.Handle) {
			if err := h.Flush(t.Context()); err != nil {
				t.Error(err)
			}
		}},
		{"by the next save", func(t *testing.T, _ *FS, h vfs.Handle) {
			mustWrite(t, h, "new", 0)
			if err := h.Flush(t.Context()); err != nil {
				t.Error(err)
			}
		}},
		{"by the last close", func(t *testing.T, _ *FS, h vfs.Handle) {
			if err := h.Cleanup(t.Context(), false); err != nil {
				t.Error(err)
			}
		}},
		{"by a reconnect, with the file closed", func(t *testing.T, fsys *FS, h vfs.Handle) {
			s := fsys.call.(*flaky)
			s.mu.Lock()
			s.fail = 1
			s.mu.Unlock()
			if err := h.Cleanup(t.Context(), false); err != nil {
				t.Errorf("Cleanup = %v, though the content is saved", err)
			}
			if _, _, handles := s.counts(); handles != 0 {
				t.Errorf("%d Handles left after Cleanup", handles)
			}
			if err := h.Close(); err != nil {
				t.Error(err)
			}
			fsys.Reconnected(true)
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s, fsys, h := overwriting(t)
			s.older()
			s.fail = 1
			if err := h.Flush(t.Context()); err != nil {
				t.Fatalf("Flush = %v, though the content is saved", err)
			}
			s.mustHave(t, "new", 2, archive)
			tt.again(t, fsys, h)
			for deadline := time.Now().Add(5 * time.Second); s.attributesOf(3) != testHidden|archive; time.Sleep(time.Millisecond) {
				if time.Now().After(deadline) {
					t.Fatalf("the server has attributes %#x", s.attributesOf(3))
				}
			}
			if got, _ := s.content(3); got != "new" {
				t.Errorf("the server has %q", got)
			}
			// Once they're there, nothing sends them again.
			s.setAttributes(3, testSystem)
			fsys.Reconnected(true)
			if err := errors.Join(h.Flush(t.Context()), h.Close()); err != nil {
				t.Error(err)
			}
			time.Sleep(10 * time.Millisecond)
			if got := s.attributesOf(3); got != testSystem {
				t.Errorf("attributes set since are now %#x", got)
			}
		})
	}
}

// TestUnconfirmedAttributesGiveWay checks that attributes something else set
// since an overwrite aren't replaced by the overwrite's when it isn't known
// that the Commit applied them.
func TestUnconfirmedAttributesGiveWay(t *testing.T) {
	losingCommit := func(s *flaky, then func()) {
		done := false
		s.on = func(m *flarefsv1.ClientMessage) error {
			if done || session.CallKind(m) != "commit" {
				return nil
			}
			done = true
			_, _ = s.server.Call(session.WithRecord(context.Background(), nil), m)
			then()
			return session.ErrConnectionLost
		}
	}
	t.Run("a lost reply", func(t *testing.T) {
		s, _, h := overwriting(t)
		losingCommit(s, func() { s.setAttributes(3, testSystem) })
		if err := h.Cleanup(t.Context(), false); err != nil {
			t.Fatal(err)
		}
		s.mustHave(t, "new", 2, testSystem)
	})
	t.Run("a lost reply, nothing set since", func(t *testing.T) {
		s, _, h := overwriting(t)
		losingCommit(s, func() {})
		if err := h.Cleanup(t.Context(), false); err != nil {
			t.Fatal(err)
		}
		s.mustHave(t, "new", 2, testHidden|archive)
		if kinds := s.callKinds(); slices.Contains(kinds, "set_info") {
			t.Errorf("calls %q: the attributes were there already", kinds)
		}
	})
	t.Run("a lost reply, on an older server", func(t *testing.T) {
		s, _, h := overwriting(t)
		s.older()
		losingCommit(s, func() { s.setAttributes(3, testSystem) })
		if err := h.Cleanup(t.Context(), false); err != nil {
			t.Fatal(err)
		}
		s.mustHave(t, "new", 2, testSystem)
	})
	t.Run("an older server, set before the Commit", func(t *testing.T) {
		s, _, h := overwriting(t)
		s.older()
		s.setAttributes(3, testSystem)
		if err := h.Cleanup(t.Context(), false); err != nil {
			t.Fatal(err)
		}
		s.mustHave(t, "new", 2, testSystem|archive)
	})
	t.Run("an older server, set before they're sent again", func(t *testing.T) {
		s, _, h := overwriting(t)
		s.older()
		s.fail = 1
		if err := h.Flush(t.Context()); err != nil {
			t.Fatalf("Flush = %v, though the content is saved", err)
		}
		s.setAttributes(3, testSystem)
		if err := h.Cleanup(t.Context(), false); err != nil {
			t.Fatal(err)
		}
		s.mustHave(t, "new", 2, testSystem)
	})
	t.Run("set by a program here before they're sent again", func(t *testing.T) {
		s, fsys, h := overwriting(t)
		s.older()
		s.fail = 1
		if err := h.Flush(t.Context()); err != nil {
			t.Fatalf("Flush = %v, though the content is saved", err)
		}
		// What the file had before the overwrite, so only knowing that it was
		// set again tells.
		attributes := uint32(0)
		if _, err := fsys.SetInfo(t.Context(), 3, vfs.Info{Attributes: &attributes}); err != nil {
			t.Fatal(err)
		}
		if err := h.Cleanup(t.Context(), false); err != nil {
			t.Fatal(err)
		}
		s.mustHave(t, "new", 2, 0)
	})
	for _, wrote := range []string{"", "newer"} {
		t.Run("a save in doubt, then wrote "+wrote, func(t *testing.T) {
			s, _, h := overwriting(t)
			lost := false
			s.on = func(m *flarefsv1.ClientMessage) error {
				switch kind := session.CallKind(m); {
				case kind == "commit" && !lost:
					lost = true
					_, _ = s.server.Call(session.WithRecord(context.Background(), nil), m)
					return session.ErrConnectionLost
				case kind == "get_extents" && lost:
					s.on = nil
					return errPastReconnect
				}
				return nil
			}
			if err := h.Flush(t.Context()); err == nil {
				t.Fatal("the save succeeded, though its reply was lost")
			}
			s.setAttributes(3, testSystem)
			content, gen, attributes := "new", uint64(2), testSystem
			if wrote != "" {
				mustWrite(t, h, wrote, 0)
				content, gen, attributes = wrote, 3, testSystem|archive
			}
			if err := h.Cleanup(t.Context(), false); err != nil {
				t.Fatal(err)
			}
			s.mustHave(t, content, gen, attributes)
		})
	}
}

// TestUnconfirmedAttributesOfAGoneFile checks that attributes kept for a file
// that has gone are forgotten, and fail no save.
func TestUnconfirmedAttributesOfAGoneFile(t *testing.T) {
	s, fsys, h := overwriting(t)
	s.older()
	s.fail = 1
	if err := h.Flush(t.Context()); err != nil {
		t.Fatalf("Flush = %v, though the content is saved", err)
	}
	s.mu.Lock()
	delete(s.files, 3)
	s.mu.Unlock()
	fsys.Apply([]*flarefsv1.Change{{Id: 3, Parent: 2, Kind: flarefsv1.ChangeKind_CHANGE_KIND_UNLINKED}})
	if err := h.Flush(t.Context()); err != nil {
		t.Errorf("Flush = %v", err)
	}
}

// TestAttributesSetElsewhereAfterAProgramHere checks that once a program's
// attributes are on the server, the Commit doesn't put them back over those
// another Session sets later.
func TestAttributesSetElsewhereAfterAProgramHere(t *testing.T) {
	s, fsys, h := overwriting(t)
	attributes := testReadOnly
	if _, err := fsys.SetInfo(t.Context(), 3, vfs.Info{Attributes: &attributes}); err != nil {
		t.Fatal(err)
	}
	s.setAttributes(3, testSystem)
	if err := h.Cleanup(t.Context(), false); err != nil {
		t.Fatal(err)
	}
	s.mustHave(t, "new", 2, testSystem|archive)
}

// TestAttributesSetWithASaveInDoubt checks that attributes a program sets while
// an overwrite's Commit is in doubt outlast it, and give way to those another
// Session sets after them, whether or not the Commit landed.
func TestAttributesSetWithASaveInDoubt(t *testing.T) {
	for _, landed := range []bool{false, true} {
		for _, elsewhere := range []bool{false, true} {
			t.Run(fmt.Sprintf("landed=%t, set elsewhere=%t", landed, elsewhere), func(t *testing.T) {
				s, fsys, h := overwriting(t)
				losing(fsys, s.server, lose{"commit", landed, nil}, lose{"get_extents", false, errPastReconnect})
				if err := h.Flush(t.Context()); err == nil {
					t.Fatal("the save succeeded, though its reply was lost")
				}
				attributes := testReadOnly
				if _, err := fsys.SetInfo(t.Context(), 3, vfs.Info{Attributes: &attributes}); err != nil {
					t.Fatal(err)
				}
				if elsewhere {
					attributes = testSystem
					s.setAttributes(3, attributes)
				}
				if err := h.Cleanup(t.Context(), false); err != nil {
					t.Fatal(err)
				}
				if !landed {
					attributes |= archive
				}
				s.mustHave(t, "new", 2, attributes)
			})
		}
	}
}

// TestOverwrittenAgainDuringAnUnconfirmedSave checks that an overwrite's
// attributes aren't sent once a later overwrite's are in the file.
func TestOverwrittenAgainDuringAnUnconfirmedSave(t *testing.T) {
	s, fsys, h := overwriting(t)
	var again vfs.Handle
	s.onUpload = func() {
		if again != nil {
			return
		}
		_, again = mustOpen(t, fsys, classicWrite)
		if _, err := again.Overwrite(t.Context(), false, 0); err != nil {
			t.Error(err)
		}
		s.older()
	}
	s.fail = 1
	if err := h.Flush(t.Context()); err != nil {
		t.Fatal(err)
	}
	s.mu.Lock()
	s.fail, s.ignoreAttributes = 0, false
	s.mu.Unlock()
	if err := errors.Join(again.Cleanup(t.Context(), false), h.Cleanup(t.Context(), false)); err != nil {
		t.Fatal(err)
	}
	s.mustHave(t, "", 3, archive)
}

// TestPushAfterAttributesAreSentAgain checks that the answer to attributes sent
// again doesn't replace what a push that came after it put in the cache.
func TestPushAfterAttributesAreSentAgain(t *testing.T) {
	s, fsys, h := overwriting(t)
	s.older()
	s.fail = 1
	if err := errors.Join(h.Flush(t.Context()), h.Close()); err != nil {
		t.Fatal(err)
	}
	fsys.call = &pushing{s, func() {
		s.commitElsewhere(3, []byte("newer elsewhere"))
		s.mu.Lock()
		e := s.entry(3)
		s.mu.Unlock()
		fsys.Apply([]*flarefsv1.Change{{Id: 3, Parent: 2, Kind: flarefsv1.ChangeKind_CHANGE_KIND_CONTENT, Entry: e}})
	}}
	fsys.confirmAllAttributes(t.Context())
	if e, err := fsys.GetInfo(t.Context(), 3); err != nil || e.Generation != 3 || e.Size != 15 {
		t.Errorf("GetInfo = %+v, %v, want what was pushed", e, err)
	}
}

// pushing is the server, with push called after the answer to a SetInfo sent
// without waiting has been read, and before the sender goes on.
type pushing struct {
	*flaky
	push func()
}

func (p *pushing) Send(ctx context.Context, m *flarefsv1.ClientMessage) (func(context.Context) (*flarefsv1.Reply, error), error) {
	wait, err := p.flaky.Send(ctx, m)
	if err != nil || session.CallKind(m) != "set_info" {
		return wait, err
	}
	return func(ctx context.Context) (*flarefsv1.Reply, error) {
		r, err := wait(ctx)
		p.push()
		return r, err
	}, nil
}

// TestAttributesSetWithASaveInDoubtArentKept checks that attributes a program
// set while a save was in doubt are done with once another open finds that it
// landed: a later save doesn't put them back over another Session's.
func TestAttributesSetWithASaveInDoubtArentKept(t *testing.T) {
	s, fsys, h := overwriting(t)
	losing(fsys, s.server, lose{"commit", true, nil}, lose{"get_extents", false, errPastReconnect})
	if err := h.Flush(t.Context()); err == nil {
		t.Fatal("the save succeeded, though its reply was lost")
	}
	attributes := testReadOnly
	if _, err := fsys.SetInfo(t.Context(), 3, vfs.Info{Attributes: &attributes}); err != nil {
		t.Fatal(err)
	}
	c := h.(*handle).copy
	if ok, err := fsys.settleDoubts(t.Context(), 3, 2, c); !ok || err != nil {
		t.Fatalf("settleDoubts = %t, %v", ok, err)
	}
	if a := c.State().Attributes; a != nil {
		t.Errorf("%+v still held", a)
	}
	s.setAttributes(3, testHidden) // the overwrite's own
	s.mu.Lock()
	e := s.entry(3)
	s.mu.Unlock()
	fsys.Apply([]*flarefsv1.Change{{Id: 3, Parent: 2, Kind: flarefsv1.ChangeKind_CHANGE_KIND_INFO, Entry: e}})
	mustWrite(t, h, "newer", 0)
	if e, err := fsys.GetInfo(t.Context(), 3); err != nil || e.Attributes != testHidden {
		t.Errorf("GetInfo = %+v, %v, want the other Session's attributes", e, err)
	}
	if err := h.Cleanup(t.Context(), false); err != nil {
		t.Fatal(err)
	}
	s.mustHave(t, "newer", 3, testHidden|archive)
}

// connecting is the server on a connection that isn't up yet: a call waits for
// it, and one sent without waiting fails, as a Session's do.
type connecting struct {
	*flaky
	up chan struct{}
}

func (c *connecting) Call(ctx context.Context, m *flarefsv1.ClientMessage) (*flarefsv1.Reply, error) {
	select {
	case <-c.up:
		return c.flaky.Call(ctx, m)
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (c *connecting) Send(ctx context.Context, m *flarefsv1.ClientMessage) (func(context.Context) (*flarefsv1.Reply, error), error) {
	select {
	case <-c.up:
		return c.flaky.Send(ctx, m)
	default:
		return nil, session.ErrDisconnected
	}
}

// TestAttributesSentAgainOnceTheConnectionIsUp checks that a reconnect sends
// the attributes kept even if that starts before calls can be sent, as the
// Session says it has reconnected first.
func TestAttributesSentAgainOnceTheConnectionIsUp(t *testing.T) {
	s, fsys, h := overwriting(t)
	s.older()
	s.fail = 1
	if err := errors.Join(h.Flush(t.Context()), h.Close()); err != nil {
		t.Fatal(err)
	}
	conn := &connecting{s, make(chan struct{})}
	fsys.call = conn
	fsys.Reconnected(true)
	time.Sleep(20 * time.Millisecond) // for it to have tried
	close(conn.up)
	for deadline := time.Now().Add(5 * time.Second); s.attributesOf(3) != testHidden|archive; time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("the server has attributes %#x", s.attributesOf(3))
		}
	}
}

// TestChangeTimeOutlastsAttributes checks that a change time a program sets
// stays, though the server stamps its own on a SetInfo that gives none: one set
// with attributes during an overwrite's Commit, and one the Commit took before
// the overwrite's attributes were sent again.
func TestChangeTimeOutlastsAttributes(t *testing.T) {
	want := time.Unix(1_700_000_000, 0)
	check := func(t *testing.T, s *flaky) {
		t.Helper()
		s.mu.Lock()
		defer s.mu.Unlock()
		if got := s.files[3].changed; got != want.UnixNano() {
			t.Errorf("the change time is %v, want %v", time.Unix(0, got), want)
		}
	}
	t.Run("set during the Commit", func(t *testing.T) {
		s, fsys, h := overwriting(t)
		set := make(chan error, 1)
		s.onUpload = func() {
			go func() {
				attributes := testReadOnly
				_, err := fsys.SetInfo(t.Context(), 3, vfs.Info{Attributes: &attributes, Changed: &want})
				set <- err
			}()
			waitsFor(t, "SetAttributes", set)
		}
		s.on = func(m *flarefsv1.ClientMessage) error {
			if si := m.GetSetInfo(); si != nil && si.Attributes != nil {
				time.Sleep(20 * time.Millisecond) // to land last
			}
			return nil
		}
		if err := errors.Join(h.Cleanup(t.Context(), false), <-set); err != nil {
			t.Fatal(err)
		}
		s.mustHave(t, "new", 2, testReadOnly)
		check(t, s)
	})
	t.Run("sent again after the Commit", func(t *testing.T) {
		s, fsys, h := overwriting(t)
		s.older()
		if _, err := fsys.SetInfo(t.Context(), 3, vfs.Info{Changed: &want}); err != nil {
			t.Fatal(err)
		}
		if err := h.Cleanup(t.Context(), false); err != nil {
			t.Fatal(err)
		}
		s.mustHave(t, "new", 2, testHidden|archive)
		check(t, s)
	})
}

// TestUnconfirmedAttributesOfAFileDeletedHere checks that attributes kept for a
// file go with it when it's deleted here.
func TestUnconfirmedAttributesOfAFileDeletedHere(t *testing.T) {
	s, fsys, h := overwriting(t)
	s.older()
	s.fail = 1
	if err := errors.Join(h.Flush(t.Context()), h.Close()); err != nil {
		t.Fatal(err)
	}
	if fsys.unconfirmed.of(3) == nil {
		t.Fatal("no attributes kept")
	}
	if err := fsys.Unlink(t.Context(), 2, "a.txt", false); err != nil {
		t.Fatal(err)
	}
	if a := fsys.unconfirmed.of(3); a != nil {
		t.Errorf("%+v still kept", a)
	}
}

// TestUnconfirmedAttributesAreKeptThroughAFailure checks that attributes kept
// for a file are still there after something that would have sent or replaced
// them fails, and are sent once it can be done.
func TestUnconfirmedAttributesAreKeptThroughAFailure(t *testing.T) {
	refuse := func(s *flaky, kind string) {
		s.on = func(m *flarefsv1.ClientMessage) error {
			if session.CallKind(m) == kind {
				return errRefused
			}
			return nil
		}
	}
	for _, tt := range []struct {
		name string
		try  func(t *testing.T, s *flaky, fsys *FS, h vfs.Handle)
	}{
		{"looking up the file", func(t *testing.T, s *flaky, _ *FS, h vfs.Handle) {
			refuse(s, "lookup")
			if err := h.Flush(t.Context()); err != nil {
				t.Errorf("Flush = %v, though the content is saved", err)
			}
		}},
		{"another file has its name", func(t *testing.T, s *flaky, _ *FS, h vfs.Handle) {
			s.mu.Lock()
			f, other := s.files[3], *s.files[3]
			f.name = "moved.txt"
			s.files[99] = &other
			s.mu.Unlock()
			if err := h.Flush(t.Context()); err != nil {
				t.Errorf("Flush = %v, though the content is saved", err)
			}
			if got := s.attributesOf(99); got != archive {
				t.Errorf("the other file has attributes %#x", got)
			}
			s.mu.Lock()
			f.name = other.name
			delete(s.files, 99)
			s.mu.Unlock()
		}},
		{"a program sets others", func(t *testing.T, s *flaky, fsys *FS, _ vfs.Handle) {
			refuse(s, "set_info")
			attributes := testReadOnly
			if _, err := fsys.SetInfo(t.Context(), 3, vfs.Info{Attributes: &attributes}); !errors.Is(err, errRefused) {
				t.Errorf("SetInfo = %v, want %v", err, errRefused)
			}
		}},
		{"another overwrite", func(t *testing.T, s *flaky, _ *FS, h vfs.Handle) {
			refuse(s, "open")
			if _, err := h.Overwrite(t.Context(), false, testReadOnly); !errors.Is(err, errRefused) {
				t.Errorf("Overwrite = %v, want %v", err, errRefused)
			}
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s, fsys, h := overwriting(t)
			s.older()
			s.fail = 1
			if err := h.Flush(t.Context()); err != nil {
				t.Fatalf("Flush = %v, though the content is saved", err)
			}
			tt.try(t, s, fsys, h)
			s.mustHave(t, "new", 2, archive)
			s.on = nil
			if err := h.Cleanup(t.Context(), false); err != nil {
				t.Fatal(err)
			}
			s.mustHave(t, "new", 2, testHidden|archive)
		})
	}
}

var errRefused = errors.New("refused")

// TestOverwrittenAgainWithAttributesKept checks that a later overwrite's
// attributes replace those kept from an earlier one.
func TestOverwrittenAgainWithAttributesKept(t *testing.T) {
	s, fsys, h := overwriting(t)
	s.older()
	s.fail = 1
	if err := h.Flush(t.Context()); err != nil {
		t.Fatalf("Flush = %v, though the content is saved", err)
	}
	s.mu.Lock()
	s.ignoreAttributes = false
	s.mu.Unlock()
	if _, err := h.Overwrite(t.Context(), false, testSystem); err != nil {
		t.Fatal(err)
	}
	if a := fsys.unconfirmed.of(3); a != nil {
		t.Errorf("%+v still kept", a)
	}
	if err := h.Cleanup(t.Context(), false); err != nil {
		t.Fatal(err)
	}
	s.mustHave(t, "", 3, testSystem|archive)
}

// TestOverwriteOfANewerGeneration checks that an overwrite of a file that the
// cache already has at a later Generation than the open's is made on the
// server, as its Commit would go to a Conflicted copy.
func TestOverwriteOfANewerGeneration(t *testing.T) {
	s := newServer()
	fsys := newWriteFS(t, s, t.TempDir())
	_, h := mustOpen(t, fsys, classicWrite)
	s.commitElsewhere(3, []byte("theirs"))
	s.mu.Lock()
	e := s.entry(3)
	s.mu.Unlock()
	fsys.Updated(meta.EntryOf(e))
	if _, err := h.Overwrite(t.Context(), false, testHidden); err != nil {
		t.Fatal(err)
	}
	s.mustHave(t, "", 3, testHidden)
	mustWrite(t, h, "new", 0)
	if err := h.Cleanup(t.Context(), false); err != nil {
		t.Fatal(err)
	}
	s.mustHave(t, "new", 4, testHidden|archive)
}

// answering is the server, with then called after a program's SetInfo has reached
// it, before the program is told.
type answering struct {
	*flaky
	then func()
}

func (a *answering) Call(ctx context.Context, m *flarefsv1.ClientMessage) (*flarefsv1.Reply, error) {
	r, err := a.flaky.Call(ctx, m)
	if session.CallKind(m) == "set_info" {
		a.then()
	}
	return r, err
}

// TestAttributesSetAsASaveInDoubtIsSettled checks that an open that finds that
// an overwrite's save had landed doesn't send its attributes over those that a
// program is setting meanwhile, which here are the ones from before it.
func TestAttributesSetAsASaveInDoubtIsSettled(t *testing.T) {
	s, fsys, h := overwriting(t)
	lost := false
	s.on = func(m *flarefsv1.ClientMessage) error {
		switch kind := session.CallKind(m); {
		case kind == "commit" && !lost:
			lost = true
			_, _ = s.server.Call(session.WithRecord(context.Background(), nil), m)
			return session.ErrConnectionLost
		case kind == "get_extents" && lost:
			s.on = nil
			return errPastReconnect
		}
		return nil
	}
	if err := h.Flush(t.Context()); err == nil {
		t.Fatal("the save succeeded, though its reply was lost")
	}
	s.mustHave(t, "new", 2, testHidden|archive)
	opened := make(chan error, 1)
	fsys.call = &answering{s, func() {
		go func() {
			_, again, err := fsys.Open(t.Context(), classicWrite)
			if err == nil {
				err = again.Close()
			}
			opened <- err
		}()
		waitsFor(t, "Settle", opened)
	}}
	attributes := uint32(0)
	if _, err := fsys.SetInfo(t.Context(), 3, vfs.Info{Attributes: &attributes}); err != nil {
		t.Fatal(err)
	}
	if err := <-opened; err != nil {
		t.Fatal(err)
	}
	if err := h.Cleanup(t.Context(), false); err != nil {
		t.Fatal(err)
	}
	s.mustHave(t, "new", 2, 0)
}

// TestFlushWithAttributesKeptWhileDisconnected checks that a flush with nothing
// to save doesn't wait for a reconnect to send attributes kept for the file,
// even if finding the file's path takes a call.
func TestFlushWithAttributesKeptWhileDisconnected(t *testing.T) {
	s, fsys, h := overwriting(t)
	s.older()
	s.fail = 1
	if err := h.Flush(t.Context()); err != nil {
		t.Fatalf("Flush = %v, though the content is saved", err)
	}
	// Another Session renamed it, so finding its path lists the folder.
	s.mu.Lock()
	s.files[3].name = "renamed.txt"
	s.mu.Unlock()
	fsys.Apply([]*flarefsv1.Change{{Id: 3, Parent: 2, Kind: flarefsv1.ChangeKind_CHANGE_KIND_RENAMED_TO}})
	conn := &connecting{s, make(chan struct{})}
	fsys.call = conn
	before := len(s.callKinds())
	if err := h.Flush(t.Context()); err != nil {
		t.Errorf("Flush = %v, though the content is saved", err)
	}
	// The cache's calls, which would wait, get straight through here.
	if kinds := s.callKinds()[before:]; len(kinds) > 0 {
		t.Errorf("calls %q while disconnected", kinds)
	}
	close(conn.up)
	// Nor if the connection goes as the folder is listed.
	listed := false
	s.on = func(m *flarefsv1.ClientMessage) error {
		if session.CallKind(m) == "read_dir" {
			listed = true
			return session.ErrConnectionLost
		}
		return nil
	}
	if err := h.Flush(t.Context()); err != nil {
		t.Errorf("Flush = %v, though the content is saved", err)
	}
	if kinds := s.callKinds()[before:]; !listed || len(kinds) > 0 {
		t.Errorf("listed %t, then calls %q", listed, kinds)
	}
	s.on = nil
	if err := h.Flush(t.Context()); err != nil {
		t.Errorf("Flush = %v, though the content is saved", err)
	}
	s.mustHave(t, "new", 2, testHidden|archive)
}
