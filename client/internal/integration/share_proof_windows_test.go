//go:build integration && windows

package integration

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

// TestRenameAndDeleteProof is temporary (#729): it isn't to be merged. It
// marks an open file delete pending with the first mount's messages delayed
// by 50 ms each way, once with the old catchUp and once with the new
// requireCaughtUp. The old way should fail, and the new way pass.
func TestRenameAndDeleteProof(t *testing.T) {
	p, err := newProxy(env.server, profile{name: "delayed", oneWay: latency{p50: 50 * time.Millisecond}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(p.close)
	a := startMountAt(t, p.addr(), "")
	b := startMountAt(t, env.server, "")
	vol := sides{a: a.dir, b: b.dir, mounts: []*mount{a, b}}
	dir := t.TempDir()
	ntfs := sides{a: dir, b: dir}

	firsts := firstOpens()
	sharing := status(uint32(windows.STATUS_SHARING_VIOLATION))
	ways := []struct {
		name  string
		files string
		run   func(t *testing.T, s sides, i int, first open) string
	}{
		{"old way", "old", deletePendingOldWay},
		{"new way", "delete", deletePending},
	}
	files := []string{syncFile}
	for _, w := range ways {
		for i := range firsts {
			files = append(files, fmt.Sprintf(`%s\file-%d`, w.files, i))
		}
	}
	makeFiles(t, ntfs, files)
	makeFiles(t, vol, files)

	for _, w := range ways {
		t.Run(w.name, func(t *testing.T) {
			names := make([]string, len(firsts))
			ntfsResults := make([]string, len(firsts))
			volResults := make([]string, len(firsts))
			refusedCases := 0
			before := proofRefused.Load()
			for i, first := range firsts {
				names[i] = "first " + first.String()
				ntfsResults[i] = w.run(t, ntfs, i, first)
				volResults[i] = w.run(t, vol, i, first)
				if strings.Contains(volResults[i], "catch up "+sharing) {
					refusedCases++
				}
			}
			requireConnected(t, vol)
			t.Logf("PROOF %s: %d of %d cases have catch up %s in their result; requireCaughtUp accepted %d refusals",
				w.name, refusedCases, len(firsts), sharing, proofRefused.Load()-before)
			// The same differences TestRenameAndDeleteMatchNTFS allows.
			compare(t, names, ntfsResults, volResults, func(i int) bool {
				oneWriter := firsts[i].access&bitWrite != 0 &&
					strings.HasPrefix(ntfsResults[i], "mark ok") &&
					volResults[i] == "mark "+sharing+
						", probe a ok, probe b ok, after the mark closes: probe a ok, at the end: probe a ok"
				return firsts[i].skipsServer() || oneWriter
			})
		})
	}
}

// deletePendingOldWay is deletePending as it was before #729.
func deletePendingOldWay(_ *testing.T, s sides, i int, first open) string {
	pa, pb := s.paths(fmt.Sprintf(`old\file-%d`, i))
	h1, s1 := openFile(pa, first)
	if s1 != 0 {
		return "first " + status(s1)
	}
	firstOpen := true
	defer func() {
		if firstOpen {
			_ = windows.CloseHandle(h1)
		}
	}()
	h, so := ntCreate(pb, windows.DELETE|windows.SYNCHRONIZE, shareAll, windows.FILE_OPEN, windows.FILE_NON_DIRECTORY_FILE)
	if so != 0 {
		return "open to delete " + status(so)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "mark %s", status(markDelete(h)))
	if c := catchUp(s.a); c != "ok" {
		fmt.Fprintf(&b, ", catch up %s", c)
	}
	fmt.Fprintf(&b, ", probe a %s, probe b %s", probe(pa), probe(pb))
	_ = windows.CloseHandle(h)
	if c := catchUp(s.b); c != "ok" {
		fmt.Fprintf(&b, ", catch up %s", c)
	}
	fmt.Fprintf(&b, ", after the mark closes: probe a %s", probe(pa))
	_ = windows.CloseHandle(h1)
	firstOpen = false
	fmt.Fprintf(&b, ", at the end: probe a %s", probe(pa))
	return b.String()
}
