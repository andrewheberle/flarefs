//go:build integration

package integration

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"
)

// workerSpan is a span wrangler dev recorded of the Worker or a Volume's
// object, with the attributes FlareFS gave it, whose names start "flarefs.".
type workerSpan struct {
	name  string
	attrs map[string]any
}

// workerSpans returns every span wrangler dev has recorded that FlareFS
// made or described.
func workerSpans(t *testing.T) []workerSpan {
	t.Helper()
	raw, _ := explorer(t, http.MethodPost, "/local/observability/query", map[string]string{
		"sql": "SELECT name, json(attributes) FROM spans WHERE json(attributes) LIKE '%\"flarefs.%' OR name = 'chunk body read'",
	})
	var result struct {
		Rows [][]any `json:"rows"`
	}
	if err := json.Unmarshal(raw, &result); err != nil {
		t.Fatalf("reading the Worker's spans: %v: %s", err, raw)
	}
	spans := make([]workerSpan, 0, len(result.Rows))
	for _, row := range result.Rows {
		if len(row) != 2 {
			t.Fatalf("a span's row has %d columns, not 2: %v", len(row), row)
		}
		name, _ := row[0].(string)
		text, _ := row[1].(string)
		var all map[string]any
		if err := json.Unmarshal([]byte(text), &all); err != nil {
			t.Fatalf("a span's attributes: %v: %q", err, text)
		}
		attrs := map[string]any{}
		for k, v := range all {
			if strings.HasPrefix(k, "flarefs.") {
				attrs[k] = v
			}
		}
		spans = append(spans, workerSpan{name: name, attrs: attrs})
	}
	return spans
}

// TestWorkerSpansSayWhatTheyServed saves and reads a file, and checks that
// the Worker's spans say which calls and chunk requests they were for,
// without the file's name or its chunk's hash.
func TestWorkerSpansSayWhatTheyServed(t *testing.T) {
	a := startMount(t, "")
	const name = "worker-trace-private-name.bin"
	// An unusual length, small enough to be one chunk, tells its requests
	// from other tests'.
	content := randomBytes(12_347)
	if err := writeFile(a.path(name), content); err != nil {
		t.Fatal(err)
	}
	b := startMount(t, "")
	if !contentIs(b.path(name), content) {
		t.Fatal("the other mount didn't read the file back whole")
	}
	// The server refuses a second writer while the first has the file open (ADR 0043).
	first, err := os.OpenFile(a.path(name), os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = first.Close() }()
	if second, err := os.OpenFile(b.path(name), os.O_RDWR, 0); err == nil {
		_ = second.Close()
		t.Fatal("a second mount opened the file for writing")
	}

	size := float64(len(content))
	wants := []struct {
		what  string
		name  string // the span's name, or "" for any
		attrs map[string]any
	}{
		{"a Hello", "", map[string]any{"flarefs.call": "hello"}},
		{"a Commit", "", map[string]any{"flarefs.call": "commit"}},
		{"a refused Open", "", map[string]any{"flarefs.call": "open", "flarefs.refusal": "CODE_SHARING_VIOLATION"}},
		{"the chunk's PUT", "PUT", map[string]any{"flarefs.auth": "pass", "flarefs.bytes": size}},
		{"the PUT's body being read", "chunk body read", nil},
		{"the chunk being stored", "", map[string]any{"flarefs.result": "created"}},
		{"the chunk's GET", "GET", map[string]any{"flarefs.auth": "pass", "flarefs.bytes": size, "flarefs.cache": "miss"}},
	}
	matches := func(s workerSpan, name string, attrs map[string]any) bool {
		if name != "" && s.name != name {
			return false
		}
		for k, v := range attrs {
			if s.attrs[k] != v {
				return false
			}
		}
		return true
	}
	var spans []workerSpan
	defer func() {
		if t.Failed() {
			t.Logf("the spans: %v", spans)
		}
	}()
	for _, want := range wants {
		eventually(t, 10*time.Second, "wrangler dev has a span for "+want.what, func() bool {
			spans = workerSpans(t)
			for _, s := range spans {
				if matches(s, want.name, want.attrs) {
					return true
				}
			}
			return false
		})
	}

	hash := sha256.Sum256(content)
	for _, s := range spans {
		for k, v := range s.attrs {
			text, ok := v.(string)
			if ok && (strings.Contains(text, "worker-trace") || strings.Contains(text, hex.EncodeToString(hash[:]))) {
				t.Errorf("the span %q has %s = %q, which names the file or its chunk", s.name, k, text)
			}
		}
	}
}
