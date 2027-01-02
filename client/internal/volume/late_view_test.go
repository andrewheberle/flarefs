package volume

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/andrewheberle/flarefs/client/internal/fserr"
	flarefsv1 "github.com/andrewheberle/flarefs/client/internal/gen/flarefs/v1"
	"github.com/andrewheberle/flarefs/client/internal/session"
	"github.com/andrewheberle/flarefs/client/internal/vfs"
	"github.com/andrewheberle/flarefs/client/internal/winfsp"
	"github.com/andrewheberle/flarefs/client/internal/work"
)

const (
	viewPath = `\Docs\a.txt`
	pageSize = 4096

	// What WinFsp's callbacks are given.
	ntOpen          = 1 << 24 // FILE_OPEN, with no options
	ntOverwrite     = 4 << 24 // FILE_OVERWRITE
	ntRead          = 0x0001
	ntWrite         = 0x0002
	ntDelete        = 0x00010000
	ntShareAll      = 7
	ntCleanupDelete = 0x01
)

// viewed is a file of 5,000 'o's, mapped here by a program that has closed
// it: the adapter's callbacks, over this package's FS on a fake server. The
// layers' own tests each fake the other, and so missed what the two do
// together (#615, #616).
type viewed struct {
	t      *testing.T
	s      *server
	fsys   *FS
	w      *winfsp.FS
	fc     uintptr
	logged logBuffer
	// shows is what the view shows.
	shows []byte
}

// newViewed opens the file, and has the kernel read it for the view. With
// wrote, the program writes to it too. Then it closes the file.
func newViewed(t *testing.T, wrote bool) *viewed {
	t.Helper()
	v := &viewed{t: t, s: newServer(), shows: bytes.Repeat([]byte("o"), 5000)}
	v.s.mu.Lock()
	v.s.put(3, v.shows)
	v.s.mu.Unlock()
	v.shows = bytes.Clone(v.shows)
	v.fsys = newWriteFS(t, v.s, t.TempDir(), func(o *Options) { o.Logger = slog.New(slog.NewTextHandler(&v.logged, nil)) })
	v.fsys.SetUsage(session.Usage{Limited: true, Size: 1 << 20, Used: 5000})
	v.w = winfsp.NewFS(t.Context(), v.fsys, slog.New(slog.NewTextHandler(&v.logged, nil)), nil)
	v.fc = v.open(ntRead | ntWrite)
	if wrote {
		v.write(v.fc, "mine")
		copy(v.shows, "mine")
	}
	if got := v.read(v.fc); got != string(v.shows) {
		t.Fatalf("the view shows %s, want %s", brief(got), brief(string(v.shows)))
	}
	v.w.Cleanup(v.fc, viewPath, 0)
	return v
}

func (v *viewed) open(access uint32) uintptr {
	v.t.Helper()
	fc, _, err := v.w.Open(viewPath, ntOpen, access, ntShareAll)
	if err != nil {
		v.t.Fatal(err)
	}
	return fc
}

// refused checks that the file can't be opened to read it while the view of
// an older version lasts, as it could be mapped then, and would show that
// one (#630).
func (v *viewed) refused() {
	v.t.Helper()
	fc, _, err := v.w.Open(viewPath, ntOpen, ntRead|ntWrite, ntShareAll)
	if err == nil {
		v.t.Errorf("the newer version, which reads %s, could be opened beside the view", brief(v.read(fc)))
		v.w.Close(fc)
	} else if got := winfsp.Status(err); got != fserr.StatusSharingViolation {
		v.t.Errorf("opening the newer version beside the view: %v, want a Sharing violation", err)
	}
}

// readAndSaved checks that the file, which has want, can be read and saved
// now that the view has gone.
func (v *viewed) readAndSaved(want string) {
	v.t.Helper()
	fc := v.open(ntRead | ntWrite)
	if got := v.read(fc); got != want {
		v.t.Errorf("once the view has gone, the file reads %s, want %s", brief(got), brief(want))
	}
	v.write(fc, "THEN")
	v.w.Cleanup(fc, viewPath, 0)
	v.w.Close(fc)
	want = "THEN" + want[min(4, len(want)):]
	if got, _ := v.s.content(3); got != want {
		v.t.Errorf("once saved again, the file has %s, want %s", brief(got), brief(want))
	}
}

func (v *viewed) read(fc uintptr) string {
	v.t.Helper()
	b := make([]byte, 4*pageSize)
	n, err := v.w.Read(fc, b, 0)
	if err != nil && !errors.Is(err, io.EOF) {
		v.t.Fatal(err)
	}
	return string(b[:n])
}

func (v *viewed) write(fc uintptr, s string) {
	v.t.Helper()
	if _, _, err := v.w.Write(fc, []byte(s), 0, false, false); err != nil {
		v.t.Fatal(err)
	}
}

// late has the program write "LATE" at the start of a page of the view, and
// Windows write the page back: all of it, with zeros past the file's end.
func (v *viewed) late(page int) winfsp.Info {
	v.t.Helper()
	off := page * pageSize
	copy(v.shows[off:], "LATE")
	b := make([]byte, pageSize)
	want := copy(b, v.shows[off:])
	n, info, err := v.w.Write(v.fc, b, uint64(off), false, true)
	if err != nil || n != want {
		v.t.Errorf("the late write = %d, %v; want %d bytes written", n, err, want)
	}
	return info
}

