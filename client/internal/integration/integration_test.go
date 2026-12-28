//go:build integration

package integration

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"math/rand/v2"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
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

// TestCloseKeepsATimeSetWhileOpen sets a file's last write time while it's
// open with changes, as an archiver or a copy does, and checks that the
// Commit at its close keeps that time rather than stamping its own (#135).
// The name matches the Windows job's tests too.
func TestCloseKeepsATimeSetWhileOpen(t *testing.T) {
	a := startMount(t, "")
	b := startMount(t, "")
	name := "time-set-while-open.txt"
	f, err := os.Create(a.path(name))
	if err != nil {
		t.Fatal(err)
	}
	content := []byte("content")
	if _, err := f.Write(content); err != nil {
		_ = f.Close()
		t.Fatal(err)
	}
	when := time.Date(2001, 2, 3, 4, 5, 6, 0, time.UTC)
	if err := os.Chtimes(a.path(name), time.Time{}, when); err != nil {
		_ = f.Close()
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Stat(a.path(name)); err != nil || !fi.ModTime().Equal(when) {
		t.Errorf("after the close, this mount has %v, %v: want %v", fi.ModTime(), err, when)
	}
	// The other mount reads the content once it's committed, with the
	// time committed with it.
	eventually(t, 5*time.Second, "the other mount reads the file", func() bool {
		return contentIs(b.path(name), content)
	})
	if fi, err := os.Stat(b.path(name)); err != nil || !fi.ModTime().Equal(when) {
		t.Errorf("the other mount has %v, %v: want %v", fi.ModTime(), err, when)
	}
}

// TestLostConnectionIsSeen checks that lostConnection sees a mount that
// lost its connection and reconnected, as the share checks rely on it to
// void a run in which that happened.
func TestLostConnectionIsSeen(t *testing.T) {
	a := startMount(t, "")
	if lost := lostConnection(a); lost != "" {
		t.Fatalf("before the cut: %s", lost)
	}
	env.proxy.cut()
	eventually(t, 30*time.Second, "the mount reconnects", func() bool {
		return strings.Contains(a.logText(), "msg=reconnected")
	})
	if lost := lostConnection(a); !strings.Contains(lost, a.dir) {
		t.Errorf("after the cut: lostConnection gave %q, want it to name %s", lost, a.dir)
	}
}

// TestRideOutAStall holds all traffic, as a silent network drop does, and
// checks that the mount rides it out (#144): cached answers come at once,
// the drop is noticed within about 10 s, and a lookup that needs the
// server waits, then is answered once the traffic flows again.
func TestRideOutAStall(t *testing.T) {
	// A file the stalled mount hasn't looked up, in a folder it hasn't listed.
	// It's there before the mount starts, as a Windows mount lists the folder
	// of each file that another creates, to tell Explorer.
	b := startMount(t, "")
	if err := os.Mkdir(b.path("stall-new"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := writeFile(b.path("stall-new/file.txt"), []byte("new")); err != nil {
		t.Fatal(err)
	}
	a := startMount(t, "")
	if err := os.Mkdir(a.path("stall-cached"), 0o755); err != nil {
		t.Fatal(err)
	}
	cached := a.path("stall-cached/file.txt")
	if err := writeFile(cached, []byte("cached")); err != nil {
		t.Fatal(err)
	}
	if _, err := os.ReadDir(a.path("stall-cached")); err != nil {
		t.Fatal(err)
	}

	env.proxy.stall(true)
	stalled := time.Now()
	lifted := false
	defer func() {
		if !lifted {
			env.proxy.stall(false)
		}
	}()

	checkCached := func(when string) {
		t.Helper()
		start := time.Now()
		if _, err := os.Stat(cached); err != nil {
			t.Errorf("stat of a cached file %s: %v", when, err)
		}
		if entries, err := os.ReadDir(a.path("stall-cached")); err != nil || len(entries) != 1 {
			t.Errorf("listing a cached folder %s: %d entries, %v", when, len(entries), err)
		}
		if d := time.Since(start); d > time.Second {
			t.Errorf("cached answers took %v %s", d, when)
		}
	}
	checkCached("as the stall begins")

	looked := make(chan error, 1)
	go func() {
		_, err := os.Stat(a.path("stall-new/file.txt"))
		looked <- err
	}()
	noticed := eventually(t, 20*time.Second, "the drop is logged", func() bool {
		return strings.Contains(a.logText(), `msg="connection lost"`)
	})
	if d := time.Since(stalled); d > 12*time.Second {
		t.Errorf("the drop was logged %v into the stall, want within about 10 s", d.Round(100*time.Millisecond))
	}
	t.Logf("the drop was logged after %s", noticed.Round(100*time.Millisecond))
	select {
	case err := <-looked:
		t.Fatalf("the uncached lookup returned during the stall: %v", err)
	default:
	}
	// The Session is down now: past the kernel's own cache (a second on
	// Windows), the client's cache answers.
	checkCached("while the Session is down")

	env.proxy.stall(false)
	lifted = true
	select {
	case err := <-looked:
		if err != nil {
			t.Errorf("the uncached lookup, once the stall lifted: %v", err)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("the uncached lookup didn't return within 30 s of the stall lifting")
	}
	t.Logf("the lookup returned %s after the stall began", time.Since(stalled).Round(100*time.Millisecond))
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

	// span is the part of the exporter's JSON this test reads.
	type span struct {
		Name        string
		SpanContext struct{ SpanID string }
		Parent      struct{ SpanID string }
	}
	spans := readSpans[span](t, traceFile)
	byID := map[string]span{}
	for _, s := range spans {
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

// TestTraceHasNamesOnlyWithTraceNames checks that a mount's trace has the
// names of files and folders only with --trace-names (ADR 0024), wherever in
// a span they could be: an attribute, or the text of an error.
func TestTraceHasNamesOnlyWithTraceNames(t *testing.T) {
	// The span of the call that removes a folder, which the server
	// refuses while the folder has a file in it.
	refusedSpan := "rmdir"
	if runtime.GOOS == "windows" {
		refusedSpan = "SetDelete"
	}
	for _, tt := range []struct {
		name  string
		flags []string
		// The names without their extensions, as a trace has those either
		// way. The two mounts share a Volume, so each has names of its own.
		saved, renamed, folder, inner string
		wantNames                     bool
	}{
		{
			name:  "without",
			saved: "quokkasaved", renamed: "quokkarenamed", folder: "quokkafolder", inner: "quokkainner",
		},
		{
			name:  "with",
			flags: []string{"--trace-names"},
			saved: "numbatsaved", renamed: "numbatrenamed", folder: "numbatfolder", inner: "numbatinner",
			wantNames: true,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			traceFile := filepath.Join(t.TempDir(), "trace.json")
			// Keeps the short spans too, which a slower machine would.
			flags := append([]string{"--trace-file", traceFile, "--trace-min-duration", "0"}, tt.flags...)
			m := startMount(t, "", flags...)
			if err := writeFile(m.path(tt.saved+".docx"), randomBytes(1000)); err != nil {
				t.Fatal(err)
			}
			if err := os.Rename(m.path(tt.saved+".docx"), m.path(tt.renamed+".xlsx")); err != nil {
				t.Fatal(err)
			}
			if err := os.Mkdir(m.path(tt.folder), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := writeFile(filepath.Join(m.path(tt.folder), tt.inner+".txt"), randomBytes(1000)); err != nil {
				t.Fatal(err)
			}
			if err := os.Remove(m.path(tt.folder)); err == nil {
				t.Fatal("removing a folder with a file in it worked")
			}
			m.stop() // flushes the spans not yet written

			type span struct {
				Name   string
				Status struct{ Code string }
			}
			if !slices.ContainsFunc(readSpans[span](t, traceFile), func(s span) bool {
				return s.Name == refusedSpan && s.Status.Code == "Error"
			}) {
				t.Errorf("no %q span has the refused delete's error", refusedSpan)
			}
			b, err := os.ReadFile(traceFile)
			if err != nil {
				t.Fatal(err)
			}
			for _, name := range []string{tt.saved, tt.renamed, tt.folder, tt.inner} {
				if tt.wantNames {
					if !bytes.Contains(b, []byte(name)) {
						t.Errorf("%q isn't in the trace with --trace-names", name)
					}
					continue
				}
				for line := range strings.Lines(string(b)) {
					if strings.Contains(line, name) {
						t.Errorf("%q is in the trace without --trace-names: %s", name, line)
					}
				}
			}
		})
	}
}

// TestLargeFileSavesSendWhatChanged checks that a save of a small change to
// a large file sends the server only that (ADR 0039), and that another
// mount reads the file with the change, having asked only for that.
func TestLargeFileSavesSendWhatChanged(t *testing.T) {
	const size = 32 << 20
	traceFile := filepath.Join(t.TempDir(), "trace.json")
	readTrace := filepath.Join(t.TempDir(), "read-trace.json")
	a, b := startMount(t, "", "--trace-file", traceFile), startMount(t, "", "--trace-file", readTrace)
	// The seed is fixed because how many chunks a change cuts again depends
	// on the content. With random content it's now and then 10 or more, which
	// takes a Commit past the limit below. With this seed each change cuts
	// one. No other test shares the seed, so none has its chunks.
	content := rand.NewChaCha8([32]byte{8, 9, 8})
	nextBytes := func(n int) []byte {
		b := make([]byte, n)
		_, _ = content.Read(b)
		return b
	}
	want := nextBytes(size)
	if err := writeFile(a.path("large.pst"), want); err != nil {
		t.Fatal(err)
	}
	// Read first, so the other mount holds the extents of a Generation to
	// ask for changes since.
	eventually(t, 10*time.Second, "the other mount reads the new file", func() bool {
		got, err := os.ReadFile(b.path("large.pst"))
		return err == nil && bytes.Equal(got, want)
	})
	// At the middle, then past the end.
	for _, off := range []int64{size / 2, size} {
		change := nextBytes(4096)
		f, err := os.OpenFile(a.path("large.pst"), os.O_RDWR, 0)
		if err != nil {
			t.Fatal(err)
		}
		_, err = f.WriteAt(change, off)
		if err := errors.Join(err, f.Sync(), f.Close()); err != nil {
			t.Fatal(err)
		}
		want = append(want[:off], append(change, want[min(off+4096, int64(len(want))):]...)...)
	}
	eventually(t, 10*time.Second, "the other mount reads the changes", func() bool {
		got, err := os.ReadFile(b.path("large.pst"))
		return err == nil && bytes.Equal(got, want)
	})
	a.stop() // flushes the spans not yet written
	b.stop()
	deltas := spanAttribute[bool](t, traceFile, "flarefs.delta", "commit")
	// Windows can commit the new file more than once, as it's written.
	if n := len(deltas); n < 3 || !deltas[n-2] || !deltas[n-1] {
		t.Fatalf("the Commits carried deltas: %v, want the last two", deltas)
	}
	// 32 MiB is about 120 extents, each about 40 bytes of a whole list.
	const small = 1000
	sent := spanAttribute[float64](t, traceFile, "flarefs.message_bytes", "call commit")
	if n := len(sent); n < 3 || sent[n-2] > small || sent[n-1] > small {
		t.Errorf("the Commits' messages were %.0f bytes, want the last two to carry only what changed", sent)
	}
	// They come with the Open where there is one (#512): on Windows, as Linux
	// makes none for an open that only reads. Windows also asks for them on
	// their own if a push comes while the file is open.
	got := spanAttribute[float64](t, readTrace, "flarefs.reply_bytes", "call open", "call get_extents")
	whole := 0
	for _, n := range got {
		if n > small {
			whole++
		}
	}
	if n := len(got); n < 2 || whole != 1 || got[n-1] > small {
		t.Errorf("the other mount's extents came in %.0f bytes, want the whole list once, then only what changed", got)
	}
	t.Logf("the Commits' messages were %.0f bytes, and the extents read %.0f", sent, got)
}

// spanAttribute returns the values of an attribute in the spans of a trace
// file with the given names, in the order they ended.
func spanAttribute[T any](t *testing.T, path, attribute string, names ...string) []T {
	t.Helper()
	type attributes struct {
		Name       string
		Attributes []map[string]any
	}
	var values []T
	for _, s := range readSpans[attributes](t, path) {
		for _, attr := range s.Attributes {
			if v, ok := attr[attribute].(T); ok && slices.Contains(names, s.Name) {
				values = append(values, v)
			}
		}
	}
	return values
}

// readSpans decodes each span of a trace file into an S, which has the parts
// of the exporter's JSON that the caller reads.
func readSpans[S any](t *testing.T, path string) []S {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var spans []S
	for line := range strings.Lines(string(b)) {
		var s S
		if err := json.Unmarshal([]byte(line), &s); err != nil {
			t.Fatalf("decoding %q: %v", line, err)
		}
		spans = append(spans, s)
	}
	return spans
}

// metricsAddr matches the log line that says where metrics are served.
var metricsAddr = regexp.MustCompile(`msg="serving metrics" addr=(\S+)`)

// TestSaveShowsInMetrics checks that --metrics-addr serves metrics, and
// that a save shows in them: a Commit, a chunk uploaded, and the file
// system calls that made them.
func TestSaveShowsInMetrics(t *testing.T) {
	m := startMount(t, "", "--metrics-addr", "127.0.0.1:0")
	found := metricsAddr.FindStringSubmatch(m.logText())
	if found == nil {
		t.Fatalf("no metrics address in the log:\n%s", m.logText())
	}
	if err := writeFile(m.path("metered.docx"), randomBytes(100_000)); err != nil {
		t.Fatal(err)
	}
	var body string
	eventually(t, 5*time.Second, "the save shows in the metrics", func() bool {
		resp, err := http.Get("http://" + found[1] + "/metrics")
		if err != nil {
			return false
		}
		defer func() { _ = resp.Body.Close() }()
		b, err := io.ReadAll(resp.Body)
		body = string(b)
		return err == nil && strings.Contains(body, `flarefs_commit_duration_seconds_count{outcome="ok"} 1`)
	})
	for _, want := range []*regexp.Regexp{
		regexp.MustCompile(`flarefs_chunk_transfer_bytes_total\{direction="upload"\} [1-9]`),
		regexp.MustCompile(`flarefs_commit_chunks_total\{result="uploaded"\} [1-9]`),
		regexp.MustCompile(`flarefs_server_call_duration_seconds_count\{call="commit",outcome="ok"\} 1`),
		regexp.MustCompile(`flarefs_fs_operation_duration_seconds_count\{op="[a-z]+",outcome="ok"\} [1-9]`),
		regexp.MustCompile(`flarefs_session_connected 1`),
		regexp.MustCompile(`flarefs_mount_info\{volume="` + volume + `"\} 1`),
	} {
		if !want.MatchString(body) {
			t.Errorf("the metrics lack %s:\n%s", want, body)
		}
	}
}

// overwriteAt writes b at the start of the file at path, opened for
// reading and writing as a database would, without truncating it.
func overwriteAt(path string, b []byte) error {
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		return err
	}
	_, err = f.WriteAt(b, 0)
	return errors.Join(err, f.Close())
}

// conflictedCopyOf returns the name of a Conflicted copy of the file
// called name in dir, or "" if there's none.
func conflictedCopyOf(dir, name string) string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return ""
	}
	stem := strings.TrimSuffix(name, filepath.Ext(name))
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), stem+" (") && strings.Contains(e.Name(), "conflicted copy") {
			return e.Name()
		}
	}
	return ""
}

