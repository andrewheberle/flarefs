//go:build integration && windows

package integration

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"sync"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

// viewAfterClose maps the file at path, to write to it, and closes the open
// it was mapped through. If wrote is set, it writes that at the start of the
// file first, through the open. The view has been read, so its pages are in
// memory, as a program's that goes on using it are.
func viewAfterClose(t *testing.T, path string, wrote []byte, size int) view {
	t.Helper()
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		t.Fatal(err)
	}
	h, err := windows.CreateFile(name, windows.GENERIC_READ|windows.GENERIC_WRITE,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(wrote) > 0 {
		var n uint32
		if err := windows.WriteFile(h, wrote, &n, nil); err != nil {
			t.Fatal(err)
		}
	}
	v, err := mapFile(h, true)
	if err != nil {
		_ = windows.CloseHandle(h)
		t.Fatal(err)
	}
	_ = v.runs(size)
	if err := windows.CloseHandle(h); err != nil {
		t.Fatal(err)
	}
	return v
}

// put writes data to the view at off.
func (v view) put(t *testing.T, off int, data []byte) {
	t.Helper()
	var n uintptr
	if err := windows.WriteProcessMemory(windows.CurrentProcess(), v.addr+uintptr(off), &data[0], uintptr(len(data)), &n); err != nil {
		t.Errorf("writing the view at %d: %v", off, err)
	}
}

// TestTwoMountsLateWriteAfterAChange has a program on one mount keep a view
// of a file it has closed, while the other mount saves the file, deletes it,
// or replaces it as Word does. What the program then writes through the view
// is kept in a Conflicted copy, with all of the version the view shows, and
// the other mount's version is left alone (#615, #616, ADR 0047).
func TestTwoMountsLateWriteAfterAChange(t *testing.T) {
	a := startMount(t, "")
	b := startMount(t, "")
	const size = 64 << 10
	original := bytes.Repeat([]byte("o"), size)
	save := func(n int) func(path string) ([]byte, error) {
		return func(path string) ([]byte, error) {
			content := bytes.Repeat([]byte("t"), n)
			return content, writeFile(path, content)
		}
	}
	for i, tt := range []struct {
		name string
		// change changes the file through the other mount, and returns what's
		// at its name then, or nil.
		change func(path string) ([]byte, error)
	}{
		{"saved shorter", save(10000)},
		{"saved longer", save(100 << 10)},
		{"deleted", func(path string) ([]byte, error) { return nil, os.Remove(path) }},
		{"replaced as Word does", func(path string) ([]byte, error) {
			content := []byte("a new document")
			old, tmp := path+".old", path+".new"
			// The step that can be refused at first, as this mount may not
			// have let go of the file yet, is the second.
			for _, step := range []func() error{
				func() error { return writeFile(tmp, content) },
				func() error { return os.Rename(path, old) },
				func() error { return os.Rename(tmp, path) },
				func() error { return os.Remove(old) },
			} {
				if err := step(); err != nil {
					return nil, err
				}
			}
			return content, nil
		}},
	} {
		for _, wrote := range []bool{false, true} {
			for _, flush := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s, wrote=%t, flushed=%t", tt.name, wrote, flush), func(t *testing.T) {
					name := fmt.Sprintf("late-%d-%t-%t.bin", i, wrote, flush)
					if err := writeFile(a.path(name), original); err != nil {
						t.Fatal(err)
					}
					eventually(t, 5*time.Second, "the other mount reads the file", func() bool { return contentIs(b.path(name), original) })
					want := bytes.Clone(original)
					var before []byte
					if wrote {
						before = []byte("mine")
						copy(want, before)
					}
					v := viewAfterClose(t, a.path(name), before, size)
					unmapped := false
					defer func() {
						if !unmapped {
							v.close()
						}
					}()
					// The close has released the Handle, so the other mount can
					// change the file.
					var file []byte
					eventually(t, 5*time.Second, "the other mount changes the file", func() bool {
						content, err := tt.change(b.path(name))
						if err != nil {
							t.Logf("not yet: %v", err)
							return false
						}
						file = content
						return true
					})
					eventually(t, 5*time.Second, "this mount has heard of the change", func() bool {
						info, err := os.Stat(a.path(name))
						if file == nil {
							return errors.Is(err, os.ErrNotExist)
						}
						return err == nil && info.Size() == int64(len(file))
					})
					if got := v.runs(size); got != runs(want) {
						t.Errorf("the view shows %s after the change, want %s still", got, runs(want))
					}
					for _, off := range []int{0, size - 4096} {
						v.put(t, off, []byte("LATE"))
						copy(want[off:], "LATE")
					}
					if flush {
						if err := windows.FlushViewOfFile(v.addr, 0); err != nil {
							t.Errorf("FlushViewOfFile: %v", err)
						}
					}
					v.close()
					unmapped = true

					var conflicted string
					took := eventually(t, 45*time.Second, "the view's changes are in a Conflicted copy", func() bool {
						conflicted = conflictedCopyOf(b.path(""), name)
						return conflicted != ""
					})
					t.Logf("saved %s after the view was unmapped, as %q", took.Round(time.Millisecond), conflicted)
					got, err := os.ReadFile(b.path(conflicted))
					if err != nil || !bytes.Equal(got, want) {
						t.Errorf("the Conflicted copy has %d bytes, %s, %v; want %d, %s", len(got), runs(got), err, len(want), runs(want))
					}
					switch got, err := os.ReadFile(b.path(name)); {
					case file == nil:
						if !errors.Is(err, os.ErrNotExist) {
							t.Errorf("the deleted file has %s, %v", runs(got), err)
						}
					case err != nil || !bytes.Equal(got, file):
						t.Errorf("the file has %s, %v; want the other mount's %s", runs(got), err, runs(file))
					}
				})
			}
		}
	}
	if lost := lostConnection(a, b); lost != "" {
		t.Fatalf("%s during the test, so its results are void; rerun it", lost)
	}
}

