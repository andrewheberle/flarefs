//go:build integration

package integration

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// foldersAtStart is which of clientFolders were there before the tests, and so
// may hold someone's own cache and unsaved changes. isolateState sets it.
var foldersAtStart []string

// present returns those of dirs that exist.
func present(dirs []string) (found []string, err error) {
	for _, dir := range dirs {
		switch _, err := os.Lstat(dir); {
		case err == nil:
			found = append(found, dir)
		case !errors.Is(err, fs.ErrNotExist):
			return nil, err
		}
	}
	return found, nil
}

// borrowFolders sets dirs aside, for a test whose clients are to start with
// none of them, and puts them back when it ends, however it ends. atStart are
// those that were there before the tests, which are someone's own: with any,
// it touches nothing and skips the test, or fails it in CI, where a skip
// wouldn't be seen.
func borrowFolders(t *testing.T, dirs, atStart []string) {
	t.Helper()
	if len(atStart) > 0 {
		why := "this account already has FlareFS folders, which the test would have to empty: " + strings.Join(atStart, ", ")
		if os.Getenv("CI") != "" {
			t.Fatal(why)
		}
		t.Skip(why)
	}
	found, err := present(dirs)
	if err != nil {
		t.Fatal(err)
	}
	for _, dir := range found {
		// Beside it, so that a rename moves it.
		aside, err := os.MkdirTemp(filepath.Dir(dir), "flarefs-set-aside-")
		if err != nil {
			t.Fatal(err)
		}
		kept := filepath.Join(aside, filepath.Base(dir))
		if err := os.Rename(dir, kept); err != nil {
			_ = os.Remove(aside)
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if err := os.Rename(kept, dir); err != nil {
				t.Errorf("putting %s back: %v", dir, err)
				return
			}
			_ = os.Remove(aside)
		})
	}
	// Last, so that it runs before any is put back.
	t.Cleanup(func() { removeFolders(t, dirs) })
}

// removeFolders removes dirs, which borrowFolders has set aside. It tries for
// a while, as Windows may not let go of a file at once.
func removeFolders(t *testing.T, dirs []string) {
	t.Helper()
	for _, dir := range dirs {
		var err error
		for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(100 * time.Millisecond) {
			if err = os.RemoveAll(dir); err == nil || time.Now().After(deadline) {
				break
			}
		}
		if err != nil {
			t.Fatal(err)
		}
	}
}

// TestUpgradeFolders checks that TestUpgrade leaves an account's own FlareFS
// folders alone, and puts back the folders the harness's clients made, even if
// a check stops halfway.
func TestUpgradeFolders(t *testing.T) {
	const own = "someone's own unsaved changes"
	// folders returns two folders, of which only the first is there.
	folders := func(t *testing.T) []string {
		t.Helper()
		dir := t.TempDir()
		dirs := []string{filepath.Join(dir, "local", "flarefs"), filepath.Join(dir, "roaming", "flarefs")}
		if err := os.MkdirAll(filepath.Join(dirs[0], "work"), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dirs[0], "work", "copy"), []byte(own), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Mkdir(filepath.Dir(dirs[1]), 0o700); err != nil {
			t.Fatal(err)
		}
		return dirs
	}
	// asBefore checks that they, and the folders they're in, are as folders
	// made them.
	asBefore := func(t *testing.T, dirs []string) {
		t.Helper()
		var found []string
		root := filepath.Dir(filepath.Dir(dirs[0]))
		if err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err == nil && !d.IsDir() {
				found = append(found, path)
			}
			return err
		}); err != nil {
			t.Fatal(err)
		}
		b, err := os.ReadFile(filepath.Join(dirs[0], "work", "copy"))
		if err != nil || string(b) != own || len(found) != 1 {
			t.Errorf("the folder has %q, %v, among the files %q; want only what was there", b, err, found)
		}
		if found, err := present(dirs); err != nil || len(found) != 1 {
			t.Errorf("%q are there, %v; want only %s", found, err, dirs[0])
		}
		for _, dir := range dirs {
			if entries, err := os.ReadDir(filepath.Dir(dir)); err != nil || len(entries) > 1 {
				t.Errorf("%s has %v, %v; want nothing set aside left in it", filepath.Dir(dir), entries, err)
			}
		}
	}

	t.Run("an account with folders of its own", func(t *testing.T) {
		t.Setenv("CI", "")
		dirs := folders(t)
		atStart, err := present(dirs)
		if err != nil {
			t.Fatal(err)
		}
		var skipped, went bool
		t.Run("skips", func(t *testing.T) {
			defer func() { skipped = t.Skipped() }()
			borrowFolders(t, dirs, atStart)
			went = true
		})
		if !skipped || went {
			t.Errorf("skipped %v, went on %v; want it skipped", skipped, went)
		}
		asBefore(t, dirs)
	})

	for _, test := range []struct {
		name string
		stop func(t *testing.T)
	}{
		{"a check that ends", func(*testing.T) {}},
		// SkipNow ends it as FailNow does, but doesn't fail this test.
		{"a check that stops halfway", func(t *testing.T) { t.SkipNow() }},
	} {
		t.Run(test.name, func(t *testing.T) {
			dirs := folders(t)
			t.Run("borrows", func(t *testing.T) {
				borrowFolders(t, dirs, nil)
				for range 2 {
					removeFolders(t, dirs)
					if found, err := present(dirs); err != nil || len(found) != 0 {
						t.Errorf("a check starts with %q, %v; want none", found, err)
					}
					for _, dir := range dirs {
						if err := os.MkdirAll(filepath.Join(dir, "state"), 0o700); err != nil {
							t.Fatal(err)
						}
						if err := os.WriteFile(filepath.Join(dir, "state", "device-id"), []byte("a check's"), 0o600); err != nil {
							t.Fatal(err)
						}
					}
				}
				test.stop(t)
			})
			asBefore(t, dirs)
		})
	}
}
