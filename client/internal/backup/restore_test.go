package backup

import (
	"context"
	"crypto/sha256"
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	flarefsv1 "github.com/andrewheberle/flarefs/client/internal/gen/flarefs/v1"
)

// restoreTo restores what's at path to the folder to, and returns the paths
// it skipped with why, as well as what Restore does.
func (f *sealedFixture) restoreTo(s *Snapshot, to string, dry bool, path ...string) (Restored, map[string]string, error) {
	f.t.Helper()
	at, found := s.Find(path)
	if !found {
		f.t.Fatalf("there's no %q", path)
	}
	skipped := map[string]string{}
	done, err := s.Restore(f.t.Context(), at, RestoreConfig{To: to, DryRun: dry, Logger: f.cfg.Logger, Each: func(path []string, _ Entry, _ Action, err error) {
		if err != nil {
			skipped[strings.Join(path, "/")] = err.Error()
		}
	}})
	return done, skipped, err
}

// held returns what's in dir: each file's content by its path, and a folder
// as its path with a / after it.
func held(t *testing.T, dir string) map[string]string {
	t.Helper()
	got := map[string]string{}
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || path == dir {
			return err
		}
		name, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		name = filepath.ToSlash(name)
		if d.IsDir() {
			got[name+"/"] = ""
			return nil
		}
		b, err := os.ReadFile(path)
		got[name] = string(b)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return got
}

// damageChunk replaces the Backup's chunk with this content with b, or
// removes it if b is nil.
func (f *sealedFixture) damageChunk(content string, b []byte) {
	f.t.Helper()
	dir, name := chunkPath(f.cipher.chunkName(sha256.Sum256([]byte(content))))
	path := filepath.Join(f.dir, chunksDir, dir, name)
	err := os.Remove(path)
	if err == nil && b != nil {
		err = os.WriteFile(path, b, 0o600)
	}
	if err != nil {
		f.t.Fatal(err)
	}
}

func TestRestore(t *testing.T) {
	f := newSealedFixture(t)
	f.folder(2, rootID, "Docs")
	f.folder(3, 2, "empty")
	f.folder(4, 2, "Deep")
	f.file(5, 4, 1, "plain.txt", false, "one ", "two")
	f.file(6, rootID, 7, "paged.bin", true, "three ", "four ", "five")
	f.file(7, rootID, 1, "nothing", false)
	f.file(8, 0, 1, "", false, "deleted while open")
	f.mustRun()
	s := f.open("")
	all := map[string]string{"Docs/": "", "Docs/empty/": "", "Docs/Deep/": "", "Docs/Deep/plain.txt": "one two", "paged.bin": "three four five", "nothing": ""}
	for _, tt := range []struct {
		name string
		path []string
		want map[string]string
		done Restored
	}{
		{"everything", nil, all, Restored{Files: 3, Folders: 3, Bytes: 22}},
		{"a folder", []string{"docs", "DEEP"}, map[string]string{"Deep/": "", "Deep/plain.txt": "one two"}, Restored{Files: 1, Folders: 1, Bytes: 7}},
		{"a file", []string{"Docs", "Deep", "plain.txt"}, map[string]string{"plain.txt": "one two"}, Restored{Files: 1, Bytes: 7}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			to := t.TempDir()
			done, skipped, err := f.restoreTo(s, to, true, tt.path...)
			if err != nil || len(skipped) != 0 || done != tt.done {
				t.Errorf("the dry run: %+v, %v, %v, want %+v", done, skipped, err, tt.done)
			}
			if got := held(t, to); len(got) != 0 {
				t.Errorf("the dry run wrote %q", got)
			}
			done, skipped, err = f.restoreTo(s, to, false, tt.path...)
			if err != nil || len(skipped) != 0 || done != tt.done {
				t.Errorf("the restore: %+v, %v, %v, want %+v", done, skipped, err, tt.done)
			}
			if got := held(t, to); !maps.Equal(got, tt.want) {
				t.Errorf("it restored %q, want %q", got, tt.want)
			}
		})
	}
}

func TestRestoreKeepsWrittenTimes(t *testing.T) {
	f := newSealedFixture(t)
	want := time.Date(2025, 3, 4, 5, 6, 7, 0, time.UTC)
	f.entry(&flarefsv1.ExportedEntry{Id: 2, Parent: rootID, Name: "a", Kind: flarefsv1.Kind_KIND_FILE, WrittenNs: want.UnixNano()})
	f.mustRun()
	to := t.TempDir()
	if _, _, err := f.restoreTo(f.open(""), to, false); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(filepath.Join(to, "a"))
	if err != nil {
		t.Fatal(err)
	}
	if !info.ModTime().Equal(want) {
		t.Errorf("it was written %v, want %v", info.ModTime(), want)
	}
}

