//go:build integration

package integration

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/andrewheberle/flarefs/client/internal/oauth"
)

// TestLostChunkHealsFromAMountThatHasIt deletes a chunk's object behind the
// server's back, has a download find it lost, and has the push after a
// garbage collection run heal it from the mount that wrote it, which holds
// it in its chunk cache (ADR 0030).
func TestLostChunkHealsFromAMountThatHasIt(t *testing.T) {
	a := startMount(t, "")
	const name = "healed.bin"
	// Small enough to be one chunk.
	content := randomBytes(16 << 10)
	before := chunkObjects(t)
	if err := writeFile(a.path(name), content); err != nil {
		t.Fatal(err)
	}
	var added []string
	for key := range chunkObjects(t) {
		if !before[key] {
			added = append(added, key)
		}
	}
	if len(added) != 1 {
		t.Fatalf("the write added %d chunk objects, not 1: %v", len(added), added)
	}
	_, _ = explorer(t, http.MethodDelete, "/r2/buckets/"+chunkBucket+"/objects/"+url.PathEscape(added[0]), nil)

	// Another mount, without the chunk cached and in another data centre
	// than the one whose edge cache the upload filled, can't read the file,
	// and its download tells the server the chunk is lost.
	env.proxy.forgetCache()
	b := startMount(t, "")
	if _, err := os.ReadFile(b.path(name)); err == nil {
		t.Fatal("the file read back whole with its chunk's object deleted")
	}
	eventually(t, 10*time.Second, "the server marks the chunk lost", func() bool { return lostChunks(t) == 1 })

	// The next garbage collection run is due now, and starts at the next
	// call to the Volume's object: here, the report of a chunk it never had.
	volumeSQL(t, "UPDATE gc SET finished_ns = 0 WHERE started_ns IS NULL")
	fetchChunk(t, a.cache, strings.Repeat("0", 64))
	defer func() {
		if t.Failed() {
			t.Logf("garbage collection: %v", volumeSQL(t, "SELECT run, started_ns, phase, finished_ns, healed FROM gc"))
		}
	}()
	took := eventually(t, 60*time.Second, "the mount that has the chunk heals it", func() bool { return lostChunks(t) == 0 })
	t.Logf("healed after %s", took.Round(10*time.Millisecond))
	// Logged once its uploads are done, just after the server has the chunk.
	eventually(t, 5*time.Second, "the mount that has the chunk logs uploading it", func() bool {
		return strings.Contains(a.logText(), `msg="the server asked for lost chunks" lost=1 held=1 uploaded=1 failed=0`)
	})
	// The healing upload filled the edge cache, so the other mount reads
	// the healed object from R2 only through another data centre.
	env.proxy.forgetCache()
	eventually(t, 10*time.Second, "the other mount reads the file", func() bool { return contentIs(b.path(name), content) })
}

// fetchChunk downloads the Volume's chunk hash straight from wrangler dev,
// with the sign-in of the Device whose ID is kept in cache, whatever the
// answer.
func fetchChunk(t *testing.T, cache, hash string) {
	t.Helper()
	cred, err := oauth.Decode(signedIn(t, cache))
	if err != nil {
		t.Fatal(err)
	}
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://"+env.server+"/v1/volumes/"+volume+"/chunks/"+hash, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+cred.AccessToken)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	_ = resp.Body.Close()
}

// chunkBucket is the R2 bucket wrangler.jsonc binds for chunks.
const chunkBucket = "flarefs-chunks-dev"

// explorer calls wrangler dev's local explorer API at path, under
// /cdn-cgi/local/explorer/api, with body as JSON if it isn't nil, and
// returns its result, and the cursor for a listing's next page, if any.
func explorer(t *testing.T, method, path string, body any) (result json.RawMessage, cursor string) {
	t.Helper()
	var r io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		r = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(t.Context(), method, "http://"+env.server+"/cdn-cgi/local/explorer/api"+path, r)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	var out struct {
		Success    bool            `json:"success"`
		Errors     json.RawMessage `json:"errors"`
		Result     json.RawMessage `json:"result"`
		ResultInfo struct {
			Cursor string `json:"cursor"`
		} `json:"result_info"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatalf("%s %s: %v", method, path, err)
	}
	if !out.Success {
		t.Fatalf("%s %s: %s", method, path, out.Errors)
	}
	return out.Result, out.ResultInfo.Cursor
}

// chunkObjects returns the keys of the Volume's chunk objects in R2.
func chunkObjects(t *testing.T) map[string]bool {
	t.Helper()
	prefix := "vol/" + volume + "/c/"
	keys := map[string]bool{}
	cursor := ""
	for {
		q := url.Values{"prefix": {prefix}}
		if cursor != "" {
			q.Set("cursor", cursor)
		}
		page, next := explorer(t, http.MethodGet, "/r2/buckets/"+chunkBucket+"/objects?"+q.Encode(), nil)
		var objects []struct {
			Key string `json:"key"`
		}
		if err := json.Unmarshal(page, &objects); err != nil {
			t.Fatalf("listing chunk objects: %v", err)
		}
		for _, o := range objects {
			keys[o.Key] = true
		}
		if next == "" {
			return keys
		}
		cursor = next
	}
}

// volumeSQL runs sql in the Volume's object, through the local explorer,
// and returns the rows of its result.
func volumeSQL(t *testing.T, sql string) [][]any {
	t.Helper()
	return volumeSQLIn(t, volume, sql)
}

// volumeSQLIn is volumeSQL for the Volume vol.
func volumeSQLIn(t *testing.T, vol, sql string) [][]any {
	t.Helper()
	var namespaces []struct {
		ID    string `json:"id"`
		Class string `json:"class"`
	}
	raw, _ := explorer(t, http.MethodGet, "/workers/durable_objects/namespaces", nil)
	if err := json.Unmarshal(raw, &namespaces); err != nil {
		t.Fatal(err)
	}
	namespace := ""
	for _, n := range namespaces {
		if n.Class == "VolumeObject" {
			namespace = n.ID
		}
	}
	if namespace == "" {
		t.Fatalf("no VolumeObject namespace in %+v", namespaces)
	}
	body := map[string]any{
		"durable_object_name": vol,
		"queries":             []map[string]any{{"sql": sql, "params": []any{}}},
	}
	var results []struct {
		Rows [][]any `json:"rows"`
	}
	raw, _ = explorer(t, http.MethodPost, "/workers/durable_objects/namespaces/"+url.PathEscape(namespace)+"/query", body)
	if err := json.Unmarshal(raw, &results); err != nil || len(results) != 1 {
		t.Fatalf("querying the Volume's object: %v %s", err, raw)
	}
	return results[0].Rows
}

// lostChunks returns how many of the Volume's chunks are lost.
func lostChunks(t *testing.T) int {
	t.Helper()
	return lostChunksIn(t, volume)
}

// lostChunksIn is lostChunks for the Volume vol.
func lostChunksIn(t *testing.T, vol string) int {
	t.Helper()
	rows := volumeSQLIn(t, vol, "SELECT COUNT(*) FROM chunks WHERE lost_ns IS NOT NULL AND state = 0")
	if len(rows) != 1 || len(rows[0]) != 1 {
		t.Fatalf("counting lost chunks: %v", rows)
	}
	n, ok := rows[0][0].(float64)
	if !ok {
		t.Fatalf("counting lost chunks: %v", rows)
	}
	return int(n)
}
