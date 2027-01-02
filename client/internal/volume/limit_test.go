package volume

import (
	"errors"
	"io"
	"log/slog"
	"math/rand/v2"
	"strings"
	"testing"

	"github.com/andrewheberle/flarefs/client/internal/fserr"
	flarefsv1 "github.com/andrewheberle/flarefs/client/internal/gen/flarefs/v1"
	"github.com/andrewheberle/flarefs/client/internal/vfs"
	"github.com/andrewheberle/flarefs/client/internal/winfsp"
	"github.com/andrewheberle/flarefs/client/internal/work"
)

// testMaxChunks is the limit these tests have in place of work.MaxChunks:
// 1 MiB always fits, and over 16 MiB never does.
const testMaxChunks = 16

// Parts of the log's lines about files that are too large.
const (
	cantSave    = "the file has too many chunks for a Volume"
	cantRecover = "unsaved changes can't be recovered, as they make a file with too many chunks for a Volume"
)

// newLimitedFS is newWriteFS with the limit lowered to testMaxChunks.
func newLimitedFS(t *testing.T, s *server, root string, opts ...func(*Options)) *FS {
	t.Helper()
	return newWriteFS(t, s, root, append(opts, func(o *Options) { o.Work.SetMaxChunks(testMaxChunks) })...)
}

// noise returns n random bytes, the same for the same seed. Unlike
// randomBytes, it's fast under the race detector too.
func noise(seed byte, n int) []byte {
	b := make([]byte, n)
	_, _ = rand.NewChaCha8([32]byte{seed}).Read(b)
	return b
}

func logTo(l io.Writer) func(*Options) {
	return func(o *Options) { o.Logger = slog.New(slog.NewTextHandler(l, nil)) }
}

// changeInTheMiddle writes b to h, with its first byte last: not from start to
// end, so that how many chunks it has is checked only when it's saved.
func changeInTheMiddle(t *testing.T, h vfs.File, b []byte) {
	t.Helper()
	const past = 1<<20 + 512<<10 // the size that always fits
	mustWrite(t, h, string(b[:1<<20]), 0)
	mustWrite(t, h, string(b[1<<20:past]), 1<<20)
	mustWrite(t, h, string(b[:1]), 0)
	mustWrite(t, h, string(b[past:]), past)
}

