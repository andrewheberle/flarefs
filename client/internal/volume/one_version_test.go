package volume

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/andrewheberle/flarefs/client/internal/data"
	flarefsv1 "github.com/andrewheberle/flarefs/client/internal/gen/flarefs/v1"
	"github.com/andrewheberle/flarefs/client/internal/session"
	"github.com/andrewheberle/flarefs/client/internal/vfs"
)

// half reads 4 bytes of f at off: half of the 8-byte files these tests use.
func half(t *testing.T, f vfs.File, off int64) string {
	t.Helper()
	b := make([]byte, 4)
	n, err := f.ReadAt(t.Context(), b, off)
	if err != nil {
		return string(b[:n]) + ": " + err.Error()
	}
	return string(b[:n])
}

// theirs has another Session save the file, in place, and tells this one.
func theirs(s *server, fsys *FS) {
	s.commitElsewhere(3, []byte("theirs!!"))
	pushContent(s, fsys, 3)
}

var (
	classicRead  = vfs.OpenRequest{Path: aPath, Disposition: vfs.DispositionOpen, Access: vfs.Access{Read: true}, Share: vfs.ShareAll}
	classicWrite = vfs.OpenRequest{Path: aPath, Disposition: vfs.DispositionOpen, Access: vfs.Access{Read: true, Write: true}, Share: vfs.ShareAll}
)

// opener opens a.txt to read or to write, as Windows or Linux does.
type opener struct {
	name        string
	read, write func(t *testing.T, fsys *FS) vfs.File
	// closed is the application's close, before the open is let go of.
	closed func(t *testing.T, f vfs.File)
}

func openers() []opener {
	classic := func(req vfs.OpenRequest) func(*testing.T, *FS) vfs.File {
		return func(t *testing.T, fsys *FS) vfs.File {
			_, h := mustOpen(t, fsys, req)
			return h
		}
	}
	must := func(t *testing.T, f vfs.File, err error) vfs.File {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return f
	}
	return []opener{
		{
			name: "Windows", read: classic(classicRead), write: classic(classicWrite),
			closed: func(t *testing.T, f vfs.File) {
				if err := f.(vfs.Handle).Cleanup(t.Context(), false); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name: "Linux",
			read: func(t *testing.T, fsys *FS) vfs.File {
				f, err := fsys.OpenRead(t.Context(), 3)
				return must(t, f, err)
			},
			write: func(t *testing.T, fsys *FS) vfs.File {
				f, err := fsys.OpenWrite(t.Context(), 3, true)
				return must(t, f, err)
			},
			closed: func(t *testing.T, f vfs.File) {
				if err := f.Flush(t.Context()); err != nil {
					t.Fatal(err)
				}
			},
		},
	}
}

// TestAnOpenKeepsItsVersion reads half of a file through an open, has
// another Session save the file in place, opens it again here, and reads
// the other half. Each open must read one version throughout: the older one
// what it was reading, and the new one the other Session's (ADR 0043,
// #617).
func TestAnOpenKeepsItsVersion(t *testing.T) {
	for _, o := range openers() {
		for _, saved := range []bool{true, false} {
			for _, again := range []string{"to read", "to write", "to write, and writes"} {
				name := o.name + ", opened again " + again
				if saved {
					name += ", after a save here"
				}
				t.Run(name, func(t *testing.T) {
					s := newServer()
					fsys := newWriteFS(t, s, t.TempDir())
					want := "original"
					var writer vfs.File
					if saved {
						want = "mineinal"
						writer = o.write(t, fsys)
						mustWrite(t, writer, "mine", 0)
					}
					reader := o.read(t, fsys)
					if got := half(t, reader, 0); got != want[:4] {
						t.Fatalf("the reader's first half is %q, want %q", got, want[:4])
					}
					if saved {
						o.closed(t, writer)
						if err := writer.Close(); err != nil {
							t.Fatal(err)
						}
					}
					theirs(s, fsys)

					newer := "theirs!!"
					var next vfs.File
					if again == "to read" {
						next = o.read(t, fsys)
					} else {
						next = o.write(t, fsys)
					}
					if again == "to write, and writes" {
						mustWrite(t, next, "NEW", 5)
						newer = "theirNEW"
					}
					if got := half(t, reader, 4); got != want[4:] {
						t.Errorf("the reader's second half is %q, want %q, of the version it was reading", got, want[4:])
					}
					if got := half(t, next, 0) + half(t, next, 4); got != newer {
						t.Errorf("the new open reads %q, want %q", got, newer)
					}
					// A save made here through the new open isn't the
					// reader's to see either: it's built on another version.
					o.closed(t, next)
					if got := half(t, reader, 0) + half(t, reader, 4); got != want {
						t.Errorf("the reader then reads %q, want %q", got, want)
					}
					for _, f := range []vfs.File{next, reader} {
						if err := f.Close(); err != nil {
							t.Errorf("Close: %v", err)
						}
					}
					if got, _ := s.content(3); got != newer {
						t.Errorf("the file has %q, want %q", got, newer)
					}
					if n := fsys.work.Len(); n != 0 {
						t.Errorf("%d Working copies left once everything closed", n)
					}
				})
			}
		}
	}
}

// TestOpensOfOneVersionShareIt checks that programs on this machine see each
// other's changes as they're written, and after they're saved, as they do on
// a local file system. That goes for a reader that opened the file before
// the program that writes it (#619), and whatever older version is open.
func TestOpensOfOneVersionShareIt(t *testing.T) {
	for _, o := range openers() {
		for _, read := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s, read before the write: %t", o.name, read), func(t *testing.T) {
				s := newServer()
				fsys := newWriteFS(t, s, t.TempDir())
				old := o.read(t, fsys)
				_ = half(t, old, 0)
				theirs(s, fsys)
				before := o.read(t, fsys)
				if read {
					if got := half(t, before, 0); got != "thei" {
						t.Fatalf("the reader reads %q", got)
					}
				}
				w := o.write(t, fsys)
				mustWrite(t, w, "MINE", 0)
				during := o.read(t, fsys)
				for name, r := range map[string]vfs.File{"opened before the write": before, "opened after it": during} {
					if got := half(t, r, 0) + half(t, r, 4); got != "MINErs!!" {
						t.Errorf("a reader %s reads %q before the save, want the change", name, got)
					}
				}
				o.closed(t, w)
				if err := w.Close(); err != nil {
					t.Fatal(err)
				}
				after := o.read(t, fsys)
				for name, r := range map[string]vfs.File{"opened before the write": before, "opened after it": during, "opened after the save": after} {
					if got := half(t, r, 0) + half(t, r, 4); got != "MINErs!!" {
						t.Errorf("a reader %s reads %q after the save, want it", name, got)
					}
				}
				if got := half(t, old, 0) + half(t, old, 4); got != "original" {
					t.Errorf("the reader of the older version reads %q", got)
				}
				for _, f := range []vfs.File{old, before, during, after} {
					if err := f.Close(); err != nil {
						t.Error(err)
					}
				}
				if n := fsys.work.Len(); n != 0 {
					t.Errorf("%d Working copies left", n)
				}
			})
		}
	}
}

