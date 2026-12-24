package session

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	flarefsv1 "github.com/andrewheberle/flarefs/client/internal/gen/flarefs/v1"
)

// caches records what a Session does to the caches kept over it.
type caches struct {
	mu sync.Mutex
	// did lists it, in order: "reset", "kept", or the seqs of a catch-up
	// or push.
	did []any
	// at is the clock's time.
	at time.Time
}

func (c *caches) add(what any) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.did = append(c.did, what)
}

// take returns what was done since the last take.
func (c *caches) take() []any {
	c.mu.Lock()
	defer c.mu.Unlock()
	did := c.did
	c.did = nil
	return did
}

func (c *caches) pass(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.at = c.at.Add(d)
}

type caughtUpOn string
type pushed string

func seqs(changes []*flarefsv1.Change) string {
	var s []byte
	for _, ch := range changes {
		s = append(s, byte('0'+ch.GetSeq()))
	}
	return string(s)
}

// config has cfg's Session keep c.
func (c *caches) config(cfg *Config) {
	c.at = time.Date(2026, 12, 3, 9, 0, 0, 0, time.UTC)
	cfg.Now = func() time.Time {
		c.mu.Lock()
		defer c.mu.Unlock()
		return c.at
	}
	cfg.OnHello = func(i Info) {
		if i.CaughtUp {
			c.add("kept")
		} else {
			c.add("reset")
		}
	}
	cfg.OnCatchUp = func(changes []*flarefsv1.Change) { c.add(caughtUpOn(seqs(changes))) }
	cfg.OnChanges = func(changes []*flarefsv1.Change) { c.add(pushed(seqs(changes))) }
	cfg.OnCachesStale = func() { c.add("reset") }
}

func at(seqs ...uint64) []*flarefsv1.Change {
	var changes []*flarefsv1.Change
	for _, seq := range seqs {
		changes = append(changes, &flarefsv1.Change{Seq: seq})
	}
	return changes
}

func ptr[T any](v T) *T { return &v }

// catchUpServer is a fake server whose log is at 3.
func catchUpServer() *fakeServer {
	f := newFakeServer()
	f.log = ptr(uint64(3))
	f.incarnation = []byte("one")
	f.onCall = answerLookups
	return f
}

// lastHello returns the last Hello, once there have been n.
func (f *fakeServer) lastHello(t *testing.T, n int) *flarefsv1.Hello {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.hellos) != n {
		t.Fatalf("%d Hellos, want %d", len(f.hellos), n)
	}
	return f.hellos[n-1]
}

// call makes a call, whose reply comes after every push sent before it.
func call(t *testing.T, s *Session) {
	t.Helper()
	if _, err := s.Call(context.Background(), lookup("x")); err != nil {
		t.Fatal(err)
	}
}