// TestOpenFileFailsOnceAnotherMountChangesIt opens a file for writing on
// one mount, loses that mount's connection for longer than its Session's
// grace, so the server releases its Handle, changes the file on the other, and checks that once the first
// reconnects, writing through its open file fails rather than build on
// the content it opened (#434). While both are connected, the other
// mount's write would be refused (ADR 0043).
func TestOpenFileFailsOnceAnotherMountChangesIt(t *testing.T) {
	a := startMount(t, "")
	b := startMountAt(t, env.server, "")
	const name = "changed-while-open.txt"
	original := []byte("the original content\n")
	theirs := []byte("their newer contents\n")
	if err := writeFile(a.path(name), original); err != nil {
		t.Fatal(err)
	}
	eventually(t, 5*time.Second, "b reads the file", func() bool { return contentIs(b.path(name), original) })

	f, err := os.OpenFile(a.path(name), os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	changedWhileAway(t, b.path(name), theirs)
	eventually(t, 10*time.Second, "a reads b's change", func() bool { return contentIs(a.path(name), theirs) })
	_, writeErr := f.WriteAt([]byte("mine"), 0)
	syncErr := f.Sync()
	closeErr := f.Close()
	if writeErr == nil && syncErr == nil && closeErr == nil {
		t.Error("writing through the open file, then syncing and closing it, all succeeded: want it to fail")
	}
	time.Sleep(time.Second)
	if !contentIs(b.path(name), theirs) {
		t.Error("the file lost b's change")
	}

	mine := []byte("mine, opened again!!\n")
	eventually(t, 5*time.Second, "a writes the file opened again", func() bool { return overwriteAt(a.path(name), mine) == nil })
	eventually(t, 5*time.Second, "b reads a's write", func() bool { return contentIs(b.path(name), mine) })
}

// sessionGrace is how long the harness's server keeps a dropped Session's
// Handles (ADR 0040), through FLAREFS_SESSION_GRACE: long enough for a
// mount to reconnect after a few seconds' outage, and short enough to
// wait out.
const sessionGrace = 15 * time.Second

// changedWhileAway takes the proxy down, which a mount through it reaches
// the server by, so the server releases its Handles once its Session's
// grace has ended; overwrites path with b, through a mount that reaches
// the server directly, once the server lets it; and brings the proxy back.
func changedWhileAway(t *testing.T, path string, b []byte) {
	t.Helper()
	env.proxy.setDown(true)
	defer env.proxy.setDown(false)
	eventually(t, sessionGrace+15*time.Second, "the other mount writes the file", func() bool { return overwriteAt(path, b) == nil })
}

// TestSaveToAConflictedCopyFails writes a file on one mount, changes it on
// the other while the first's connection is lost, before the first saves,
// and checks that the first mount's save goes to a Conflicted copy and is
// reported as failed, rather than as saved (#434).
func TestSaveToAConflictedCopyFails(t *testing.T) {
	a := startMount(t, "")
	b := startMountAt(t, env.server, "")
	const name = "conflicted-save.txt"
	original := []byte("the original content\n")
	theirs := []byte("their newer contents\n")
	if err := writeFile(a.path(name), original); err != nil {
		t.Fatal(err)
	}
	eventually(t, 5*time.Second, "b reads the file", func() bool { return contentIs(b.path(name), original) })

	f, err := os.OpenFile(a.path(name), os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteAt([]byte("MINE"), 0); err != nil {
		_ = f.Close()
		t.Fatal(err)
	}
	changedWhileAway(t, b.path(name), theirs)
	// Windows can't report a failure at the close, so the save is a sync,
	// as a database makes.
	if err := f.Sync(); err == nil {
		t.Error("the sync succeeded: want it to fail, as the changes didn't reach the file")
	}
	_ = f.Close()

	var copied string
	eventually(t, 10*time.Second, "b sees the Conflicted copy", func() bool {
		copied = conflictedCopyOf(b.dir, name)
		return copied != ""
	})
	if want := []byte("MINEoriginal content\n"); !contentIs(b.path(copied), want) {
		t.Errorf("the Conflicted copy %q doesn't hold a's changes", copied)
	}
	if !contentIs(b.path(name), theirs) {
		t.Error("the file lost b's change")
	}
	eventually(t, 5*time.Second, "a reads b's change", func() bool { return contentIs(a.path(name), theirs) })
}

// TestConflictedCopyWhoseReplyIsLost saves a Conflicted copy, and loses
// the reply to its CreateFile, which the server acts on: one copy is left,
// whole (#629). The other mount holds the file open for writing as the
// first reconnects, so the first's Handle is lost (ADR 0043), and its save
// goes straight to the copy: the copy's chunk is the first it uploads, and
// its CreateFile the next call.
func TestConflictedCopyWhoseReplyIsLost(t *testing.T) {
	a := startMount(t, "")
	b := startMountAt(t, env.server, "")
	const name = "lost-copy.txt"
	original := []byte("the original content\n")
	theirs := []byte("their newer contents\n")
	if err := writeFile(a.path(name), original); err != nil {
		t.Fatal(err)
	}
	eventually(t, 5*time.Second, "b reads the file", func() bool { return contentIs(b.path(name), original) })

	f, err := os.OpenFile(a.path(name), os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteAt([]byte("MINE"), 0); err != nil {
		_ = f.Close()
		t.Fatal(err)
	}
	var held *os.File
	func() {
		env.proxy.setDown(true)
		defer env.proxy.setDown(false)
		eventually(t, sessionGrace+15*time.Second, "b writes the file", func() bool { return overwriteAt(b.path(name), theirs) == nil })
		if held, err = os.OpenFile(b.path(name), os.O_RDWR, 0); err != nil {
			t.Fatal(err)
		}
	}()
	eventually(t, 30*time.Second, "a reconnects", func() bool { return strings.Contains(a.logText(), "msg=reconnected") })
	dropped := strings.Count(a.logText(), `msg="connection lost"`)
	want := []byte("MINEoriginal content\n")
	// Held until b, which reaches the server directly, sees the whole
	// copy: its CreateFile has landed, and only then is its reply lost.
	lost := env.proxy.loseRepliesAtUpload(func() bool {
		c := conflictedCopyOf(b.dir, name)
		return c != "" && contentIs(b.path(c), want)
	}, 30*time.Second)
	if err := f.Sync(); err == nil {
		t.Error("the sync succeeded: want it to fail, as the changes didn't reach the file")
	}
	_ = f.Close()
	_ = held.Close()
	select {
	case landed := <-lost:
		if !landed {
			t.Fatal("the copy didn't land while its reply was held")
		}
	case <-time.After(45 * time.Second):
		t.Fatal("the copy uploaded nothing")
	}
	if n := strings.Count(a.logText(), `msg="connection lost"`); n <= dropped {
		t.Error("a's connection wasn't cut while it saved the copy")
	}

	eventually(t, 10*time.Second, "b sees the Conflicted copy", func() bool { return conflictedCopyOf(b.dir, name) != "" })
	time.Sleep(2 * time.Second) // for a second copy to show, if there were one
	entries, err := os.ReadDir(b.dir)
	if err != nil {
		t.Fatal(err)
	}
	var copies []string
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), "lost-copy (") {
			copies = append(copies, e.Name())
		}
	}
	if len(copies) != 1 {
		t.Fatalf("copies %q, want one", copies)
	}
	if !contentIs(b.path(copies[0]), want) {
		t.Errorf("the Conflicted copy %q doesn't hold a's changes", copies[0])
	}
}