// TestAReaderSeesAnEmptiedFile empties and rewrites a file through opens
// and calls of their own, as a shell's redirection does, while a reader has
// it open.
func TestAReaderSeesAnEmptiedFile(t *testing.T) {
	s := newServer()
	fsys := newWriteFS(t, s, t.TempDir())
	r, err := fsys.OpenRead(t.Context(), 3)
	if err != nil {
		t.Fatal(err)
	}
	_ = half(t, r, 0)
	if err := fsys.Truncate(t.Context(), 3, 0); err != nil {
		t.Fatal(err)
	}
	if got := half(t, r, 0); got != ": EOF" {
		t.Errorf("the reader reads %q of the emptied file", got)
	}
	w, err := fsys.OpenWrite(t.Context(), 3, false)
	if err != nil {
		t.Fatal(err)
	}
	mustWrite(t, w, "new", 0)
	if err := errors.Join(w.Flush(t.Context()), w.Close()); err != nil {
		t.Fatal(err)
	}
	if got := half(t, r, 0); got != "new: EOF" {
		t.Errorf("the reader reads %q once it's rewritten, want %q", got, "new: EOF")
	}
	if err := r.Close(); err != nil {
		t.Error(err)
	}
}

// TestReadersMakeNoCalls checks that a reader that shares a Working copy
// makes the calls it did when it didn't: one for the file's chunk list, and
// none if this machine has the content.
func TestReadersMakeNoCalls(t *testing.T) {
	s := newServer()
	fsys := newWriteFS(t, s, t.TempDir())
	if _, err := fsys.ReadDir(t.Context(), 2); err != nil {
		t.Fatal(err)
	}
	calls := func(f func()) []string {
		n := len(s.callKinds())
		f()
		return s.callKinds()[n:]
	}
	var r vfs.File
	if got := calls(func() {
		var err error
		if r, err = fsys.OpenRead(t.Context(), 3); err != nil {
			t.Fatal(err)
		}
	}); !slices.Equal(got, []string{"get_extents"}) {
		t.Errorf("a first open makes %q, want one for the chunk list", got)
	}
	if got := calls(func() {
		_ = half(t, r, 0)
		if err := r.Close(); err != nil {
			t.Fatal(err)
		}
	}); len(got) != 0 {
		t.Errorf("reading and closing it makes %q, want nothing: it holds no Handle", got)
	}
	w, err := fsys.OpenWrite(t.Context(), 3, true)
	if err != nil {
		t.Fatal(err)
	}
	mustWrite(t, w, "mine", 0)
	if got := calls(func() {
		if r, err = fsys.OpenRead(t.Context(), 3); err != nil {
			t.Fatal(err)
		}
		_ = half(t, r, 0)
	}); len(got) != 0 {
		t.Errorf("an open of a file being written here makes %q", got)
	}
	if err := errors.Join(r.Close(), w.Flush(t.Context()), w.Close()); err != nil {
		t.Error(err)
	}
}

// TestAViewOfAnOlderVersionStaysOut checks a view that outlives its close,
// once a program here has the other Session's newer version open. The view's
// pages go on coming from its own version, and what's written through it
// never reaches the newer one: before #617, the file became a mix of both.
func TestAViewOfAnOlderVersionStaysOut(t *testing.T) {
	for _, wrote := range []bool{false, true} {
		name := "only read"
		want := "original"
		if wrote {
			name, want = "written before its close", "mineinal"
		}
		t.Run(name, func(t *testing.T) {
			s := newServer()
			fsys := newWriteFS(t, s, t.TempDir())
			_, view := mustOpen(t, fsys, classicWrite)
			if wrote {
				mustWrite(t, view, "mine", 0)
			}
			_ = half(t, view, 0)
			if err := view.Cleanup(t.Context(), false); err != nil {
				t.Fatal(err)
			}
			theirs(s, fsys)
			_, w := mustOpen(t, fsys, classicWrite)
			mustWrite(t, w, "NEW", 5)
			if got := half(t, view, 4); got != want[4:] {
				t.Errorf("the view's second half is %q, want %q", got, want[4:])
			}
			// Kept for a Conflicted copy, and never the file's.
			_, werr := view.WriteAt(t.Context(), []byte("LATE"), 0)
			if err := errors.Join(w.Cleanup(t.Context(), false), w.Close()); err != nil {
				t.Fatal(err)
			}
			ferr := view.Flush(t.Context())
			if err := view.Close(); err != nil {
				t.Error(err)
			}
			if got, _ := s.content(3); got != "theirNEW" {
				t.Errorf("the file has %q, want %q: the view's write reached it (WriteAt = %v, Flush = %v)", got, "theirNEW", werr, ferr)
			}
			if got, _ := s.named(2, conflictedA); got != "LATEinal" {
				t.Errorf("the Conflicted copy has %q, want %q", got, "LATEinal")
			}
		})
	}
}

