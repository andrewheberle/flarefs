package data

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/andrewheberle/flarefs/client/internal/tracing"
)

func TestChunkSpansRecordTheConnectionAndRayID(t *testing.T) {
	chunk := []byte("chunk content")
	hash := sha256.Sum256(chunk)
	// Each step is one request, in order, over one client, so the first
	// opens a connection and the rest reuse it.
	steps := []struct {
		name   string
		upload bool
		ray    string // the reply's CF-Ray header, if any
		// wantRay and wantColo are "" when the span shouldn't have them.
		wantReused        bool
		wantRay, wantColo string
	}{
		{"the first upload opens a connection", true, "8f2a6b1c3d4e5f60-PER", false, "8f2a6b1c3d4e5f60-PER", "PER"},
		{"a download reuses it", false, "8f2a6b1c3d4e5f61-SYD", true, "8f2a6b1c3d4e5f61-SYD", "SYD"},
		{"a reply without a Ray ID, as from wrangler dev", true, "", true, "", ""},
		{"a Ray ID without a colo", false, "8f2a6b1c3d4e5f62", true, "8f2a6b1c3d4e5f62", ""},
	}

	var mu sync.Mutex
	var ray string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		mu.Lock()
		if ray != "" {
			w.Header().Set("CF-Ray", ray)
		}
		mu.Unlock()
		if r.Method == http.MethodPut {
			w.WriteHeader(http.StatusCreated)
			return
		}
		_, _ = w.Write(chunk)
	}))
	t.Cleanup(srv.Close)
	u, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}

	var out bytes.Buffer
	shutdown, err := tracing.Setup(t.Context(), tracing.Options{File: "-", Stdout: &out})
	if err != nil {
		t.Fatal(err)
	}
	f := HTTPFetcher{Server: u, Volume: "vol", Tokens: staticTokens("secret"), Client: srv.Client()}
	for _, st := range steps {
		mu.Lock()
		ray = st.ray
		mu.Unlock()
		if st.upload {
			err = f.Upload(t.Context(), hash, chunk)
		} else {
			_, err = f.Fetch(t.Context(), hash)
		}
		if err != nil {
			t.Fatalf("%s: %v", st.name, err)
		}
	}
	if err := shutdown(t.Context()); err != nil {
		t.Fatal(err)
	}

	// span is the part of the exporter's JSON this test reads.
	type span struct {
		Name       string
		Attributes []map[string]any
	}
	var spans []span
	for line := range strings.Lines(out.String()) {
		var sp span
		if err := json.Unmarshal([]byte(line), &sp); err != nil {
			t.Fatalf("decoding %q: %v", line, err)
		}
		spans = append(spans, sp)
	}
	if len(spans) != len(steps) {
		t.Fatalf("%d spans, want %d:\n%s", len(spans), len(steps), out.String())
	}
	for i, st := range steps {
		t.Run(st.name, func(t *testing.T) {
			sp := spans[i]
			attrs := map[string]any{}
			for _, a := range sp.Attributes {
				for k, v := range a {
					attrs[k] = v
				}
			}
			if want := map[bool]string{true: "chunk PUT", false: "chunk GET"}[st.upload]; sp.Name != want {
				t.Fatalf("span %q, want %q", sp.Name, want)
			}
			if got, ok := attrs["flarefs.conn_reused"]; !ok || got != st.wantReused {
				t.Errorf("flarefs.conn_reused = %v (present %v), want %v", got, ok, st.wantReused)
			}
			got, ok := attrs["http.response.header.cf-ray"]
			switch {
			case st.wantRay == "" && ok:
				t.Errorf("http.response.header.cf-ray = %v, want none", got)
			case st.wantRay != "":
				values, _ := got.([]any)
				if !slices.Equal(values, []any{st.wantRay}) {
					t.Errorf("http.response.header.cf-ray = %v, want [%s]", got, st.wantRay)
				}
			}
			colo, ok := attrs["flarefs.colo"]
			if (st.wantColo == "") == ok || (ok && colo != st.wantColo) {
				t.Errorf("flarefs.colo = %v (present %v), want %q", colo, ok, st.wantColo)
			}
		})
	}
}