func TestReconnectCatchesUp(t *testing.T) {
	tests := []struct {
		name string
		// before runs once connected, and may change what the server does.
		before func(t *testing.T, s *Session, f *fakeServer, conn *fakeConn, c *caches)
		// since is the since_seq the reconnect's Hello must have, or nil.
		since *uint64
		want  []any
	}{
		{name: "nothing changed", since: ptr(uint64(3)), want: []any{"kept"}},
		{
			name: "changes in two messages, applied at once",
			before: func(_ *testing.T, _ *Session, f *fakeServer, _ *fakeConn, _ *caches) {
				f.log, f.ahead = ptr(uint64(6)), [][]*flarefsv1.Change{at(4, 5), at(6)}
			},
			since: ptr(uint64(3)),
			want:  []any{"kept", caughtUpOn("456")},
		},
		{
			name: "after a push",
			before: func(t *testing.T, s *Session, _ *fakeServer, conn *fakeConn, c *caches) {
				conn.push(at(4, 5)...)
				call(t, s)
				if got := c.take(); !slices.Equal(got, []any{pushed("45")}) {
					t.Errorf("did %v, want the push", got)
				}
			},
			since: ptr(uint64(5)),
			want:  []any{"kept"},
		},
		{
			name: "the server says the caches are stale, partway through",
			before: func(_ *testing.T, _ *Session, f *fakeServer, _ *fakeConn, _ *caches) {
				f.ahead, f.cachesStale = [][]*flarefsv1.Change{at(4)}, true
			},
			since: ptr(uint64(3)),
			want:  []any{"reset"},
		},
		{
			// A server says so itself, with caches_stale.
			name:   "another Incarnation",
			before: func(_ *testing.T, _ *Session, f *fakeServer, _ *fakeConn, _ *caches) { f.setIncarnation("two") },
			since:  ptr(uint64(3)),
			want:   []any{"reset"},
		},
		{
			name:   "a server that no longer gives a seq",
			before: func(_ *testing.T, _ *Session, f *fakeServer, _ *fakeConn, _ *caches) { f.log = nil },
			since:  ptr(uint64(3)),
			want:   []any{"reset"},
		},
		{
			name:   "caches that started empty 7 days ago",
			before: func(_ *testing.T, _ *Session, _ *fakeServer, _ *fakeConn, c *caches) { c.pass(maxCacheAge) },
			since:  ptr(uint64(3)),
			want:   []any{"kept"},
		},
		{
			name: "caches that started empty more than 7 days ago",
			before: func(_ *testing.T, _ *Session, _ *fakeServer, _ *fakeConn, c *caches) {
				c.pass(maxCacheAge + time.Second)
			},
			want: []any{"reset"},
		},
		{
			name:   "a clock set back since",
			before: func(_ *testing.T, _ *Session, _ *fakeServer, _ *fakeConn, c *caches) { c.pass(-time.Hour) },
			want:   []any{"reset"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f, c := catchUpServer(), &caches{}
			cfg := testConfig(f)
			c.config(&cfg)
			s := open(t, cfg)
			conn := nextConn(t, f)
			if h := f.lastHello(t, 1); h.SinceSeq != nil || h.Incarnation != nil {
				t.Errorf("the first Hello asks to catch up: %v", h)
			}
			if got := c.take(); !slices.Equal(got, []any{"reset"}) {
				t.Errorf("the first Hello did %v, want a reset", got)
			}
			if tt.before != nil {
				tt.before(t, s, f, conn, c)
			}
			dropAndWait(t, s, conn, 1)
			h := f.lastHello(t, 2)
			if (h.SinceSeq == nil) != (tt.since == nil) || h.GetSinceSeq() != ptrOr0(tt.since) {
				t.Errorf("the reconnect's Hello has since_seq %v, want %v", h.SinceSeq, tt.since)
			}
			if tt.since != nil && string(h.GetIncarnation()) != "one" {
				t.Errorf("the reconnect's Hello has Incarnation %q, want one", h.GetIncarnation())
			}
			if got := c.take(); !slices.Equal(got, tt.want) {
				t.Errorf("the reconnect did %v, want %v", got, tt.want)
			}
			if got, want := s.Info().CaughtUp, tt.want[0] == "kept"; got != want {
				t.Errorf("Info().CaughtUp = %v, want %v", got, want)
			}
		})
	}
}

func ptrOr0(p *uint64) uint64 {
	if p == nil {
		return 0
	}
	return *p
}

// TestResetStartsTheCursorAgain checks that the reconnect after a reset
// catches up from the seq the reset's HelloResult gave, and that the 7 days
// count from it.
func TestResetStartsTheCursorAgain(t *testing.T) {
	f, c := catchUpServer(), &caches{}
	cfg := testConfig(f)
	c.config(&cfg)
	s := open(t, cfg)
	c.pass(maxCacheAge + time.Second)
	f.mu.Lock()
	f.log = ptr(uint64(9))
	f.mu.Unlock()
	dropAndWait(t, s, nextConn(t, f), 1)
	c.pass(maxCacheAge)
	dropAndWait(t, s, nextConn(t, f), 2)
	if got := f.lastHello(t, 3).GetSinceSeq(); got != 9 {
		t.Errorf("since_seq = %d, want 9", got)
	}
	if got, want := c.take(), []any{"reset", "reset", "kept"}; !slices.Equal(got, want) {
		t.Errorf("did %v, want %v", got, want)
	}
}

// TestCatchUpCutOffIsAskedForAgain drops the connection partway through a
// catch-up: nothing of it is applied, and the next Hello asks again.
func TestCatchUpCutOffIsAskedForAgain(t *testing.T) {
	f, c := catchUpServer(), &caches{}
	cfg := testConfig(f)
	c.config(&cfg)
	s := open(t, cfg)
	c.take()
	f.mu.Lock()
	f.log, f.ahead, f.dropAhead = ptr(uint64(4)), [][]*flarefsv1.Change{at(4)}, 1
	f.mu.Unlock()
	dropAndWait(t, s, nextConn(t, f), 1)
	if got := f.lastHello(t, 3).GetSinceSeq(); got != 3 {
		t.Errorf("since_seq = %d, want 3", got)
	}
	if got, want := c.take(), []any{"kept", caughtUpOn("4")}; !slices.Equal(got, want) {
		t.Errorf("did %v, want %v", got, want)
	}
}

