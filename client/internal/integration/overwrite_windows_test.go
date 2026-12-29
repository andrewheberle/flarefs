//go:build integration && windows

package integration

import (
	"os"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

// TestTwoMountsSeeAnOverwriteOnceSaved checks that a file one mount
// overwrites keeps its old content and attributes on the other until the
// program closes it, and that both change then (#557).
func TestTwoMountsSeeAnOverwriteOnceSaved(t *testing.T) {
	a := startMountAt(t, env.server, "")
	b := startMountAt(t, env.server, "")
	s := sides{a: a.dir, b: b.dir, mounts: []*mount{a, b}}
	names := []string{`Overwrites\written.txt`, `Overwrites\emptied.txt`}
	makeFiles(t, s, names)

	for name, content := range map[string]string{names[0]: "new content", names[1]: ""} {
		t.Run(name, func(t *testing.T) {
			pa, pb := s.paths(name)
			hidden := func(path string) bool {
				attrs, err := windows.GetFileAttributes(windows.StringToUTF16Ptr(path))
				return err == nil && attrs&windows.FILE_ATTRIBUTE_HIDDEN != 0
			}
			h, err := windows.CreateFile(windows.StringToUTF16Ptr(pa), windows.GENERIC_WRITE, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil, windows.CREATE_ALWAYS, windows.FILE_ATTRIBUTE_HIDDEN, 0)
			if err != nil {
				t.Fatalf("overwriting the file: %v", err)
			}
			f := os.NewFile(uintptr(h), pa)
			if _, err := f.WriteString(content); err != nil {
				t.Error(err)
			}
			if !hidden(pa) {
				t.Error("the file isn't hidden where it was overwritten")
			}
			if !contentIs(pb, []byte("content of "+name)) || hidden(pb) {
				t.Error("the other mount sees the overwrite before the file is closed")
			}
			if err := f.Close(); err != nil {
				t.Error(err)
			}
			eventually(t, 10*time.Second, "the other mount has the new content and attributes", func() bool {
				return contentIs(pb, []byte(content)) && hidden(pb)
			})
			if !contentIs(pa, []byte(content)) || !hidden(pa) {
				t.Error("the overwrite is lost where it was made")
			}
		})
	}
	requireConnected(t, s)
}
