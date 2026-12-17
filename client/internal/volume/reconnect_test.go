package volume

import (
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	flarefsv1 "github.com/andrewheberle/flarefs/client/internal/gen/flarefs/v1"
	"github.com/andrewheberle/flarefs/client/internal/session"
	"github.com/andrewheberle/flarefs/client/internal/vfs"
)

// dropSession is the server's side of a WebSocket that closed: the
// Session's Handles are released.
func (s *server) dropSession() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.handles = map[uint64]uint64{}
}

func (s *server) setOnOpen(fn func(*flarefsv1.Open) error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.onOpen = fn
}

const conflictedA = "a (test-host's conflicted copy 2026-12-03 090507).txt"

func TestReconnectRegistersHandlesAgain(t *testing.T) {
	s := newServer()
	fsys := newWriteFS(t, s, t.TempDir())
	ctx := t.Context()
	h, err := fsys.OpenWrite(ctx, 3, true)
	if err != nil {
		t.Fatal(err)
	}
	mustWrite(t, h, "mine", 0)

	var opens []*flarefsv1.Open
	s.setOnOpen(func(o *flarefsv1.Open) error {
		opens = append(opens, o)
		return nil
	})
	s.dropSession()
	fsys.Reconnected()

	if err := h.Flush(ctx); err != nil {
		t.Fatalf("Flush after a reconnect: %v", err)
	}
	if got, gen := s.content(3); got != "mineinal" || gen != 2 {
		t.Errorf("server has %q at generation %d", got, gen)
	}
	if len(opens) != 1 {
		t.Fatalf("%d Opens to register again, want 1", len(opens))
	}
	o := opens[0]
	if o.GetDisposition() != flarefsv1.Disposition_DISPOSITION_OPEN || !o.GetPosix() ||
		!o.GetAccess().GetRead() || !o.GetAccess().GetWrite() || o.GetAccess().GetDelete() {
		t.Errorf("registered again with %v: want the open's own access, opening only an existing file", o)
	}
	if err := h.Close(); err != nil {
		t.Errorf("Close: %v", err)
	}
	if _, _, handles := s.counts(); handles != 0 {
		t.Errorf("%d Handles still held", handles)
	}
}

func TestReconnectLosesHandles(t *testing.T) {
	tests := []struct {
		name string
		// meanwhile is what happens while the Session is down.
		meanwhile func(s *server)
		// original is the file's content after the save.
		original string
		// releases are the Releases expected: the Conflicted copy's
		// Handle, and any registered on the wrong file.
		releases int
	}{
		{
			name: "another Session opened it",
			meanwhile: func(s *server) {
				s.onOpen = func(o *flarefsv1.Open) error {
					if o.GetDisposition() == flarefsv1.Disposition_DISPOSITION_OPEN {
						return refusal(flarefsv1.Code_CODE_SHARING_VIOLATION)
					}
					return nil
				}
			},
			original: "original",
			releases: 1,
		},
		{
			name: "another file has its name",
			meanwhile: func(s *server) {
				s.files[3].name = "a-old.txt"
				s.files[50] = &sfile{parent: 2, name: "a.txt", gen: 1}
			},
			original: "original",
			releases: 2,
		},
		{
			name:      "it was deleted",
			meanwhile: func(s *server) { delete(s.files, 3) },
			releases:  1,
		},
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
			mustWrite(t, h, "mine", 0)

			s.dropSession()
			s.mu.Lock()
			tt.meanwhile(s)
			s.mu.Unlock()
			fsys.Reconnected()

			// The changes are saved, but not in the file, which the
			// application is told (#434).
			if err := h.Flush(ctx); !errors.Is(err, vfs.ErrChangedElsewhere) {
				t.Fatalf("Flush = %v, want vfs.ErrChangedElsewhere: a lost Handle should still save the changes, and fail", err)
			}
			if got, ok := s.named(2, conflictedA); !ok || got != "mineinal" {
				t.Errorf("Conflicted copy has %q, %v", got, ok)
			}
			if tt.original != "" {
				if got, gen := s.content(3); got != tt.original || gen != 1 {
					t.Errorf("the file has %q at generation %d: it should be untouched", got, gen)
				}
			}
			// The lost Handle isn't on the server, so Close doesn't release
			// it.
			if err := h.Close(); err != nil {
				t.Errorf("Close: %v", err)
			}
			s.mu.Lock()
			releases, handles := s.releases, len(s.handles)
			s.mu.Unlock()
			if releases != tt.releases || handles != 0 {
				t.Errorf("%d releases and %d Handles held, want %d and none", releases, handles, tt.releases)
			}
		})
	}
}