// TestCallWithNoReplyResets checks that a call that may have changed the
// Volume, and got no reply while the connection stayed up, has the next
// reconnect reset, though a push came since, and that one that only reads
// doesn't.
func TestCallWithNoReplyResets(t *testing.T) {
	tests := []struct {
		name string
		msg  *flarefsv1.ClientMessage
		want string
	}{
		{"an unlink", &flarefsv1.ClientMessage{Call: &flarefsv1.ClientMessage_Unlink{Unlink: &flarefsv1.Unlink{}}}, "reset"},
		{"a release", &flarefsv1.ClientMessage{Call: &flarefsv1.ClientMessage_Release{Release: &flarefsv1.Release{}}}, "reset"},
		{"a listing", &flarefsv1.ClientMessage{Call: &flarefsv1.ClientMessage_ReadDir{ReadDir: &flarefsv1.ReadDir{}}}, "kept"},
		{"who holds a file", &flarefsv1.ClientMessage{Call: &flarefsv1.ClientMessage_ListHolders{ListHolders: &flarefsv1.ListHolders{}}}, "kept"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f, c := catchUpServer(), &caches{}
			f.onCall = nil // so calls are never answered
			cfg := testConfig(f)
			cfg.ReplyTimeout = 20 * time.Millisecond
			c.config(&cfg)
			s := open(t, cfg)
			conn := nextConn(t, f)
			if _, err := s.Call(t.Context(), tt.msg); !errors.Is(err, ErrNoReply) {
				t.Fatalf("Call = %v, want ErrNoReply", err)
			}
			conn.push(at(5)...)
			for deadline := time.Now().Add(5 * time.Second); s.Stats().Changes == 0; time.Sleep(time.Millisecond) {
				if time.Now().After(deadline) {
					t.Fatal("the push didn't arrive")
				}
			}
			c.take()
			dropAndWait(t, s, conn, 1)
			if got := c.take(); !slices.Equal(got, []any{tt.want}) {
				t.Errorf("the reconnect did %v, want %s", got, tt.want)
			}
		})
	}
}

// TestPushDuringARenewHoldsTheCursor drops the connection after a Renew was
// sent and a push came, but not the Renew's answer: it might have said that
// changes before the push were left out, so the reconnect asks for them.
func TestPushDuringARenewHoldsTheCursor(t *testing.T) {
	for _, tt := range []struct {
		name     string
		answered bool
		want     uint64
	}{
		{"answered", true, 9},
		{"not answered", false, 3},
	} {
		t.Run(tt.name, func(t *testing.T) {
			c := &caches{}
			var renew *flarefsv1.ClientMessage
			sent := make(chan struct{})
			s, tokens, f, _ := renewSetup(t, func(cfg *Config) {
				c.config(cfg)
				f := cfg.Dialer.(*fakeServer) // as renewSetup makes it
				f.log = ptr(uint64(3))
				f.onCall = func(c *fakeConn, m *flarefsv1.ClientMessage) {
					if m.GetRenew() != nil {
						renew = m
						close(sent)
						return
					}
					<-sent
					c.push(at(9)...)
					if tt.answered {
						c.reply(&flarefsv1.Reply{Id: renew.GetId(), Result: &flarefsv1.Reply_Renew{Renew: &flarefsv1.RenewResult{}}})
					}
					answerLookups(c, m)
				}
			})
			tokens.set("t2", nil)
			call(t, s)
			dropAndWait(t, s, nextConn(t, f), 1)
			if got := f.lastHello(t, 2).GetSinceSeq(); got != tt.want {
				t.Errorf("since_seq = %d, want %d", got, tt.want)
			}
		})
	}
}

// slowDialer takes its time over each dial after the first, as given, and
// fails all but the last of those.
type slowDialer struct {
	*fakeServer
	takes []time.Duration
	dials int
}

func (d *slowDialer) Dial(ctx context.Context) (Transport, error) {
	d.dials++
	if d.dials > 1 {
		time.Sleep(d.takes[d.dials-2])
		if d.dials <= len(d.takes) {
			return nil, errors.New("no route")
		}
	}
	return d.fakeServer.Dial(ctx)
}

