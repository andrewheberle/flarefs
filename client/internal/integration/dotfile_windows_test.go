//go:build integration && windows

package integration

import (
	"os"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

// TestTwoMountsShowDotfilesHidden checks that Windows sees dotfiles as
// hidden on both mounts, that programs can still overwrite them, and that
// the attribute comes and goes with the name (#421).
func TestTwoMountsShowDotfilesHidden(t *testing.T) {
	a := startMountAt(t, env.server, "")
	b := startMountAt(t, env.server, "")
	s := sides{a: a.dir, b: b.dir, mounts: []*mount{a, b}}
	makeFiles(t, s, []string{`Dotfiles\.env`, `Dotfiles\.cache\inner.txt`, `Dotfiles\plain.txt`, `Dotfiles\stored.txt`})

	attributes := func(t *testing.T, path string) uint32 {
		t.Helper()
		attrs, err := windows.GetFileAttributes(windows.StringToUTF16Ptr(path))
		if err != nil {
			t.Fatalf("the attributes of %s: %v", path, err)
		}
		return attrs
	}
	hidden := func(path string) bool {
		attrs, err := windows.GetFileAttributes(windows.StringToUTF16Ptr(path))
		return err == nil && attrs&windows.FILE_ATTRIBUTE_HIDDEN != 0
	}
	shown := func(path string) bool {
		attrs, err := windows.GetFileAttributes(windows.StringToUTF16Ptr(path))
		return err == nil && attrs&windows.FILE_ATTRIBUTE_HIDDEN == 0
	}

	for name, want := range map[string]bool{`Dotfiles\.env`: true, `Dotfiles\.cache`: true, `Dotfiles\.cache\inner.txt`: false, `Dotfiles\plain.txt`: false} {
		pa, pb := s.paths(name)
		for _, path := range []string{pa, pb} {
			if got := attributes(t, path)&windows.FILE_ATTRIBUTE_HIDDEN != 0; got != want {
				t.Errorf("%s is hidden: %t, want %t", path, got, want)
			}
		}
	}

	// As a program that truncates and rewrites its file opens it, without
	// asking for a hidden one.
	for _, tt := range []struct {
		name        string
		disposition uint32
	}{
		{"CREATE_ALWAYS", windows.CREATE_ALWAYS},
		{"TRUNCATE_EXISTING", windows.TRUNCATE_EXISTING},
	} {
		t.Run("overwriting with "+tt.name, func(t *testing.T) {
			path, _ := s.paths(`Dotfiles\.env`)
			h, err := windows.CreateFile(windows.StringToUTF16Ptr(path), windows.GENERIC_WRITE, 0, nil, tt.disposition, windows.FILE_ATTRIBUTE_NORMAL, 0)
			if err != nil {
				t.Fatalf("opening a dotfile to overwrite it: %v", err)
			}
			f := os.NewFile(uintptr(h), path)
			if _, err := f.WriteString(tt.name); err != nil {
				t.Error(err)
			}
			if err := f.Close(); err != nil {
				t.Error(err)
			}
			if !contentIs(path, []byte(tt.name)) {
				t.Error("the file doesn't hold what was written")
			}
			if !hidden(path) {
				t.Error("the file isn't hidden after the overwrite")
			}
		})
	}

	t.Run("a file stored as hidden still refuses it", func(t *testing.T) {
		path, _ := s.paths(`Dotfiles\stored.txt`)
		if err := windows.SetFileAttributes(windows.StringToUTF16Ptr(path), windows.FILE_ATTRIBUTE_HIDDEN); err != nil {
			t.Fatal(err)
		}
		h, err := windows.CreateFile(windows.StringToUTF16Ptr(path), windows.GENERIC_WRITE, 0, nil, windows.CREATE_ALWAYS, windows.FILE_ATTRIBUTE_NORMAL, 0)
		if err == nil {
			_ = windows.CloseHandle(h)
		}
		if err != windows.ERROR_ACCESS_DENIED {
			t.Errorf("overwriting a hidden file: %v, want access denied, as on NTFS", err)
		}
	})

	t.Run("follows a rename", func(t *testing.T) {
		dotA, dotB := s.paths(`Dotfiles\.env`)
		plainA, plainB := s.paths(`Dotfiles\env`)
		// As a program that changes one attribute does: the hidden one it
		// read comes back with it, and mustn't be stored.
		if err := windows.SetFileAttributes(windows.StringToUTF16Ptr(dotA), attributes(t, dotA)|windows.FILE_ATTRIBUTE_NOT_CONTENT_INDEXED); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(dotA, plainA); err != nil {
			t.Fatal(err)
		}
		eventually(t, 10*time.Second, "the renamed file isn't hidden on a", func() bool { return shown(plainA) })
		eventually(t, 10*time.Second, "the renamed file isn't hidden on b", func() bool { return shown(plainB) })
		if attributes(t, plainA)&windows.FILE_ATTRIBUTE_NOT_CONTENT_INDEXED == 0 {
			t.Error("the attribute set on the dotfile is lost")
		}
		if err := os.Rename(plainA, dotA); err != nil {
			t.Fatal(err)
		}
		eventually(t, 10*time.Second, "the file is hidden again on a", func() bool { return hidden(dotA) })
		eventually(t, 10*time.Second, "the file is hidden again on b", func() bool { return hidden(dotB) })
	})
	requireConnected(t, s)
}
