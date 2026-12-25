package volume

import (
	"cmp"
	"context"
	"slices"
	"sync/atomic"
	"testing"

	flarefsv1 "github.com/andrewheberle/flarefs/client/internal/gen/flarefs/v1"
	"github.com/andrewheberle/flarefs/client/internal/session"
	"github.com/andrewheberle/flarefs/client/internal/vfs"
)

// content is the change that a Commit of the file id logged, as a push or
// a catch-up now has it.
func (s *server) contentChange(id uint64) *flarefsv1.Change {
	s.mu.Lock()
	defer s.mu.Unlock()
	return &flarefsv1.Change{Id: id, Parent: s.files[id].parent, Kind: flarefsv1.ChangeKind_CHANGE_KIND_CONTENT, Entry: s.entry(id)}
}

// caughtUp is a reconnect's Hello that catches up, from the Volume hello
// describes.
func caughtUp(inc string) session.Info {
	return session.Info{Incarnation: []byte(inc), CaughtUp: true}
}

// readA reads a.txt through v from the start.
func readA(t *testing.T, v *Volume) string {
	t.Helper()
	f, err := v.OpenRead(t.Context(), find(t, v, "Docs", "a.txt").ID)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	return readAll(t, f)
}

// TestReconnectKeepsTheCaches checks which calls a path walk and a read
// make after a reconnect: none if it caught up, but for the extents of a
// file it was told had changed (ADR 0048), and all of them again if not.
func TestReconnectKeepsTheCaches(t *testing.T) {
	all := []string{"read_dir", "read_dir", "get_extents"}
	tests := []struct {
		name  string
		hello session.Info
		// changed is whether another Session changed a.txt meanwhile.
		changed bool
		want    []string
	}{
		{"caught up, with nothing changed", caughtUp("one"), false, nil},
		{"caught up on a file changed elsewhere", caughtUp("one"), true, []string{"get_extents"}},
		{"the caches are stale", hello("one"), true, all},
		{"another Incarnation", hello("two"), true, all},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := newServer()
			v := testVolume(t, s, t.TempDir())
			if got := readA(t, v); got != "original" {
				t.Fatalf("read %q", got)
			}
			want := "original"
			if tt.changed {
				want = "theirs"
				s.commitElsewhere(3, []byte(want))
			}
			before := len(s.callKinds())
			v.Hello(tt.hello)
			if tt.hello.CaughtUp && tt.changed {
				v.CatchUp([]*flarefsv1.Change{s.contentChange(3)})
			}
			v.Reconnected(true)
			if got := readA(t, v); got != want {
				t.Errorf("read %q after the reconnect, want %q", got, want)
			}
			made := slices.DeleteFunc(s.callKinds()[before:], func(k string) bool { return !slices.Contains(all, k) })
			if !slices.Equal(made, tt.want) {
				t.Errorf("made %v, want %v", made, tt.want)
			}
		})
	}
}

// losesCommit loses the reply to the next Commit, which lands, as when the
// connection drops just then, and reconnects before the client goes on. The
// call fails with err, or session.ErrConnectionLost.
type losesCommit struct {
	*server
	lose      atomic.Bool
	reconnect func()
	err       error
}

func (l *losesCommit) Call(ctx context.Context, m *flarefsv1.ClientMessage) (*flarefsv1.Reply, error) {
	if m.GetCommit() == nil || !l.lose.CompareAndSwap(true, false) {
		return l.server.Call(ctx, m)
	}
	if _, err := l.server.Call(session.WithRecord(ctx, nil), m); err != nil {
		return nil, err
	}
	l.reconnect()
	return nil, cmp.Or(l.err, session.ErrConnectionLost)
}

// TestCatchUpOnItsOwnCommitLeavesTheOpenWorking replays a Commit of this
// Session's whose reply was lost, which must not be taken for another
// machine's (ADR 0048).
func TestCatchUpOnItsOwnCommitLeavesTheOpenWorking(t *testing.T) {
	ctx := t.Context()
	s := newServer()
	c := &losesCommit{server: s}
	v := testVolumeOn(t, c, s, t.TempDir())
	// So the client asks whether the Commit landed.
	v.cur.Load().fs.holdsCommits = func() bool { return true }
	c.reconnect = func() {
		v.ResumeHandles()
		v.Hello(caughtUp("one"))
		v.CatchUp([]*flarefsv1.Change{s.contentChange(3)})
		v.Reconnected(true)
	}
	h, err := v.OpenWrite(ctx, find(t, v, "Docs", "a.txt").ID, true)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = h.Close() }()
	mustWrite(t, h, "mine", 0)
	c.lose.Store(true)
	if err := h.Flush(ctx); err != nil {
		t.Fatalf("Flush = %v", err)
	}
	if c.lose.Load() {
		t.Fatal("the save made no Commit")
	}
	if _, err := h.ReadAt(ctx, make([]byte, 4), 0); err != nil {
		t.Fatalf("a read through the open = %v", err)
	}
	mustWrite(t, h, "more", 4)
	if err := h.Flush(ctx); err != nil {
		t.Fatalf("the next save = %v", err)
	}
	if got, _ := s.content(3); got != "minemore" {
		t.Errorf("the server has %q", got)
	}
	if _, ok := s.named(2, conflictedA); ok {
		t.Error("the save went to a Conflicted copy")
	}
}

// TestNewGenerationHeardOfBeforeTheDoubtIsSettled loses the reply to a
// Commit that landed, so whether it did isn't known, and has a push, or a
// reconnect's catch-up, report its Generation before the next save finds
// out. Both of this machine's opens of the file carry on, and the next save
// goes to the file (#605).
func TestNewGenerationHeardOfBeforeTheDoubtIsSettled(t *testing.T) {
	tests := []struct {
		name  string
		heard func(v *Volume, s *server)
	}{
		{"a push", func(v *Volume, s *server) { v.Apply([]*flarefsv1.Change{s.contentChange(3)}) }},
		{"a catch-up", func(v *Volume, s *server) {
			v.ResumeHandles()
			v.Hello(caughtUp("one"))
			v.CatchUp([]*flarefsv1.Change{s.contentChange(3)})
			v.Reconnected(true)
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := t.Context()
			s := newServer()
			c := &losesCommit{server: s, err: session.ErrNoReply, reconnect: func() {}}
			v := testVolumeOn(t, c, s, t.TempDir())
			id := find(t, v, "Docs", "a.txt").ID
			h, err := v.OpenWrite(ctx, id, true)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = h.Close() }()
			other, err := v.OpenWrite(ctx, id, true)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = other.Close() }()
			mustWrite(t, h, "mine", 0)
			c.lose.Store(true)
			if err := h.Flush(ctx); err == nil {
				t.Fatal("the save succeeded, though its reply was lost")
			}
			tt.heard(v, s)
			for _, f := range []vfs.File{h, other} {
				if _, err := f.ReadAt(ctx, make([]byte, 4), 0); err != nil {
					t.Errorf("a read through an open = %v", err)
				}
			}
			mustWrite(t, other, "more", 8)
			if err := other.Flush(ctx); err != nil {
				t.Fatalf("the next save = %v", err)
			}
			mustWrite(t, h, "!", 12)
			if err := h.Flush(ctx); err != nil {
				t.Fatalf("the save after it = %v", err)
			}
			if got, _ := s.content(3); got != "mineinalmore!" {
				t.Errorf("the server has %q", got)
			}
			if _, ok := s.named(2, conflictedA); ok {
				t.Error("a save went to a Conflicted copy")
			}
		})
	}
}