// TestAReaderOutlivesAConflictedSave checks a reader of changes this
// machine then saves to a Conflicted copy: it goes on reading them, not the
// version that beat them.
func TestAReaderOutlivesAConflictedSave(t *testing.T) {
	for _, o := range openers() {
		t.Run(o.name, func(t *testing.T) {
			s := newServer()
			fsys := newWriteFS(t, s, t.TempDir())
			w := o.write(t, fsys)
			mustWrite(t, w, "mine", 0)
			r := o.read(t, fsys)
			if got := half(t, r, 0); got != "mine" {
				t.Fatalf("the reader reads %q", got)
			}
			s.commitElsewhere(3, []byte("theirs!!"))
			if err := w.Flush(t.Context()); !errors.Is(err, vfs.ErrChangedElsewhere) {
				t.Fatalf("Flush = %v, want vfs.ErrChangedElsewhere", err)
			}
			if got := half(t, r, 4); got != "inal" {
				t.Errorf("the reader's second half is %q, want %q", got, "inal")
			}
			next := o.read(t, fsys)
			if got := half(t, next, 0); got != "thei" {
				t.Errorf("a new open reads %q, want the other Session's version", got)
			}
			if err := errors.Join(w.Close(), r.Close(), next.Close()); err != nil {
				t.Error(err)
			}
			if n := fsys.work.Len(); n != 0 {
				t.Errorf("%d Working copies left", n)
			}
		})
	}
}

// TestAnOverwriteHereLeavesOlderReaders checks a reader of an older version
// when this machine overwrites the newer one: the content dropped is the
// newer version's, not the reader's.
func TestAnOverwriteHereLeavesOlderReaders(t *testing.T) {
	s := newServer()
	fsys := newWriteFS(t, s, t.TempDir())
	_, w := mustOpen(t, fsys, classicWrite)
	mustWrite(t, w, "mine", 0)
	_, r := mustOpen(t, fsys, classicRead)
	_ = half(t, r, 0)
	if err := errors.Join(w.Cleanup(t.Context(), false), w.Close()); err != nil {
		t.Fatal(err)
	}
	theirs(s, fsys)
	req := classicWrite
	req.Disposition = vfs.DispositionOverwrite
	_, o := mustOpen(t, fsys, req)
	mustWrite(t, o, "over", 0)
	if got := half(t, r, 4); got != "inal" {
		t.Errorf("the reader's second half is %q, want %q", got, "inal")
	}
	if err := errors.Join(o.Cleanup(t.Context(), false), o.Close(), r.Close()); err != nil {
		t.Error(err)
	}
	if got, _ := s.content(3); got != "over" {
		t.Errorf("the file has %q", got)
	}
}

// TestAnOlderCopyDoesntCountAsGrowth checks a Volume with a size limit: a
// view's write to an older version, and the Conflicted copy it goes to,
// leave the count of what's unsaved in the newer version alone. The two
// share the file's ID, which that count goes by.
func TestAnOlderCopyDoesntCountAsGrowth(t *testing.T) {
	s := newServer()
	fsys := newWriteFS(t, s, t.TempDir())
	fsys.SetUsage(session.Usage{Limited: true, Size: 1000, Used: 100})
	_, view := mustOpen(t, fsys, classicWrite)
	mustWrite(t, view, "mine", 0)
	if err := view.Cleanup(t.Context(), false); err != nil {
		t.Fatal(err)
	}
	theirs(s, fsys)
	_, w := mustOpen(t, fsys, classicWrite)
	mustWrite(t, w, strings.Repeat("n", 58), 0) // 50 bytes past the 8 saved
	want := fsys.Space().Free
	if want != 850 {
		t.Fatalf("%d bytes free with 50 unsaved, want 850", want)
	}
	if _, err := view.WriteAt(t.Context(), []byte("LATE"), 0); err != nil {
		t.Fatal(err)
	}
	if got := fsys.Space().Free; got != want {
		t.Errorf("%d bytes free after the view's write, want %d still", got, want)
	}
	if err := view.Flush(t.Context()); !errors.Is(err, vfs.ErrChangedElsewhere) {
		t.Fatalf("Flush = %v, want vfs.ErrChangedElsewhere", err)
	}
	if got := fsys.Space().Free; got != want {
		t.Errorf("%d bytes free after its Conflicted copy, want %d still", got, want)
	}
	if err := errors.Join(view.Close(), w.Cleanup(t.Context(), false), w.Close()); err != nil {
		t.Error(err)
	}
	if got := fsys.Space().Free; got != 900 {
		t.Errorf("%d bytes free once all's saved, want 900 until the server's next count", got)
	}
}

