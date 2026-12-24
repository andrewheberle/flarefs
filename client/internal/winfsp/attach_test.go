package winfsp

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/andrewheberle/flarefs/client/internal/fserr"
	flarefsv1 "github.com/andrewheberle/flarefs/client/internal/gen/flarefs/v1"
	"github.com/andrewheberle/flarefs/client/internal/session"
	"github.com/andrewheberle/flarefs/client/internal/vfs"
)

const shareEverything = fileShareRead | fileShareWrite | fileShareDelete

// set puts e in the Volume, as another Session's change does, or moves it.
func (f *fakeFS) set(e vfs.Entry) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.entries[e.ID] = e
}

func (f *fakeFS) remove(id uint64) {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.entries, id)
}

// replaceA does what Word's save on another machine does: it moves a.txt
// (3) away and puts a new file, 4, at its name.
func (f *fakeFS) replaceA() {
	f.set(vfs.Entry{ID: 3, Parent: 2, Name: "a.old", Size: 10})
	f.set(vfs.Entry{ID: 4, Parent: 2, Name: "a.txt", Size: 20})
}

func openToRead(t *testing.T, f *FS, name string) uintptr {
	t.Helper()
	fc, _, err := f.Open(name, fileOpen<<24, fileReadData, shareEverything)
	if err != nil {
		t.Fatalf("opening %s: %v", name, err)
	}
	return fc
}

func openStatus(f *FS, name string, disposition uint32) uint32 {
	fc, _, err := f.Open(name, disposition<<24, fileReadData, shareEverything)
	if err == nil {
		f.Close(fc) // as when the kernel refuses it: no Cleanup
	}
	return Status(err)
}