func TestRestoreSkipsWhatItCantRead(t *testing.T) {
	f := newSealedFixture(t)
	f.file(2, rootID, 1, "good", false, "good")
	f.file(3, rootID, 1, "missing", false, "here ", "not here")
	f.file(4, rootID, 1, "damaged", false, "fine ", "damaged")
	f.file(5, rootID, 1, "short", false, "cut short")
	f.file(6, rootID, 1, "also good", false, "also good")
	f.mustRun()
	s := f.open("")
	f.damageChunk("not here", nil)
	f.damageChunk("damaged", make([]byte, len("damaged")+sealOverhead))
	f.damageChunk("cut short", []byte("x"))

	// A dry run doesn't read chunks, so it can't tell that one is damaged
	// but for its size.
	to := t.TempDir()
	done, skipped, err := f.restoreTo(s, to, true)
	if !errors.Is(err, ErrSkipped) || done.Files != 3 || done.Skipped != 2 {
		t.Errorf("the dry run: %+v, %v", done, err)
	}
	if got := slices.Sorted(maps.Keys(skipped)); !slices.Equal(got, []string{"missing", "short"}) {
		t.Errorf("the dry run skipped %q", skipped)
	}

	done, skipped, err = f.restoreTo(s, to, false)
	if !errors.Is(err, ErrSkipped) || done != (Restored{Files: 2, Skipped: 3, Bytes: 13}) {
		t.Errorf("the restore: %+v, %v", done, err)
	}
	if got := slices.Sorted(maps.Keys(skipped)); !slices.Equal(got, []string{"damaged", "missing", "short"}) || !strings.Contains(skipped["missing"], "lacks one of its chunks") {
		t.Errorf("it skipped %q", skipped)
	}
	// Nothing is left of those it skipped.
	if got, want := held(t, to), map[string]string{"good": "good", "also good": "also good"}; !maps.Equal(got, want) {
		t.Errorf("it restored %q, want %q", got, want)
	}
}

func TestRestoreNeverOverwrites(t *testing.T) {
	f := newSealedFixture(t)
	f.file(2, rootID, 1, "a", false, "new a")
	f.file(3, rootID, 1, "b", false, "new b")
	f.mustRun()
	s := f.open("")
	for _, dry := range []bool{true, false} {
		to := t.TempDir()
		if err := os.WriteFile(filepath.Join(to, "b"), []byte("old b"), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, _, err := f.restoreTo(s, to, dry); err == nil || errors.Is(err, ErrSkipped) || !strings.Contains(err.Error(), "never overwrites") {
			t.Errorf("dry %v: err = %v", dry, err)
		}
		if got := held(t, to); !maps.Equal(got, map[string]string{"b": "old b"}) {
			t.Errorf("dry %v: the folder holds %q", dry, got)
		}
		// What isn't in the way can be restored.
		if _, _, err := f.restoreTo(s, to, dry, "a"); err != nil {
			t.Errorf("dry %v: restoring a: %v", dry, err)
		}
	}

	// A name that's taken once it has started: here by the same name twice,
	// which the server doesn't allow.
	f.folder(10, rootID, "twice")
	f.file(11, 10, 1, "c", false, "first")
	f.file(12, 10, 1, "c", false, "second")
	f.mustRun()
	to := t.TempDir()
	done, skipped, err := f.restoreTo(f.open(""), to, false, "twice")
	if !errors.Is(err, ErrSkipped) || done.Files != 1 || skipped["twice/c"] != errTaken.Error() {
		t.Errorf("the same name twice: %+v, %q, %v", done, skipped, err)
	}
}

func TestRestoreStaysInItsFolder(t *testing.T) {
	names := []string{"..", ".", "../escaped", "/escaped", "a/../../escaped", "..\\escaped", "nul\x00", ""}
	f := newSealedFixture(t)
	for i, name := range names {
		id := uint64(10 + 2*i) //nolint:gosec // a small index.
		f.folder(id, rootID, name)
		f.file(id+1, id, 1, "inside", false, "inside")
	}
	f.folder(100, rootID, "ok")
	f.file(101, 100, 1, "../../escaped", false, "escaped")
	f.file(102, 100, 1, "good", false, "good")
	f.mustRun()
	outer := t.TempDir()
	to := filepath.Join(outer, "to")
	if err := os.Mkdir(to, 0o700); err != nil {
		t.Fatal(err)
	}
	done, _, err := f.restoreTo(f.open(""), to, false)
	if !errors.Is(err, ErrSkipped) || done.Files != 1 || done.Folders != 1 || done.Skipped != 2*len(names)+1 {
		t.Errorf("it did %+v, %v", done, err)
	}
	if got, want := held(t, outer), map[string]string{"to/": "", "to/ok/": "", "to/ok/good": "good"}; !maps.Equal(got, want) {
		t.Errorf("there is %q, want %q", got, want)
	}
}

func TestRestoreNeedsAFolder(t *testing.T) {
	f := newSealedFixture(t)
	f.file(2, rootID, 1, "a", false, "one")
	f.mustRun()
	s := f.open("")
	file := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for to, want := range map[string]string{
		filepath.Join(t.TempDir(), "nope"): "doesn't exist",
		file:                               "opening the folder",
		f.dir:                              "in the Backup itself",
		filepath.Join(f.dir, snapshotsDir): "in the Backup itself",
	} {
		if _, _, err := f.restoreTo(s, to, false); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("restoring to %s: %v, want %q", to, err, want)
		}
	}
}

