//go:build integration && windows

package integration

import (
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"testing"
	"time"
)

// TestNotificationsInvalidateTheKernelCache mounts the Volume twice, with
// WinFsp caching metadata for a minute. It checks that the cache is on, and
// that each change made through one mount is seen through the other once
// its change notification arrives, long before the cache would expire.
func TestNotificationsInvalidateTheKernelCache(t *testing.T) {
	a := startMountAt(t, env.server, "", "--file-info-timeout", "1m")
	b := startMountAt(t, env.server, "", "--file-info-timeout", "1m", "--metrics-addr", "127.0.0.1:0")
	s := sides{a: a.dir, b: b.dir, mounts: []*mount{a, b}}
	makeFiles(t, s, []string{`Cached\doc.txt`})
	docA, docB := s.paths(`Cached\doc.txt`)
	folderA, folderB := s.paths("Cached")

	// Held open on b: WinFsp keeps what it caches of a file or folder for
	// as long as it's open.
	doc, err := os.Open(docB)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = doc.Close() }()
	folder, err := os.Open(folderB)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = folder.Close() }()

	t.Run("the cache is on", func(t *testing.T) {
		before := opCount(t, b, "getfileinfo")
		const queries = 20
		for range queries {
			if _, err := doc.Stat(); err != nil {
				t.Fatal(err)
			}
		}
		if asked := opCount(t, b, "getfileinfo") - before; asked >= queries/2 {
			t.Errorf("WinFsp asked for the file's information %d times in %d queries, want it cached", asked, queries)
		}
	})

	t.Run("new content", func(t *testing.T) {
		content := []byte("new content, longer than the first")
		if err := os.WriteFile(docA, content, 0o644); err != nil {
			t.Fatal(err)
		}
		eventually(t, 10*time.Second, "b's open Handle sees the new size", func() bool {
			fi, err := doc.Stat()
			return err == nil && fi.Size() == int64(len(content))
		})
		if !contentIs(docB, content) {
			t.Error("b reads the old content")
		}
	})

	t.Run("a time set", func(t *testing.T) {
		written := time.Date(2020, 1, 2, 3, 4, 5, 0, time.UTC)
		if err := os.Chtimes(docA, written, written); err != nil {
			t.Fatal(err)
		}
		eventually(t, 10*time.Second, "b's open Handle sees the new written time", func() bool {
			fi, err := doc.Stat()
			return err == nil && fi.ModTime().Equal(written)
		})
	})

	t.Run("a create, a rename and a delete", func(t *testing.T) {
		listed := func(want ...string) func() bool {
			return func() bool {
				entries, err := os.ReadDir(folderB)
				if err != nil {
					return false
				}
				var names []string
				for _, e := range entries {
					names = append(names, e.Name())
				}
				return slices.Equal(names, want)
			}
		}
		if err := os.WriteFile(filepath.Join(folderA, "new.txt"), []byte("new"), 0o644); err != nil {
			t.Fatal(err)
		}
		eventually(t, 10*time.Second, "b lists the new file", listed("doc.txt", "new.txt"))
		if err := os.Rename(filepath.Join(folderA, "new.txt"), filepath.Join(folderA, "renamed.txt")); err != nil {
			t.Fatal(err)
		}
		eventually(t, 10*time.Second, "b lists the new name", listed("doc.txt", "renamed.txt"))
		if err := os.Remove(filepath.Join(folderA, "renamed.txt")); err != nil {
			t.Fatal(err)
		}
		eventually(t, 10*time.Second, "b no longer lists the file", listed("doc.txt"))
	})
	requireConnected(t, s)
}

// opCount returns how many times m's file system answered op without an
// error, from its metrics.
func opCount(t *testing.T, m *mount, op string) int {
	t.Helper()
	return metricCount(t, m, `flarefs_fs_operation_duration_seconds_count{op="`+op+`",outcome="ok"}`)
}

// metricCount returns the count of series, a name with any labels, from m's
// metrics, or 0 if they don't have it.
func metricCount(t *testing.T, m *mount, series string) int {
	t.Helper()
	found := metricsAddr.FindStringSubmatch(m.logText())
	if found == nil {
		t.Fatalf("no metrics address in the log:\n%s", m.logText())
	}
	resp, err := http.Get("http://" + found[1] + "/metrics")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	match := regexp.MustCompile(`(?m)^` + regexp.QuoteMeta(series) + ` (\d+)`).FindSubmatch(body)
	if match == nil {
		return 0
	}
	n, err := strconv.Atoi(string(match[1]))
	if err != nil {
		t.Fatal(err)
	}
	return n
}
