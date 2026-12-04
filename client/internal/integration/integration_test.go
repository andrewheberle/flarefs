//go:build integration

package integration

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestTwoMountsSeeEachOthersChanges(t *testing.T) {
	a := startMount(t, "")
	b := startMount(t, "")
	tests := []struct {
		name     string
		from, to *mount
	}{
		{"a to b", a, b},
		{"b to a", b, a},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			name := "seen-" + strings.ReplaceAll(tt.name, " ", "-") + ".txt"
			// The other mount looks first, so it has the name cached as
			// missing.
			if _, err := os.Stat(tt.to.path(name)); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("Stat before the write = %v", err)
			}
			content := []byte("written on " + tt.name)
			if err := writeFile(tt.from.path(name), content); err != nil {
				t.Fatal(err)
			}
			took := eventually(t, 3*time.Second, "the other mount reads the new file", func() bool {
				return contentIs(tt.to.path(name), content)
			})
			t.Logf("seen after %s", took.Round(10*time.Millisecond))

			changed := []byte("changed on " + tt.name)
			if err := writeFile(tt.from.path(name), changed); err != nil {
				t.Fatal(err)
			}
			took = eventually(t, 3*time.Second, "the other mount reads the change", func() bool {
				return contentIs(tt.to.path(name), changed)
			})
			t.Logf("change seen after %s", took.Round(10*time.Millisecond))
		})
	}
}

func TestKillMidSaveKeepsThePreviousSave(t *testing.T) {
	cache := t.TempDir()
	a := startMount(t, cache)
	b := startMount(t, "")
	const name = "killed.txt"
	first := []byte("the first save\n")
	if err := writeFile(a.path(name), first); err != nil {
		t.Fatal(err)
	}
	eventually(t, 3*time.Second, "b reads the first save", func() bool { return contentIs(b.path(name), first) })

	// The second save starts, with the traffic held, and the client is
	// killed during it.
	second := randomBytes(4 << 20)
	f, err := os.OpenFile(a.path(name), os.O_WRONLY|os.O_TRUNC, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.Write(second); err != nil {
		t.Fatal(err)
	}
	env.proxy.stall(true)
	closed := make(chan error, 1)
	go func() { closed <- f.Close() }()
	time.Sleep(500 * time.Millisecond)
	a.kill()
	env.proxy.stall(false)
	if err := <-closed; err == nil {
		t.Log("the close finished before the kill: the save wasn't cut short")
	}

	// The Volume keeps the first save.
	time.Sleep(time.Second)
	if !contentIs(b.path(name), first) {
		t.Fatal("after the kill, the file doesn't hold the first save")
	}

	// The next start saves the second as a Recovered copy beside it.
	startMount(t, cache)
	var recovered string
	eventually(t, 10*time.Second, "a Recovered copy appears", func() bool {
		entries, err := os.ReadDir(b.dir)
		if err != nil {
			return false
		}
		for _, e := range entries {
			if strings.HasPrefix(e.Name(), "killed (") && strings.Contains(e.Name(), "unsaved changes") {
				recovered = e.Name()
				return true
			}
		}
		return false
	})
	if !contentIs(b.path(recovered), second) {
		t.Errorf("the Recovered copy %q doesn't hold the second save", recovered)
	}
	if !contentIs(b.path(name), first) {
		t.Error("the file no longer holds the first save")
	}
}

func TestDropMidUploadWithinTheTimeout(t *testing.T) {
	a := startMount(t, "", "--reconnect-timeout", "30s")
	b := startMount(t, "")
	const name = "dropped.bin"
	content := randomBytes(16 << 20)
	env.proxy.whenUploading(func() { env.proxy.outage(3 * time.Second) })
	if err := writeFile(a.path(name), content); err != nil {
		t.Fatalf("saving across a 3 s outage: %v", err)
	}
	eventually(t, 10*time.Second, "b reads the save", func() bool { return contentIs(b.path(name), content) })
}

func TestDropPastTheTimeoutLosesNothing(t *testing.T) {
	a := startMount(t, "", "--reconnect-timeout", "3s")
	b := startMount(t, "")
	const name = "timed-out.bin"
	content := randomBytes(16 << 20)
	outage := make(chan struct{})
	env.proxy.whenUploading(func() {
		env.proxy.outage(8 * time.Second)
		close(outage)
	})
	saveFailsPastTimeout(t, a.path(name), content)
	<-outage

	// The changes are still in the Working copy: the next save of the file
	// commits them.
	eventually(t, 15*time.Second, "a later save commits the changes", func() bool {
		return saveAgain(a.path(name))
	})
	eventually(t, 10*time.Second, "b reads the save", func() bool { return contentIs(b.path(name), content) })
}

// TestSaveIsTraced checks that --trace-file writes a save's spans: the
// Commit and the chunk upload, each under the file system callback that
// made it.
func TestSaveIsTraced(t *testing.T) {
	traceFile := filepath.Join(t.TempDir(), "trace.json")
	m := startMount(t, "", "--trace-file", traceFile)
	if err := writeFile(m.path("traced.docx"), randomBytes(100_000)); err != nil {
		t.Fatal(err)
	}
	m.stop() // flushes the spans not yet written
	b, err := os.ReadFile(traceFile)
	if err != nil {
		t.Fatal(err)
	}

	// span is the part of the exporter's JSON this test reads.
	type span struct {
		Name        string
		SpanContext struct{ SpanID string }
		Parent      struct{ SpanID string }
		Attributes  []struct{ Key string }
	}
	var spans []span
	byID := map[string]span{}
	for line := range strings.Lines(string(b)) {
		var s span
		if err := json.Unmarshal([]byte(line), &s); err != nil {
			t.Fatalf("decoding %q: %v", line, err)
		}
		spans = append(spans, s)
		byID[s.SpanContext.SpanID] = s
	}
	// root follows s up to its root span.
	root := func(s span) span {
		for {
			p, ok := byID[s.Parent.SpanID]
			if !ok {
				return s
			}
			s = p
		}
	}
	found := map[string]string{} // span name to its root's name
	for _, s := range spans {
		for _, a := range s.Attributes {
			if a.Key == "flarefs.name" {
				t.Errorf("span %q has a file name without --trace-names", s.Name)
			}
		}
		if s.Name == "call commit" || s.Name == "chunk PUT" {
			found[s.Name] = root(s).Name
		}
	}
	for _, name := range []string{"call commit", "chunk PUT"} {
		r, ok := found[name]
		if !ok {
			t.Errorf("no %q span in %d spans", name, len(spans))
			continue
		}
		if r == name || strings.HasPrefix(r, "call ") || strings.HasPrefix(r, "chunk ") {
			t.Errorf("%q's root span is %q, want a file system callback", name, r)
		}
		t.Logf("%q is under %q", name, r)
	}
}
