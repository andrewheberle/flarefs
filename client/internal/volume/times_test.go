package volume

import (
	"errors"
	"slices"
	"testing"
	"time"

	flarefsv1 "github.com/andrewheberle/flarefs/client/internal/gen/flarefs/v1"
	"github.com/andrewheberle/flarefs/client/internal/vfs"
)

// returnsWithoutReply fails the test if f doesn't return within a second.
func returnsWithoutReply(t *testing.T, what string, f func()) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		defer close(done)
		f()
	}()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatalf("%s waited for the server's reply", what)
	}
}

// holdReplies holds the replies to sent calls until the test ends.
func holdReplies(t *testing.T, s *server) {
	t.Helper()
	hold := make(chan struct{})
	s.mu.Lock()
	s.holdReplies = hold
	s.mu.Unlock()
	t.Cleanup(func() { close(hold) })
}

func (s *server) sent() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.sends
}

func TestSetInfo(t *testing.T) {
	created, written := time.Unix(1_000, 0), time.Unix(2_000, 0)
	ro := uint32(1)
	tests := []struct {
		name string
		// dirty writes to the file before SetInfo, and attributes sets
		// attributes as well as the times.
		dirty, attributes bool
		// wantCalls are the calls SetInfo makes, and wantSent says whether
		// it sends them without waiting.
		wantCalls []string
		wantSent  bool
		// wantHeld says the times reach the server only with the Commit.
		wantHeld bool
	}{
		{name: "times on a clean file are sent without waiting", wantCalls: []string{"set_info"}, wantSent: true},
		{name: "attributes on a clean file wait", attributes: true, wantCalls: []string{"set_info"}},
		{name: "times on a file with changes are held, with no call", dirty: true, wantHeld: true},
		{name: "attributes on a file with changes are sent, its times held", dirty: true, attributes: true, wantCalls: []string{"set_info"}, wantHeld: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := newServer()
			fsys := newWriteFS(t, s, t.TempDir())
			ctx := t.Context()
			h, err := fsys.OpenWrite(ctx, 3, true)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = h.Close() }()
			if tt.dirty {
				mustWrite(t, h, "O", 0)
			}
			holdReplies(t, s)
			calls, sent := len(s.callKinds()), s.sent()

			info := vfs.Info{Created: &created, Written: &written}
			if tt.attributes {
				info.Attributes = &ro
			}
			var e vfs.Entry
			returnsWithoutReply(t, "SetInfo", func() { e, err = fsys.SetInfo(ctx, 3, info) })
			if err != nil {
				t.Fatal(err)
			}
			if got := s.callKinds()[calls:]; !slices.Equal(got, tt.wantCalls) {
				t.Errorf("SetInfo made calls %v, want %v", got, tt.wantCalls)
			}
			if got := s.sent() > sent; got != tt.wantSent {
				t.Errorf("sent without waiting: %v, want %v", got, tt.wantSent)
			}
			// This machine sees the times at once, either way.
			if !e.Created.Equal(created) || !e.Written.Equal(written) {
				t.Errorf("SetInfo returned times %v, %v", e.Created, e.Written)
			}
			if got, err := fsys.GetInfo(ctx, 3); err != nil || !got.Created.Equal(created) || !got.Written.Equal(written) {
				t.Errorf("GetInfo = %+v, %v: want the times set", got, err)
			}
			if tt.wantSent {
				if got, _ := fsys.GetInfo(ctx, 3); !got.Changed.Equal(testTime) {
					t.Errorf("the cache has the change time %v, want now", got.Changed)
				}
			}
			if _, w, _ := s.timesOf(3); (w == written.UnixNano()) == tt.wantHeld {
				t.Errorf("the server has the written time %v before the Commit", time.Unix(0, w))
			}
			if tt.attributes {
				if e, _ := fsys.GetInfo(ctx, 3); e.Attributes != ro {
					t.Errorf("attributes %#x, want %#x", e.Attributes, ro)
				}
			}

			// A write after a held time doesn't change it, and the Commit
			// sets it.
			mustWrite(t, h, "!", 8)
			if got, _ := fsys.GetInfo(ctx, 3); tt.wantHeld && !got.Written.Equal(written) {
				t.Errorf("after a write, the written time is %v, want the one held", got.Written)
			}
			if err := h.Flush(ctx); err != nil {
				t.Fatal(err)
			}
			c, w, _ := s.timesOf(3)
			if c != created.UnixNano() {
				t.Errorf("the server has the creation time %v", time.Unix(0, c))
			}
			if tt.wantHeld && w != written.UnixNano() {
				t.Errorf("after the Commit the server has the written time %v, want %v", time.Unix(0, w), written)
			}
			if !tt.wantHeld && w != serverNow {
				// Held times win over later writes only while held: a time
				// already sent is replaced by the Commit's.
				t.Errorf("after the Commit the server has the written time %v, want the Commit's", time.Unix(0, w))
			}
		})
	}
}

