package volume

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"sync"
	"testing"

	"github.com/andrewheberle/flarefs/client/internal/data"
	flarefsv1 "github.com/andrewheberle/flarefs/client/internal/gen/flarefs/v1"
	"github.com/andrewheberle/flarefs/client/internal/session"
	"github.com/andrewheberle/flarefs/client/internal/vfs"
	"github.com/andrewheberle/flarefs/client/internal/work"
)

// saveNotes is the Working copy and the caches a save tells of its new
// Generation. It notes what it's told, in order.
type saveNotes struct {
	mu    sync.Mutex
	notes []string
	gen   uint64
}

func (n *saveNotes) note(what string) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.notes = append(n.notes, what)
}

func (n *saveNotes) Advance(gen uint64) {
	n.note("copy")
	n.mu.Lock()
	defer n.mu.Unlock()
	n.gen = gen
}

func (n *saveNotes) View() (work.View, bool)        { return work.View{}, false }
func (n *saveNotes) Saved(vfs.Entry)                { n.note("caches") }
func (n *saveNotes) Apply([]*flarefsv1.Change)      { n.note("caches") }
func (n *saveNotes) Amend(uint64, func(*vfs.Entry)) { n.note("caches") }

func (n *saveNotes) told() (notes []string, gen uint64) {
	n.mu.Lock()
	defer n.mu.Unlock()
	return slices.Clone(n.notes), n.gen
}

// reach makes a call, and with lost, loses its reply: nothing records it.
type reach func(lost bool) (*flarefsv1.Reply, error)

// saveCalls passes calls to a server, through during, if it's set.
type saveCalls struct {
	s *server
	// during, if set, makes each call in place of the server, through call.
	during func(m *flarefsv1.ClientMessage, call reach) (*flarefsv1.Reply, error)
}

func (c *saveCalls) Call(ctx context.Context, m *flarefsv1.ClientMessage) (*flarefsv1.Reply, error) {
	call := func(lost bool) (*flarefsv1.Reply, error) {
		if !lost {
			return c.s.Call(ctx, m)
		}
		if _, err := c.s.Call(session.WithRecord(ctx, nil), m); err != nil {
			return nil, err
		}
		return nil, session.ErrConnectionLost
	}
	if c.during == nil {
		return call(false)
	}
	return c.during(m, call)
}

// saveHandle is the Handle the tests of a save commit through.
const saveHandle = 7