// TestAnOverwriteOfAChangedFile overwrites a file, as Windows does with an
// open it has just made, after another Session saved it in between. A reader
// of the version the open was first of keeps that version, and the open is of
// the new one from then on: later opens see what it writes, and it sees what
// they do.
func TestAnOverwriteOfAChangedFile(t *testing.T) {
	for _, between := range []bool{false, true} {
		t.Run(fmt.Sprintf("opened in between=%t", between), func(t *testing.T) {
			s := newServer()
			fsys := newWriteFS(t, s, t.TempDir())
			_, w := mustOpen(t, fsys, classicWrite)
			mustWrite(t, w, "mine", 0)
			_, r := mustOpen(t, fsys, classicRead)
			if got := half(t, r, 0); got != "mine" {
				t.Fatalf("the reader starts with %q", got)
			}
			if err := errors.Join(w.Cleanup(t.Context(), false), w.Close()); err != nil {
				t.Fatal(err)
			}
			_, o := mustOpen(t, fsys, classicWrite)
			theirs(s, fsys)
			var newer vfs.Handle
			if between {
				_, newer = mustOpen(t, fsys, classicRead)
				if got := half(t, newer, 0); got != "thei" {
					t.Fatalf("the open in between starts with %q", got)
				}
			}
			if _, err := o.Overwrite(t.Context(), false, 0); err != nil {
				t.Fatal(err)
			}
			if got := half(t, r, 4); got != "inal" {
				t.Errorf("the reader's second half is %q, want %q, of the version it was reading", got, "inal")
			}
			_, next := mustOpen(t, fsys, classicWrite)
			mustWrite(t, next, "over", 0)
			for name, h := range map[string]vfs.Handle{"the overwriting open": o, "the open in between": newer} {
				if h == nil {
					continue
				}
				if got := half(t, h, 0); got != "over" {
					t.Errorf("%s reads %q once the file is written here, want %q", name, got, "over")
				}
			}
			if err := errors.Join(next.Cleanup(t.Context(), false), next.Close(), o.Close(), r.Close()); err != nil {
				t.Error(err)
			}
			if newer != nil {
				if err := newer.Close(); err != nil {
					t.Error(err)
				}
			}
			if n := fsys.work.Len(); n != 0 {
				t.Errorf("%d Working copies left", n)
			}
		})
	}
}

// overwriters overwrite a.txt, as one open or as Windows does: an open, and
// then its overwrite.
var overwriters = map[string]func(t *testing.T, fsys *FS) vfs.Handle{
	"an open that overwrites": func(t *testing.T, fsys *FS) vfs.Handle {
		req := classicWrite
		req.Disposition = vfs.DispositionOverwrite
		_, h := mustOpen(t, fsys, req)
		return h
	},
	"an open, then its overwrite": func(t *testing.T, fsys *FS) vfs.Handle {
		_, h := mustOpen(t, fsys, classicWrite)
		if _, err := h.Overwrite(t.Context(), false, 0); err != nil {
			t.Fatal(err)
		}
		return h
	},
	"an open, then its overwrite on an older server": func(t *testing.T, fsys *FS) vfs.Handle {
		fsys.acceptsAttributes = nil
		_, h := mustOpen(t, fsys, classicWrite)
		if _, err := h.Overwrite(t.Context(), false, 0); err != nil {
			t.Fatal(err)
		}
		return h
	},
}

// TestAnOverwriteKeepsUnsavedChangesToAnOlderVersion overwrites a file that
// another program here has unsaved changes to. If another Session saved the
// file since, those were never changes to what's overwritten, so they go to a
// Conflicted copy, as they would without the overwrite. Otherwise they're
// gone, as on a local disk.
func TestAnOverwriteKeepsUnsavedChangesToAnOlderVersion(t *testing.T) {
	const conflicted = "a (test-host's conflicted copy 2026-12-03 090507).txt"
	for how, overwrite := range overwriters {
		for _, elsewhere := range []string{"", "saved elsewhere", "saved elsewhere, and told"} {
			for _, when := range []string{"before the overwriter writes", "after the overwriter saves", "after writing more"} {
				t.Run(fmt.Sprintf("%s, %s, saved %s", how, elsewhere, when), func(t *testing.T) {
					s := newServer()
					fsys := newWriteFS(t, s, t.TempDir())
					_, a := mustOpen(t, fsys, classicWrite)
					mustWrite(t, a, "mine", 0)
					want := ""
					if elsewhere != "" {
						want = "mineinal"
						s.commitElsewhere(3, []byte("theirs!!"))
					}
					told := elsewhere == "saved elsewhere, and told"
					if told {
						pushContent(s, fsys, 3)
					}
					b := overwrite(t, fsys)
					var err error
					if when == "before the overwriter writes" {
						err = a.Flush(t.Context())
					}
					mustWrite(t, b, "over", 0)
					if err := errors.Join(b.Cleanup(t.Context(), false), b.Close()); err != nil {
						t.Errorf("the overwriter's save: %v", err)
					}
					file := "over"
					if when == "after writing more" {
						_, werr := a.WriteAt(t.Context(), []byte("MORE"), 0)
						switch {
						case told:
							if !errors.Is(werr, vfs.ErrChangedElsewhere) {
								t.Errorf("writing more = %v, want vfs.ErrChangedElsewhere", werr)
							}
						case werr != nil:
							t.Error(werr)
						case elsewhere != "":
							want = "MOREinal"
						default:
							file = "MORE"
						}
					}
					if when != "before the overwriter writes" {
						err = a.Flush(t.Context())
					}
					if failed := errors.Is(err, vfs.ErrChangedElsewhere); failed != (want != "") || !failed && err != nil {
						t.Errorf("the save of the unsaved changes = %v, want vfs.ErrChangedElsewhere: %t", err, want != "")
					}
					if got, ok := s.named(2, conflicted); got != want || ok != (want != "") {
						t.Errorf("the Conflicted copy has %q, %t; want %q", got, ok, want)
					}
					if got, _ := s.content(3); got != file {
						t.Errorf("the file has %q, want %q", got, file)
					}
					if err := a.Close(); err != nil {
						t.Error(err)
					}
					if n := fsys.work.Len(); n != 0 {
						t.Errorf("%d Working copies left", n)
					}
				})
			}
		}
	}
}