// TestOpenOfAReplacedFile checks which opens are refused because the
// driver would join them to another file's open (#580), and what lifts the
// refusal.
func TestOpenOfAReplacedFile(t *testing.T) {
	const path = `\Docs\a.txt`
	tests := []struct {
		name string
		// do gets a.txt's open file context, after replaceA.
		do     func(t *testing.T, f *FS, fake *fakeFS, fc uintptr)
		open   string
		refuse bool
	}{
		{"the old file still open", nil, path, true},
		{"by the name in another case", nil, `\DOCS\A.TXT`, true},
		{"the old file at its new name", nil, `\Docs\a.old`, false},
		{"another name", func(_ *testing.T, _ *FS, fake *fakeFS, _ uintptr) {
			fake.set(vfs.Entry{ID: 5, Parent: 2, Name: "a.txt.b"})
		}, `\Docs\a.txt.b`, false},
		{"the same file back at its name", func(_ *testing.T, _ *FS, fake *fakeFS, _ uintptr) {
			fake.remove(4)
			fake.set(vfs.Entry{ID: 3, Parent: 2, Name: "a.txt"})
		}, path, false},
		{"a folder put at the name", func(_ *testing.T, _ *FS, fake *fakeFS, _ uintptr) {
			fake.set(vfs.Entry{ID: 4, Parent: 2, Name: "a.txt", Folder: true})
		}, path, false},
		{"cleaned up but not closed, as while a view stays", func(_ *testing.T, f *FS, _ *fakeFS, fc uintptr) {
			f.Cleanup(fc, path, 0)
		}, path, true},
		{"closed", func(_ *testing.T, f *FS, _ *fakeFS, fc uintptr) {
			f.Cleanup(fc, path, 0)
			f.Close(fc)
		}, path, false},
		{"one of two opens closed", func(t *testing.T, f *FS, fake *fakeFS, fc uintptr) {
			fake.remove(4)
			fake.set(vfs.Entry{ID: 3, Parent: 2, Name: "a.txt"})
			second := openToRead(t, f, path)
			fake.replaceA()
			f.Cleanup(second, path, 0)
			f.Close(second)
		}, path, true},
		{"deleted here, with a view that stays", func(_ *testing.T, f *FS, _ *fakeFS, fc uintptr) {
			f.Cleanup(fc, path, cleanupDelete)
		}, path, false},
		{"moved away here", func(t *testing.T, f *FS, _ *fakeFS, fc uintptr) {
			if err := f.Rename(fc, `\Docs\b.txt`, false); err != nil {
				t.Fatal(err)
			}
		}, path, false},
		{"moved here to a name another file then takes", func(t *testing.T, f *FS, fake *fakeFS, fc uintptr) {
			if err := f.Rename(fc, `\Docs\b.txt`, false); err != nil {
				t.Fatal(err)
			}
			fake.set(vfs.Entry{ID: 5, Parent: 2, Name: "b.txt"})
		}, `\Docs\b.txt`, true},
		{"moved here with its folder", func(t *testing.T, f *FS, fake *fakeFS, _ uintptr) {
			folder := openToRead(t, f, `\Docs`)
			if err := f.Rename(folder, `\Old papers`, false); err != nil {
				t.Fatal(err)
			}
			fake.set(vfs.Entry{ID: 2, Parent: 1, Name: "Old papers", Folder: true})
		}, `\Old papers\a.txt`, true},
		{"its folder moved here, and another put in its place", func(t *testing.T, f *FS, fake *fakeFS, _ uintptr) {
			folder := openToRead(t, f, `\Docs`)
			if err := f.Rename(folder, `\Old`, false); err != nil {
				t.Fatal(err)
			}
			fake.set(vfs.Entry{ID: 2, Parent: 1, Name: "Old", Folder: true})
			fake.set(vfs.Entry{ID: 6, Parent: 1, Name: "Docs", Folder: true})
			fake.set(vfs.Entry{ID: 7, Parent: 6, Name: "a.txt"})
		}, path, false},
		{"replaced here by a rename, with a view that stays", func(t *testing.T, f *FS, fake *fakeFS, fc uintptr) {
			f.Cleanup(fc, path, 0)
			fake.remove(4)
			fake.set(vfs.Entry{ID: 5, Parent: 2, Name: "tmp"})
			tmp := openToRead(t, f, `\Docs\tmp`)
			if err := f.Rename(tmp, path, true); err != nil {
				t.Fatal(err)
			}
			fake.remove(3)
			fake.set(vfs.Entry{ID: 5, Parent: 2, Name: "a.txt"})
		}, path, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f, fake := newTestFS(t)
				fc := openToRead(t, f, path)
				fake.replaceA()
				if tt.do != nil {
					tt.do(t, f, fake, fc)
				}
				want, count := uint32(fserr.StatusSuccess), uint64(0)
				if tt.refuse {
					want, count = fserr.StatusSharingViolation, 3
				}
				// The kernel gives a plain open and an overwrite to Open, with
				// their disposition: none may slip through.
				for _, d := range []uint32{fileOpen, fileOverwrite, fileSupersede} {
					if got := openStatus(f, tt.open, d); got != want {
						t.Errorf("disposition %d: status %#x, want %#x", d, got, want)
					}
				}
				if got := f.Stats().ReplacedRefusals; got != count {
					t.Errorf("counted %d refusals, want %d", got, count)
				}
			})
		})
	}
}

// TestRefusedOpenIsReleased checks that an open refused after the server
// allowed it gives up its Handle, and never empties or deletes the file.
func TestRefusedOpenIsReleased(t *testing.T) {
	f, fake := newTestFS(t)
	openToRead(t, f, `\Docs\a.txt`)
	fake.replaceA()
	_, _, err := f.Open(`\Docs\a.txt`, fileOverwriteIf<<24, fileWriteData, shareEverything)
	var r *session.RefusalError
	if !errors.As(err, &r) || r.Code != flarefsv1.Code_CODE_SHARING_VIOLATION {
		t.Fatalf("Open = %v, want a Sharing violation", err)
	}
	if got := fake.calls(); !slices.Equal(got, []string{"close"}) {
		t.Errorf("calls %q, want only the Handle's close", got)
	}
}