// TestTwoMountsNewViewAfterAChange opens and maps a file that the other mount
// has saved in place, while an older view of it lasts here, and writes
// through the new view. It only logs what happens: Windows keeps one set of
// pages for a file, whichever version an open is on, so the new view shows
// the older one's (#630).
func TestTwoMountsNewViewAfterAChange(t *testing.T) {
	a := startMount(t, "")
	b := startMount(t, "")
	const size = 64 << 10
	original, theirs := bytes.Repeat([]byte("o"), size), bytes.Repeat([]byte("t"), size)
	const name = "new-view.bin"
	if err := writeFile(a.path(name), original); err != nil {
		t.Fatal(err)
	}
	eventually(t, 5*time.Second, "the other mount reads the file", func() bool { return contentIs(b.path(name), original) })
	old := viewAfterClose(t, a.path(name), nil, size)
	closeOld := sync.OnceFunc(old.close)
	defer closeOld()
	eventually(t, 5*time.Second, "the other mount saves the file", func() bool { return writeFile(b.path(name), theirs) == nil })
	// Long enough for this mount to hear of it.
	time.Sleep(2 * time.Second)
	f, err := os.OpenFile(a.path(name), os.O_RDWR, 0)
	if err != nil {
		t.Logf("a new open: %v", err)
		return
	}
	closeFile := sync.OnceValue(f.Close)
	defer func() { _ = closeFile() }()
	got := make([]byte, size)
	n, err := f.ReadAt(got, 0)
	t.Logf("a new open reads %s, %v; the file has %s", runs(got[:n]), err, runs(theirs))
	v, err := mapFile(windows.Handle(f.Fd()), true)
	if err != nil {
		t.Logf("mapping it: %v", err)
		return
	}
	closeView := sync.OnceFunc(v.close)
	defer closeView()
	t.Logf("its view shows %s, and the older view %s", v.runs(size), old.runs(size))

	v.put(t, 0, []byte("NEW!"))
	t.Logf("written through the new view, and flushed: %v", windows.FlushViewOfFile(v.addr, 0))
	closeView()
	t.Logf("the new open is closed: %v", closeFile())
	time.Sleep(3 * time.Second)
	describe := func(when string) {
		file, err := os.ReadFile(b.path(name))
		t.Logf("%s, the file has %s, %v", when, runs(file), err)
		if c := conflictedCopyOf(b.path(""), name); c != "" {
			content, err := os.ReadFile(b.path(c))
			t.Logf("%s, the Conflicted copy %q has %s, %v", when, c, runs(content), err)
		}
	}
	describe("with the older view left")
	closeOld()
	time.Sleep(5 * time.Second)
	describe("once that's gone too")
}