// changed has another Session save the file, and this one hear of it.
func (v *viewed) changed(content string) {
	v.s.commitElsewhere(3, []byte(content))
	pushContent(v.s, v.fsys, 3)
}

// apply changes what's on the server, as another Session would, and has this
// one hear of it.
func (v *viewed) apply(kind flarefsv1.ChangeKind, id uint64, do func()) {
	v.s.mu.Lock()
	do()
	ch := &flarefsv1.Change{Id: id, Parent: 2, Kind: kind}
	if v.s.files[id] != nil {
		ch.Entry = v.s.entry(id)
	}
	v.s.mu.Unlock()
	v.fsys.Apply([]*flarefsv1.Change{ch})
}

func (v *viewed) deleted() {
	v.apply(flarefsv1.ChangeKind_CHANGE_KIND_UNLINKED, 3, func() { delete(v.s.files, 3) })
}

// replaced has another Session save as Word does, up to deleting the
// document it renamed out of the way.
func (v *viewed) replaced() {
	v.apply(flarefsv1.ChangeKind_CHANGE_KIND_RENAMED_FROM, 3, func() { v.s.files[3].name = "~WRL0001.tmp" })
	v.apply(flarefsv1.ChangeKind_CHANGE_KIND_RENAMED_TO, 3, func() {})
	v.apply(flarefsv1.ChangeKind_CHANGE_KIND_CREATED, 50, func() { v.s.files[50] = &sfile{parent: 2, name: "a.txt", gen: 1, content: []byte("new")} })
}

// brief describes s by its runs of one letter, so that a failure can be read.
func brief(s string) string {
	var out []string
	for i := 0; i < len(s); {
		j := i
		for j < len(s) && s[j] == s[i] {
			j++
		}
		if j-i < 4 {
			out = append(out, s[i:j])
		} else {
			out = append(out, fmt.Sprintf("<%d %q>", j-i, s[i:i+1]))
		}
		i = j
	}
	return strings.Join(out, "")
}

// wantConflicted checks that the Conflicted copy has what the view shows.
func (v *viewed) wantConflicted() {
	v.t.Helper()
	got, ok := v.s.named(2, conflictedA)
	if !ok || got != string(v.shows) {
		v.t.Errorf("the Conflicted copy has %s, %t; want what the view shows, %s", brief(got), ok, brief(string(v.shows)))
	}
	if log := v.logged.String(); strings.Contains(log, "lost") {
		v.t.Errorf("logged that something was lost: %s", log)
	}
}

// TestLateWriteAfterAnotherSessionsChange has another Session save the file,
// in place, before a page of the view is written back. The view's version is
// kept whole in a Conflicted copy, whatever size the file has now (#615).
// Programs here that open the newer version only to write it save that
// alone, and can read it once the view has gone.
func TestLateWriteAfterAnotherSessionsChange(t *testing.T) {
	for _, wrote := range []bool{false, true} {
		for _, saved := range []struct{ name, content string }{
			{"as long", strings.Repeat("t", 5000)}, {"shorter", "ttt"}, {"within the page", strings.Repeat("t", 4100)},
			{"longer", strings.Repeat("t", 9000)}, {"empty", ""},
		} {
			for _, page := range []int{0, 1} {
				for _, opened := range []string{"", "before", "after"} {
					t.Run(fmt.Sprintf("wrote=%t, saved %s, page %d, opened=%s", wrote, saved.name, page, opened), func(t *testing.T) {
						t.Parallel() // a refused open waits for the view first
						v := newViewed(t, wrote)
						v.changed(saved.content)
						var newer uintptr
						open := func() {
							v.refused()
							newer = v.open(ntWrite)
						}
						if opened == "before" {
							open()
						}
						if info := v.late(page); info.FileSize != uint64(len(saved.content)) {
							t.Errorf("the late write gives the file %d bytes, want the newest version's %d", info.FileSize, len(saved.content))
						}
						if opened == "after" {
							open()
						}
						file := saved.content
						if opened != "" {
							v.write(newer, "NEW")
							file = "NEW" + saved.content[min(3, len(saved.content)):]
							if got := v.read(v.fc); got != string(v.shows) {
								t.Errorf("the view's version reads %s, want %s", brief(got), brief(string(v.shows)))
							}
							v.w.Cleanup(newer, viewPath, 0)
							v.w.Close(newer)
						}
						v.w.Close(v.fc)
						v.wantConflicted()
						if got, _ := v.s.content(3); got != file {
							t.Errorf("the file has %s, want %s", brief(got), brief(file))
						}
						v.readAndSaved(file)
						if n := v.fsys.work.Len(); n != 0 {
							t.Errorf("%d Working copies left", n)
						}
					})
				}
			}
		}
	}
}

