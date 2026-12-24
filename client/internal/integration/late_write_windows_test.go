//go:build integration && windows

package integration

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
	"unsafe"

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

var procReplaceFileW = windows.NewLazySystemDLL("kernel32.dll").NewProc("ReplaceFileW")

// replaceFile calls ReplaceFile, with no backup if that's empty.
func replaceFile(replaced, replacement, backup string) error {
	var names [3]*uint16
	for i, name := range []string{replaced, replacement, backup} {
		if name == "" {
			continue
		}
		var err error
		if names[i], err = windows.UTF16PtrFromString(name); err != nil {
			return err
		}
	}
	ok, _, err := procReplaceFileW.Call(uintptr(unsafe.Pointer(names[0])), uintptr(unsafe.Pointer(names[1])), uintptr(unsafe.Pointer(names[2])), 0, 0, 0)
	if ok == 0 {
		return fmt.Errorf("ReplaceFile: %w", err)
	}
	return nil
}

// moveFileOver calls MoveFileEx to rename a file over another.
func moveFileOver(from, to string) error {
	old, err := windows.UTF16PtrFromString(from)
	if err != nil {
		return err
	}
	name, err := windows.UTF16PtrFromString(to)
	if err != nil {
		return err
	}
	if err := windows.MoveFileEx(old, name, windows.MOVEFILE_REPLACE_EXISTING); err != nil {
		return fmt.Errorf("MoveFileEx: %w", err)
	}
	return nil
}