// TestAnOverwriteKeepsWhatCouldntBeSaved is for changes to an older version
// that no open has any more, as after a save that failed: nothing's left to
// save them to a Conflicted copy, so the next start makes a Recovered copy.
func TestAnOverwriteKeepsWhatCouldntBeSaved(t *testing.T) {
	for how, overwrite := range overwriters {
		t.Run(how, func(t *testing.T) {
			s := newServer()
			root := t.TempDir()
			fsys := newWriteFS(t, s, root)
			_, a := mustOpen(t, fsys, classicWrite)
			mustWrite(t, a, "mine", 0)
			if err := a.Close(); err != nil {
				t.Fatal(err)
			}
			theirs(s, fsys)
			b := overwrite(t, fsys)
			mustWrite(t, b, "over", 0)
			if err := errors.Join(b.Cleanup(t.Context(), false), b.Close()); err != nil {
				t.Fatal(err)
			}
			fsys.work.Close()

			again := newWriteFS(t, s, root)
			if err := again.Recover(t.Context()); err != nil {
				t.Fatal(err)
			}
			if got, ok := s.named(2, "a (test-host's unsaved changes 2026-12-03 090507).txt"); got != "mineinal" {
				t.Errorf("the Recovered copy has %q, %t; want %q", got, ok, "mineinal")
			}
			if got, _ := s.content(3); got != "over" {
				t.Errorf("the file has %q, want %q", got, "over")
			}
		})
	}
}

// TestADeleteLeavesOlderReaders deletes a file at the close of an open made
// before another Session saved it. A reader of that same older version keeps
// it.
func TestADeleteLeavesOlderReaders(t *testing.T) {
	s := newServer()
	fsys := newWriteFS(t, s, t.TempDir())
	_, w := mustOpen(t, fsys, classicWrite)
	mustWrite(t, w, "mine", 0)
	_, r := mustOpen(t, fsys, classicRead)
	if got := half(t, r, 0); got != "mine" {
		t.Fatalf("the reader starts with %q", got)
	}
	if err := errors.Join(w.Cleanup(t.Context(), false), w.Close()); err != nil {
		t.Fatal(err)
	}
	req := classicRead
	req.Access.Delete = true
	_, d := mustOpen(t, fsys, req)
	theirs(s, fsys)
	if _, err := d.SetDelete(t.Context(), true); err != nil {
		t.Fatal(err)
	}
	if err := d.Cleanup(t.Context(), true); err != nil {
		t.Fatal(err)
	}
	if got := half(t, r, 4); got != "inal" {
		t.Errorf("the reader's second half is %q, want %q, of the version it was reading", got, "inal")
	}
}

// onInvalidate is an Invalidator that runs a function the first time it's
// told of a file's change.
type onInvalidate struct{ f func() }

func (o *onInvalidate) InvalidateInode(uint64) {
	if f := o.f; f != nil {
		o.f = nil
		f()
	}
}
func (*onInvalidate) InvalidateEntry(uint64, string) {}
func (*onInvalidate) InvalidateAttributes(uint64)    {}

// TestGrowthIsTheCurrentCopys has a write, and saves, finish after another
// open got a newer version and wrote to it. What counts as the file's unsaved
// growth is then the newer Working copy's, and the older one's end leaves it
// alone.
func TestGrowthIsTheCurrentCopys(t *testing.T) {
	const grown = 58 // 50 bytes past the 8 saved
	// newer opens the version another Session saved, and writes to it.
	newer := func(t *testing.T, s *server, fsys *FS) {
		theirs(s, fsys)
		_, w := mustOpen(t, fsys, classicWrite)
		mustWrite(t, w, strings.Repeat("n", grown), 0)
	}
	for _, tt := range []struct {
		name string
		do   func(t *testing.T, s *server, fsys *FS, older *handle)
	}{
		{"a write", func(t *testing.T, s *server, fsys *FS, older *handle) {
			done, err := older.reserve(t.Context(), 20)
			if err != nil {
				t.Fatal(err)
			}
			newer(t, s, fsys)
			done()
		}},
		{"a save", func(t *testing.T, s *server, fsys *FS, older *handle) {
			newer(t, s, fsys)
			fsys.savedCopy(3, 2, 500, older.copy)
		}},
		{"a conflicted save", func(t *testing.T, s *server, fsys *FS, older *handle) {
			mustWrite(t, older, "mine", 0)
			s.commitElsewhere(3, []byte("theirs!!"))
			// The save has gone to its Conflicted copy by the time it tells
			// of the version it was refused for.
			fsys.SetInvalidator(&onInvalidate{func() { newer(t, s, fsys) }})
			if err := older.Flush(t.Context()); !errors.Is(err, vfs.ErrChangedElsewhere) {
				t.Fatalf("Flush = %v, want vfs.ErrChangedElsewhere", err)
			}
		}},
		{"a conflicted save, during a write", func(t *testing.T, s *server, fsys *FS, _ *handle) {
			theirs(s, fsys)
			_, w := mustOpen(t, fsys, classicWrite)
			h := w.(*handle)
			if err := h.fill(t.Context(), false); err != nil {
				t.Fatal(err)
			}
			done, err := h.reserve(t.Context(), grown)
			if err != nil {
				t.Fatal(err)
			}
			fsys.keptAfterConflict(t.Context(), 3, fsys.growthOf(3))
			if _, err := h.copy.WriteAt(t.Context(), []byte(strings.Repeat("n", grown)), 0); err != nil {
				t.Fatal(err)
			}
			done()
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s := newServer() // a.txt holds 8 bytes
			fsys := newWriteFS(t, s, t.TempDir())
			fsys.SetUsage(session.Usage{Limited: true, Size: 1000, Used: 100})
			_, older := mustOpen(t, fsys, classicWrite)
			tt.do(t, s, fsys, older.(*handle))
			if got := fsys.Space().Free; got != 850 {
				t.Errorf("%d bytes free with 50 unsaved, want 850", got)
			}
		})
	}
}