// TestLateWriteBeforeAnotherSessionsChange is for a page written back before
// another Session saves the file. A program here that then opens the newer
// version, to write it or once the view has gone, doesn't get the view's
// changes with it.
func TestLateWriteBeforeAnotherSessionsChange(t *testing.T) {
	for _, wrote := range []bool{false, true} {
		t.Run(fmt.Sprintf("wrote=%t", wrote), func(t *testing.T) {
			v := newViewed(t, wrote)
			v.late(0)
			v.changed("ttt")
			v.refused()
			newer := v.open(ntWrite)
			v.write(newer, "NEW")
			v.late(1)
			v.w.Cleanup(newer, viewPath, 0)
			v.w.Close(newer)
			v.w.Close(v.fc)
			v.wantConflicted()
			if got, _ := v.s.content(3); got != "NEW" {
				t.Errorf("the file has %s, want NEW", brief(got))
			}
			v.readAndSaved("NEW")
		})
	}
}

// TestOpenBesideAViewAfterAChangeHere has a program here save or overwrite
// the file while a view of it lasts. That takes the view's open to the new
// version too, so the file can still be opened to read it.
func TestOpenBesideAViewAfterAChangeHere(t *testing.T) {
	for _, tt := range []struct {
		name        string
		disposition uint32
		want        string
	}{
		{"saved", ntOpen, "HERE" + strings.Repeat("o", 4996)},
		{"overwritten", ntOverwrite, "HERE"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			v := newViewed(t, false)
			fc, _, err := v.w.Open(viewPath, tt.disposition, ntRead|ntWrite, ntShareAll)
			if err != nil {
				t.Fatal(err)
			}
			if tt.disposition == ntOverwrite {
				if _, err := v.w.Overwrite(fc, 0, false, 0); err != nil {
					t.Fatal(err)
				}
			}
			v.write(fc, "HERE")
			// While it's still being changed, and once it's saved.
			during := v.open(ntRead)
			v.w.Cleanup(fc, viewPath, 0)
			v.w.Close(fc)
			after := v.open(ntRead)
			for _, fc := range []uintptr{during, after} {
				if got := v.read(fc); got != tt.want {
					t.Errorf("reads %s, want %s", brief(got), brief(tt.want))
				}
			}
			if got := v.w.Stats(); got != (winfsp.Stats{}) {
				t.Errorf("counted %+v, want no refusals", got)
			}
		})
	}
}

// TestLateWriteToADeletedFile has another Session delete the file, or
// replace it as Word does and then delete it. The view's version is kept in
// a Conflicted copy, named after the file the program opened (#616).
func TestLateWriteToADeletedFile(t *testing.T) {
	for _, wrote := range []bool{false, true} {
		for _, tt := range []struct {
			name          string
			before, after func(v *viewed) // the late write
			file          string          // at its name in the end
		}{
			{"deleted", (*viewed).deleted, nil, ""},
			{"deleted after", nil, (*viewed).deleted, ""},
			{"replaced, then deleted", func(v *viewed) { v.replaced(); v.deleted() }, nil, "new"},
			{"replaced, then deleted after", (*viewed).replaced, (*viewed).deleted, "new"},
			{"changed, then deleted", func(v *viewed) { v.changed("ttt"); v.deleted() }, nil, ""},
			{"changed, then deleted after", func(v *viewed) { v.changed("ttt") }, (*viewed).deleted, ""},
		} {
			t.Run(fmt.Sprintf("%s, wrote=%t", tt.name, wrote), func(t *testing.T) {
				v := newViewed(t, wrote)
				if tt.before != nil {
					tt.before(v)
				}
				v.late(0)
				if tt.after != nil {
					tt.after(v)
				}
				if info := v.late(1); info.FileSize != 5000 {
					t.Errorf("the late write gives the deleted file %d bytes, want the 5000 of the view's version", info.FileSize)
				}
				v.w.Close(v.fc)
				v.wantConflicted()
				if got, ok := v.s.named(2, "a.txt"); got != tt.file || ok != (tt.file != "") {
					t.Errorf("a.txt has %q, %t; want %q", got, ok, tt.file)
				}
				if n := v.fsys.work.Len(); n != 0 {
					t.Errorf("%d Working copies left", n)
				}
			})
		}
	}
}

// TestLateWriteToAFileDeletedHere has another program here delete the file
// while the view lasts. What's written through the view goes nowhere, as on
// a local disk, and nothing brings the file back (#402), whether or not the
// view shows the version that's deleted.
func TestLateWriteToAFileDeletedHere(t *testing.T) {
	for _, tt := range []struct{ wrote, changed bool }{{false, false}, {true, false}, {false, true}, {true, true}} {
		t.Run(fmt.Sprintf("%+v", tt), func(t *testing.T) {
			v := newViewed(t, tt.wrote)
			if tt.changed {
				v.changed("ttt")
			}
			v.late(0)
			d := v.open(ntDelete)
			if err := v.w.SetDelete(d, true); err != nil {
				t.Fatal(err)
			}
			v.w.Cleanup(d, viewPath, ntCleanupDelete)
			v.w.Close(d)
			v.late(1)
			v.w.Close(v.fc)
			for id, f := range v.s.files {
				if f.parent == 2 {
					t.Errorf("file %d, %q, is there with %s", id, f.name, brief(string(f.content)))
				}
			}
			// One left here would be recovered at the next start.
			if n := v.fsys.work.Len(); n != 0 {
				t.Errorf("%d Working copies left", n)
			}
		})
	}
}