// onLocalDisk replaces a file under a view with ReplaceFile, on a local disk
// and with no backup, and returns what the folder has then.
func onLocalDisk(t *testing.T) []string {
	t.Helper()
	dir := t.TempDir()
	path, tmp := filepath.Join(dir, "a.bin"), filepath.Join(dir, "a.bin.new")
	original := bytes.Repeat([]byte("o"), 64<<10)
	if err := errors.Join(writeFile(path, original), writeFile(tmp, []byte("new"))); err != nil {
		t.Fatal(err)
	}
	v := viewAfterClose(t, path, nil, len(original))
	defer v.close()
	if err := replaceFile(path, tmp, ""); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

// TestTwoMountsLateWriteAfterAReplacementHere has a program keep a view of a
// file it has closed, while a program on the same mount replaces the file.
// As with a file deleted here, what's then written through the view goes
// nowhere, with no Conflicted copy now and no Recovered copy at the next
// start (#635, ADR 0047).
//
// ReplaceFile never renames over the old file. It moves it aside first, to the
// backup name if there's one, and it then has the view's changes there. With
// no backup, that's a temporary name, by which ReplaceFile then deletes it.
// WinFsp's driver doesn't let a mapped file be deleted, so it's left behind,
// again with the view's changes. NTFS leaves nothing.
func TestTwoMountsLateWriteAfterAReplacementHere(t *testing.T) {
	a := startMount(t, "")
	b := startMount(t, "")
	const size = 64 << 10
	original, content := bytes.Repeat([]byte("o"), size), []byte("a new document")
	files := map[string][]byte{} // each name that's to be there, and its content
	for i, tt := range []struct {
		name    string
		backup  bool
		replace func(path, tmp, backup string) error
	}{
		{"MoveFileEx", false, func(path, tmp, _ string) error { return moveFileOver(tmp, path) }},
		{"ReplaceFile", false, func(path, tmp, _ string) error { return replaceFile(path, tmp, "") }},
		{"ReplaceFile with a backup", true, replaceFile},
	} {
		for _, before := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, written before too=%t", tt.name, before), func(t *testing.T) {
				name := fmt.Sprintf("replaced-%d-%t.bin", i, before)
				tmp, backup := name+".new", name+".bak"
				if err := errors.Join(writeFile(a.path(name), original), writeFile(a.path(tmp), content)); err != nil {
					t.Fatal(err)
				}
				old := bytes.Clone(original)
				var wrote []byte
				if before {
					wrote = []byte("mine")
					copy(old, wrote)
				}
				v := viewAfterClose(t, a.path(name), wrote, size)
				closeView := sync.OnceFunc(v.close)
				defer closeView()
				if before {
					v.put(t, 4096, []byte("LATE"))
					copy(old[4096:], "LATE")
				}
				if err := tt.replace(a.path(name), a.path(tmp), a.path(backup)); err != nil {
					t.Fatal(err)
				}
				files[name] = content
				v.put(t, size-4096, []byte("LATE"))
				copy(old[size-4096:], "LATE")
				if err := windows.FlushViewOfFile(v.addr, 0); err != nil {
					t.Errorf("FlushViewOfFile: %v", err)
				}
				if got := v.runs(size); got != runs(old) {
					t.Errorf("the view shows %s after the replacement, want %s", got, runs(old))
				}
				// The temporary name is ReplaceFile's own.
				left, err := filepath.Glob(a.path(name + "~RF*.TMP"))
				if err != nil {
					t.Fatal(err)
				}
				closeView()
				for _, path := range left {
					files[filepath.Base(path)] = old
				}
				if tt.name == "ReplaceFile" {
					t.Logf("a known deviation: the old file is left as %q, and on a local disk the folder has %q", left, onLocalDisk(t))
				} else if len(left) > 0 {
					t.Errorf("the old file is left as %q", left)
				}
				if tt.backup {
					files[backup] = old
					took := eventually(t, 45*time.Second, "the backup has the view's changes", func() bool { return contentIs(b.path(backup), old) })
					t.Logf("saved %s after the view was unmapped", took.Round(time.Millisecond))
				}
				eventually(t, 5*time.Second, "the other mount reads the new file", func() bool { return contentIs(b.path(name), content) })
			})
		}
	}

	// Windows can keep a replaced file open long after its view has gone, so
	// the unmount is what's sure to close it. The next start would recover
	// what that left.
	first := a
	a = a.remount(true)
	log := first.logText()
	if strings.Contains(log, "another machine") {
		t.Error("the log blames another machine")
	}
	entries, err := os.ReadDir(b.path(""))
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if _, ok := files[e.Name()]; !ok && strings.HasPrefix(e.Name(), "replaced-") {
			got, err := os.ReadFile(b.path(e.Name()))
			t.Errorf("%q was left behind, with %s, %v", e.Name(), runs(got), err)
		}
	}
	for name, want := range files {
		if got, err := os.ReadFile(b.path(name)); err != nil || !bytes.Equal(got, want) {
			t.Errorf("%s has %s, %v; want %s", name, runs(got), err, runs(want))
		}
	}
	if lost := lostConnection(first, a, b); lost != "" {
		t.Fatalf("%s during the test, so its results are void; rerun it", lost)
	}
}

// olderViewRefusals counts the opens a mount refused because it might still
// have had a view of an older version.
const olderViewRefusals = "flarefs_older_view_refusals_total"

