//go:build integration && windows

package integration

import (
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"testing"
)

var tmpBefore map[string]string

// tmpSnapshot reads every file in clientFolders.
func tmpSnapshot(t *testing.T) map[string]string {
	dirs, err := clientFolders()
	if err != nil {
		t.Fatal(err)
	}
	all := map[string]string{}
	for _, dir := range dirs {
		_ = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			all[path] = ""
			if !d.IsDir() {
				b, err := os.ReadFile(path)
				if err != nil {
					t.Error(err)
				}
				all[path] = string(b)
			}
			return nil
		})
		left, _ := filepath.Glob(filepath.Join(filepath.Dir(dir), "flarefs-set-aside-*"))
		for _, l := range left {
			t.Errorf("left behind: %s", l)
		}
	}
	return all
}

func TestTmpBefore(t *testing.T) {
	m := startMount(t, "")
	if err := writeFile(m.path("tmp-before.txt"), []byte("x")); err != nil {
		t.Fatal(err)
	}
	m.stop()
	tmpBefore = tmpSnapshot(t)
	t.Logf("before: %q", tmpBefore)
}

func tmpAfter(t *testing.T) {
	after := tmpSnapshot(t)
	t.Logf("after: %q", after)
	if !maps.Equal(tmpBefore, after) {
		t.Error("the folders aren't as they were")
	}
	m := startMount(t, "")
	if !contentIs(m.path("tmp-before.txt"), []byte("x")) {
		t.Error("the harness's mounts don't work afterwards")
	}
}