func TestRestoreStopsWhenTheSnapshotGoes(t *testing.T) {
	f := newSealedFixture(t)
	f.file(2, rootID, 1, "a", false, "one")
	f.file(3, rootID, 1, "b", false, "two")
	m := f.mustRun()
	s := f.open("")
	// As pruning does.
	if err := os.Remove(filepath.Join(f.dir, snapshotsDir, m.ID+manifestSuffix)); err != nil {
		t.Fatal(err)
	}
	f.damageChunk("two", nil)
	to := t.TempDir()
	done, _, err := f.restoreTo(s, to, false)
	if err == nil || errors.Is(err, ErrSkipped) || !strings.Contains(err.Error(), "was removed from the Backup") || done.Files != 1 {
		t.Errorf("it did %+v, %v", done, err)
	}
	if got := held(t, to); !maps.Equal(got, map[string]string{"a": "one"}) {
		t.Errorf("it left %q", got)
	}
}

func TestRestoreStopsWhenCancelled(t *testing.T) {
	f := newSealedFixture(t)
	f.file(2, rootID, 1, "a", false, "one")
	f.file(3, rootID, 1, "b", false, "two")
	f.mustRun()
	s := f.open("")
	at, _ := s.Find(nil)
	to := t.TempDir()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done, err := s.Restore(ctx, at, RestoreConfig{To: to, Logger: f.cfg.Logger, Each: func([]string, Entry, Action, error) { cancel() }})
	if !errors.Is(err, context.Canceled) || done.Files != 1 {
		t.Errorf("it did %+v, %v", done, err)
	}
	if got := held(t, to); !maps.Equal(got, map[string]string{"a": "one"}) {
		t.Errorf("it left %q", got)
	}
}

// TestRestoreStopsAtASkippedFile stops at a file whose folder was skipped, after
// time enough for the next one to be restored if that had started.
func TestRestoreStopsAtASkippedFile(t *testing.T) {
	f := newSealedFixture(t)
	f.folder(2, rootID, "..\\skipped")
	f.file(3, 2, 1, "in it", false, "one")
	f.file(4, rootID, 1, "next", false, "two")
	f.mustRun()
	s := f.open("")
	at, _ := s.Find(nil)
	to := t.TempDir()
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		done, err := s.Restore(ctx, at, RestoreConfig{To: to, Logger: f.cfg.Logger, Each: func(_ []string, e Entry, _ Action, _ error) {
			if e.Name == "in it" {
				time.Sleep(time.Second)
				cancel()
			}
		}})
		if !errors.Is(err, context.Canceled) || done.Skipped != 2 || done.Files != 0 {
			t.Errorf("it did %+v, %v", done, err)
		}
	})
	if got := held(t, to); len(got) != 0 {
		t.Errorf("it left %q", got)
	}
}

// TestRestoreLosesNoRace makes a file with the name just before a restored
// one would get it.
func TestRestoreLosesNoRace(t *testing.T) {
	f := newSealedFixture(t)
	f.file(2, rootID, 1, "a", false, "restored")
	f.file(3, rootID, 1, "b", false, "restored")
	f.mustRun()
	s := f.open("")
	at, _ := s.Find(nil)
	noLinks := func(*os.Root, string, string) error { return &os.LinkError{Op: "link", Err: syscall.EPERM} }
	for name, link := range map[string]func(*os.Root, string, string) error{"with links": (*os.Root).Link, "without links": noLinks} {
		t.Run(name, func(t *testing.T) {
			to := t.TempDir()
			done, err := s.Restore(t.Context(), at, RestoreConfig{To: to, Logger: f.cfg.Logger, link: func(root *os.Root, from, name string) error {
				if name == "a" {
					if err := root.WriteFile(name, []byte("another's"), 0o600); err != nil {
						t.Error(err)
					}
				}
				return link(root, from, name)
			}})
			if !errors.Is(err, ErrSkipped) || done.Files != 1 || done.Skipped != 1 {
				t.Errorf("it did %+v, %v", done, err)
			}
			if got, want := held(t, to), map[string]string{"a": "another's", "b": "restored"}; !maps.Equal(got, want) {
				t.Errorf("there is %q, want %q", got, want)
			}
		})
	}
}