// TestCreateAtAnAttachedName checks a create at a name whose file another
// machine moved away or deleted while it's open here: it's refused before
// the server makes the file.
func TestCreateAtAnAttachedName(t *testing.T) {
	create := func(f *FS, options uint32) error {
		_, _, err := f.Create(`\Docs\a.txt`, fileCreate<<24|options, fileWriteData, 0, shareEverything, 0)
		return err
	}
	t.Run("refused", func(t *testing.T) {
		f, fake := newTestFS(t)
		openToRead(t, f, `\Docs\a.txt`)
		fake.remove(3)
		if err := create(f, 0); Status(err) != fserr.StatusSharingViolation {
			t.Errorf("Create = %v, want a Sharing violation", err)
		}
		if len(fake.opens) != 1 {
			t.Errorf("asked the server for %d opens, want only the first", len(fake.opens))
		}
	})
	t.Run("a folder", func(t *testing.T) {
		f, fake := newTestFS(t)
		openToRead(t, f, `\Docs\a.txt`)
		fake.remove(3)
		if err := create(f, fileDirectoryFile); err != nil {
			t.Errorf("Create = %v, want the folder made", err)
		}
	})
	t.Run("a name that's taken", func(t *testing.T) {
		f, _ := newTestFS(t)
		openToRead(t, f, `\Docs\a.txt`)
		if err := create(f, 0); Status(err) != fserr.StatusObjectNameCollision {
			t.Errorf("Create = %v, want a name collision", err)
		}
	})
	t.Run("a name that's Delete pending", func(t *testing.T) {
		f, fake := newTestFS(t)
		openToRead(t, f, `\Docs\a.txt`)
		fake.set(vfs.Entry{ID: 3, Parent: 2, Name: "a.txt", DeletePending: true})
		if err := create(f, 0); Status(err) != fserr.StatusDeletePending {
			t.Errorf("Create = %v, want Delete pending", err)
		}
	})
	t.Run("a name the cache still thinks is taken", func(t *testing.T) {
		f, fake := newTestFS(t)
		openToRead(t, f, `\Docs\a.txt`)
		if err := create(f, 0); Status(err) != fserr.StatusObjectNameCollision {
			t.Errorf("Create = %v, want a name collision", err)
		}
		// The server, where the name may be free, would make a file that
		// then has to be refused.
		if len(fake.opens) != 1 {
			t.Errorf("asked the server for %d opens, want only the first", len(fake.opens))
		}
	})
}

// TestOpenWaitsForAClose checks that an open made just after the old file
// is closed waits for WinFsp to report the Close, and prompts it for one
// that Windows is putting off, even for a file only read.
func TestOpenWaitsForAClose(t *testing.T) {
	const path = `\Docs\a.txt`
	tests := []struct {
		name   string
		mapped bool // a view of the old file stays
		clean  bool // the old file's handle is closed
		want   uint32
		took   time.Duration
	}{
		{"cached but not mapped", false, true, fserr.StatusSuccess, 0},
		{"still mapped", true, true, fserr.StatusSharingViolation, closeWait},
		{"still open", false, false, fserr.StatusSharingViolation, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				p := &prompts{mapped: tt.mapped}
				f, fake := lingerFS(t, p)
				fc := openToRead(t, f, path)
				p.purged = func() { f.Close(fc) }
				if tt.clean {
					f.Cleanup(fc, path, 0)
				}
				fake.replaceA()
				start := time.Now()
				if got := openStatus(f, path, fileOpen); got != tt.want {
					t.Errorf("status %#x, want %#x", got, tt.want)
				}
				if took := time.Since(start); took != tt.took {
					t.Errorf("took %v, want %v", took, tt.took)
				}
				if at, _ := p.sent(); (len(at) > 0) != tt.clean {
					t.Errorf("prompted at %v, want prompts only for a file that's been closed", at)
				}
				if tt.mapped {
					// Unmapped later, it's freed with no further open.
					p.unmap()
					time.Sleep(maxPrompt)
					if got := openStatus(f, path, fileOpen); got != fserr.StatusSuccess {
						t.Errorf("once unmapped: status %#x, want it opened", got)
					}
				}
				f.Close(fc)
			})
		})
	}
}

// TestCloseAsTheWaitEnds has the old open's Close come after an open has
// stopped waiting for it, but before the open is refused. Nothing is in its
// way any more, so it goes ahead. The wait is ended by its context here, as a
// test can't stop between its timer and what follows.
func TestCloseAsTheWaitEnds(t *testing.T) {
	const path = `\Docs\a.txt`
	for _, tt := range []struct {
		name   string
		change func(*fakeFS)
	}{
		{"replaced", (*fakeFS).replaceA},
		{"saved elsewhere", func(fake *fakeFS) { fake.savedElsewhere("newer") }},
	} {
		t.Run(tt.name, func(t *testing.T) {
			// Which of the two the wait sees first is random.
			for range 20 {
				synctest.Test(t, func(t *testing.T) {
					ctx, cancel := context.WithCancel(t.Context())
					defer cancel()
					fake := newFakeFS()
					f := NewFS(ctx, fake, nil, nil)
					fake.savedElsewhere("older")
					old := openToRead(t, f, path)
					f.Cleanup(old, path, 0)
					tt.change(fake)
					status := make(chan uint32, 1)
					go func() { status <- openStatus(f, path, fileOpen) }()
					synctest.Wait()
					f.mu.Lock()
					cancel()
					detachLocked(f.files[old])
					f.mu.Unlock()
					if got := <-status; got != fserr.StatusSuccess {
						t.Errorf("status %#x, want it opened", got)
					}
					if got := f.Stats(); got != (Stats{}) {
						t.Errorf("counted %+v, want no refusals", got)
					}
				})
			}
		})
	}
}