// TestAReaderOpensOneVersion opens a file to read while another Session saves
// it and a program here opens the newer version to write. The reader has
// loaded the older version's chunk list by then, so that's what it reads
// throughout, whatever the writer writes.
func TestAReaderOpensOneVersion(t *testing.T) {
	s := newServer()
	fsys := newWriteFS(t, s, t.TempDir())
	var w vfs.File
	meanwhile := func() {
		theirs(s, fsys)
		var err error
		if w, err = fsys.OpenWrite(t.Context(), 3, true); err != nil {
			t.Fatal(err)
		}
	}
	fsys.extents = data.NewExtentCache(callerFunc(func(ctx context.Context, m *flarefsv1.ClientMessage) (*flarefsv1.Reply, error) {
		reply, err := s.Call(ctx, m)
		if do := meanwhile; do != nil && m.GetGetExtents() != nil {
			meanwhile = nil
			do()
		}
		return reply, err
	}), nil)
	r, err := fsys.OpenRead(t.Context(), 3)
	if err != nil {
		t.Fatal(err)
	}
	first := half(t, r, 0)
	mustWrite(t, w, "MINEMINE", 0)
	got := first + half(t, r, 4)
	if got != "original" && got != "theirs!!" && got != "MINEMINE" && got != "theiMINE" {
		t.Errorf("the reader read %q, a mix of two versions", got)
	}
	if got == "theiMINE" {
		t.Log("the reader opened the newer version, and saw it written")
	}
	next, err := fsys.OpenRead(t.Context(), 3)
	if err != nil {
		t.Fatal(err)
	}
	if got := half(t, next, 0) + half(t, next, 4); got != "MINEMINE" {
		t.Errorf("a new open reads %q, want what's being written, MINEMINE", got)
	}
	if err := errors.Join(r.Close(), next.Close(), w.Flush(t.Context()), w.Close()); err != nil {
		t.Error(err)
	}
	if n := fsys.work.Len(); n != 0 {
		t.Errorf("%d Working copies left", n)
	}
}

// TestAReaderOpensWhatAWriterHas opens a file to read that a program here has
// just opened to write, at a version newer than the chunk list this machine
// has cached. The reader asks for the newer list, to read what the writer
// does.
func TestAReaderOpensWhatAWriterHas(t *testing.T) {
	s := newServer()
	fsys := newWriteFS(t, s, t.TempDir())
	early, err := fsys.OpenRead(t.Context(), 3)
	if err != nil {
		t.Fatal(err)
	}
	if got := half(t, early, 0); got != "orig" {
		t.Fatalf("the first reader starts with %q", got)
	}
	s.commitElsewhere(3, []byte("theirs!!"))
	w, err := fsys.OpenWrite(t.Context(), 3, true)
	if err != nil {
		t.Fatal(err)
	}
	r, err := fsys.OpenRead(t.Context(), 3)
	if err != nil {
		t.Fatal(err)
	}
	if got := half(t, r, 0); got != "thei" {
		t.Errorf("the reader starts with %q, want %q", got, "thei")
	}
	mustWrite(t, w, "MINE", 4)
	if got := half(t, r, 0) + half(t, r, 4); got != "theiMINE" {
		t.Errorf("the reader then reads %q, want %q", got, "theiMINE")
	}
	if got := half(t, early, 4); got != "inal" {
		t.Errorf("the first reader's second half is %q, want %q", got, "inal")
	}
	if err := errors.Join(early.Close(), r.Close(), w.Flush(t.Context()), w.Close()); err != nil {
		t.Error(err)
	}
}

// TestAReaderOpensAheadOfThePush opens a file to read that another Session has
// just saved, before this one has heard. The chunk list is the new version's,
// so that's the version it opens, and it shares it with a program here that
// opens the file to write.
func TestAReaderOpensAheadOfThePush(t *testing.T) {
	s := newServer()
	fsys := newWriteFS(t, s, t.TempDir())
	if _, err := fsys.ReadDir(t.Context(), 2); err != nil {
		t.Fatal(err)
	}
	s.commitElsewhere(3, []byte("theirs!!"))
	r, err := fsys.OpenRead(t.Context(), 3)
	if err != nil {
		t.Fatal(err)
	}
	w, err := fsys.OpenWrite(t.Context(), 3, true)
	if err != nil {
		t.Fatal(err)
	}
	if got := half(t, r, 0); got != "thei" {
		t.Errorf("the reader starts with %q, want %q", got, "thei")
	}
	mustWrite(t, w, "MINE", 4)
	if got := half(t, r, 4); got != "MINE" {
		t.Errorf("the reader's second half is %q, want what was written here, %q", got, "MINE")
	}
	if err := errors.Join(r.Close(), w.Flush(t.Context()), w.Close()); err != nil {
		t.Error(err)
	}
}