// openNew creates a file in Docs, open for writing.
func openNew(t *testing.T, fsys *FS, name string) (id uint64, h vfs.File) {
	t.Helper()
	e, h, err := fsys.Create(t.Context(), 2, name, vfs.CreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	return e.ID, h
}

// TestSaveOfAFileTooLarge saves a file changed in the middle that has too many
// chunks. It fails before anything is asked or uploaded, and the log says why,
// once for each failed save. The content can still be read, by another open
// too, and once it's cut down until it fits, it saves.
func TestSaveOfAFileTooLarge(t *testing.T) {
	s := newServer()
	var logged logBuffer
	fsys := newLimitedFS(t, s, t.TempDir(), logTo(&logged))
	id, h := openNew(t, fsys, "big.bin")
	b := noise(1, 8<<20)
	changeInTheMiddle(t, h, b)
	before := len(s.callKinds())
	for range 2 {
		if err := h.Flush(t.Context()); !errors.Is(err, vfs.ErrTooLarge) {
			t.Fatalf("Flush = %v, want ErrTooLarge", err)
		}
	}
	if kinds := s.callKinds()[before:]; len(kinds) != 0 {
		t.Errorf("the saves made the calls %q, want none", kinds)
	}
	if _, uploads, _ := s.counts(); uploads != 0 {
		t.Errorf("%d chunks uploaded, want none", uploads)
	}
	if n := strings.Count(logged.String(), cantSave); n != 2 || !strings.Contains(logged.String(), "max_chunks=16") {
		t.Errorf("logged %d lines about it, want one a save, with the limit:\n%s", n, logged.String())
	}
	if err := h.Close(); err != nil {
		t.Fatal(err)
	}
	again, err := fsys.OpenWrite(t.Context(), id, false)
	if err != nil {
		t.Fatal(err)
	}
	if got := readAll(t, again); got != string(b) {
		t.Errorf("the file reads %d bytes, want the %d written", len(got), len(b))
	}
	if err := again.Truncate(t.Context(), 1<<20); err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(again.Flush(t.Context()), again.Close()); err != nil {
		t.Fatalf("saving it cut down: %v", err)
	}
	if got, _ := s.content(id); got != string(b[:1<<20]) {
		t.Errorf("the server has %d bytes, want the first 1 MiB", len(got))
	}
}

// TestGrowsPastTheLimitSaveBySave appends to a file and saves it, over and
// over. Once it has too many chunks, the save fails, having uploaded nothing,
// and the server keeps the last good one.
func TestGrowsPastTheLimitSaveBySave(t *testing.T) {
	s := newServer()
	fsys := newLimitedFS(t, s, t.TempDir())
	id, h := openNew(t, fsys, "log.bin")
	if err := errors.Join(h.Flush(t.Context()), h.Close()); err != nil {
		t.Fatal(err)
	}
	const step = 900 << 10
	b := noise(1, 20*step)
	for n := range 20 {
		h, err := fsys.OpenWrite(t.Context(), id, false)
		if err != nil {
			t.Fatal(err)
		}
		mustWrite(t, h, string(b[n*step:(n+1)*step]), int64(n*step))
		commits, uploads, _ := s.counts()
		err = h.Flush(t.Context())
		if err == nil {
			if err := h.Close(); err != nil {
				t.Fatal(err)
			}
			continue
		}
		if !errors.Is(err, vfs.ErrTooLarge) {
			t.Fatalf("save %d = %v, want ErrTooLarge", n, err)
		}
		if c, u, _ := s.counts(); c != commits || u != uploads {
			t.Errorf("the save that failed made %d Commits and uploaded %d chunks", c-commits, u-uploads)
		}
		if got, _ := s.content(id); got != string(b[:n*step]) || n == 0 {
			t.Errorf("the server has %d bytes, want the %d of the last good save", len(got), n*step)
		}
		if got := readAll(t, h); got != string(b[:(n+1)*step]) {
			t.Errorf("the file reads %d bytes here, want all %d", len(got), (n+1)*step)
		}
		_ = h.Close()
		return
	}
	t.Fatal("no save failed")
}

// TestCountGoesOnAfterASave writes a file from start to end, saving it now
// and then, as a program that calls fsync does: the write that passes the
// limit is still refused.
func TestCountGoesOnAfterASave(t *testing.T) {
	s := newServer()
	fsys := newLimitedFS(t, s, t.TempDir())
	id, h := openNew(t, fsys, "big.bin")
	defer func() { _ = h.Close() }()
	b := noise(1, 12<<20)
	for at := 0; at < len(b); at += 512 << 10 {
		_, err := h.WriteAt(t.Context(), b[at:at+512<<10], int64(at))
		if errors.Is(err, vfs.ErrTooLarge) {
			// What was written before it fits, so it saves.
			if err := h.Flush(t.Context()); err != nil {
				t.Errorf("saving what fits: %v", err)
			}
			if got, _ := s.content(id); got != string(b[:at]) {
				t.Errorf("the server has %d bytes, want the %d before the write refused", len(got), at)
			}
			return
		}
		if err != nil {
			t.Fatal(err)
		}
		if err := h.Flush(t.Context()); err != nil {
			t.Fatalf("saving %d bytes: %v", at, err)
		}
	}
	t.Fatal("no write was refused")
}

// TestCopyOnWindowsIsToldWithoutAFlush copies a file as Windows does: it sets
// the size, writes from start to end, and closes without flushing. Windows
// can't report an error at the close, so a write has to fail, for the program
// to know, and a move to keep the original.
func TestCopyOnWindowsIsToldWithoutAFlush(t *testing.T) {
	s := newServer()
	w := winfsp.NewFS(t.Context(), newLimitedFS(t, s, t.TempDir()), slog.New(slog.DiscardHandler), nil)
	fc, _, err := w.Open(viewPath, ntOverwrite, ntRead|ntWrite, ntShareAll)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Overwrite(fc, 0, false, 0); err != nil {
		t.Fatal(err)
	}
	b := noise(1, 10<<20)
	if _, err := w.SetFileSize(fc, 17<<20, false); winfsp.Status(err) != fserr.StatusFileTooLarge {
		t.Errorf("setting a size that never fits = %v, want STATUS_FILE_TOO_LARGE", err)
	}
	if _, err := w.SetFileSize(fc, 17<<20, true); winfsp.Status(err) != fserr.StatusFileTooLarge {
		t.Errorf("allocating a size that never fits = %v, want STATUS_FILE_TOO_LARGE", err)
	}
	if _, err := w.SetFileSize(fc, uint64(len(b)), false); err != nil {
		t.Fatal(err)
	}
	err = nil
	for at := 0; at < len(b) && err == nil; at += 1 << 20 {
		_, _, err = w.Write(fc, b[at:at+1<<20], uint64(at), false, false)
	}
	if winfsp.Status(err) != fserr.StatusFileTooLarge {
		t.Errorf("writing it = %v, want a write to fail with STATUS_FILE_TOO_LARGE", err)
	}
	w.Cleanup(fc, viewPath, 0)
	w.Close(fc)
}

// TestMappedWritesAreNeverRefused sets a file's size and fills it through a
// view while it's open. No program hears if the system can't write a page back,
// and it would read as zeros, which could even make the file fit. So each is
// taken, and the save tells. Nothing is uploaded, and the content is whole.
func TestMappedWritesAreNeverRefused(t *testing.T) {
	s := newServer()
	fsys := newLimitedFS(t, s, t.TempDir())
	w := winfsp.NewFS(t.Context(), fsys, slog.New(slog.DiscardHandler), nil)
	fc, _, err := w.Open(viewPath, ntOverwrite, ntRead|ntWrite, ntShareAll)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Overwrite(fc, 0, false, 0); err != nil {
		t.Fatal(err)
	}
	b := noise(1, 5<<20)
	if _, err := w.SetFileSize(fc, uint64(len(b)), false); err != nil {
		t.Fatal(err)
	}
	const page = 64 << 10
	for at := 0; at < len(b); at += page {
		if _, _, err := w.Write(fc, b[at:at+page], uint64(at), false, true); err != nil {
			t.Fatalf("the page at %d: %v", at, err)
		}
	}
	if _, err := w.Flush(fc); winfsp.Status(err) != fserr.StatusFileTooLarge {
		t.Errorf("saving it = %v, want STATUS_FILE_TOO_LARGE", err)
	}
	h, err := fsys.OpenWrite(t.Context(), 3, false)
	if err != nil {
		t.Fatal(err)
	}
	if readAll(t, h) != string(b) {
		t.Error("the file doesn't read as it was written")
	}
	_ = h.Close()
	if _, uploads, _ := s.counts(); uploads != 0 {
		t.Errorf("%d chunks uploaded, want none", uploads)
	}
	w.Cleanup(fc, viewPath, 0)
	w.Close(fc)
}

// TestTooLargeIsToldWithoutTheServer saves a file too large after a push has
// left its name unknown. The warning names it without asking the server, which
// could wait for a reconnect.
func TestTooLargeIsToldWithoutTheServer(t *testing.T) {
	s := newServer()
	var logged logBuffer
	fsys := newLimitedFS(t, s, t.TempDir(), logTo(&logged))
	h, err := fsys.OpenWrite(t.Context(), 3, false)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = h.Close() }()
	changeInTheMiddle(t, h, noise(1, 8<<20))
	fsys.Apply([]*flarefsv1.Change{
		{Id: 3, Parent: 2, Kind: flarefsv1.ChangeKind_CHANGE_KIND_RENAMED_FROM},
		{Id: 3, Parent: 2, Kind: flarefsv1.ChangeKind_CHANGE_KIND_RENAMED_TO},
	})
	before := len(s.callKinds())
	if err := h.Flush(t.Context()); !errors.Is(err, vfs.ErrTooLarge) {
		t.Errorf("Flush = %v, want ErrTooLarge", err)
	}
	if kinds := s.callKinds()[before:]; len(kinds) != 0 {
		t.Errorf("the save made the calls %q, want none", kinds)
	}
	if got := logged.String(); strings.Count(got, cantSave) != 1 || !strings.Contains(got, "file=*.txt") {
		t.Errorf("want one line about it, with the file's path:\n%s", got)
	}
}