// replaceHere has another program here write a new file and rename it over
// the one at path, as a program that saves through a temporary file does. It
// returns the rename's error.
func (v *viewed) replaceHere(path string, replace bool) error {
	v.t.Helper()
	const tmp = `\Docs\new.tmp`
	fc, _, err := v.w.Create(tmp, 2<<24, ntRead|ntWrite, 0, ntShareAll, 0)
	if err != nil {
		v.t.Fatal(err)
	}
	v.write(fc, "new")
	v.w.Cleanup(fc, tmp, 0)
	v.w.Close(fc)
	fc, _, err = v.w.Open(tmp, ntOpen, ntDelete, ntShareAll)
	if err != nil {
		v.t.Fatal(err)
	}
	err = v.w.Rename(fc, path, replace)
	v.w.Cleanup(fc, path, 0)
	v.w.Close(fc)
	return err
}

// only checks that the folder has just the one file, with the content.
func (v *viewed) only(name, content string) {
	v.t.Helper()
	if got, ok := v.s.named(2, name); !ok || got != content {
		v.t.Errorf("%s has %s, %t; want %s", name, brief(got), ok, brief(content))
	}
	v.s.mu.Lock()
	defer v.s.mu.Unlock()
	for id, f := range v.s.files {
		if f.parent == 2 && f.name != name {
			v.t.Errorf("file %d, %q, is there with %s", id, f.name, brief(string(f.content)))
		}
	}
}

// TestLateWriteToAFileReplacedHere has another program here rename a file
// over the one in view. As with a file deleted here, what's written through
// the view goes nowhere, and nothing blames another machine (#635).
func TestLateWriteToAFileReplacedHere(t *testing.T) {
	for _, wrote := range []bool{false, true} {
		for _, changed := range []bool{false, true} {
			for _, late := range []struct{ before, after bool }{{true, false}, {false, true}, {true, true}} {
				t.Run(fmt.Sprintf("wrote=%t, older version=%t, late %+v", wrote, changed, late), func(t *testing.T) {
					v := newViewed(t, wrote)
					if changed {
						v.changed("ttt")
					}
					if late.before {
						v.late(0)
					}
					if err := v.replaceHere(viewPath, true); err != nil {
						t.Fatal(err)
					}
					if late.after {
						v.late(0)
						v.late(1)
					}
					v.w.Close(v.fc)
					v.only("a.txt", "new")
					// One left here would be recovered at the next start.
					if n := v.fsys.work.Len(); n != 0 {
						t.Errorf("%d Working copies left", n)
					}
					log, want := v.logged.String(), 0
					if late.before {
						want = 1 // unsaved when the file was replaced
					}
					if strings.Count(log, droppedLine) != want || strings.Count(log, "\n") != want {
						t.Errorf("logged %q, want %d lines that changes were dropped, and no others", log, want)
					}
				})
			}
		}
	}
}

// TestLateWriteWhenTheReplacedFileIsKept has the server keep the replaced
// file for a while, as it does while this Session has a Handle on it. It can
// still be asked about then, and isn't Delete pending, but it's gone from its
// name for good.
func TestLateWriteWhenTheReplacedFileIsKept(t *testing.T) {
	v := newViewed(t, true)
	v.s.mu.Lock()
	v.s.handles[999] = 3
	v.s.mu.Unlock()
	v.s.holdElsewhere(3)
	if err := v.replaceHere(viewPath, true); err != nil {
		t.Fatal(err)
	}
	v.late(0)
	v.w.Close(v.fc)
	v.only("a.txt", "new")
	if log := v.logged.String(); log != "" {
		t.Errorf("logged %s", log)
	}
}

// TestViewClosedAsAReplacementReturns has Windows close the replaced file once
// the rename's reply has arrived, and before the rename returns. Its changes
// are given up by then, so saving them doesn't make a Conflicted copy.
func TestViewClosedAsAReplacementReturns(t *testing.T) {
	v := newViewed(t, true)
	v.late(0)
	p := &pushedBehind{server: v.s, kind: "rename"}
	v.fsys.call = p
	closed := false
	p.arm(func() bool {
		closed = true
		v.w.Close(v.fc)
		return true
	}, nil)
	if err := v.replaceHere(viewPath, true); err != nil {
		t.Fatal(err)
	}
	if !closed {
		t.Fatal("the file wasn't closed during the rename")
	}
	v.only("a.txt", "new")
	if n := v.fsys.work.Len(); n != 0 {
		t.Errorf("%d Working copies left", n)
	}
}