func TestCloseWhileRegisteringAgain(t *testing.T) {
	s := newServer()
	fsys := newWriteFS(t, s, t.TempDir())
	h, err := fsys.OpenWrite(t.Context(), 3, false)
	if err != nil {
		t.Fatal(err)
	}
	entered, gate := make(chan struct{}, 1), make(chan struct{})
	s.setOnOpen(func(*flarefsv1.Open) error {
		entered <- struct{}{}
		<-gate
		return nil
	})
	s.dropSession()
	fsys.Reconnected()
	<-entered

	// Close doesn't wait for the Open; the Handle it registers is released.
	if err := h.Close(); err != nil {
		t.Errorf("Close: %v", err)
	}
	close(gate)
	deadline := time.Now().Add(5 * time.Second)
	for {
		s.mu.Lock()
		releases, handles := s.releases, len(s.handles)
		s.mu.Unlock()
		if releases == 1 && handles == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("%d releases and %d Handles held: want the new Handle released", releases, handles)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestReconnectAgainWhileRegistering(t *testing.T) {
	s := newServer()
	fsys := newWriteFS(t, s, t.TempDir())
	ctx := t.Context()
	h, err := fsys.OpenWrite(ctx, 3, true)
	if err != nil {
		t.Fatal(err)
	}
	mustWrite(t, h, "mine", 0)

	// The connection drops again during the Open that registers it.
	s.setOnOpen(func(*flarefsv1.Open) error { return session.ErrConnectionLost })
	s.dropSession()
	fsys.Reconnected()
	err = h.Flush(ctx)
	if !errors.Is(err, session.ErrDisconnected) {
		t.Errorf("Flush with the Handle not registered = %v, want ErrDisconnected", err)
	}
	if _, ok := s.named(2, conflictedA); ok {
		t.Error("a Conflicted copy was made: the Handle isn't lost, only not registered yet")
	}

	// The next reconnect registers it, and the save goes to the file.
	s.setOnOpen(nil)
	fsys.Reconnected()
	if err := h.Flush(ctx); err != nil {
		t.Fatalf("Flush after the second reconnect: %v", err)
	}
	if got, gen := s.content(3); got != "mineinal" || gen != 2 {
		t.Errorf("server has %q at generation %d", got, gen)
	}
	if err := h.Close(); err != nil {
		t.Errorf("Close: %v", err)
	}
	if _, _, handles := s.counts(); handles != 0 {
		t.Errorf("%d Handles still held", handles)
	}
}

func TestReconnectDuringACommit(t *testing.T) {
	tests := []struct {
		name string
		// lose has the reconnect fail to register the Handle again.
		lose bool
	}{
		{"commits through the new Handle", false},
		{"a lost Handle makes a Conflicted copy", true},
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
			mustWrite(t, h, "mine", 0)

			// The connection drops while the Commit's chunks upload, after
			// it took the Handle's ID; the reconnect registers it again.
			s.onUpload = func() {
				if tt.lose {
					s.setOnOpen(func(o *flarefsv1.Open) error {
						if o.GetDisposition() == flarefsv1.Disposition_DISPOSITION_OPEN {
							return refusal(flarefsv1.Code_CODE_SHARING_VIOLATION)
						}
						return nil
					})
				}
				s.dropSession()
				fsys.Reconnected()
			}
			err = h.Flush(ctx)
			if tt.lose && !errors.Is(err, vfs.ErrChangedElsewhere) {
				t.Fatalf("Flush = %v, want vfs.ErrChangedElsewhere", err)
			}
			if !tt.lose && err != nil {
				t.Fatalf("Flush: %v", err)
			}
			if tt.lose {
				if got, ok := s.named(2, conflictedA); !ok || got != "mineinal" {
					t.Errorf("Conflicted copy has %q, %v", got, ok)
				}
			} else if got, gen := s.content(3); got != "mineinal" || gen != 2 {
				t.Errorf("server has %q at generation %d", got, gen)
			}
			if err := h.Close(); err != nil {
				t.Errorf("Close: %v", err)
			}
		})
	}
}

// TestReconnectFailsAStaleOpen checks that an open for writing with nothing
// unsaved fails after a reconnect if another Session changed the file while
// the connection was down, or the Handle was lost, as this Session wasn't
// told (#434). Without either, it carries on.
func TestReconnectFailsAStaleOpen(t *testing.T) {
	for _, tt := range []struct {
		name      string
		meanwhile func(s *server)
		fails     bool
	}{
		{name: "nothing changed", meanwhile: func(*server) {}},
		{name: "another Session committed", meanwhile: func(s *server) { s.put(3, []byte("theirs")); s.files[3].gen++ }, fails: true},
		{name: "another Session opened it", meanwhile: func(s *server) {
			s.onOpen = func(*flarefsv1.Open) error { return refusal(flarefsv1.Code_CODE_SHARING_VIOLATION) }
		}, fails: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s := newServer()
			fsys := newWriteFS(t, s, t.TempDir())
			ctx := t.Context()
			h, err := fsys.OpenWrite(ctx, 3, true)
			if err != nil {
				t.Fatal(err)
			}
			if got := readAll(t, h); got != "original" {
				t.Fatalf("reads %q", got)
			}
			s.dropSession()
			s.mu.Lock()
			tt.meanwhile(s)
			s.mu.Unlock()
			fsys.Reconnected()
			_, _ = h.(*handle).registered(ctx)
			if tt.fails {
				expectChangedElsewhere(t, h)
			} else {
				mustWrite(t, h, "O", 0)
				if err := h.Flush(ctx); err != nil {
					t.Fatal(err)
				}
			}
			_ = h.Close()
		})
	}
}