// newSaver returns a saver of its own on a stand-in server, whose file 3 is
// at Generation 1 and has a Handle, and what the saver tells of its saves.
func newSaver(t *testing.T) (*saver, *server, *saveCalls, *saveNotes) {
	t.Helper()
	s := newServer()
	s.handles[saveHandle] = 3
	store, err := data.OpenStore(t.Context(), t.TempDir(), 64<<20, s, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(store.Close)
	if err := store.SetKey(make([]byte, data.KeyLength)); err != nil {
		t.Fatal(err)
	}
	calls, notes := &saveCalls{s: s}, &saveNotes{}
	return &saver{maxChunks: work.MaxChunks,
		call: calls, chunks: store, extents: data.NewExtentCache(calls, nil), upload: s, caches: notes, counts: &counts{},
		log: slog.New(slog.DiscardHandler), takesAttributes: s.takesAttributes,
		deltaOf: func(_, _ uint64, _ []work.Piece) *flarefsv1.Delta { return nil },
	}, s, calls, notes
}

// saveOf is a save of content to file 3, on top of Generation base.
func saveOf(t *testing.T, content string, base uint64, c advancer, doubts ...work.Doubt) save {
	t.Helper()
	return save{body: bodyOf(t, content), id: 3, handle: saveHandle, base: base, copy: c, doubts: doubts}
}

func bodyOf(t *testing.T, content string) body {
	t.Helper()
	pieces, err := work.Chunk(bytes.NewReader([]byte(content)))
	if err != nil {
		t.Fatal(err)
	}
	return body{content: bytes.NewReader([]byte(content)), size: int64(len(content)), pieces: pieces}
}

// TestSaveLostReply checks what a save answers when the connection drops
// before its Commit's reply arrives, sent after the
// uploads or alongside them.
func TestSaveLostReply(t *testing.T) {
	const content = "what was saved"
	type answer struct {
		landed, inDoubt bool
		refused         flarefsv1.Code
	}
	tests := []struct {
		name string
		// lose makes the nth Commit, and loses its reply or not.
		lose func(s *server, n int, call reach) (*flarefsv1.Reply, error)
		// checkFails has the connection drop during the check of the file too.
		checkFails  bool
		want        answer
		wantGen     uint64
		wantContent string
		wantCommits int
	}{
		{
			name: "it landed",
			lose: func(_ *server, _ int, call reach) (*flarefsv1.Reply, error) {
				return call(true)
			},
			want: answer{landed: true}, wantGen: 2, wantContent: content, wantCommits: 1,
		},
		{
			name: "it arrived as the connection dropped",
			lose: func(_ *server, _ int, call reach) (*flarefsv1.Reply, error) {
				_, err := call(false)
				return nil, errors.Join(err, session.ErrConnectionLost)
			},
			want: answer{landed: true}, wantGen: 2, wantContent: content, wantCommits: 1,
		},
		{
			name: "it didn't arrive, and is sent again",
			lose: func(_ *server, n int, call reach) (*flarefsv1.Reply, error) {
				if n == 1 {
					return nil, session.ErrConnectionLost
				}
				return call(false)
			},
			want: answer{landed: true}, wantGen: 2, wantContent: content, wantCommits: 2,
		},
		{
			name: "it didn't arrive, and nor did the second",
			lose: func(*server, int, reach) (*flarefsv1.Reply, error) {
				return nil, session.ErrConnectionLost
			},
			want: answer{inDoubt: true}, wantContent: "original", wantCommits: 2,
		},
		{
			name: "it landed, and the check fails",
			lose: func(_ *server, _ int, call reach) (*flarefsv1.Reply, error) {
				return call(true)
			},
			checkFails: true,
			want:       answer{inDoubt: true}, wantContent: content, wantCommits: 1,
		},
		{
			name: "another Session saved the file first",
			lose: func(s *server, n int, call reach) (*flarefsv1.Reply, error) {
				if n == 1 {
					s.commitElsewhere(3, []byte("theirs"))
					return nil, session.ErrConnectionLost
				}
				return call(false)
			},
			want: answer{refused: flarefsv1.Code_CODE_STALE_GENERATION}, wantContent: "theirs", wantCommits: 2,
		},
	}
	for _, tt := range tests {
		for _, alongside := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, alongside=%t", tt.name, alongside), func(t *testing.T) {
				sr, s, calls, notes := newSaver(t)
				sr.holdsCommits = func() bool { return alongside }
				commits := 0
				calls.during = func(m *flarefsv1.ClientMessage, call reach) (*flarefsv1.Reply, error) {
					switch {
					case m.GetCommit() != nil:
						commits++
						return tt.lose(s, commits, call)
					case m.GetGetExtents() != nil && tt.checkFails:
						return nil, session.ErrConnectionLost
					}
					return call(false)
				}

				to, err := sr.save(t.Context(), saveOf(t, content, 1, notes))

				var doubt *work.InDoubtError
				got := answer{landed: err == nil, inDoubt: errors.As(err, &doubt), refused: code(err)}
				if got != tt.want {
					t.Errorf("save answered %+v (%v), want %+v", got, err, tt.want)
				}
				if doubt != nil && doubt.Base != 1 {
					t.Errorf("in doubt on top of Generation %d, want 1", doubt.Base)
				}
				if to.gen != tt.wantGen || to.base != 1 {
					t.Errorf("saved as Generation %d on top of %d, want %d on top of 1", to.gen, to.base, tt.wantGen)
				}
				if now, _ := s.content(3); now != tt.wantContent {
					t.Errorf("the file has %q, want %q", now, tt.wantContent)
				}
				if commits != tt.wantCommits {
					t.Errorf("made %d Commits, want %d", commits, tt.wantCommits)
				}
				told, gen := notes.told()
				if gen != tt.wantGen {
					t.Errorf("the Working copy went on to Generation %d, want %d", gen, tt.wantGen)
				}
				if tt.want.landed && (len(told) < 2 || told[0] != "copy" || slices.Contains(told[1:], "copy")) {
					t.Errorf("told %q of the new Generation, want the Working copy first and once", told)
				}
				if !tt.want.landed && len(told) > 0 {
					t.Errorf("told %q of a save that isn't known to have landed", told)
				}
			})
		}
	}
}