// TestLateWriteAfterAnOpenOutlivesAReplacement has another Session move a
// file that's open here, and a program here replace it at its new name, where
// WinFsp's driver doesn't know it to be open. What's written through its view
// after it's closed is dropped too.
func TestLateWriteAfterAnOpenOutlivesAReplacement(t *testing.T) {
	v := newViewed(t, false)
	v.w.Close(v.fc)
	v.fc = v.open(ntRead | ntWrite)
	_ = v.read(v.fc)
	v.apply(flarefsv1.ChangeKind_CHANGE_KIND_RENAMED_FROM, 3, func() { v.s.files[3].name = "b.txt" })
	v.apply(flarefsv1.ChangeKind_CHANGE_KIND_RENAMED_TO, 3, func() {})
	if err := v.replaceHere(`\Docs\b.txt`, true); err != nil {
		t.Fatal(err)
	}
	v.w.Cleanup(v.fc, viewPath, 0)
	v.late(0)
	v.w.Close(v.fc)
	v.only("b.txt", "new")
	if log := v.logged.String(); log != "" {
		t.Errorf("logged %s", log)
	}
}

// TestLateWriteToAFileNotReplacedHere has a program here rename a file onto
// the name of the one in view, without the server saying it replaced that
// one: what's written through the view is kept, as it was before #635.
func TestLateWriteToAFileNotReplacedHere(t *testing.T) {
	// Another Session moves the file away, and gives its name to another.
	movedAway := func(s *server) {
		s.files[3].name = "moved.txt"
		s.files[50] = &sfile{parent: 2, name: "a.txt", gen: 1, content: []byte("other")}
	}
	for _, tt := range []struct {
		name string
		// before is what happens first, and replace what the rename asks.
		before  func(v *viewed)
		replace bool
		refused bool
		// kept is the name of the file that has the view's changes.
		kept string
	}{
		{"moved away by another Session", func(v *viewed) {
			v.apply(flarefsv1.ChangeKind_CHANGE_KIND_RENAMED_FROM, 3, func() { movedAway(v.s) })
			v.apply(flarefsv1.ChangeKind_CHANGE_KIND_RENAMED_TO, 3, func() {})
			v.apply(flarefsv1.ChangeKind_CHANGE_KIND_CREATED, 50, func() {})
		}, true, false, "moved.txt"},
		{"moved away by another Session, unheard of", func(v *viewed) {
			v.s.mu.Lock()
			movedAway(v.s)
			v.s.mu.Unlock()
		}, true, false, conflictedA},
		{"the rename refused", func(*viewed) {}, false, true, "a.txt"},
		{"an older server", func(v *viewed) { v.s.hideRemoved = true }, true, false, conflictedA},
	} {
		for _, late := range []struct{ before, after bool }{{true, false}, {false, true}, {true, true}} {
			t.Run(fmt.Sprintf("%s, late %+v", tt.name, late), func(t *testing.T) {
				v := newViewed(t, true)
				tt.before(v)
				if late.before {
					v.late(0)
				}
				if err := v.replaceHere(viewPath, tt.replace); (err != nil) != tt.refused {
					t.Fatalf("Rename = %v, want it refused: %t", err, tt.refused)
				}
				if late.after {
					v.late(1)
				}
				v.w.Close(v.fc)
				if got, ok := v.s.named(2, tt.kept); !ok || got != string(v.shows) {
					t.Errorf("%s has %s, %t; want what the view shows, %s", tt.kept, brief(got), ok, brief(string(v.shows)))
				}
			})
		}
	}
}

// TestReplacingHereDropsChangesLeftUnsaved has a save fail, a program here
// replace the file, and the client start again: there's no Recovered copy of
// what the save left (#635).
func TestReplacingHereDropsChangesLeftUnsaved(t *testing.T) {
	for _, refused := range []bool{false, true} {
		t.Run(fmt.Sprintf("refused=%t", refused), func(t *testing.T) {
			s, root := newServer(), t.TempDir()
			v := &viewed{t: t, s: s, fsys: newWriteFS(t, s, root)}
			v.w = winfsp.NewFS(t.Context(), v.fsys, slog.New(slog.DiscardHandler), nil)
			s.mu.Lock()
			s.refuseCommits = flarefsv1.Code_CODE_NO_SPACE
			s.mu.Unlock()
			fc := v.open(ntRead | ntWrite)
			v.write(fc, "unsaved")
			v.w.Cleanup(fc, viewPath, 0)
			v.w.Close(fc)
			if n := v.fsys.work.Len(); n != 1 {
				t.Fatalf("%d Working copies, want the one the save left", n)
			}
			s.mu.Lock()
			s.refuseCommits = flarefsv1.Code_CODE_UNSPECIFIED
			s.mu.Unlock()
			if err := v.replaceHere(viewPath, !refused); (err != nil) != refused {
				t.Fatalf("Rename = %v, want it refused: %t", err, refused)
			}
			v.fsys.work.Close() // as the client stops

			again := newWriteFS(t, s, root)
			if err := again.Recover(t.Context()); err != nil {
				t.Fatal(err)
			}
			if refused {
				wantOneCopy(t, s, "unsaved changes", "unsavedl")
				return
			}
			v.only("a.txt", "new")
		})
	}
}