// callerFunc is a Caller made of a function.
type callerFunc func(context.Context, *flarefsv1.ClientMessage) (*flarefsv1.Reply, error)

func (f callerFunc) Call(ctx context.Context, m *flarefsv1.ClientMessage) (*flarefsv1.Reply, error) {
	return f(ctx, m)
}

// TestAReaderOpensAsTheWriterCloses opens a file to read as the last program
// writing it here closes it, and its Working copy goes. Whichever comes
// first, the reader keeps the version it opened once another Session saves
// the file, though it hadn't read any of it.
func TestAReaderOpensAsTheWriterCloses(t *testing.T) {
	s := newServer()
	fsys := newWriteFS(t, s, t.TempDir())
	for i := range 50 {
		mine := fmt.Sprintf("mine%04d", i)
		w, err := fsys.OpenWrite(t.Context(), 3, true)
		if err != nil {
			t.Fatal(err)
		}
		mustWrite(t, w, mine, 0)
		if err := w.Flush(t.Context()); err != nil {
			t.Fatal(err)
		}
		closed := make(chan error)
		go func() { closed <- w.Close() }()
		r, err := fsys.OpenRead(t.Context(), 3)
		if err := errors.Join(err, <-closed); err != nil {
			t.Fatal(err)
		}
		theirs(s, fsys)
		if got := half(t, r, 0) + half(t, r, 4); got != mine {
			t.Fatalf("round %d: the reader read %q, want %q, the version it opened", i, got, mine)
		}
		if err := r.Close(); err != nil {
			t.Fatal(err)
		}
	}
}

// TestAnOpenKnowsItsVersion checks what each open tells an adapter whose
// kernel would mix versions (vfs.Versioned): which opens are on the same
// one, whether another Session has saved the file since, and the size it
// has (ADR 0049, #619).
func TestAnOpenKnowsItsVersion(t *testing.T) {
	type opens struct {
		writer vfs.File
		// elsewhere has another Session save the file.
		elsewhere func(content string)
	}
	for _, tt := range []struct {
		name string
		do   func(t *testing.T, o opens)
		// superseded is whether the reader's version is an older one then,
		// and size is the size of it. A new open shares it if not.
		superseded bool
		size       uint64
	}{
		{"nothing's saved", func(*testing.T, opens) {}, false, 8},
		{"saved elsewhere", func(_ *testing.T, o opens) { o.elsewhere("theirs, longer") }, true, 8},
		{"saved here", func(t *testing.T, o opens) {
			mustWrite(t, o.writer, "mine, longer", 0)
			if err := o.writer.Flush(t.Context()); err != nil {
				t.Fatal(err)
			}
		}, false, 12},
		{"saved here, then elsewhere", func(t *testing.T, o opens) {
			mustWrite(t, o.writer, "mine, longer", 0)
			if err := o.writer.Flush(t.Context()); err != nil {
				t.Fatal(err)
			}
			o.elsewhere("theirs")
		}, true, 12},
		// A new open gets the unsaved changes too, so there's one version.
		{"written here, then saved elsewhere", func(t *testing.T, o opens) {
			mustWrite(t, o.writer, "mine, longer", 0)
			o.elsewhere("theirs")
		}, false, 12},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s := newServer()
			v := testVolume(t, s, t.TempDir())
			ctx := t.Context()
			id := find(t, v, "Docs", "a.txt").ID
			writer, err := v.OpenWrite(ctx, id, true)
			if err != nil {
				t.Fatal(err)
			}
			reader, err := v.OpenRead(ctx, id)
			if err != nil {
				t.Fatal(err)
			}
			if a, b := reader.(vfs.Versioned).Version(), writer.(vfs.Versioned).Version(); a != b {
				t.Error("two opens of one version say they're of two")
			}
			tt.do(t, opens{writer, func(b string) {
				s.commitElsewhere(3, []byte(b))
				s.mu.Lock()
				e := s.entry(3)
				s.mu.Unlock()
				v.Apply([]*flarefsv1.Change{{Id: 3, Kind: flarefsv1.ChangeKind_CHANGE_KIND_CONTENT, Entry: e}})
			}})

			e, err := v.GetInfo(ctx, id)
			if err != nil {
				t.Fatal(err)
			}
			r := reader.(vfs.Versioned)
			if got := r.Superseded(e.Generation); got != tt.superseded {
				t.Errorf("before the next open, Superseded = %t, want %t", got, tt.superseded)
			}
			next, err := v.OpenRead(ctx, id)
			if err != nil {
				t.Fatal(err)
			}
			if got := r.Superseded(e.Generation); got != tt.superseded {
				t.Errorf("after the next open, Superseded = %t, want %t", got, tt.superseded)
			}
			if got := r.Superseded(0); got != tt.superseded {
				t.Errorf("after the next open, going by the opens alone, Superseded = %t, want %t", got, tt.superseded)
			}
			if next.(vfs.Versioned).Superseded(e.Generation) {
				t.Error("the next open says it's superseded")
			}
			if same := r.Version() == next.(vfs.Versioned).Version(); same == tt.superseded {
				t.Errorf("the next open is of the same version: %t, want %t", same, !tt.superseded)
			}
			at := r.At(e)
			if at.Size != tt.size {
				t.Errorf("the size of the reader's version is %d, want %d", at.Size, tt.size)
			}
			if at.ID != id || at.Name != e.Name || at.Parent != e.Parent {
				t.Errorf("At changed the file from %+v to %+v", e, at)
			}
			b := make([]byte, 100)
			if n, _ := reader.ReadAt(ctx, b, 0); uint64(n) != tt.size {
				t.Errorf("the reader reads %d bytes, but says its version has %d", n, tt.size)
			}
			_ = writer.Close()
			if err := errors.Join(reader.Close(), next.Close()); err != nil {
				t.Error(err)
			}
		})
	}
}