// TestAllocateForAFileDeletedHere allocates a size no file can have to one that
// this machine has deleted, as programs do with scratch files: it's never
// saved, so it's let through.
func TestAllocateForAFileDeletedHere(t *testing.T) {
	fsys := newLimitedFS(t, newServer(), t.TempDir())
	h, err := fsys.OpenWrite(t.Context(), 3, false)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = h.Close() }()
	if err := fsys.Allocate(t.Context(), 3, 17<<20); !errors.Is(err, vfs.ErrTooLarge) {
		t.Errorf("Allocate = %v, want ErrTooLarge", err)
	}
	if err := fsys.Unlink(t.Context(), 2, "a.txt", false); err != nil {
		t.Fatal(err)
	}
	if err := fsys.Allocate(t.Context(), 3, 17<<20); err != nil {
		t.Errorf("Allocate, once it's deleted: %v", err)
	}
}

// TestConflictedCopyTooLarge saves changes that another machine's save would
// send to a Conflicted copy, once they have too many chunks: nothing is
// uploaded, and they stay here.
func TestConflictedCopyTooLarge(t *testing.T) {
	s := newServer()
	fsys := newLimitedFS(t, s, t.TempDir())
	_, h := openNew(t, fsys, "big.bin")
	defer func() { _ = h.Close() }()
	b := noise(1, 8<<20)
	changeInTheMiddle(t, h, b)
	before := len(s.callKinds())
	c := h.(*handle).copy
	if _, err := fsys.commit(t.Context(), c, h.(*handle).id, 0, true); !errors.Is(err, vfs.ErrTooLarge) {
		t.Fatalf("the save = %v, want ErrTooLarge", err)
	}
	if kinds := s.callKinds()[before:]; len(kinds) != 0 {
		t.Errorf("the save made the calls %q, want none", kinds)
	}
	if v, ok := c.View(); !ok || !v.Dirty || v.Size != int64(len(b)) {
		t.Errorf("the Working copy is %+v, want it with its changes", v)
	}
}

