package volume

import (
	"context"
	"fmt"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/andrewheberle/flarefs/client/internal/data"
	flarefsv1 "github.com/andrewheberle/flarefs/client/internal/gen/flarefs/v1"
	"github.com/andrewheberle/flarefs/client/internal/session"
	"github.com/andrewheberle/flarefs/client/internal/vfs"
	"github.com/andrewheberle/flarefs/client/internal/work"
)

// count returns how many lines have what in them.
func (l *logBuffer) count(what string) int {
	return strings.Count(l.String(), what)
}

func (l *logBuffer) logger() *slog.Logger { return slog.New(slog.NewTextHandler(l, nil)) }

// TestRecoveredThoughItsFileWasWritten fails a recovery, and then has a
// program save the file, which sets the leftover aside. The next start
// recovers it all the same, and leaves the file as the program saved it.
func TestRecoveredThoughItsFileWasWritten(t *testing.T) {
	root := t.TempDir()
	leaveDirty(t, root, nil)
	s := newServer()
	fsys := newWriteFS(t, s, root)
	left := losing(fsys, s, lose{"create_file", false, nil}, lose{"create_file", false, nil})
	if err := fsys.Recover(t.Context()); err != nil {
		t.Fatal(err)
	}
	if l := left(); len(l) != 0 {
		t.Fatalf("not lost: %v", l)
	}
	write(t, fsys, 3, "newer")
	fsys.work.Close()

	again := newWriteFS(t, s, root)
	if err := again.Recover(t.Context()); err != nil {
		t.Fatal(err)
	}
	wantOneCopy(t, s, "unsaved changes", "unsaved")
	if got, _ := s.content(3); got != "newernal" {
		t.Errorf("the file holds %q, want what the program saved", got)
	}
	wantNothingLeft(t, root)
}