// TestLateWriteDuringASaveHere writes through a view while another program
// here saves the file. The save's Generation can be known before the Working
// copy they share has gone on to it, which mustn't pass for another
// Session's change.
func TestLateWriteDuringASaveHere(t *testing.T) {
	v := newViewed(t, false)
	_, h := mustOpen(t, v.fsys, classicWrite)
	mustWrite(t, h, "o", 0)
	c := h.(*handle).copy
	v.fsys.beginCommit(3)
	v.changed(strings.Repeat("o", 5000))
	done := make(chan struct{})
	go func() {
		defer close(done)
		v.late(0)
	}()
	select {
	case <-done:
		t.Error("the late write didn't wait for the save")
	case <-time.After(50 * time.Millisecond):
	}
	c.Advance(2)
	v.fsys.endCommit(3)
	<-done
	if v.fsys.work.Current(3) != c {
		t.Error("the view's version was taken for an older one")
	}
}

// heldSave is the server, holding a save here between its answer being
// recorded and the call returning, which is before the Working copy is saved
// as clean. How its first Commit ends is answer's to say.
type heldSave struct {
	*server
	answer saveAnswer
	// held is closed once the save is held, until release is.
	held, release chan struct{}

	mu sync.Mutex
	// kind is the call to hold next, or empty.
	kind string
}

// saveAnswer is how the answer to a Commit that landed arrives.
type saveAnswer int

const (
	answered saveAnswer = iota
	// recordedThenLost: the connection fails once the answer is recorded.
	recordedThenLost
	// lostThenFound: the answer is lost, and the client asks whether the
	// Commit landed. That's what's held then.
	lostThenFound
)

func newHeldSave(s *server, answer saveAnswer) *heldSave {
	return &heldSave{server: s, answer: answer, held: make(chan struct{}), release: make(chan struct{}), kind: "commit"}
}

func (h *heldSave) Call(ctx context.Context, m *flarefsv1.ClientMessage) (*flarefsv1.Reply, error) {
	h.mu.Lock()
	kind := session.CallKind(m)
	mine := kind == h.kind
	lose := mine && kind == "commit" && h.answer == lostThenFound
	switch {
	case lose:
		h.kind = "get_extents"
	case mine:
		h.kind = ""
	}
	h.mu.Unlock()
	if lose {
		if _, err := h.server.Call(session.WithRecord(ctx, nil), m); err != nil {
			return nil, err
		}
		return nil, session.ErrConnectionLost
	}
	reply, err := h.server.Call(ctx, m)
	if !mine {
		return reply, err
	}
	close(h.held)
	<-h.release
	if h.answer == recordedThenLost {
		return nil, session.ErrConnectionLost
	}
	return reply, err
}

// saveThroughAnotherView gives the file a second view, and has a program
// save what it wrote through the first, held as the server's answer is
// recorded. v's view is the second from then on, which shows the change too.
// saved lets the save go, and waits for it.
func (v *viewed) saveThroughAnotherView(answer saveAnswer) (saved func()) {
	v.t.Helper()
	other := v.open(ntRead | ntWrite)
	_ = v.read(other)
	v.w.Cleanup(other, viewPath, 0)
	v.late(0)
	call := newHeldSave(v.s, answer)
	v.fsys.call = call
	saver := v.fc
	v.fc = other
	done := make(chan struct{})
	go func() {
		defer close(done)
		v.w.Close(saver)
	}()
	release := sync.OnceFunc(func() { close(call.release) })
	v.t.Cleanup(release)
	select {
	case <-call.held:
	case <-done:
		v.t.Fatal("the save wasn't held")
	}
	return func() {
		release()
		<-done
	}
}

// toldOf is a vfs.Invalidator that notes the Working copy's Generation each
// time the cache has been told of a change to its file.
type toldOf struct {
	copy *work.Copy
	at   []uint64
}

func (o *toldOf) note()                        { o.at = append(o.at, o.copy.Generation()) }
func (o *toldOf) InvalidateInode(uint64)       { o.note() }
func (o *toldOf) InvalidateAttributes(uint64)  { o.note() }
func (*toldOf) InvalidateEntry(uint64, string) {}