// TestAnOlderVersionsTimes checks the times an older version is shown with
// once another Session has saved the file: those it last had, whoever set
// them here, and not those of the newer version.
func TestAnOlderVersionsTimes(t *testing.T) {
	past := time.Date(2020, 5, 17, 12, 0, 0, 0, time.UTC)
	write := func(t *testing.T, _ *FS, w vfs.File) { mustWrite(t, w, "mine", 0) }
	set := func(t *testing.T, fsys *FS, _ vfs.File) {
		if _, err := fsys.SetInfo(t.Context(), 3, vfs.Info{Written: &past}); err != nil {
			t.Fatal(err)
		}
	}
	save := func(t *testing.T, _ *FS, w vfs.File) {
		if err := w.Flush(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	for _, tt := range []struct {
		name string
		do   []func(*testing.T, *FS, vfs.File)
		past bool // whether the time is the one that was set
	}{
		{"nothing's done here", nil, false},
		{"the time is set", []func(*testing.T, *FS, vfs.File){set}, true},
		{"written and saved", []func(*testing.T, *FS, vfs.File){write, save}, false},
		{"written, the time is set, and saved", []func(*testing.T, *FS, vfs.File){write, set, save}, true},
		{"written and saved, and the time is set", []func(*testing.T, *FS, vfs.File){write, save, set}, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s := newServer()
			fsys := newWriteFS(t, s, t.TempDir())
			w, err := fsys.OpenWrite(t.Context(), 3, true)
			if err != nil {
				t.Fatal(err)
			}
			r, err := fsys.OpenRead(t.Context(), 3)
			if err != nil {
				t.Fatal(err)
			}
			for _, do := range tt.do {
				do(t, fsys, w)
			}
			if err := w.Close(); err != nil {
				t.Fatal(err)
			}
			// Times are set without waiting for the reply, which then has the
			// server's change time for the one noted ahead of it.
			waitFor(t, func() bool {
				fsys.times.mu.Lock()
				defer fsys.times.mu.Unlock()
				return len(fsys.times.files) == 0
			}, "the server to answer")
			before, err := fsys.GetInfo(t.Context(), 3)
			if err != nil {
				t.Fatal(err)
			}
			if before.Written.Equal(past) != tt.past {
				t.Fatalf("before the other Session's save, it was written at %v", before.Written)
			}
			s.mu.Lock()
			s.files[3].written = time.Now().Add(time.Hour).UnixNano()
			s.mu.Unlock()
			theirs(s, fsys)
			now, err := fsys.GetInfo(t.Context(), 3)
			if err != nil {
				t.Fatal(err)
			}
			if now.Written.Equal(before.Written) {
				t.Fatal("the other Session's save left the time as it was, so this can't tell the two apart")
			}
			at := r.(vfs.Versioned).At(now)
			if !at.Written.Equal(before.Written) || !at.Changed.Equal(before.Changed) {
				t.Errorf("the reader's version was written at %v and changed at %v, want %v and %v", at.Written, at.Changed, before.Written, before.Changed)
			}
			if err := r.Close(); err != nil {
				t.Error(err)
			}
		})
	}
}

// TestAVersionWithUnsavedChanges checks what a version is shown with while
// there are changes to it still to be saved: their size and times, as a
// listing shows them.
func TestAVersionWithUnsavedChanges(t *testing.T) {
	past := time.Date(2020, 5, 17, 12, 0, 0, 0, time.UTC)
	s := newServer()
	fsys := newWriteFS(t, s, t.TempDir())
	w, err := fsys.OpenWrite(t.Context(), 3, true)
	if err != nil {
		t.Fatal(err)
	}
	server, ok := fsys.Known(3)
	if !ok {
		t.Fatal("the open file isn't known")
	}
	mustWrite(t, w, "mine, longer", 0)
	if _, err := fsys.SetInfo(t.Context(), 3, vfs.Info{Written: &past}); err != nil {
		t.Fatal(err)
	}
	if at := w.(vfs.Versioned).At(server); at.Size != 12 || !at.Written.Equal(past) {
		t.Errorf("the version has %d bytes, written at %v; want 12, %v", at.Size, at.Written, past)
	}
	if err := errors.Join(w.Flush(t.Context()), w.Close()); err != nil {
		t.Error(err)
	}
}

// TestAnOwnCommitDoesntSupersede asks an open whether it's superseded while
// this machine's own Commit is under way, when the file's new Generation is
// known before the Working copy has moved on to it.
func TestAnOwnCommitDoesntSupersede(t *testing.T) {
	s := newServer()
	fsys := newWriteFS(t, s, t.TempDir())
	f, err := fsys.OpenRead(t.Context(), 3)
	if err != nil {
		t.Fatal(err)
	}
	h := f.(*handle)
	fsys.beginCommit(3)
	got := make(chan bool)
	go func() { got <- h.Superseded(h.gen + 1) }()
	select {
	case v := <-got:
		t.Fatalf("Superseded = %t during the Commit, without waiting for it", v)
	case <-time.After(50 * time.Millisecond):
	}
	h.copy.Advance(h.gen + 1)
	fsys.endCommit(3)
	if <-got {
		t.Error("this machine's own Commit superseded the open")
	}
	if err := f.Close(); err != nil {
		t.Error(err)
	}
}