// TestReconnectLogsHowLongItTook checks that the time is the attempt's that
// connected, without the ones that failed or the waits between.
func TestReconnectLogsHowLongItTook(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFakeServer()
		cfg := testConfig(f)
		cfg.Dialer = &slowDialer{fakeServer: f, takes: []time.Duration{time.Second, 1234 * time.Millisecond}}
		var logs bytes.Buffer
		cfg.Logger = slog.New(slog.NewTextHandler(&logs, nil))
		s := open(t, cfg)
		dropAndWait(t, s, nextConn(t, f), 1)
		if got, want := logs.String(), "msg=reconnected attempt=2 caught_up=false changes=0 took=1.234s\n"; !strings.Contains(got, want) {
			t.Errorf("logged:\n%swant %q", got, want)
		}
	})
}

type restored string

// TestFirstHelloCatchesUpKeptCaches checks the first Hello of a mount that
// starts with the caches an earlier one kept on disk (ADR 0048): it asks to
// catch up from their cursor, and they're restored, with the cache key it
// gives, before the changes are applied, unless they can't be.
func TestFirstHelloCatchesUpKeptCaches(t *testing.T) {
	now := time.Date(2026, 12, 3, 9, 0, 0, 0, time.UTC) // as caches.config sets it
	tests := []struct {
		name string
		kept *Cursor
		// restoreErr is what restoring them returns.
		restoreErr error
		// since is the since_seq the Hello must have, or nil.
		since *uint64
		want  []any
	}{
		{
			name:  "kept caches",
			kept:  &Cursor{Seq: 1, Incarnation: []byte("one"), Emptied: now.Add(-time.Hour)},
			since: ptr(uint64(1)),
			want:  []any{restored("device"), "kept", caughtUpOn("23")},
		},
		{
			name: "none kept",
			want: []any{"reset"},
		},
		{
			name: "kept caches that started empty more than 7 days ago",
			kept: &Cursor{Seq: 1, Incarnation: []byte("one"), Emptied: now.Add(-maxCacheAge - time.Second)},
			want: []any{"reset"},
		},
		{
			name:  "kept caches of another Incarnation",
			kept:  &Cursor{Seq: 1, Incarnation: []byte("old"), Emptied: now.Add(-time.Hour)},
			since: ptr(uint64(1)),
			want:  []any{"reset"},
		},
		{
			name:       "kept caches that can't be restored",
			kept:       &Cursor{Seq: 1, Incarnation: []byte("one"), Emptied: now.Add(-time.Hour)},
			restoreErr: errors.New("doesn't open"),
			since:      ptr(uint64(1)),
			want:       []any{restored("device"), "reset"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f, c := catchUpServer(), &caches{}
			f.sendsCacheKey = true
			f.ahead = [][]*flarefsv1.Change{at(2), at(3)}
			cfg := testConfig(f)
			cfg.DeviceID = "device"
			c.config(&cfg)
			cfg.Kept = tt.kept
			var logs bytes.Buffer
			cfg.Logger = slog.New(slog.NewTextHandler(&logs, nil))
			cfg.Restore = func(key []byte) error {
				if !bytes.Equal(key, cacheKeyFor("device")) {
					t.Errorf("restored with the key %x", key)
				}
				c.add(restored("device"))
				return tt.restoreErr
			}
			s := open(t, cfg)
			h := f.lastHello(t, 1)
			if (h.SinceSeq == nil) != (tt.since == nil) || h.GetSinceSeq() != ptrOr0(tt.since) {
				t.Errorf("the Hello has since_seq %v, want %v", h.SinceSeq, tt.since)
			}
			if tt.since != nil && !bytes.Equal(h.GetIncarnation(), tt.kept.Incarnation) {
				t.Errorf("the Hello has Incarnation %q, want %q", h.GetIncarnation(), tt.kept.Incarnation)
			}
			if got := c.take(); !slices.Equal(got, tt.want) {
				t.Errorf("did %v, want %v", got, tt.want)
			}
			caughtUp := slices.Contains(tt.want, any("kept"))
			if got := s.Info().CaughtUp; got != caughtUp {
				t.Errorf("Info().CaughtUp = %v, want %v", got, caughtUp)
			}
			changes := 0
			if caughtUp {
				changes = 2
			}
			if want := fmt.Sprintf("caught_up=%v changes=%d", caughtUp, changes); !strings.Contains(logs.String(), want) {
				t.Errorf("logged:\n%swant %q", logs.String(), want)
			}
			// Restored only once, and the 7 days count from whenever the
			// caches started empty.
			f.mu.Lock()
			f.ahead = nil
			f.mu.Unlock()
			c.pass(maxCacheAge - 30*time.Minute)
			dropAndWait(t, s, nextConn(t, f), 1)
			wantNext := "kept"
			if tt.want[len(tt.want)-1] == caughtUpOn("23") {
				wantNext = "reset"
			}
			if got := c.take(); !slices.Equal(got, []any{wantNext}) {
				t.Errorf("the reconnect did %v, want %s", got, wantNext)
			}
		})
	}
}