// startAgain opens the Working copies in root as a start does, and recovers
// what's there. It returns what was logged, and how many times content was
// read to cut it.
func startAgain(t *testing.T, s *server, root string, then func(*FS)) (logged string, cuts int) {
	t.Helper()
	var l logBuffer
	obs := &commitObserver{}
	fsys := newLimitedFS(t, s, root, logTo(&l), func(o *Options) { o.Observer = obs })
	if err := fsys.Recover(t.Context()); err != nil {
		t.Fatal(err)
	}
	obs.mu.Lock()
	cuts = obs.chunking
	obs.mu.Unlock()
	if then != nil {
		then(fsys)
	}
	fsys.work.Close()
	return l.String(), cuts
}

// TestTooLargeIsKeptAcrossStarts leaves content with too many chunks, and some
// that fits, on this machine as the client stops. Each start keeps the first,
// says so, and doesn't try to save it. It reads it once at most, and only if
// an earlier release left it. The other is recovered. Writing the file anew
// meanwhile loses neither.
func TestTooLargeIsKeptAcrossStarts(t *testing.T) {
	b := noise(1, 8<<20)
	// leave leaves b unsaved in the file 3, with the limit.
	leave := func(t *testing.T, s *server, root string, limit int, flush bool) {
		t.Helper()
		fsys := newWriteFS(t, s, root, func(o *Options) { o.Work.SetMaxChunks(limit) })
		h, err := fsys.OpenWrite(t.Context(), 3, false)
		if err != nil {
			t.Fatal(err)
		}
		changeInTheMiddle(t, h, b)
		if flush {
			if err := h.Flush(t.Context()); !errors.Is(err, vfs.ErrTooLarge) {
				t.Fatalf("Flush = %v, want ErrTooLarge", err)
			}
		}
		_, other := openNew(t, fsys, "small.txt")
		mustWrite(t, other, "unsaved", 0)
		fsys.work.Close()
	}
	tests := []struct {
		name  string
		limit int
		flush bool
		// sameSize has the file on the server be as large, so that the start
		// compares the two.
		sameSize bool
		cuts     int // of the large content, at the first start
	}{
		{"after a failed save", testMaxChunks, true, false, 0},
		{"after a failed save, the file as large", testMaxChunks, true, true, 0},
		{"left before a save", testMaxChunks, false, false, 1},
		{"left by an earlier release", work.MaxChunks, false, false, 1},
		{"left by an earlier release, the file as large", work.MaxChunks, false, true, 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s, root := newServer(), t.TempDir()
			leave(t, s, root, tt.limit, tt.flush)
			if tt.sameSize {
				s.commitElsewhere(3, make([]byte, len(b)))
			}
			was, _ := s.content(3)
			for start := range 3 {
				_, uploads, _ := s.counts()
				var then func(*FS)
				if start == 1 {
					// A program writes the file, and the client stops before it's
					// saved.
					then = func(fsys *FS) {
						h, err := fsys.OpenWrite(t.Context(), 3, false)
						if err != nil {
							t.Fatal(err)
						}
						if err := h.Truncate(t.Context(), 0); err != nil {
							t.Fatal(err)
						}
						mustWrite(t, h, "anew", 0)
					}
				}
				logged, cuts := startAgain(t, s, root, then)
				if n := strings.Count(logged, cantRecover); n != 1 {
					t.Errorf("start %d logged %d lines about it, want one:\n%s", start, n, logged)
				}
				// The first start also cuts small.txt, and the last what was
				// written anew.
				want := 1
				switch start {
				case 0:
					want += tt.cuts
				case 1:
					want = 0
				}
				if cuts != want {
					t.Errorf("start %d cut content %d times, want %d", start, cuts, want)
				}
				if _, after, _ := s.counts(); after-uploads > 1 {
					t.Errorf("start %d uploaded %d chunks, want only the small file's", start, after-uploads)
				}
			}
			if got, _ := s.content(3); got != was {
				t.Errorf("the file on the server changed")
			}
			if got, ok := s.named(2, "small (test-host's unsaved changes 2026-12-03 090507).txt"); !ok || got != "unsaved" {
				t.Errorf("the other content wasn't recovered: %q, %t; files %q", got, ok, s.copies("unsaved changes"))
			}
			if got, ok := s.named(2, recoveredA); !ok || got != "anew" {
				t.Errorf("what was written anew wasn't recovered: %q, %t", got, ok)
			}
			// The content is all still here: a release that allows it saves it.
			fsys := newWriteFS(t, s, root, func(o *Options) { o.Work.SetMaxChunks(work.MaxChunks) })
			if err := fsys.Recover(t.Context()); err != nil {
				t.Fatal(err)
			}
			found := false
			for _, name := range s.copies("unsaved changes") {
				got, _ := s.named(2, name)
				found = found || got == string(b)
			}
			if !found {
				t.Errorf("the large content is gone: the server has %q", s.copies("unsaved changes"))
			}
		})
	}
}