// TestOpenDuringASaveOfAViewHere has a program here open the file as a save
// of what was written through one view of it lands, while another view lasts.
// The save's Generation is known before the save returns. The open joins the
// Working copy the views share, without waiting for the save, so it can read
// the file, and the other view still saves to it (#685).
func TestOpenDuringASaveOfAViewHere(t *testing.T) {
	for _, answer := range []struct {
		name string
		saveAnswer
	}{{"answered", answered}, {"connection lost once it's recorded", recordedThenLost}, {"answer lost, then found landed", lostThenFound}} {
		for _, by := range []struct {
			name   string
			access uint32
		}{{"the cache", ntRead}, {"the server", ntRead | ntWrite}} {
			t.Run(answer.name+", opened by "+by.name, func(t *testing.T) {
				v := newViewed(t, false)
				// So that the cache can answer an open.
				if _, err := v.fsys.Resolve(t.Context(), aPath); err != nil {
					t.Fatal(err)
				}
				told := &toldOf{copy: v.fsys.work.Current(3)}
				v.fsys.SetInvalidator(told)
				saved := v.saveThroughAnotherView(answer.saveAnswer)
				if len(told.at) == 0 || told.at[0] != 2 {
					t.Errorf("the Working copy was on Generations %v as the cache was told of the save, want 2", told.at)
				}
				type opened struct {
					fc  uintptr
					err error
				}
				got := make(chan opened, 1)
				calls := len(v.s.callKinds())
				go func() {
					fc, _, err := v.w.Open(viewPath, ntOpen, by.access, ntShareAll)
					got <- opened{fc, err}
				}()
				var o opened
				select {
				case o = <-got:
				case <-time.After(5 * time.Second):
					t.Fatal("the open waited for the save")
				}
				if o.err != nil {
					t.Fatalf("opening the file during the save: %v", o.err)
				}
				// A lost answer leaves nothing cached to answer from.
				if n := len(v.s.callKinds()) - calls; answer.saveAnswer != lostThenFound && (n == 0) != (by.access == ntRead) {
					t.Errorf("the open made the calls %v", v.s.callKinds()[calls:])
				}
				if got := v.read(o.fc); got != string(v.shows) {
					t.Errorf("the open reads %s, want what was saved, %s", brief(got), brief(string(v.shows)))
				}
				if n := v.fsys.work.Len(); n != 1 {
					t.Errorf("%d Working copies, want the one they all share", n)
				}
				saved()
				v.w.Cleanup(o.fc, viewPath, 0)
				v.w.Close(o.fc)
				v.late(1)
				v.w.Close(v.fc)
				v.only("a.txt", string(v.shows))
				if got := v.w.Stats(); got != (winfsp.Stats{}) {
					t.Errorf("counted %+v, want no refusals", got)
				}
			})
		}
	}
}

// TestAnotherSessionsChangeDuringASaveOfAViewHere has another Session save
// the file right after a save of a view here has landed. That's still another
// version: the file can't be opened to read it until the other view goes, and
// that view's changes go to a Conflicted copy.
func TestAnotherSessionsChangeDuringASaveOfAViewHere(t *testing.T) {
	v := newViewed(t, false)
	saved := v.saveThroughAnotherView(answered)
	v.changed("ttt")
	v.refused()
	saved()
	v.refused()
	v.late(1)
	v.w.Close(v.fc)
	v.wantConflicted()
	v.readAndSaved("ttt")
}

// TestLateWriteAfterAnOverwriteHere has a program here overwrite the file
// while a view of it lasts. The two share a Working copy, which starts again
// empty: the view's version mustn't go back into it, nor its writes into what
// the program has written since.
func TestLateWriteAfterAnOverwriteHere(t *testing.T) {
	for how, overwrite := range overwriters {
		for _, first := range []string{"the view", "the program"} {
			for _, wrote := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s, %s writes first, wrote=%t", how, first, wrote), func(t *testing.T) {
					v := newViewed(t, wrote)
					h := overwrite(t, v.fsys)
					if first == "the program" {
						mustWrite(t, h, "over", 0)
					}
					if _, _, err := v.w.Write(v.fc, []byte("LATE"), 0, false, true); err == nil {
						t.Error("a write through the view of what was overwritten succeeded")
					}
					if first == "the view" {
						mustWrite(t, h, "over", 0)
					}
					if err := errors.Join(h.Cleanup(t.Context(), false), h.Close()); err != nil {
						t.Fatal(err)
					}
					v.w.Close(v.fc)
					if got, _ := v.s.content(3); got != "over" {
						t.Errorf("the file has %s, want over", brief(got))
					}
					if n := strings.Count(v.logged.String(), "that's lost"); n != 1 {
						t.Errorf("logged %d times that the write is lost, want once: %s", n, v.logged.String())
					}
				})
			}
		}
	}
}

// TestLateWriteAfterASaveHere has another program here open the file, change
// it and save it while a view of it lasts. That's the view's version still,
// so what's written through the view is saved to the file too.
func TestLateWriteAfterASaveHere(t *testing.T) {
	for _, wrote := range []bool{false, true} {
		t.Run(fmt.Sprintf("wrote=%t", wrote), func(t *testing.T) {
			v := newViewed(t, wrote)
			w := v.open(ntRead | ntWrite)
			v.write(w, "SAVE")
			copy(v.shows, "SAVE")
			v.w.Cleanup(w, viewPath, 0)
			v.w.Close(w)
			v.late(1)
			v.w.Close(v.fc)
			if got, _ := v.s.content(3); got != string(v.shows) {
				t.Errorf("the file has %s, want %s", brief(got), brief(string(v.shows)))
			}
			if got, ok := v.s.named(2, conflictedA); ok {
				t.Errorf("a Conflicted copy has %s", brief(got))
			}
		})
	}
}