// TestTwoMountsNewViewAfterAChange opens a file that the other mount has
// saved in place, while an older view of it lasts here. Windows keeps one set
// of pages for a file, whichever version an open is on, so a view mapped then
// would show the older version. So the open is refused until the older view
// has gone, and then reads and maps the new version (#630).
func TestTwoMountsNewViewAfterAChange(t *testing.T) {
	a := startMount(t, "", "--metrics-addr", "127.0.0.1:0")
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
	for _, flag := range []int{os.O_RDONLY, os.O_RDWR} {
		f, err := os.OpenFile(a.path(name), flag, 0)
		if err == nil {
			_ = f.Close()
		}
		if !errors.Is(err, windows.ERROR_SHARING_VIOLATION) {
			t.Errorf("a new open with flags %#x while the older view lasts: %v, want a sharing violation", flag, err)
		}
	}
	// By this mount for the view, not by the server for the other mount's open.
	if n := metricCount(t, a, olderViewRefusals); n < 2 {
		t.Errorf("counted %d refusals for the older view, want both opens", n)
	}
	if _, err := os.Stat(a.path(name)); err != nil {
		t.Errorf("asking for the file's attributes while the older view lasts: %v", err)
	}
	if got := old.runs(size); got != runs(original) {
		t.Errorf("the older view shows %s, want %s still", got, runs(original))
	}

	closeOld()
	var f *os.File
	took := eventually(t, 45*time.Second, "the file can be opened once the older view has gone", func() bool {
		var err error
		f, err = os.OpenFile(a.path(name), os.O_RDWR, 0)
		return err == nil
	})
	t.Logf("opened %s after the older view was unmapped", took.Round(time.Millisecond))
	closeFile := sync.OnceValue(f.Close)
	defer func() { _ = closeFile() }()
	got := make([]byte, size)
	if n, err := f.ReadAt(got, 0); err != nil || !bytes.Equal(got, theirs) {
		t.Errorf("the new open reads %s, %v; want %s", runs(got[:n]), err, runs(theirs))
	}
	v, err := mapFile(windows.Handle(f.Fd()), true)
	if err != nil {
		t.Fatal(err)
	}
	closeView := sync.OnceFunc(v.close)
	defer closeView()
	if got := v.runs(size); got != runs(theirs) {
		t.Errorf("the new view shows %s, want %s", got, runs(theirs))
	}

	v.put(t, 0, []byte("NEW!"))
	if err := windows.FlushViewOfFile(v.addr, 0); err != nil {
		t.Errorf("FlushViewOfFile: %v", err)
	}
	closeView()
	if err := closeFile(); err != nil {
		t.Errorf("closing the new open: %v", err)
	}
	want := append([]byte("NEW!"), theirs[4:]...)
	eventually(t, 45*time.Second, "what's written through the new view is saved", func() bool { return contentIs(b.path(name), want) })
	if c := conflictedCopyOf(b.path(""), name); c != "" {
		t.Errorf("there's a Conflicted copy, %q", c)
	}
	if lost := lostConnection(a, b); lost != "" {
		t.Fatalf("%s during the test, so its results are void; rerun it", lost)
	}
}

// TestTwoMountsNewViewBesideAnOlderOpen maps a file that the other mount has
// saved in place, while a program here still has the older version open. It
// only logs what the new view shows, which is expected to be the older version
// if that's mapped: a known bug (#648).
func TestTwoMountsNewViewBesideAnOlderOpen(t *testing.T) {
	a := startMount(t, "")
	b := startMount(t, "")
	const size = 64 << 10
	original, theirs := bytes.Repeat([]byte("o"), size), bytes.Repeat([]byte("t"), size)
	for _, mapped := range []bool{true, false} {
		t.Run(fmt.Sprintf("the older open mapped=%t", mapped), func(t *testing.T) {
			name := fmt.Sprintf("older-open-%t.bin", mapped)
			if err := writeFile(a.path(name), original); err != nil {
				t.Fatal(err)
			}
			eventually(t, 5*time.Second, "the other mount reads the file", func() bool { return contentIs(b.path(name), original) })
			older, err := os.Open(a.path(name))
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = older.Close() }()
			var old view
			if mapped {
				if old, err = mapFile(windows.Handle(older.Fd()), false); err != nil {
					t.Fatal(err)
				}
				defer old.close()
				_ = old.runs(size)
			}
			eventually(t, 5*time.Second, "the other mount saves the file", func() bool { return writeFile(b.path(name), theirs) == nil })
			// Long enough for this mount to hear of it.
			time.Sleep(2 * time.Second)

			newer, err := os.Open(a.path(name))
			if err != nil {
				t.Logf("a new open: %v", err)
				return
			}
			defer func() { _ = newer.Close() }()
			got := make([]byte, size)
			n, err := newer.ReadAt(got, 0)
			t.Logf("the file has %s, and a new open reads %s, %v", runs(theirs), runs(got[:n]), err)
			v, err := mapFile(windows.Handle(newer.Fd()), false)
			if err != nil {
				t.Logf("mapping it: %v", err)
				return
			}
			defer v.close()
			t.Logf("its view shows %s", v.runs(size))
			if mapped {
				t.Logf("the older open's view shows %s", old.runs(size))
			}
		})
	}
	if lost := lostConnection(a, b); lost != "" {
		t.Fatalf("%s during the test, so its results are void; rerun it", lost)
	}
}