// TestSaveMissingChunk checks that a save refused for a chunk that the client
// took the Volume to have uploads it and commits again, once.
func TestSaveMissingChunk(t *testing.T) {
	tests := []struct {
		name    string
		holds   bool
		goes    int // how many times the chunk goes from the Volume as a Commit arrives
		landed  bool
		commits int
	}{
		{name: "gone once", goes: 1, landed: true, commits: 2},
		{name: "gone once, and the server holds Commits", holds: true, goes: 1, landed: true, commits: 2},
		{name: "gone each time", goes: 2, commits: 2},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			sr, s, calls, notes := newSaver(t)
			sr.holdsCommits = func() bool { return tt.holds }
			sv := saveOf(t, "what was saved", 1, notes)
			// In the chunk cache, so taken to be in the Volume.
			if err := sr.chunks.Put(sv.pieces[0].Hash, []byte("what was saved")); err != nil {
				t.Fatal(err)
			}
			commits := 0
			calls.during = func(m *flarefsv1.ClientMessage, call reach) (*flarefsv1.Reply, error) {
				if m.GetCommit() != nil {
					if commits++; commits <= tt.goes {
						s.mu.Lock()
						delete(s.chunks, sv.pieces[0].Hash)
						s.mu.Unlock()
					}
				}
				return call(false)
			}

			to, err := sr.save(t.Context(), sv)

			now, gen := s.content(3)
			if commits != tt.commits {
				t.Errorf("made %d Commits, want %d", commits, tt.commits)
			}
			if got := s.missingAsks(); !slices.Equal(got, []int{1}) {
				t.Errorf("asked about %v chunks, want 1, once", got)
			}
			if !tt.landed {
				if code(err) != flarefsv1.Code_CODE_MISSING_CHUNK || now != "original" {
					t.Errorf("save answered %v and the file has %q, want a refusal for the missing chunk and %q", err, now, "original")
				}
				return
			}
			if err != nil || to.gen != 2 || gen != 2 || now != "what was saved" {
				t.Errorf("save answered Generation %d, %v, and the file has %q at %d, want it saved as 2", to.gen, err, now, gen)
			}
			if told, _ := notes.told(); !slices.Equal(told, []string{"copy", "caches"}) {
				t.Errorf("told %q of the new Generation, want the Working copy, then the caches", told)
			}
		})
	}
}

// TestSaveAfterDoubt checks a save refused as stale while an earlier Commit
// is in doubt: it goes on from that one if it landed, and is refused if the
// file is another Session's (#605).
func TestSaveAfterDoubt(t *testing.T) {
	const first = "the first save"
	tests := []struct {
		name        string
		has         string // what the file moved on to
		saves       string
		want        saved
		wantCode    flarefsv1.Code
		wantContent string
	}{
		{"the same content landed", first, first, saved{gen: 2, base: 2, earlier: true}, 0, first},
		{"it landed, and more was written", first, "the second save", saved{gen: 3, base: 2}, 0, "the second save"},
		{"another Session's content", "theirs", "the second save", saved{base: 1}, flarefsv1.Code_CODE_STALE_GENERATION, "theirs"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			sr, s, _, notes := newSaver(t)
			s.commitElsewhere(3, []byte(tt.has))
			b := bodyOf(t, first)

			to, err := sr.save(t.Context(), saveOf(t, tt.saves, 1, notes, work.Doubt{Base: 1, Size: b.size, Pieces: b.pieces}))

			if to != tt.want || code(err) != tt.wantCode || (err == nil) != (tt.wantCode == 0) {
				t.Errorf("save answered %+v, %v, want %+v and code %v", to, err, tt.want, tt.wantCode)
			}
			if now, _ := s.content(3); now != tt.wantContent {
				t.Errorf("the file has %q, want %q", now, tt.wantContent)
			}
		})
	}
}