// TestLateWriteAfterADeleteIsCalledOff has another program here delete the
// file while the view lasts, and another Session, which has it open, call
// that off. The file is there after all, so what's written through the view
// from then on is kept, or logged as lost if it can't be, but never dropped
// without a word.
func TestLateWriteAfterADeleteIsCalledOff(t *testing.T) {
	for _, changed := range []bool{false, true} {
		t.Run(fmt.Sprintf("changed first=%t", changed), func(t *testing.T) {
			v := newViewed(t, false)
			file := string(v.shows)
			if changed {
				file = "ttt"
				v.changed(file)
				v.late(0) // so that the view has a version of its own by now
			}
			v.s.mu.Lock()
			v.s.handles[999] = 3 // the other Session's
			v.s.mu.Unlock()
			v.s.holdElsewhere(3)
			d := v.open(ntDelete)
			if err := v.w.SetDelete(d, true); err != nil {
				t.Fatal(err)
			}
			v.w.Cleanup(d, viewPath, ntCleanupDelete)
			v.w.Close(d)
			if !changed {
				before := bytes.Clone(v.shows)
				v.late(0) // dropped, as the file is on its way out
				v.shows = before
			}
			v.apply(flarefsv1.ChangeKind_CHANGE_KIND_INFO, 3, func() { v.s.files[3].deletePending = false })

			if changed {
				// What it wrote before went with the delete, so there's nothing
				// whole to add this to.
				if _, _, err := v.w.Write(v.fc, []byte("LATE"), pageSize, false, true); err == nil {
					t.Error("a write to the version that was given up succeeded")
				}
				if !strings.Contains(v.logged.String(), "that's lost") {
					t.Errorf("not logged that it's lost: %s", v.logged.String())
				}
			} else {
				v.late(1)
				file = string(v.shows)
			}
			v.w.Close(v.fc)
			if got, _ := v.s.content(3); got != file {
				t.Errorf("the file has %s, want %s", brief(got), brief(file))
			}
			if n := v.fsys.work.Len(); n != 0 {
				t.Errorf("%d Working copies left", n)
			}
		})
	}
}

// TestSavingAViewsVersionLeavesOthersAlone saves a view's version to a
// Conflicted copy twice, as the file can't be opened to save it. A program
// here that opened the file in between shares nothing with the view, and the
// file hasn't changed, so its writes go on.
func TestSavingAViewsVersionLeavesOthersAlone(t *testing.T) {
	v := newViewed(t, false)
	h := func() vfs.Handle {
		_, h := mustOpen(t, v.fsys, classicWrite)
		return h
	}
	view := h()
	_ = half(t, view, 0)
	if err := view.Cleanup(t.Context(), false); err != nil {
		t.Fatal(err)
	}
	mustWrite(t, view, "LATE", 0)
	v.s.setOnOpen(func(o *flarefsv1.Open) error {
		if o.GetDisposition() == flarefsv1.Disposition_DISPOSITION_OPEN {
			return refusal(flarefsv1.Code_CODE_SHARING_VIOLATION)
		}
		return nil
	})
	if err := view.Flush(t.Context()); !errors.Is(err, vfs.ErrChangedElsewhere) {
		t.Fatalf("Flush = %v, want vfs.ErrChangedElsewhere", err)
	}
	v.s.setOnOpen(nil)
	other := h()
	mustWrite(t, other, "mine", 0)
	mustWrite(t, view, "MORE", 4)
	if err := view.Flush(t.Context()); !errors.Is(err, vfs.ErrChangedElsewhere) {
		t.Fatalf("the second Flush = %v, want vfs.ErrChangedElsewhere", err)
	}
	if _, err := other.WriteAt(t.Context(), []byte("more"), 4); err != nil {
		t.Errorf("the other program's write = %v", err)
	}
	if err := errors.Join(other.Cleanup(t.Context(), false), other.Close(), view.Close()); err != nil {
		t.Error(err)
	}
	if got, _ := v.s.content(3); !strings.HasPrefix(got, "minemoreo") {
		t.Errorf("the file has %s, want the other program's changes", brief(got))
	}
}

// TestLateWriteAfterAConflictedSave closes a file whose changes go to a
// Conflicted copy, and then writes through its view. The view shows those
// changes, so a second copy has them too, with what's written since.
func TestLateWriteAfterAConflictedSave(t *testing.T) {
	v := newViewed(t, false)
	v.w.Close(v.fc)
	v.fc = v.open(ntRead | ntWrite)
	v.write(v.fc, "mine")
	copy(v.shows, "mine")
	v.changed("ttt")
	v.w.Cleanup(v.fc, viewPath, 0)
	if got, _ := v.s.named(2, conflictedA); got != string(v.shows) {
		t.Fatalf("the save's Conflicted copy has %s", brief(got))
	}
	v.late(1)
	v.w.Close(v.fc)
	if got, ok := v.s.named(2, strings.Replace(conflictedA, "090507", "090508", 1)); !ok || got != string(v.shows) {
		t.Errorf("the view's Conflicted copy has %s, %t; want %s", brief(got), ok, brief(string(v.shows)))
	}
}

// TestLateWriteThatCantBeKept checks that a late write that fails for
// another reason than a change elsewhere is logged, once.
func TestLateWriteThatCantBeKept(t *testing.T) {
	v := newViewed(t, false)
	v.fsys.work.Close()
	for range 3 {
		if _, _, err := v.w.Write(v.fc, []byte("LATE"), 0, false, true); err == nil {
			t.Error("a write that can't be kept succeeded")
		}
	}
	if n := strings.Count(v.logged.String(), "lost"); n != 1 {
		t.Errorf("logged %d times that it's lost, want once: %s", n, v.logged.String())
	}
}