// TestCursorToKeep checks the Cursor a closed Session gives to keep the
// caches on disk with, and that it gives none when a Hello wouldn't catch
// them up from it.
func TestCursorToKeep(t *testing.T) {
	tests := []struct {
		name string
		// before runs once connected.
		before func(t *testing.T, s *Session, conn *fakeConn, c *caches)
		want   *Cursor
	}{
		{
			name: "after a push",
			before: func(t *testing.T, s *Session, conn *fakeConn, _ *caches) {
				conn.push(at(4, 5)...)
				call(t, s)
			},
			want: &Cursor{Seq: 5, Incarnation: []byte("one")},
		},
		{name: "nothing changed", want: &Cursor{Seq: 3, Incarnation: []byte("one")}},
		{
			name: "a call with no reply",
			before: func(t *testing.T, s *Session, _ *fakeConn, _ *caches) {
				msg := &flarefsv1.ClientMessage{Call: &flarefsv1.ClientMessage_Unlink{Unlink: &flarefsv1.Unlink{}}}
				if _, err := s.Call(t.Context(), msg); !errors.Is(err, ErrNoReply) {
					t.Fatalf("Call = %v, want ErrNoReply", err)
				}
			},
		},
		{
			name: "caches that started empty more than 7 days ago",
			before: func(_ *testing.T, _ *Session, _ *fakeConn, c *caches) {
				c.pass(maxCacheAge + time.Second)
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f, c := catchUpServer(), &caches{}
			f.onCall = func(c *fakeConn, m *flarefsv1.ClientMessage) {
				if m.GetLookup() != nil {
					answerLookups(c, m)
				}
			}
			cfg := testConfig(f)
			cfg.ReplyTimeout = 50 * time.Millisecond
			c.config(&cfg)
			s := open(t, cfg)
			opened := c.at
			conn := nextConn(t, f)
			if tt.before != nil {
				tt.before(t, s, conn, c)
			}
			if err := s.Close(); err != nil {
				t.Fatal(err)
			}
			got := s.Cursor()
			if tt.want != nil {
				tt.want.Emptied = opened
			}
			if (got == nil) != (tt.want == nil) || got != nil && (got.Seq != tt.want.Seq || !bytes.Equal(got.Incarnation, tt.want.Incarnation) || !got.Emptied.Equal(tt.want.Emptied)) {
				t.Errorf("Cursor() = %+v, want %+v", got, tt.want)
			}
		})
	}
}

// TestCloseWaitsForWhatConnectionsBring closes a Session while a
// reconnect's Hello answer is being handled: Close returns only once it
// has been, so the Cursor it then gives can't be ahead of the caches.
func TestCloseWaitsForWhatConnectionsBring(t *testing.T) {
	f, c := catchUpServer(), &caches{}
	cfg := testConfig(f)
	c.config(&cfg)
	entered, release := make(chan struct{}), make(chan struct{})
	var hellos atomic.Int32
	onHello := cfg.OnHello
	cfg.OnHello = func(i Info) {
		if hellos.Add(1) == 2 {
			close(entered)
			<-release
		}
		onHello(i)
	}
	s := open(t, cfg)
	nextConn(t, f).drop()
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("the reconnect's Hello wasn't answered")
	}
	closed := make(chan struct{})
	go func() {
		_ = s.Close()
		close(closed)
	}()
	select {
	case <-closed:
		t.Error("Close returned while the Hello's answer was being handled")
	case <-time.After(100 * time.Millisecond):
	}
	close(release)
	select {
	case <-closed:
	case <-time.After(5 * time.Second):
		t.Fatal("Close didn't return")
	}
}