func TestTimesHeldDuringACommitAreSentAfterIt(t *testing.T) {
	s := newServer()
	fsys := newWriteFS(t, s, t.TempDir())
	ctx := t.Context()
	h, err := fsys.OpenWrite(ctx, 3, true)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = h.Close() }()
	mustWrite(t, h, "changed", 0)
	written := time.Unix(2_000, 0)
	s.mu.Lock()
	s.onUpload = func() {
		// The file still has changes not yet committed, so the times are
		// held, but too late for this Commit.
		if _, err := fsys.SetInfo(ctx, 3, vfs.Info{Written: &written}); err != nil {
			t.Error(err)
		}
	}
	s.mu.Unlock()
	if err := h.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	if _, w, _ := s.timesOf(3); w != written.UnixNano() {
		t.Errorf("the server has the written time %v, want %v", time.Unix(0, w), written)
	}
	kinds := s.callKinds()
	if i := slices.Index(kinds, "commit"); i < 0 || !slices.Contains(kinds[i:], "set_info") {
		t.Errorf("calls %v: want a SetInfo after the Commit", kinds)
	}
}

func TestConflictedCopyGetsTheHeldTimes(t *testing.T) {
	s := newServer()
	fsys := newWriteFS(t, s, t.TempDir())
	ctx := t.Context()
	h, err := fsys.OpenWrite(ctx, 3, true)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = h.Close() }()
	mustWrite(t, h, "mine", 0)
	written := time.Unix(2_000, 0)
	if _, err := fsys.SetInfo(ctx, 3, vfs.Info{Written: &written}); err != nil {
		t.Fatal(err)
	}
	s.commitElsewhere(3, []byte("theirs"))
	if err := h.Flush(ctx); !errors.Is(err, vfs.ErrChangedElsewhere) {
		t.Fatalf("Flush = %v, want vfs.ErrChangedElsewhere", err)
	}
	const name = "a (test-host's conflicted copy 2026-12-03 090507).txt"
	s.mu.Lock()
	id, ok := s.find([]string{"Docs", name})
	s.mu.Unlock()
	if !ok {
		t.Fatalf("no Conflicted copy %q", name)
	}
	if _, w, _ := s.timesOf(id); w != written.UnixNano() {
		t.Errorf("the Conflicted copy has the written time %v, want %v", time.Unix(0, w), written)
	}
	if _, w, _ := s.timesOf(3); w == written.UnixNano() {
		t.Error("the original got the times held for the Conflicted copy")
	}
}

func TestRefusedTimesDropTheCachedEntry(t *testing.T) {
	s := newServer()
	fsys := newWriteFS(t, s, t.TempDir())
	ctx := t.Context()
	hold := make(chan struct{})
	s.mu.Lock()
	s.holdReplies, s.replyErr = hold, refusal(flarefsv1.Code_CODE_NOT_FOUND)
	s.mu.Unlock()
	written := time.Unix(2_000, 0)
	if _, err := fsys.SetInfo(ctx, 3, vfs.Info{Written: &written}); err != nil {
		t.Fatal(err)
	}
	// The server has other times than the cache was given.
	theirs := time.Unix(3_000, 0)
	s.mu.Lock()
	s.files[3].written = theirs.UnixNano()
	s.mu.Unlock()
	close(hold)
	deadline := time.Now().Add(5 * time.Second)
	for {
		e, err := fsys.GetInfo(ctx, 3)
		if err != nil {
			t.Fatal(err)
		}
		if e.Written.Equal(theirs) {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("the cache still has the written time %v after the refusal, want the server's", e.Written)
		}
		time.Sleep(10 * time.Millisecond)
	}
}