// savedElsewhere has opens from now on be of the version called v, as once
// another Session has saved the file.
func (f *fakeFS) savedElsewhere(v string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.version = v
}

// TestOpenWhileAnOlderViewLasts checks which kinds of open are refused while
// a view of an older version of the file may be left, as one mapped through
// them would show that version (#630), and that none are once its open's
// Close has come.
func TestOpenWhileAnOlderViewLasts(t *testing.T) {
	const path = `\Docs\a.txt`
	tests := []struct {
		name                       string
		disposition, access, share uint32
		refuse                     bool
	}{
		{"to read", fileOpen, fileReadData, shareEverything, true},
		{"to read, sharing nothing", fileOpen, fileReadData, 0, true},
		{"to execute", fileOpen, fileExecute, shareEverything, true},
		{"to read and write", fileOpen, fileReadData | fileWriteData, shareEverything, true},
		{"to read, or create", fileOpenIf, fileReadData, shareEverything, true},
		{"for attributes", fileOpen, fileReadAttributes | synchronize, shareEverything, false},
		{"to rename or delete", fileOpen, accessDelete | synchronize, shareEverything, false},
		{"only to write", fileOpen, fileWriteData, shareEverything, false},
		{"only to append", fileOpen, fileAppendData, shareEverything, false},
		{"to overwrite", fileOverwrite, fileReadData | fileWriteData, shareEverything, false},
		{"to overwrite, or create", fileOverwriteIf, fileReadData | fileWriteData, shareEverything, false},
		{"to supersede", fileSupersede, fileReadData | fileWriteData, shareEverything, false},
	}
	for _, tt := range tests {
		for _, mapped := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s, mapped=%t", tt.name, mapped), func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					p := &prompts{mapped: mapped}
					f, fake := lingerFS(t, p)
					fake.savedElsewhere("older")
					old := openToRead(t, f, path)
					p.purged = func() { f.Close(old) }
					f.Cleanup(old, path, 0)
					fake.savedElsewhere("newer")

					start := time.Now()
					fc, _, err := f.Open(path, tt.disposition<<24, tt.access, tt.share)
					took := time.Since(start)
					wantTook, wantRefusals := time.Duration(0), uint64(0)
					if tt.refuse && mapped {
						wantTook, wantRefusals = closeWait, 1
						var r *session.RefusalError
						if !errors.As(err, &r) || r.Code != flarefsv1.Code_CODE_SHARING_VIOLATION || !strings.Contains(r.Detail, "older version") {
							t.Errorf("Open = %v, want a Sharing violation for the older version", err)
						}
						if got := fake.calls(); !slices.Equal(got, []string{"cleanup false", "close"}) {
							t.Errorf("calls %q, want the refused open's Handle closed", got)
						}
					} else if err != nil {
						t.Errorf("Open = %v, want it opened", err)
					}
					if took != wantTook {
						t.Errorf("took %v, want %v", took, wantTook)
					}
					if got, want := f.Stats(), (Stats{OlderViewRefusals: wantRefusals}); got != want {
						t.Errorf("counted %+v, want %+v", got, want)
					}
					f.Close(fc)
					f.Close(old)
				})
			})
		}
	}
}

