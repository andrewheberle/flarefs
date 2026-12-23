package volume

import (
	"errors"
	"strings"
	"testing"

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

// TestOpensOfOneVersionShareIt checks that programs on this machine still
// see each other's changes as they're written, whatever was open before.
func TestOpensOfOneVersionShareIt(t *testing.T) {
	s := newServer()
	fsys := newWriteFS(t, s, t.TempDir())
	_, old := mustOpen(t, fsys, classicRead)
	_ = half(t, old, 0)
	theirs(s, fsys)
	_, w := mustOpen(t, fsys, classicWrite)
	_, r := mustOpen(t, fsys, classicRead)
	mustWrite(t, w, "MINE", 0)
	if got := half(t, r, 0); got != "MINE" {
		t.Errorf("a reader of the same version reads %q before the save, want the change", got)
	}
	if err := w.Cleanup(t.Context(), false); err != nil {
		t.Fatal(err)
	}
	if got := half(t, r, 0) + half(t, r, 4); got != "MINErs!!" {
		t.Errorf("and %q after it", got)
	}
	_, late := mustOpen(t, fsys, classicRead)
	if got := half(t, late, 0); got != "MINE" {
		t.Errorf("an open after the save reads %q", got)
	}
	if err := errors.Join(old.Close(), w.Close(), r.Close(), late.Close()); err != nil {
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
			// Kept for a Conflicted copy or refused, but never the file's.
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
			if wrote {
				if got, _ := s.named(2, conflictedA); got != "LATEinal" {
					t.Errorf("the Conflicted copy has %q, want %q", got, "LATEinal")
				}
			} else if !errors.Is(werr, vfs.ErrChangedElsewhere) {
				t.Errorf("WriteAt = %v, want vfs.ErrChangedElsewhere", werr)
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