// TestSaveWhoseReplyIsLost saves a file back to content the Volume has, a
// Commit with nothing to upload, and loses its reply, though it landed.
// The client finds out that it did, so that save and the next are both in
// the file, with no Conflicted copy (#605).
func TestSaveWhoseReplyIsLost(t *testing.T) {
	a := startMount(t, "")
	b := startMountAt(t, env.server, "")
	const name = "lost-save.txt"
	first := []byte("the first version\n")
	second := []byte("the second version\n")
	for _, v := range [][]byte{first, second} {
		if err := writeFile(a.path(name), v); err != nil {
			t.Fatal(err)
		}
		eventually(t, 5*time.Second, "b reads the file", func() bool { return contentIs(b.path(name), v) })
	}

	f, err := os.OpenFile(a.path(name), os.O_RDWR|os.O_TRUNC, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	if _, err := f.WriteAt(first, 0); err != nil {
		t.Fatal(err)
	}
	dropped := strings.Count(a.logText(), `msg="connection lost"`)
	// Held until b, which reaches the server directly, sees the first
	// version again: the Commit has landed, and only then is its reply lost.
	lost := env.proxy.loseReplies(func() bool { return contentIs(b.path(name), first) }, 30*time.Second)
	if err := f.Sync(); err != nil {
		t.Errorf("the save whose reply was lost = %v", err)
	}
	select {
	case landed := <-lost:
		if !landed {
			t.Fatal("the save didn't land while its reply was held")
		}
	case <-time.After(45 * time.Second):
		t.Fatal("the replies weren't lost")
	}
	if n := strings.Count(a.logText(), `msg="connection lost"`); n <= dropped {
		t.Error("a's connection wasn't cut while it saved")
	}

	more := []byte("and more\n")
	if _, err := f.WriteAt(more, int64(len(first))); err != nil {
		t.Fatalf("a write after the save = %v", err)
	}
	if err := f.Sync(); err != nil {
		t.Fatalf("the next save = %v", err)
	}
	want := append(slices.Clone(first), more...)
	eventually(t, 10*time.Second, "b reads both saves", func() bool { return contentIs(b.path(name), want) })
	time.Sleep(2 * time.Second) // for a Conflicted copy to show, if there were one
	if c := conflictedCopyOf(b.dir, name); c != "" {
		t.Errorf("a save went to the Conflicted copy %q", c)
	}
}