func TestRestoreStopsWhenItCantWrite(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("needs a folder that can't be written to")
	}
	f := newSealedFixture(t)
	f.folder(2, rootID, "a")
	f.folder(3, 2, "inside")
	f.file(4, rootID, 1, "b", false, "b")
	f.mustRun()
	s := f.open("")
	at, _ := s.Find(nil)
	to := t.TempDir()
	locked := filepath.Join(to, "a")
	defer func() { _ = os.Chmod(locked, 0o700) }() //nolint:gosec // a folder has to be searchable.
	done, err := s.Restore(t.Context(), at, RestoreConfig{To: to, Logger: f.cfg.Logger, Each: func(path []string, _ Entry, _ Action, _ error) {
		if len(path) == 1 && path[0] == "a" {
			if err := os.Chmod(locked, 0o500); err != nil { //nolint:gosec // a folder has to be searchable.
				t.Error(err)
			}
		}
	}})
	if !errors.Is(err, fs.ErrPermission) || errors.Is(err, ErrSkipped) || done != (Restored{Folders: 1}) {
		t.Errorf("it did %+v, %v", done, err)
	}
}

func TestRestoreSkipsANameTheSystemCantHold(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows can hold every name the server allows")
	}
	// 255 UTF-16 units, which the server allows, but 765 bytes.
	long := strings.Repeat("あ", 255)
	f := newSealedFixture(t)
	f.file(2, rootID, 1, long, false, "a")
	f.folder(3, rootID, long+"b")
	f.file(4, 3, 1, "inside", false, "b")
	f.file(5, rootID, 1, "good", false, "good")
	f.mustRun()
	to := t.TempDir()
	done, skipped, err := f.restoreTo(f.open(""), to, false)
	if !errors.Is(err, ErrSkipped) || done.Files != 1 || done.Skipped != 3 || !strings.Contains(skipped[long], "can't have a file with its name") {
		t.Errorf("it did %+v, %q, %v", done, skipped, err)
	}
}

func TestNameError(t *testing.T) {
	var skipped skipError
	if err := nameError(&fs.PathError{Err: syscall.ENOSPC}); err == nil || errors.As(err, &skipped) {
		t.Errorf("a full disk: %v, want an error that stops the restore", err)
	}
	if err := nameError(&fs.PathError{Err: fs.ErrExist}); !errors.Is(err, errTaken) || !errors.As(err, &skipped) {
		t.Errorf("a name that's taken: %v", err)
	}
	if err := nameError(nil); err != nil {
		t.Errorf("no error: %v", err)
	}
}

// TestRestoreStopsWhenTheDiskIsFullAtTheLink checks that it doesn't go on
// as it does where there are no links.
func TestRestoreStopsWhenTheDiskIsFullAtTheLink(t *testing.T) {
	f := newSealedFixture(t)
	f.file(2, rootID, 1, "a", false, "one")
	f.mustRun()
	s := f.open("")
	at, _ := s.Find(nil)
	to := t.TempDir()
	done, err := s.Restore(t.Context(), at, RestoreConfig{To: to, Logger: f.cfg.Logger, link: func(*os.Root, string, string) error {
		return &os.LinkError{Op: "link", Err: diskFull}
	}})
	if !errors.Is(err, diskFull) || errors.Is(err, ErrSkipped) || done != (Restored{}) {
		t.Errorf("it did %+v, %v", done, err)
	}
	if got := held(t, to); len(got) != 0 {
		t.Errorf("it left %q", got)
	}
}

// TestIsInsideChecksTheOpenFolder replaces the folder after it's opened.
func TestIsInsideChecksTheOpenFolder(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows doesn't let an open folder be renamed")
	}
	parent := t.TempDir()
	to := filepath.Join(parent, "to")
	if err := os.Mkdir(to, 0o700); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(to)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()
	if inside, err := isInside(root, t.TempDir()); err != nil || inside {
		t.Errorf("before: %v, %v", inside, err)
	}
	if err := errors.Join(os.Rename(to, to+"-moved"), os.Mkdir(to, 0o700)); err != nil {
		t.Fatal(err)
	}
	if _, err := isInside(root, t.TempDir()); err == nil || !strings.Contains(err.Error(), "was replaced") {
		t.Errorf("after: %v", err)
	}
}