// TestReconnectFailsAStaleCreatedOpen checks the same for a file this
// Session created, whose open starts empty.
func TestReconnectFailsAStaleCreatedOpen(t *testing.T) {
	s := newServer()
	fsys := newWriteFS(t, s, t.TempDir())
	ctx := t.Context()
	e, h, err := fsys.Create(ctx, 2, "new.txt", vfs.CreateOptions{Read: true})
	if err != nil {
		t.Fatal(err)
	}
	s.dropSession()
	s.mu.Lock()
	s.put(e.ID, []byte("theirs"))
	s.files[e.ID].gen++
	s.mu.Unlock()
	fsys.Reconnected()
	_, _ = h.(*handle).registered(ctx)
	expectChangedElsewhere(t, h)
	_ = h.Close()
}

// TestReconnectHandsOffToACommit checks the handoff between a reconnect that
// finds a newer Generation while this Session commits the file and that
// Commit's end: the open goes stale only if another Session made it.
func TestReconnectHandsOffToACommit(t *testing.T) {
	tests := []struct {
		name string
		// own is the Generation this Session's Commit makes, applied before
		// the reconnect sees the server's.
		own   uint64
		later uint64
		fails bool
	}{
		{name: "this Session's Commit", own: 2, later: 2},
		{name: "another Session's after this one's", own: 2, later: 3, fails: true},
		{name: "another Session's, before the Commit lands", later: 2, fails: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := newServer()
			fsys := newWriteFS(t, s, t.TempDir())
			ctx := t.Context()
			w, err := fsys.OpenWrite(ctx, 3, true)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = w.Close() }()
			h := w.(*handle)
			fsys.beginCommit(3)
			if tt.own > 0 {
				fsys.advanced(3, tt.own, false)
			}
			s.dropSession()
			s.mu.Lock()
			s.files[3].gen = tt.later
			s.mu.Unlock()
			fsys.Reconnected()
			if _, err := h.registered(ctx); err != nil {
				t.Fatal(err)
			}
			if h.isStale() {
				t.Fatal("stale before the Commit ended")
			}
			fsys.endCommit(3)
			if got := h.isStale(); got != tt.fails {
				t.Errorf("stale = %v after the Commit, want %v", got, tt.fails)
			}
		})
	}
}

// TestReconnectThenOverwrite checks that an overwrite doesn't clear the
// stale mark a reconnect set for a Generation newer than the overwrite's.
func TestReconnectThenOverwrite(t *testing.T) {
	s := newServer()
	fsys := newWriteFS(t, s, t.TempDir())
	ctx := t.Context()
	_, h := mustOpen(t, fsys, vfs.OpenRequest{Path: aPath, Disposition: vfs.DispositionOpen,
		Access: vfs.Access{Read: true, Write: true}, Share: shareRead})
	s.dropSession()
	s.mu.Lock()
	s.files[3].gen = 10
	s.mu.Unlock()
	fsys.Reconnected()
	if _, err := h.(*handle).registered(ctx); err != nil {
		t.Fatal(err)
	}
	// As if the overwrite's reply came before the change the reconnect saw:
	// it names an earlier Generation.
	s.mu.Lock()
	s.files[3].gen = 1
	s.mu.Unlock()
	if _, err := h.Overwrite(ctx, false, 0); err != nil {
		t.Fatal(err)
	}
	expectChangedElsewhere(t, h)
	_ = h.Close()
}

// TestReconnectRefusedByAnotherWriter checks that an open for writing whose
// re-registration after a reconnect is refused, as another machine opened
// the file for writing meanwhile (ADR 0043), fails, and that the log says
// so and names that machine.
func TestReconnectRefusedByAnotherWriter(t *testing.T) {
	s := newServer()
	var logged logBuffer
	fsys := newWriteFS(t, s, t.TempDir(), func(o *Options) { o.Logger = slog.New(slog.NewTextHandler(&logged, nil)) })
	ctx := t.Context()
	h, err := fsys.OpenWrite(ctx, 3, true)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = h.Close() }()
	s.mu.Lock()
	s.holders = map[uint64][]*flarefsv1.Holder{3: {
		{Principal: "writer@example.com", Machine: "WRITER", Access: &flarefsv1.Access{Read: true, Write: true}},
	}}
	s.mu.Unlock()
	s.setOnOpen(func(*flarefsv1.Open) error { return refusal(flarefsv1.Code_CODE_SHARING_VIOLATION) })
	s.dropSession()
	fsys.Reconnected()
	_, _ = h.(*handle).registered(ctx)
	expectChangedElsewhere(t, h)
	// The round logs after it marks the open, so wait for its lines.
	explained := func(out string) bool {
		return strings.Contains(out, "another machine has it open for writing") && strings.Contains(out, "machine=WRITER")
	}
	deadline := time.Now().Add(5 * time.Second)
	for !explained(logged.String()) && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if out := logged.String(); !explained(out) {
		t.Errorf("logged %q: want the refusal explained, naming the writer", out)
	}
}