// TestOpensBesideAnOlderVersion checks when an older version of a file
// that's open here, or was, keeps it from being read.
func TestOpensBesideAnOlderVersion(t *testing.T) {
	const path = `\Docs\a.txt`
	tests := []struct {
		name string
		// do is called with a.txt open at the older version.
		do     func(t *testing.T, f *FS, fake *fakeFS, fc uintptr)
		open   string
		refuse bool
	}{
		{"still open", func(_ *testing.T, _ *FS, fake *fakeFS, _ uintptr) {
			fake.savedElsewhere("newer")
		}, path, false},
		{"one open closed, another not", func(t *testing.T, f *FS, fake *fakeFS, fc uintptr) {
			openToRead(t, f, path)
			f.Cleanup(fc, path, 0)
			fake.savedElsewhere("newer")
		}, path, true},
		{"by the name in another case", func(_ *testing.T, f *FS, fake *fakeFS, fc uintptr) {
			f.Cleanup(fc, path, 0)
			fake.savedElsewhere("newer")
		}, `\DOCS\A.TXT`, true},
		{"saved here, or not at all", func(_ *testing.T, f *FS, _ *fakeFS, fc uintptr) {
			f.Cleanup(fc, path, 0)
		}, path, false},
		{"moved by the other Session too", func(_ *testing.T, f *FS, fake *fakeFS, fc uintptr) {
			f.Cleanup(fc, path, 0)
			fake.savedElsewhere("newer")
			fake.set(vfs.Entry{ID: 3, Parent: 2, Name: "b.txt"})
		}, `\Docs\b.txt`, false},
		{"closed", func(_ *testing.T, f *FS, fake *fakeFS, fc uintptr) {
			f.Cleanup(fc, path, 0)
			fake.savedElsewhere("newer")
			f.Close(fc)
		}, path, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f, fake := newTestFS(t)
				fake.savedElsewhere("older")
				tt.do(t, f, fake, openToRead(t, f, path))
				want := uint32(fserr.StatusSuccess)
				if tt.refuse {
					want = fserr.StatusSharingViolation
				}
				if got := openStatus(f, tt.open, fileOpen); got != want {
					t.Errorf("status %#x, want %#x", got, want)
				}
			})
		})
	}
}

// TestOpensTriedOverAndOver checks that a program that keeps trying a
// refused open doesn't keep the prompts from being sent, or flood WinFsp
// with them.
func TestOpensTriedOverAndOver(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := &prompts{mapped: true}
		f, fake := lingerFS(t, p)
		fc := openToRead(t, f, `\Docs\a.txt`)
		f.Cleanup(fc, `\Docs\a.txt`, 0)
		fake.replaceA()
		const tries = 40
		for range tries {
			openStatus(f, `\Docs\a.txt`, fileOpen)
		}
		if at, _ := p.sent(); len(at) < 2 || len(at) > tries+10 {
			t.Errorf("prompted %d times in %v of tries, want about one a try at most", len(at), tries*closeWait)
		}
		f.Close(fc)
	})
}

// TestHurryAfterClose checks that an open waiting for a file whose Close
// comes just before it prompts for it leaves nothing lingering, which would
// be prompted for ever and hold up the unmount.
func TestHurryAfterClose(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := &prompts{mapped: true}
		f, _ := lingerFS(t, p)
		fc := openToRead(t, f, `\Docs\a.txt`)
		f.Cleanup(fc, `\Docs\a.txt`, 0)
		f.Close(fc)
		f.hurry(fc)
		if n := len(f.linger.files); n != 0 {
			t.Errorf("%d files linger, want none", n)
		}
		f.finishLingering()
		if took := time.Since(p.start); took != 0 {
			t.Errorf("the unmount took %v, want no wait", took)
		}
	})
}

// TestHurryDuringAPrompt checks that a prompt being sent when an open
// starts to wait leaves the timer to the prompt made for that open. If both
// set it, the later prompts come further apart, and the open's own is put
// off if it's still due.
func TestHurryDuringAPrompt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		var at []time.Duration
		var fc uintptr
		f := NewFS(t.Context(), newFakeFS(), nil, nil)
		f.promptWith(func([]Notification) error {
			at = append(at, time.Since(start))
			if len(at) == 1 {
				f.hurry(fc)
			}
			return nil
		})
		fc = openToRead(t, f, `\Docs\a.txt`)
		f.Cleanup(fc, `\Docs\a.txt`, 0)
		f.lingers(fc)
		time.Sleep(3 * firstPrompt)
		synctest.Wait()
		if want := []time.Duration{firstPrompt, firstPrompt, 3 * firstPrompt}; !slices.Equal(at, want) {
			t.Errorf("prompted at %v, want %v", at, want)
		}
		f.Close(fc)
	})
}