// TestCutDownAfterAFailedSaveIsRecovered has the client stop after a file too
// large to save was made to fit, and before that was saved: the next start
// recovers it.
func TestCutDownAfterAFailedSaveIsRecovered(t *testing.T) {
	b := noise(1, 8<<20)
	tests := []struct {
		name   string
		change func(t *testing.T, h vfs.File)
		want   string
	}{
		{"truncated", func(t *testing.T, h vfs.File) {
			if err := h.Truncate(t.Context(), 1000); err != nil {
				t.Fatal(err)
			}
		}, string(b[:1000])},
		{"written over, at the same size", func(t *testing.T, h vfs.File) {
			mustWrite(t, h, strings.Repeat("\x00", 8<<20), 0)
		}, strings.Repeat("\x00", 8<<20)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s, root := newServer(), t.TempDir()
			fsys := newLimitedFS(t, s, root)
			h, err := fsys.OpenWrite(t.Context(), 3, false)
			if err != nil {
				t.Fatal(err)
			}
			changeInTheMiddle(t, h, b)
			if err := h.Flush(t.Context()); !errors.Is(err, vfs.ErrTooLarge) {
				t.Fatalf("Flush = %v, want ErrTooLarge", err)
			}
			tt.change(t, h)
			fsys.work.Close()
			if logged, _ := startAgain(t, s, root, nil); strings.Contains(logged, cantRecover) {
				t.Errorf("the start took it for too large:\n%s", logged)
			}
			if got, ok := s.named(2, recoveredA); !ok || got != tt.want {
				t.Errorf("recovered %d bytes, %t: want the %d left", len(got), ok, len(tt.want))
			}
		})
	}
}

// TestTooLargeAtARollback has the Volume rolled back, twice, with content too
// large to save: it's kept, and the log says so once.
func TestTooLargeAtARollback(t *testing.T) {
	s, root := newServer(), t.TempDir()
	var logged logBuffer
	fsys := newLimitedFS(t, s, root, logTo(&logged))
	h, err := fsys.OpenWrite(t.Context(), 3, false)
	if err != nil {
		t.Fatal(err)
	}
	changeInTheMiddle(t, h, noise(1, 8<<20))
	fsys.work.Close()
	for range 2 {
		states, _, err := fsys.work.Leftovers(t.Context())
		if err != nil || len(states) != 1 {
			t.Fatalf("%d leftovers, %v: want one", len(states), err)
		}
		if kept, err := fsys.recoverOne(t.Context(), fsys.work, states[0], "rolled back"); err != nil || !kept {
			t.Errorf("recoverOne = %t, %v, want it kept", kept, err)
		}
	}
	if n := strings.Count(logged.String(), cantRecover); n != 1 {
		t.Errorf("logged %d lines about it, want one:\n%s", n, logged.String())
	}
	if kinds := s.callKinds(); countOf(kinds, "create_file") != 0 {
		t.Errorf("calls %q, want no CreateFile", kinds)
	}
}