// write saves text at the start of the file id, through an open of its own.
func write(t *testing.T, fsys *FS, id uint64, text string) {
	t.Helper()
	h, err := fsys.OpenWrite(t.Context(), id, true)
	if err != nil {
		t.Fatal(err)
	}
	mustWrite(t, h, text, 0)
	if err := h.Flush(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := h.Close(); err != nil {
		t.Fatal(err)
	}
}

func wantNothingLeft(t *testing.T, root string) {
	t.Helper()
	if files, err := os.ReadDir(root); err != nil || len(files) != 0 {
		t.Errorf("files left in the Working copies' folder: %v, %v; want none", files, err)
	}
}

// lacking is a file whose changes a crash left, on a server that has lost one
// of the chunks they rely on.
type lacking struct {
	t    *testing.T
	s    *server
	root string
	id   uint64
	// complete is the file with the changes, and incomplete that with zeros
	// where the chunk was.
	complete, incomplete string
	lost                 map[[32]byte][]byte
	// missing is how the log gives the bytes that are zeros.
	missing string
	extents []data.Extent
	now     time.Time
	log     *logBuffer
}

func newLacking(t *testing.T) *lacking {
	t.Helper()
	const size = 2 << 20
	l := &lacking{t: t, s: newServer(), root: t.TempDir(), now: testTime, log: &logBuffer{}}
	content := randomBytes(1, size)
	l.id = saveNew(t, newWriteFS(t, l.s, t.TempDir()), "large.pst", content)
	fsys := newWriteFS(t, l.s, l.root)
	h, err := fsys.OpenWrite(t.Context(), l.id, true)
	if err != nil {
		t.Fatal(err)
	}
	mustWrite(t, h, "edit", 0)
	c, err := fsys.extents.Get(t.Context(), l.id)
	if err != nil {
		t.Fatal(err)
	}
	fsys.work.Close() // as the client stops

	copy(content, "edit")
	l.complete = string(content)
	e := c.Extents[len(c.Extents)-2]
	l.extents = c.Extents
	l.lose(len(c.Extents) - 2)
	// Blocks are read whole, so those the chunk shares with the next are lost.
	first, end := e.Offset/4096*4096, (e.Offset+int64(e.Length)+4095)/4096*4096
	clear(content[first:end])
	l.missing = fmt.Sprintf("missing_bytes=%d-%d ", first, end-1)
	l.incomplete = string(content)
	return l
}

// start is a mount's start, with a chunk cache of its own, that recovers what
// it finds, after makes change, if not nil, what it's given.
func (l *lacking) start(change func(*FS)) *FS {
	l.t.Helper()
	fsys := newWriteFS(l.t, l.s, l.root, func(o *Options) {
		o.Logger = l.log.logger()
		o.Now = func() time.Time { return l.now }
	})
	if change != nil {
		change(fsys)
	}
	if err := fsys.Recover(l.t.Context()); err != nil {
		l.t.Fatal(err)
	}
	return fsys
}

// lose has the server lose one of the chunks.
func (l *lacking) lose(i int) {
	l.s.mu.Lock()
	defer l.s.mu.Unlock()
	hash := l.extents[i].Hash
	l.lost = map[[32]byte][]byte{hash: l.s.chunks[hash]}
	delete(l.s.chunks, hash)
}

// restore puts the lost chunk back, as a repair does.
func (l *lacking) restore() {
	l.s.mu.Lock()
	defer l.s.mu.Unlock()
	maps.Copy(l.s.chunks, l.lost)
}

// want checks which Recovered copies the server has, in the order of their
// names, which is that they were made in.
func (l *lacking) want(contents ...string) {
	l.t.Helper()
	copies := l.s.copies("unsaved changes")
	if len(copies) != len(contents) {
		l.t.Fatalf("Recovered copies %q, want %d", copies, len(contents))
	}
	for i, name := range copies {
		if got, _ := l.s.named(2, name); got != contents[i] {
			what := "something else"
			switch got {
			case l.complete:
				what = "the complete changes"
			case l.incomplete:
				what = "the incomplete ones"
			}
			l.t.Errorf("%q holds %s", name, what)
		}
	}
}

// remove deletes the only Recovered copy, as a person does.
func (l *lacking) remove() {
	l.t.Helper()
	l.want(l.incomplete)
	l.s.mu.Lock()
	defer l.s.mu.Unlock()
	for id, f := range l.s.files {
		if strings.Contains(f.name, "unsaved changes") {
			delete(l.s.files, id)
		}
	}
}

// TestRecoveryWaitsForAMissingChunk checks that changes that lack a chunk are
// saved at once with zeros in its place, and once more, whole, when it's back.
func TestRecoveryWaitsForAMissingChunk(t *testing.T) {
	const day = 24 * time.Hour
	t.Run("back at the next start", func(t *testing.T) {
		l := newLacking(t)
		l.start(nil).work.Close()
		l.want(l.incomplete)
		if l.log.count(l.missing) != 1 {
			t.Errorf("logged %s, want the bytes missing", l.log)
		}
		l.restore()
		l.start(nil).work.Close() // in the same second, by its clock
		l.want(l.incomplete, l.complete)
		wantNothingLeft(t, l.root)
	})
	t.Run("still missing, and then back", func(t *testing.T) {
		l := newLacking(t)
		l.start(nil).work.Close()
		for range 2 {
			l.now = l.now.Add(day)
			l.s.mu.Lock()
			l.s.fetches = 0
			l.s.mu.Unlock()
			l.start(nil).work.Close()
			l.want(l.incomplete)
			l.s.mu.Lock()
			// The chunk, and the one before it, which shares a block with it,
			// each once more to tell which is gone. Nothing ahead of them.
			if l.s.fetches > 4 {
				t.Errorf("%d fetches to find the chunk still missing", l.s.fetches)
			}
			l.s.mu.Unlock()
		}
		l.restore()
		l.start(nil).work.Close()
		l.want(l.incomplete, l.complete)
		wantNothingLeft(t, l.root)
	})
	t.Run("missing after 30 days", func(t *testing.T) {
		l := newLacking(t)
		l.start(nil).work.Close()
		l.now = l.now.Add(30*day - time.Second)
		l.start(nil).work.Close()
		if files, err := os.ReadDir(l.root); err != nil || len(files) == 0 {
			t.Errorf("gone before 30 days: %v, %v", files, err)
		}
		l.now = l.now.Add(time.Second)
		l.start(nil).work.Close()
		l.want(l.incomplete)
		wantNothingLeft(t, l.root)
		if l.log.count("gave up on a complete one") != 1 {
			t.Errorf("logged %s, want that it gave up", l.log)
		}
	})
	t.Run("back after 30 days", func(t *testing.T) {
		l := newLacking(t)
		l.start(nil).work.Close()
		l.now = l.now.Add(40 * day)
		l.restore()
		l.start(nil).work.Close()
		l.want(l.incomplete, l.complete)
		wantNothingLeft(t, l.root)
	})
	t.Run("the incomplete copy deleted in between", func(t *testing.T) {
		l := newLacking(t)
		l.start(nil).work.Close()
		l.remove()
		l.now = l.now.Add(day)
		l.start(nil).work.Close()
		l.want()
		l.restore()
		l.start(nil).work.Close()
		l.want(l.complete)
		wantNothingLeft(t, l.root)
	})
	t.Run("the file written meanwhile", func(t *testing.T) {
		l := newLacking(t)
		fsys := l.start(nil)
		if err := fsys.Truncate(t.Context(), l.id, 0); err != nil {
			t.Fatal(err)
		}
		write(t, fsys, l.id, "later")
		fsys.work.Close()
		l.now = l.now.Add(day)
		l.start(nil).work.Close()
		l.want(l.incomplete)
		l.restore()
		l.start(nil).work.Close()
		l.want(l.incomplete, l.complete)
		if got, _ := l.s.content(l.id); got != "later" {
			t.Error("the file lost what was saved to it")
		}
		wantNothingLeft(t, l.root)
	})
	t.Run("another chunk missing once it's back", func(t *testing.T) {
		l := newLacking(t)
		l.start(nil).work.Close()
		l.restore()
		// Far from the first, so what was missing is all there.
		l.lose(2)
		for range 2 {
			l.now = l.now.Add(day)
			l.start(nil).work.Close()
			l.want(l.incomplete)
		}
		l.restore()
		l.start(nil).work.Close()
		l.want(l.incomplete, l.complete)
		wantNothingLeft(t, l.root)
	})
	t.Run("can't be looked for after 30 days", func(t *testing.T) {
		l := newLacking(t)
		l.start(nil).work.Close()
		l.restore()
		l.now = l.now.Add(40 * day)
		l.s.mu.Lock()
		l.s.fetchErr = session.ErrDisconnected
		l.s.mu.Unlock()
		l.start(nil).work.Close()
		l.want(l.incomplete)
		l.s.mu.Lock()
		l.s.fetchErr = nil
		l.s.mu.Unlock()
		l.start(nil).work.Close()
		l.want(l.incomplete, l.complete)
		wantNothingLeft(t, l.root)
	})
	for _, landed := range []bool{true, false} {
		t.Run(map[bool]string{true: "the complete copy's reply lost, which landed", false: "the complete copy's reply lost, which didn't"}[landed], func(t *testing.T) {
			l := newLacking(t)
			l.start(nil).work.Close()
			l.restore()
			l.now = l.now.Add(day)
			l.start(func(fsys *FS) {
				losing(fsys, l.s, lose{"create_file", landed, nil}, lose{"create_file", landed, nil})
			}).work.Close()
			l.now = l.now.Add(day)
			l.start(nil).work.Close()
			l.want(l.incomplete, l.complete)
			wantNothingLeft(t, l.root)
		})
	}
	t.Run("the incomplete copy's reply lost", func(t *testing.T) {
		l := newLacking(t)
		l.start(func(fsys *FS) {
			losing(fsys, l.s, lose{"create_file", true, nil}, lose{"create_file", true, nil})
		}).work.Close()
		l.now = l.now.Add(day)
		l.start(nil).work.Close()
		l.want(l.incomplete)
		l.restore()
		l.start(nil).work.Close()
		l.want(l.incomplete, l.complete)
		wantNothingLeft(t, l.root)
	})
}

// TestRollbackDoesntWaitForAMissingChunk rolls the Volume back with changes
// that lack a chunk, and others whose recovery a lost connection puts off. The
// tries that follow are only for the others.
func TestRollbackDoesntWaitForAMissingChunk(t *testing.T) {
	restore := recoverRetry
	recoverRetry = time.Millisecond
	t.Cleanup(func() { recoverRetry = restore })
	s := newServer()
	root := t.TempDir()
	id := saveNew(t, newWriteFS(t, s, t.TempDir()), "large.pst", randomBytes(1, 2<<20))
	var mu sync.Mutex
	refused := 0
	log := &logBuffer{}
	v := testVolumeOn(t, &interceptor{s, func(_ context.Context, m *flarefsv1.ClientMessage) (bool, error) {
		mu.Lock()
		defer mu.Unlock()
		p := m.GetCreateFile().GetPath()
		if len(p) == 0 || !strings.HasPrefix(p[len(p)-1], "a (") || refused == 20 {
			return false, nil
		}
		refused++
		return true, session.ErrDisconnected
	}}, s, root)
	v.log = log.logger()
	v.opts.Logger = v.log
	for name, text := range map[string]string{"a.txt": "mine", "large.pst": "edit"} {
		h, err := v.OpenWrite(t.Context(), find(t, v, "Docs", name).ID, true)
		if err != nil {
			t.Fatal(err)
		}
		mustWrite(t, h, text, 0)
	}
	c, err := v.cur.Load().fs.extents.Get(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	e := c.Extents[len(c.Extents)-2]
	s.mu.Lock()
	delete(s.chunks, e.Hash)
	s.mu.Unlock()
	rollBack(s, v, "two")
	v.wg.Wait()
	if got := s.copies("unsaved changes"); len(got) != 2 {
		t.Errorf("Recovered copies %q, want one of each file", got)
	}
	if n := log.count("still lack chunks"); n != 0 {
		t.Errorf("looked for the missing chunk %d more times", n)
	}
	if left, err := filepath.Glob(filepath.Join(root, "work", "*.json")); err != nil || len(left) != 1 {
		t.Errorf("left: %v, %v; want the changes that lack a chunk", left, err)
	}
}

func TestRangesText(t *testing.T) {
	ranges := make([]work.Range, 12)
	for i := range ranges {
		ranges[i] = work.Range{Start: int64(i) * 100, End: int64(i)*100 + 10}
	}
	const ten = "0-9, 100-109, 200-209, 300-309, 400-409, 500-509, 600-609, 700-709, 800-809, 900-909"
	for n, want := range map[int]string{0: "", 1: "0-9", 2: "0-9, 100-109", 10: ten, 11: ten + " and 1 more", 12: ten + " and 2 more"} {
		if got := rangesText(ranges[:n]); got != want {
			t.Errorf("%d ranges: %q, want %q", n, got, want)
		}
	}
}

// droppedLine is in the log line for unsaved changes dropped on purpose.
const droppedLine = "level=INFO msg=\"a file was deleted or replaced on this machine before its changes were saved: dropped them\" file=*.txt"

// TestDroppedChangesAreLogged checks that a file that's deleted or replaced
// here with unsaved changes gets one line in the log, which doesn't name it,
// and one without gets none.
func TestDroppedChangesAreLogged(t *testing.T) {
	for _, unsaved := range []bool{true, false} {
		want := map[bool]int{true: 1}[unsaved]
		suffix := map[bool]string{true: ", unsaved", false: ", saved"}[unsaved]
		check := func(t *testing.T, log *logBuffer) {
			t.Helper()
			if got := log.count(droppedLine); got != want || log.count("dropped them") != want {
				t.Errorf("logged %d lines, want %d: %s", got, want, log)
			}
		}
		for _, tt := range removals {
			t.Run(tt.name+suffix, func(t *testing.T) {
				_, fsys, f := newUnsaved(t)
				log := &logBuffer{}
				fsys.log = log.logger()
				if !unsaved {
					if err := f.Flush(t.Context()); err != nil {
						t.Fatal(err)
					}
				}
				if err := tt.do(t.Context(), fsys); err != nil {
					t.Fatal(err)
				}
				if err := f.Close(); err != nil {
					t.Fatal(err)
				}
				check(t, log)
			})
		}
		t.Run("replaced on Windows"+suffix, func(t *testing.T) {
			_, fsys, f := newUnsaved(t)
			log := &logBuffer{}
			fsys.log = log.logger()
			if !unsaved {
				if err := f.Flush(t.Context()); err != nil {
					t.Fatal(err)
				}
			}
			_, h := mustOpen(t, fsys, vfs.OpenRequest{Path: []string{"Docs", "new.txt"}, Disposition: vfs.DispositionOpen,
				Access: vfs.Access{Read: true, Delete: true}, Share: vfs.ShareAll})
			if _, err := h.Rename(t.Context(), []string{"Docs", "a.txt"}, true); err != nil {
				t.Fatal(err)
			}
			if err := f.Close(); err != nil {
				t.Fatal(err)
			}
			check(t, log)
		})
		for _, way := range waysToDelete {
			t.Run("deleted on Windows, "+way.name+suffix, func(t *testing.T) {
				d := newDeletes(t)
				log := &logBuffer{}
				d.fsys.log = log.logger()
				b := d.open(winRead|winDelete, 0)
				a := d.openDeleter(winRead|winWrite, way.options)
				if unsaved {
					d.write(a, "mine")
				}
				d.w.Cleanup(a, "", 0)
				d.w.Close(a)
				d.w.Cleanup(b, winPathA, winCleanupDelete)
				d.w.Close(b)
				d.gone()
				check(t, log)
			})
		}
	}
}