// versionProgram is a program that prints its version, and runs until its
// input ends.
const versionProgram = `package main

import (
	"fmt"
	"io"
	"os"
)

var version string

func main() {
	fmt.Println(version)
	_, _ = io.Copy(io.Discard, os.Stdin)
}
`

// buildVersion builds versionProgram as version, and returns the program.
func buildVersion(t *testing.T, version string) []byte {
	t.Helper()
	dir := t.TempDir()
	source, exe := filepath.Join(dir, "main.go"), filepath.Join(dir, "program.exe")
	if err := writeFile(source, []byte(versionProgram)); err != nil {
		t.Fatal(err)
	}
	build := exec.Command("go", "build", "-ldflags", "-s -w -X main.version="+version, "-o", exe, source)
	build.Env = append(os.Environ(), "CGO_ENABLED=0")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("building the program: %v\n%s", err, out)
	}
	b, err := os.ReadFile(exe)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// startVersion starts the program at path, and returns the version it
// prints, and what ends it.
func startVersion(t *testing.T, path string) (version string, end func(), err error) {
	t.Helper()
	cmd := exec.Command(path)
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		return "", nil, err
	}
	end = sync.OnceFunc(func() {
		_ = in.Close()
		if err := cmd.Wait(); err != nil {
			t.Errorf("the program ended with %v", err)
		}
	})
	t.Cleanup(end)
	line, err := bufio.NewReader(out).ReadString('\n')
	if err != nil {
		t.Errorf("reading the program's version: %v", err)
	}
	return strings.TrimSpace(line), end, nil
}

// TestTwoMountsNewVersionOfARunningProgram has the other mount save a new
// version of a program over the one that's running here. Windows closes a
// program's file once it's loaded, and keeps it mapped, so starting it again
// would run the old version. It's refused instead until the first copy has
// ended, and then runs the new one (#630).
func TestTwoMountsNewVersionOfARunningProgram(t *testing.T) {
	a := startMount(t, "", "--metrics-addr", "127.0.0.1:0")
	b := startMount(t, "")
	const name = "program.exe"
	older := buildVersion(t, "older")
	// Of another size, to tell when this mount has heard of it.
	newer := append(buildVersion(t, "newer"), make([]byte, 4096)...)
	if err := writeFile(a.path(name), older); err != nil {
		t.Fatal(err)
	}
	eventually(t, 10*time.Second, "the other mount reads the program", func() bool { return contentIs(b.path(name), older) })
	version, end, err := startVersion(t, a.path(name))
	if err != nil || version != "older" {
		t.Fatalf("starting the program: version %q, %v", version, err)
	}
	eventually(t, 15*time.Second, "the other mount saves the new version", func() bool {
		err := writeFile(b.path(name), newer)
		if err != nil {
			t.Logf("not yet: %v", err)
		}
		return err == nil
	})
	eventually(t, 10*time.Second, "this mount has heard of the new version", func() bool {
		info, err := os.Stat(a.path(name))
		return err == nil && info.Size() == int64(len(newer))
	})

	if version, _, err := startVersion(t, a.path(name)); !errors.Is(err, windows.ERROR_SHARING_VIOLATION) {
		t.Errorf("starting it again while the first copy runs: version %q, %v; want a sharing violation", version, err)
	}
	// By this mount for the view, not by the server for the other mount's open.
	if n := metricCount(t, a, olderViewRefusals); n == 0 {
		t.Error("counted no refusal for the older view")
	}

	end()
	took := eventually(t, 45*time.Second, "the program starts once the first copy has ended", func() bool {
		version, _, err = startVersion(t, a.path(name))
		return err == nil
	})
	t.Logf("started %s after the first copy ended", took.Round(time.Millisecond))
	if version != "newer" {
		t.Errorf("version %q started, want the newer", version)
	}
	if lost := lostConnection(a, b); lost != "" {
		t.Fatalf("%s during the test, so its results are void; rerun it", lost)
	}
}
