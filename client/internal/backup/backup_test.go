package backup

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"maps"
	"math/rand/v2"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	flarefsv1 "github.com/andrewheberle/flarefs/client/internal/gen/flarefs/v1"
	"google.golang.org/protobuf/proto"
)

const testServiceKey = "flarefs_sa_test"

// fakeServer serves the export and the chunks of a Volume as the Worker
// does. A "file" is a root record, which needs a list record, which names
// the chunks.
type fakeServer struct {
	*httptest.Server

	mu sync.Mutex
	// log holds every version of every record, in order, as the changes log
	// does. A finished token is the length it had.
	log      []*flarefsv1.ExportRecord
	chunks   map[chunkName][]byte
	keyID    string
	masterID string
	// wrapped is the Volume's key, wrapped. nil stands for one by masterID.
	wrapped []byte
	// oldest is the oldest token an export goes on from.
	oldest int
	// answer, if set, may answer a request itself.
	answer func(w http.ResponseWriter, r *http.Request, n int) bool
	// The requests made: the query of each for a page, and each chunk's name.
	pages    []string
	fetched  []chunkName
	requests int
}

func newFakeServer(t *testing.T) *fakeServer {
	t.Helper()
	s := &fakeServer{chunks: map[chunkName][]byte{}, keyID: "volume-key", masterID: "master1"}
	s.Server = httptest.NewServer(http.HandlerFunc(s.serve))
	t.Cleanup(s.Close)
	return s
}

func keyOf(label string) []byte {
	sum := sha256.Sum256([]byte(label))
	return sum[:16]
}

// chunkOf returns a chunk's name and what the server stores for it.
func chunkOf(content string) (chunkName, []byte) {
	return sha256.Sum256([]byte("name of " + content)), []byte("sealed " + content)
}

func (s *fakeServer) put(label string, root bool, needs []string, chunks ...string) {
	r := &flarefsv1.ExportRecord{Key: keyOf(label), Sealed: []byte("sealed " + label), Root: root}
	for _, n := range needs {
		r.Records = append(r.Records, keyOf(n)...)
	}
	for _, c := range chunks {
		name, b := chunkOf(c)
		s.chunks[name] = b
		r.Chunks = append(r.Chunks, name[:]...)
	}
	s.log = append(s.log, r)
}

// save saves generation gen of the file with these chunks.
func (s *fakeServer) save(file string, gen int, chunks ...string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	list := fmt.Sprintf("list %s %d", file, gen)
	s.put("file "+file, true, []string{list})
	s.put(list, false, nil, chunks...)
}

func (s *fakeServer) removeFile(file string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.log = append(s.log, &flarefsv1.ExportRecord{Key: keyOf("file " + file), Root: true})
}

func (s *fakeServer) serve(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	s.requests++
	n := s.requests
	answer := s.answer
	s.mu.Unlock()
	if r.Header.Get("Authorization") != "Bearer "+testServiceKey {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	if answer != nil && answer(w, r, n) {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if hexName, ok := strings.CutPrefix(r.URL.Path, "/v1/volumes/dev/backup/chunks/"); ok {
		var name chunkName
		_, _ = hex.Decode(name[:], []byte(hexName))
		s.fetched = append(s.fetched, name)
		b, ok := s.chunks[name]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		writeChunkAnswer(w, b, b)
		return
	}
	if r.URL.Path != "/v1/volumes/dev/backup/export" {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	s.pages = append(s.pages, r.URL.RawQuery)
	// Two records a page, from the token or cursor.
	at, _ := strconv.Atoi(r.URL.Query().Get("from") + r.URL.Query().Get("cursor"))
	if r.URL.Query().Has("from") && at < s.oldest {
		w.WriteHeader(http.StatusGone)
		return
	}
	end := min(at+2, len(s.log))
	wrapped := s.wrapped
	if wrapped == nil {
		wrapped = []byte("wrapped by " + s.masterID)
	}
	page := &flarefsv1.ExportPage{
		Key:     &flarefsv1.WrappedKey{Id: s.keyID, Wrapped: wrapped, MasterId: s.masterID},
		Records: s.log[at:end],
	}
	if end == len(s.log) {
		page.Progress = &flarefsv1.ExportPage_Finished{Finished: strconv.Itoa(end)}
	} else {
		page.Progress = &flarefsv1.ExportPage_Cursor{Cursor: strconv.Itoa(end)}
	}
	b, _ := proto.Marshal(page)
	_, _ = w.Write(b)
}

// writeChunkAnswer answers with the chunk b, and the digest of stored.
func writeChunkAnswer(w http.ResponseWriter, b, stored []byte) {
	sum := sha256.Sum256(stored)
	w.Header().Set("Repr-Digest", "sha-256=:"+base64.StdEncoding.EncodeToString(sum[:])+":")
	_, _ = w.Write(b)
}

// took returns the requests made since the last call.
func (s *fakeServer) took() (pages []string, fetched []chunkName) {
	s.mu.Lock()
	defer s.mu.Unlock()
	pages, fetched = s.pages, s.fetched
	s.pages, s.fetched = nil, nil
	slices.SortFunc(fetched, compareNames)
	return pages, fetched
}

func (s *fakeServer) setAnswer(f func(w http.ResponseWriter, r *http.Request, n int) bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.answer = f
}

func namesOf(chunks ...string) []chunkName {
	var names []chunkName
	for _, c := range chunks {
		name, _ := chunkOf(c)
		names = append(names, name)
	}
	slices.SortFunc(names, compareNames)
	return names
}

// fixture is a server, a folder, and a clock.
type fixture struct {
	t      *testing.T
	server *fakeServer
	dir    string
	log    bytes.Buffer
	clock  time.Time
	cfg    Config
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	f := &fixture{t: t, server: newFakeServer(t), dir: t.TempDir(), clock: time.Date(2027, 1, 2, 3, 4, 5, 0, time.UTC)}
	server, err := url.Parse(f.server.URL)
	if err != nil {
		t.Fatal(err)
	}
	f.cfg = Config{
		Server: server, Volume: "dev", ServiceKey: testServiceKey, Folder: f.dir, Concurrency: 1,
		Logger: slog.New(slog.NewTextHandler(&f.log, nil)),
		now:    func() time.Time { return f.clock },
		client: func(c *client) {
			c.backoff, c.retryFor, c.stall = time.Millisecond, 200*time.Millisecond, 5*time.Second
		},
	}
	return f
}

// run takes a Backup a day after the last.
func (f *fixture) run() error {
	f.clock = f.clock.Add(24 * time.Hour)
	f.log.Reset()
	return Run(f.t.Context(), f.cfg)
}

func (f *fixture) mustRun() manifest {
	f.t.Helper()
	if err := f.run(); err != nil {
		f.t.Fatalf("the run failed: %v\n%s", err, f.log.String())
	}
	m := f.newest()
	if !m.Complete || len(m.Missing) != 0 || m.Finished == nil {
		f.t.Fatalf("the snapshot isn't complete: %+v", m)
	}
	return m
}

func (f *fixture) manifests() []manifest {
	f.t.Helper()
	finished, _, err := f.onDisk().snapshots(f.t.Context())
	if err != nil {
		f.t.Fatal(err)
	}
	return finished
}

func (f *fixture) newest() manifest {
	f.t.Helper()
	all := f.manifests()
	if len(all) == 0 {
		f.t.Fatal("there's no snapshot")
	}
	return all[len(all)-1]
}

// files returns the files that match pattern, from the folder.
func (f *fixture) files(pattern string) []string {
	f.t.Helper()
	names, err := filepath.Glob(filepath.Join(f.dir, pattern))
	if err != nil {
		f.t.Fatal(err)
	}
	return names
}

// wantSnapshot checks that the snapshot holds exactly the records with
// these labels, and that the folder has every chunk they need.
func (f *fixture) wantSnapshot(m manifest, labels []string, chunks ...string) {
	f.t.Helper()
	file, refs, names, err := f.onDisk().records(f.t.Context(), m)
	if err != nil {
		f.t.Fatal(err)
	}
	defer func() { _ = file.Close() }()
	var got, want []string
	for _, r := range refs {
		record, _, err := r.read(nil)
		if err != nil {
			f.t.Fatal(err)
		}
		got = append(got, strings.TrimPrefix(string(record.GetSealed()), "sealed "))
	}
	want = append(want, labels...)
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		f.t.Errorf("the snapshot holds %q, want %q", got, want)
	}
	if !slices.Equal(names, namesOf(chunks...)) {
		f.t.Errorf("the snapshot needs %d chunks, want those of %q", len(names), chunks)
	}
	for _, c := range chunks {
		f.wantChunk(c)
	}
}

func (f *fixture) chunkFile(content string) string {
	name, _ := chunkOf(content)
	return filepath.Join(f.dir, "chunks", name.String()[:2], name.String())
}

func (f *fixture) wantChunk(content string) {
	f.t.Helper()
	_, want := chunkOf(content)
	if got, err := os.ReadFile(f.chunkFile(content)); err != nil || !bytes.Equal(got, want) {
		f.t.Errorf("the chunk %q is %q, %v", content, got, err)
	}
}

func (f *fixture) wantFetched(chunks ...string) {
	f.t.Helper()
	if _, got := f.server.took(); !slices.Equal(got, namesOf(chunks...)) {
		f.t.Errorf("fetched %d chunks, want those of %q", len(got), chunks)
	}
}

func TestFirstRun(t *testing.T) {
	f := newFixture(t)
	f.server.save("a", 1, "one", "two")
	f.server.save("b", 1, "two", "three")
	m := f.mustRun()
	f.wantSnapshot(m, []string{"file a", "list a 1", "file b", "list b 1"}, "one", "two", "three")
	f.wantFetched("one", "two", "three")
	if !m.Full || m.ID != "20270103T030405Z" || m.KeyID != "volume-key" || m.MasterKeyID != "master1" || m.Volume != "dev" {
		t.Errorf("manifest %+v", m)
	}
	if m.Chunks != (chunksInfo{Count: 3, Added: 3, AddedBytes: int64(len("sealed one") + len("sealed two") + len("sealed three"))}) {
		t.Errorf("chunks %+v", m.Chunks)
	}

	var key wrappedKey
	b, err := os.ReadFile(filepath.Join(f.dir, "keys", "master1.json"))
	if err != nil || json.Unmarshal(b, &key) != nil || string(key.Wrapped) != "wrapped by master1" || key.KeyID != "volume-key" {
		t.Errorf("wrapped key %s, %v", b, err)
	}
	// As sha256sum --check reads them from the folder.
	sums := f.checksumLines()
	if len(sums) != 3 {
		t.Fatalf("checksums %q, want 3", sums)
	}
	for _, line := range sums {
		sum, path, _ := strings.Cut(line, "  ")
		b, err := os.ReadFile(filepath.Join(f.dir, filepath.FromSlash(path)))
		if got := sha256.Sum256(b); err != nil || hex.EncodeToString(got[:]) != sum {
			t.Errorf("%q doesn't match its file: %v", line, err)
		}
	}
	if left := append(f.files("tmp/*"), f.files("snapshots/*.partial.json")...); len(left) != 0 {
		t.Errorf("left behind %q", left)
	}
	if runtime.GOOS != "windows" {
		_ = filepath.WalkDir(f.dir, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				t.Errorf("%s: %v", path, err)
				return nil
			}
			info, err := d.Info()
			if err != nil {
				t.Errorf("%s: %v", path, err)
			} else if path != f.dir && info.Mode().Perm()&0o077 != 0 {
				t.Errorf("%s can be read by others: %v", path, info.Mode())
			}
			return nil
		})
	}
	if strings.Contains(f.log.String(), testServiceKey) {
		t.Error("the log shows the key")
	}
}

// TestExportWithoutEnd checks that a run stops, and leaves no snapshot, if the
// server's export goes on without giving anything, or for longer than any
// Volume's would, whether it's a full export or one of what changed.
func TestExportWithoutEnd(t *testing.T) {
	const most = 300
	tests := []struct {
		name string
		// records is how many a page has.
		records func(page int) int
		want    string
		pages   int
	}{
		{"nothing on any page", func(int) int { return 0 }, "no records", maxEmptyPages},
		{"a record on every page", func(int) int { return 1 }, "300 pages", most},
		{"a record now and then", func(page int) int {
			if page%maxEmptyPages == 0 {
				return 1
			}
			return 0
		}, "300 pages", most},
	}
	for _, tt := range tests {
		for _, full := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s, full %t", tt.name, full), func(t *testing.T) {
				f := newFixture(t)
				f.server.save("a", 1, "one")
				use := f.cfg.client
				f.cfg.client = func(c *client) {
					use(c)
					c.maxPages = most
				}
				before := 0
				if !full {
					f.mustRun()
					before = 1
				}
				pages := 0
				f.server.setAnswer(func(w http.ResponseWriter, _ *http.Request, _ int) bool {
					pages++
					p := &flarefsv1.ExportPage{
						Key: &flarefsv1.WrappedKey{Id: "volume-key", Wrapped: []byte("wrapped by master1"), MasterId: "master1"},
						// A cursor is sealed, so each is new even if it's to the same place.
						Progress: &flarefsv1.ExportPage_Cursor{Cursor: fmt.Sprintf("cursor %d", pages)},
					}
					for range tt.records(pages) {
						p.Records = append(p.Records, &flarefsv1.ExportRecord{Key: keyOf("file a"), Sealed: []byte("sealed file a"), Root: true})
					}
					b, _ := proto.Marshal(p)
					_, _ = w.Write(b)
					return true
				})
				if err := f.run(); err == nil || !strings.Contains(err.Error(), tt.want) {
					t.Errorf("the run ended with %v, want an error saying %q", err, tt.want)
				}
				if pages != tt.pages {
					t.Errorf("it read %d pages, want %d", pages, tt.pages)
				}
				if got := len(f.manifests()); got != before {
					t.Errorf("there are %d snapshots, want %d", got, before)
				}
			})
		}
	}
}

func TestIncrementalRuns(t *testing.T) {
	f := newFixture(t)
	f.server.save("a", 1, "one", "two")
	f.server.save("b", 1, "three")
	f.server.save("gone", 1, "four")
	first := f.mustRun()
	f.server.took()

	f.server.save("a", 2, "two", "five")
	f.server.removeFile("gone")
	second := f.mustRun()
	// The list of a's first Generation is no longer needed, nor the removed
	// file's, though the server says nothing of either.
	f.wantSnapshot(second, []string{"file a", "list a 2", "file b", "list b 1"}, "two", "three", "five")
	pages, fetched := f.server.took()
	if want := []string{"from=6", "cursor=8"}; !slices.Equal(pages, want) {
		t.Errorf("asked for the pages %q, want %q", pages, want)
	}
	if !slices.Equal(fetched, namesOf("five")) {
		t.Errorf("fetched %d chunks, want only the new one", len(fetched))
	}
	if second.Full || second.Chunks.Added != 1 {
		t.Errorf("manifest %+v", second)
	}
	// The first snapshot is as it was.
	f.wantSnapshot(first, []string{"file a", "list a 1", "file b", "list b 1", "file gone", "list gone 1"}, "one", "two", "three", "four")

	third := f.mustRun()
	f.wantSnapshot(third, []string{"file a", "list a 2", "file b", "list b 1"}, "two", "three", "five")
	f.wantFetched()

	f.cfg.Full = true
	fourth := f.mustRun()
	if pages, fetched := f.server.took(); pages[0] != "" || len(fetched) != 0 || !fourth.Full {
		t.Errorf("--full asked for the pages %q and %d chunks, want every page and no chunk", pages, len(fetched))
	}
	f.wantSnapshot(fourth, []string{"file a", "list a 2", "file b", "list b 1"}, "two", "three", "five")
}

func TestExportsInFull(t *testing.T) {
	records := func(t *testing.T, f *fixture) string {
		t.Helper()
		return filepath.Join(f.dir, "snapshots", f.newest().ID+".records")
	}
	tests := []struct {
		name  string
		spoil func(t *testing.T, f *fixture)
		log   string
	}{
		{"when the server can't go on from the last", func(_ *testing.T, f *fixture) { f.server.oldest = 100 }, "too old"},
		{"when the last one's records are damaged", func(t *testing.T, f *fixture) {
			b, err := os.ReadFile(records(t, f))
			if err != nil {
				t.Fatal(err)
			}
			b[len(b)/2] ^= 1
			if err := os.WriteFile(records(t, f), b, 0o600); err != nil {
				t.Fatal(err)
			}
		}, "can't be built on"},
		{"when the last one's records are gone", func(t *testing.T, f *fixture) {
			if err := os.Remove(records(t, f)); err != nil {
				t.Fatal(err)
			}
		}, "can't be built on"},
		{"when the changes don't fit", func(_ *testing.T, f *fixture) {
			// As if a record had gone without the server saying.
			f.server.put("odd", true, []string{"list b 1"})
			m := f.newest()
			m.Next = strconv.Itoa(len(f.server.log) - 1)
			if err := f.onDisk().writeJSON(t.Context(), m, snapshotsDir+"/"+m.ID+".json"); err != nil {
				f.t.Fatal(err)
			}
			// The last snapshot, but without b.
			f.rewriteWithout(m, "list b 1", "file b")
		}, "don't fit"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			f.server.save("a", 1, "one")
			f.server.save("b", 1, "two")
			f.mustRun()
			f.server.took()
			tt.spoil(t, f)
			m := f.mustRun()
			if !m.Full || !strings.Contains(f.log.String(), tt.log) {
				t.Errorf("full = %t, want a full export, with %q in the log:\n%s", m.Full, tt.log, f.log.String())
			}
			want := []string{"file a", "list a 1", "file b", "list b 1"}
			if len(f.server.log) > 4 {
				want = append(want, "odd")
			}
			f.wantSnapshot(m, want, "one", "two")
			f.wantFetched()
		})
	}
}

// rewriteWithout writes the snapshot m again without the records labelled.
func (f *fixture) rewriteWithout(m manifest, labels ...string) {
	f.t.Helper()
	d := f.onDisk()
	file, refs, _, err := d.records(f.t.Context(), m)
	if err != nil {
		f.t.Fatal(err)
	}
	refs = slices.DeleteFunc(refs, func(r recordRef) bool {
		return slices.ContainsFunc(labels, func(l string) bool { return bytes.Equal(r.key[:], keyOf(l)) })
	})
	var b bytes.Buffer
	if m.Records, err = writeRecords(f.t.Context(), &b, refs); err != nil {
		f.t.Fatal(err)
	}
	_ = file.Close()
	if err := os.WriteFile(filepath.Join(f.dir, "snapshots", m.ID+".records"), b.Bytes(), 0o600); err != nil {
		f.t.Fatal(err)
	}
	if err := d.writeJSON(f.t.Context(), m, snapshotsDir+"/"+m.ID+".json"); err != nil {
		f.t.Fatal(err)
	}
}

// interrupt makes a first run stop after one chunk.
func (f *fixture) interrupt() {
	f.t.Helper()
	ctx, cancel := context.WithCancel(f.t.Context())
	defer cancel()
	f.server.setAnswer(func(_ http.ResponseWriter, r *http.Request, _ int) bool {
		if strings.Contains(r.URL.Path, "/chunks/") {
			f.server.mu.Lock()
			defer f.server.mu.Unlock()
			if len(f.server.fetched) == 1 {
				cancel()
				<-r.Context().Done()
				return true
			}
		}
		return false
	})
	finished := len(f.manifests())
	f.clock = f.clock.Add(24 * time.Hour)
	err := Run(ctx, f.cfg)
	f.server.setAnswer(nil)
	if !errors.Is(err, context.Canceled) {
		f.t.Fatalf("the interrupted run ended with %v", err)
	}
	if got := len(f.files("snapshots/*.partial.json")); got != 1 || len(f.manifests()) != finished {
		f.t.Fatalf("%d partial snapshots and %d finished, want 1 and %d", got, len(f.manifests()), finished)
	}
}

func TestInterruptedRun(t *testing.T) {
	tests := []struct {
		name string
		// later is how long after the next run starts, besides the day
		// between runs.
		later time.Duration
		full  bool
		// resumes is whether it goes on with the same snapshot.
		resumes bool
	}{
		{name: "is finished by the next", resumes: true},
		{name: "is finished 29 days later, less an hour", later: 28*24*time.Hour - time.Hour, resumes: true},
		{name: "starts over after 29 days", later: 28 * 24 * time.Hour},
		{name: "starts over with --full", full: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			f.server.save("a", 1, "one", "two", "three")
			f.interrupt()
			started := f.clock
			_, before := f.server.took()
			if len(before) != 1 {
				t.Fatalf("%d chunks copied before the interruption, want 1", len(before))
			}

			// As if it was killed while writing.
			half := filepath.Join(f.dir, "tmp", "half")
			if err := os.WriteFile(half, nil, 0o600); err != nil {
				t.Fatal(err)
			}
			f.server.save("b", 1, "four")
			f.clock = f.clock.Add(tt.later)
			f.cfg.Full = tt.full
			m := f.mustRun()
			pages, fetched := f.server.took()
			if _, err := os.Stat(half); !errors.Is(err, fs.ErrNotExist) {
				t.Errorf("the unfinished file is still there: %v", err)
			}
			if slices.Contains(fetched, before[0]) {
				t.Error("it copied the first chunk again")
			}
			if tt.resumes {
				// One page, for the key.
				if len(pages) != 1 || !m.Started.Equal(started) {
					t.Errorf("it exported again, %q, or the snapshot started at %v, want %v", pages, m.Started, started)
				}
				f.wantSnapshot(m, []string{"file a", "list a 1"}, "one", "two", "three")
			} else {
				if len(pages) == 0 || !m.Started.Equal(f.clock) {
					t.Errorf("it didn't start over: pages %q, started %v", pages, m.Started)
				}
				f.wantSnapshot(m, []string{"file a", "list a 1", "file b", "list b 1"}, "one", "two", "three", "four")
			}
			if left := f.files("snapshots/*"); len(left) != 2 {
				t.Errorf("the snapshots folder holds %q, want one snapshot", left)
			}
		})
	}
}

func TestStopsAfter29DaysOfCopying(t *testing.T) {
	f := newFixture(t)
	f.server.save("a", 1, "one", "two", "three")
	var mu sync.Mutex
	clock := f.clock
	f.cfg.now = func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		return clock
	}
	f.server.setAnswer(func(_ http.ResponseWriter, r *http.Request, _ int) bool {
		if strings.Contains(r.URL.Path, "/chunks/") {
			mu.Lock()
			defer mu.Unlock()
			clock = clock.Add(keptFor)
		}
		return false
	})
	if err := Run(t.Context(), f.cfg); !errors.Is(err, errTooOld) {
		t.Fatalf("err = %v, want errTooOld", err)
	}
	f.server.setAnswer(nil)
	_, before := f.server.took()
	if err := Run(t.Context(), f.cfg); err != nil {
		t.Fatal(err)
	}
	pages, after := f.server.took()
	if len(pages) == 0 {
		t.Error("the next run didn't start over")
	}
	if len(f.newest().Missing) != 0 || len(after) > 3 || len(before) == 0 {
		t.Errorf("copied %d chunks, then %d", len(before), len(after))
	}
}

func TestMissingChunk(t *testing.T) {
	name, stored := chunkOf("two")
	damaged := func(w http.ResponseWriter, r *http.Request, _ int) bool {
		if !strings.HasSuffix(r.URL.Path, name.String()) {
			return false
		}
		writeChunkAnswer(w, []byte("damaged"), stored)
		return true
	}
	tests := []struct {
		name string
		lose func(s *fakeServer)
	}{
		{"the server doesn't have", func(s *fakeServer) { delete(s.chunks, name) }},
		{"the server has damaged", func(s *fakeServer) { s.setAnswer(damaged) }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			f.server.save("a", 1, "one", "two", "three")
			tt.lose(f.server)
			if err := f.run(); !errors.Is(err, ErrIncomplete) {
				t.Fatalf("err = %v, want ErrIncomplete", err)
			}
			m := f.newest()
			if m.Complete || !slices.Equal(m.Missing, []string{name.String()}) || m.Chunks.Added != 2 {
				t.Errorf("manifest %+v", m)
			}
			f.wantChunk("one")
			f.wantChunk("three")
			if _, err := os.Stat(f.chunkFile("two")); err == nil {
				t.Error("it kept a chunk that isn't right")
			}

			f.server.setAnswer(nil)
			f.server.chunks[name] = stored
			f.server.took()
			m = f.mustRun()
			f.wantFetched("two")
			f.wantSnapshot(m, []string{"file a", "list a 1"}, "one", "two", "three")
			if m.Full {
				t.Error("it exported in full after an incomplete snapshot")
			}
		})
	}
}

func TestRetries(t *testing.T) {
	tests := []struct {
		name   string
		answer func(w http.ResponseWriter, r *http.Request, n int) bool
		want   string
	}{
		{"a busy server", func(w http.ResponseWriter, _ *http.Request, n int) bool {
			if n%2 == 1 {
				w.WriteHeader(http.StatusServiceUnavailable)
			}
			return n%2 == 1
		}, ""},
		{"a chunk damaged on the way", func(w http.ResponseWriter, r *http.Request, n int) bool {
			_, stored := chunkOf("one")
			if n != 2 {
				return false
			}
			writeChunkAnswer(w, []byte("damaged"), stored)
			return true
		}, ""},
		{"an answer cut short", func(w http.ResponseWriter, _ *http.Request, n int) bool {
			if n%2 == 1 {
				w.Header().Set("Content-Length", "1000")
				_, _ = w.Write([]byte("short"))
			}
			return n%2 == 1
		}, ""},
		{"an answer that stalls", func(w http.ResponseWriter, r *http.Request, n int) bool {
			if n == 1 {
				<-r.Context().Done()
			}
			return n == 1
		}, ""},
		{"an answer that stalls partway", func(w http.ResponseWriter, r *http.Request, n int) bool {
			if n == 1 {
				_, _ = w.Write([]byte("part"))
				_ = http.NewResponseController(w).Flush()
				<-r.Context().Done()
			}
			return n == 1
		}, ""},
		{"a slow answer that keeps arriving", func(w http.ResponseWriter, r *http.Request, _ int) bool {
			if !strings.Contains(r.URL.Path, "/chunks/") {
				return false
			}
			// Longer in all than a stall, but never without anything for that long.
			_, stored := chunkOf("one")
			sum := sha256.Sum256(stored)
			w.Header().Set("Repr-Digest", "sha-256=:"+base64.StdEncoding.EncodeToString(sum[:])+":")
			for part := range slices.Chunk(stored, 2) {
				_, _ = w.Write(part)
				_ = http.NewResponseController(w).Flush()
				time.Sleep(40 * time.Millisecond)
			}
			return true
		}, ""},
		{"a server that stays down", func(w http.ResponseWriter, _ *http.Request, _ int) bool {
			w.WriteHeader(http.StatusServiceUnavailable)
			return true
		}, "gave up after"},
		{"a server that gives no checksum", func(w http.ResponseWriter, r *http.Request, _ int) bool {
			if strings.Contains(r.URL.Path, "/chunks/") {
				_, _ = w.Write([]byte("sealed one"))
				return true
			}
			return false
		}, "may be older than this client"},
		{"a redirect", func(w http.ResponseWriter, r *http.Request, _ int) bool {
			if r.URL.Path == "/elsewhere" {
				panic("the client followed it")
			}
			http.Redirect(w, r, "/elsewhere", http.StatusFound)
			return true
		}, "answered 302"},
		{"a Volume that isn't there", func(w http.ResponseWriter, _ *http.Request, _ int) bool {
			w.WriteHeader(http.StatusNotFound)
			return true
		}, "users list names the account"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			f.server.save("a", 1, "one")
			f.server.setAnswer(tt.answer)
			f.cfg.client = func(c *client) {
				c.backoff, c.retryFor, c.stall = time.Millisecond, 400*time.Millisecond, 100*time.Millisecond
			}
			err := f.run()
			if tt.want == "" {
				if err != nil {
					t.Fatal(err)
				}
				f.wantSnapshot(f.newest(), []string{"file a", "list a 1"}, "one")
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.want) || errors.Is(err, ErrIncomplete) {
				t.Errorf("err = %v, want one mentioning %q", err, tt.want)
			}
			if len(f.manifests()) != 0 {
				t.Error("it finished a snapshot")
			}
		})
	}
}

// fault is what a request meets on its way to the server. It returns nothing
// if it gets there.
type fault func(*http.Request) (*http.Response, error)

func refusesConnection(*http.Request) (*http.Response, error) {
	return nil, &net.OpError{Op: "dial", Net: "tcp", Err: syscall.ECONNREFUSED}
}

func noSuchHost(r *http.Request) (*http.Response, error) {
	return nil, &net.OpError{Op: "dial", Net: "tcp", Err: &net.DNSError{Err: "no such host", Name: r.URL.Hostname(), IsNotFound: true}}
}

func lookupFails(r *http.Request) (*http.Response, error) {
	return nil, &net.OpError{Op: "dial", Net: "tcp", Err: &net.DNSError{Err: "server misbehaving", Name: r.URL.Hostname(), IsTemporary: true}}
}

func unavailable(*http.Request) (*http.Response, error) {
	return &http.Response{StatusCode: http.StatusServiceUnavailable, Header: http.Header{}, Body: http.NoBody}, nil
}

func neverAnswers(r *http.Request) (*http.Response, error) {
	<-r.Context().Done()
	return nil, r.Context().Err()
}

// network is a transport that takes requests to handler without a
// connection, so a test in a synctest bubble can use the real timings.
type network struct {
	handler http.HandlerFunc
	// fault is what the nth request meets, counted from 1.
	fault func(n int, r *http.Request) (*http.Response, error)

	mu       sync.Mutex
	requests int
}

func (n *network) RoundTrip(r *http.Request) (*http.Response, error) {
	n.mu.Lock()
	n.requests++
	count := n.requests
	n.mu.Unlock()
	if resp, err := n.fault(count, r); resp != nil || err != nil {
		return resp, err
	}
	if r.Body == nil {
		r.Body = http.NoBody
	}
	w := httptest.NewRecorder()
	n.handler(w, r)
	return w.Result(), nil
}

// use makes the client send its requests through n, with its real timings.
func (n *network) use(c *client) { c.http.Transport = n }

// during returns a fault that lasts from the time after to the time until,
// both counted from now.
func during(after, until time.Duration, f fault) func(int, *http.Request) (*http.Response, error) {
	start := time.Now()
	return func(_ int, r *http.Request) (*http.Response, error) {
		if since := time.Since(start); since < after || since >= until {
			return nil, nil
		}
		return f(r)
	}
}

const forever = 1000 * time.Hour

// faults are the ways a request can fail that a run outlasts once the server
// has answered.
var faults = []struct {
	name  string
	fault fault
	// reason is what a run that gives up before the first answer says. It's
	// empty if it doesn't try again at all.
	reason string
	// hangs is whether one try takes all the time until it gives up.
	hangs bool
}{
	{name: "a refused connection", fault: refusesConnection, reason: "connection refused"},
	{name: "a 503", fault: unavailable, reason: "the server answered 503"},
	{name: "a server that never answers", fault: neverAnswers, reason: "didn't answer in time", hangs: true},
	{name: "a lookup that fails for now", fault: lookupFails, reason: "server misbehaving"},
	{name: "a host that isn't found", fault: noSuchHost},
}

// wantGaveUp checks what a command that never reached the server did.
func (f *fixture) wantGaveUp(err error, took time.Duration, reason string) {
	f.t.Helper()
	if err == nil || !strings.Contains(err.Error(), reason) || !strings.Contains(err.Error(), "gave up after") {
		f.t.Errorf("err = %v, want it to give up, mentioning %q", err, reason)
	}
	if took < 25*time.Second || took > 30*time.Second {
		f.t.Errorf("it gave up after %v, want about 30s", took)
	}
	log := f.log.String()
	if f.warnings() != 1 || !strings.Contains(log, reason) {
		f.t.Errorf("want one warning, mentioning %q:\n%s", reason, log)
	}
	if strings.Contains(log+err.Error(), testServiceKey) || strings.Contains(log+err.Error(), testAdminToken) {
		f.t.Error("it shows the key")
	}
}

// warnings counts the warnings logged of requests that failed.
func (f *fixture) warnings() int {
	return strings.Count(f.log.String(), "a request to the server failed")
}

// retryWarning is a warning that a request is tried again.
type retryWarning struct {
	at   time.Time
	left time.Duration
}

// retryWarnings reads the warnings logged of requests that are tried again.
func (f *fixture) retryWarnings() []retryWarning {
	f.t.Helper()
	var all []retryWarning
	for line := range strings.Lines(f.log.String()) {
		if !strings.Contains(line, "a request to the server failed: trying again") {
			continue
		}
		at, _, _ := strings.Cut(strings.TrimPrefix(line, "time="), " ")
		_, left, _ := strings.Cut(strings.TrimSpace(line), "for_up_to=")
		var w retryWarning
		var err error
		if w.at, err = time.Parse(time.RFC3339, at); err != nil {
			f.t.Fatal(err)
		}
		if w.left, err = time.ParseDuration(left); err != nil {
			f.t.Fatal(err)
		}
		all = append(all, w)
	}
	return all
}

func TestRunSaysWhatItBacksUp(t *testing.T) {
	f := newFixture(t)
	f.server.save("a", 1, "one")
	f.mustRun()
	first, _, _ := strings.Cut(f.log.String(), "\n")
	if !strings.Contains(first, "level=INFO") || !strings.Contains(first, "server="+f.server.URL) || !strings.Contains(first, "volume=dev") {
		t.Errorf("the first line logged is %q, want the server and the Volume", first)
	}
}

func TestNoSuchHost(t *testing.T) {
	f := newFixture(t)
	synctest.Test(t, func(t *testing.T) {
		f.t = t
		f.cfg.Server = &url.URL{Scheme: "https", Host: "flarefs.example.com:8443"}
		n := &network{fault: during(0, forever, noSuchHost)}
		f.cfg.client = n.use
		start := time.Now()
		err := f.run()
		if err == nil || !strings.Contains(err.Error(), `"flarefs.example.com"`) || !strings.Contains(err.Error(), "check the address") {
			t.Errorf("err = %v, want it to name the host, and say to check the address", err)
		}
		if took := time.Since(start); took != 0 || n.requests != 1 {
			t.Errorf("it took %v and %d requests, want it to fail at once", took, n.requests)
		}
	})
}

func TestServerNeverReached(t *testing.T) {
	for _, tt := range faults {
		if tt.reason == "" {
			continue
		}
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			synctest.Test(t, func(t *testing.T) {
				f.t = t
				f.cfg.client = (&network{fault: during(0, forever, tt.fault)}).use
				start := time.Now()
				err := f.run()
				f.wantGaveUp(err, time.Since(start), tt.reason)
			})
		})
	}
}

// TestLastTryIsCutShort checks that the reason holds what failed before the
// server's time ran out.
func TestLastTryIsCutShort(t *testing.T) {
	f := newFixture(t)
	synctest.Test(t, func(t *testing.T) {
		f.t = t
		f.cfg.client = (&network{fault: func(n int, r *http.Request) (*http.Response, error) {
			if n == 1 {
				return refusesConnection(r)
			}
			return neverAnswers(r)
		}}).use
		start := time.Now()
		err := f.run()
		f.wantGaveUp(err, time.Since(start), "connection refused")
		if !strings.Contains(err.Error(), "didn't answer in time") {
			t.Errorf("err = %v, want it to say the last try got no answer", err)
		}
	})
}

// stalledBody never gives anything, until its request ends.
type stalledBody struct{ ctx context.Context }

func (b stalledBody) Read([]byte) (int, error) {
	<-b.ctx.Done()
	return 0, b.ctx.Err()
}

func (stalledBody) Close() error { return nil }

// TestRefusalWhoseBodyStalls checks that a refusal is final once its status
// arrives.
func TestRefusalWhoseBodyStalls(t *testing.T) {
	for _, tt := range []struct {
		status int
		want   string
	}{
		{http.StatusUnauthorized, ErrRefused.Error()},
		{http.StatusForbidden, "the server answered 403"},
		{http.StatusNotFound, "users list names the account"},
	} {
		t.Run(strconv.Itoa(tt.status), func(t *testing.T) {
			f := newFixture(t)
			synctest.Test(t, func(t *testing.T) {
				f.t = t
				n := &network{fault: func(_ int, r *http.Request) (*http.Response, error) {
					return &http.Response{StatusCode: tt.status, Header: http.Header{}, Body: stalledBody{r.Context()}}, nil
				}}
				f.cfg.client = n.use
				start := time.Now()
				err := f.run()
				if err == nil || !strings.Contains(err.Error(), tt.want) {
					t.Errorf("err = %v, want one mentioning %q", err, tt.want)
				}
				if took := time.Since(start); took != 0 || n.requests != 1 {
					t.Errorf("it took %v and %d requests, want it to fail at once", took, n.requests)
				}
			})
		})
	}
}

func TestServerReachedInTime(t *testing.T) {
	for _, tt := range faults {
		if tt.hangs || tt.reason == "" {
			continue
		}
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			f.server.save("a", 1, "one")
			synctest.Test(t, func(t *testing.T) {
				f.t = t
				f.cfg.client = (&network{handler: f.server.serve, fault: during(0, 25*time.Second, tt.fault)}).use
				f.mustRun()
				if f.warnings() != 1 {
					t.Errorf("want one warning:\n%s", f.log.String())
				}
			})
		})
	}
}

// slowBody gives a byte every second, until its request ends.
type slowBody struct {
	ctx context.Context
	r   *bytes.Reader
}

func (b slowBody) Read(p []byte) (int, error) {
	if err := sleep(b.ctx, time.Second); err != nil {
		return 0, err
	}
	return b.r.Read(p[:1])
}

func (slowBody) Close() error { return nil }

// TestSlowFirstAnswer checks that the time for the first answer doesn't cut
// off one that's still arriving.
func TestSlowFirstAnswer(t *testing.T) {
	f := newFixture(t)
	f.server.save("a", 1, "one")
	synctest.Test(t, func(t *testing.T) {
		f.t = t
		start := time.Now()
		f.cfg.client = (&network{handler: f.server.serve, fault: func(n int, r *http.Request) (*http.Response, error) {
			if n > 1 {
				return nil, nil
			}
			w := httptest.NewRecorder()
			f.server.serve(w, r)
			resp := w.Result()
			resp.Body = slowBody{ctx: r.Context(), r: bytes.NewReader(w.Body.Bytes())}
			return resp, nil
		}}).use
		f.mustRun()
		if took := time.Since(start); took <= 30*time.Second || f.warnings() != 0 {
			t.Errorf("it took %v, want longer than the limit, and no warning:\n%s", took, f.log.String())
		}
	})
}

// cutShort is a body that breaks before its end.
type cutShort struct{ io.ReadCloser }

func (b cutShort) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	if err == io.EOF {
		err = io.ErrUnexpectedEOF
	}
	return n, err
}

// TestFirstAnswerCutShort checks that the server has answered once good
// headers arrive: a body that breaks after the time for the first answer is
// tried again, for as long as after any answer.
func TestFirstAnswerCutShort(t *testing.T) {
	for _, tt := range []struct {
		name string
		// broken is how long the server goes on cutting its answers short.
		broken time.Duration
		gaveUp bool
		// warnings is how many are logged. An answer that's cut short is part
		// of the outage, so there's one as it starts, and one 5 minutes later.
		warnings int
	}{
		{"once", time.Second, false, 1},
		{"for 8 minutes", 8 * time.Minute, false, 2},
		{"for good", forever, true, 2},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			f.server.save("a", 1, "one")
			synctest.Test(t, func(t *testing.T) {
				f.t = t
				start := time.Now()
				f.cfg.client = (&network{handler: f.server.serve, fault: during(0, tt.broken, func(r *http.Request) (*http.Response, error) {
					// 40 bytes, at one a second.
					body := slowBody{ctx: r.Context(), r: bytes.NewReader(make([]byte, 40))}
					return &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: cutShort{body}}, nil
				})}).use
				if !tt.gaveUp {
					f.mustRun()
				} else if err := f.run(); err == nil || !strings.Contains(err.Error(), "unexpected EOF") {
					t.Errorf("err = %v, want one saying the answer was cut short", err)
				} else if took := time.Since(start); took < 9*time.Minute || took > 11*time.Minute {
					t.Errorf("it gave up after %v, want about 10m", took)
				}
				// The first try took 41 seconds of the 10 minutes.
				if w := f.retryWarnings(); len(w) == 0 || w[0].left != 9*time.Minute+19*time.Second {
					t.Errorf("want a warning that it tries again for up to 9m19s:\n%s", f.log.String())
				}
				if f.warnings() != tt.warnings {
					t.Errorf("%d warnings, want %d:\n%s", f.warnings(), tt.warnings, f.log.String())
				}
			})
		})
	}
}

// TestOutageAfterAnAnswer has the server go away for 9 minutes after the
// export, while 8 downloads are under way.
func TestOutageAfterAnAnswer(t *testing.T) {
	chunks := []string{"1", "2", "3", "4", "5", "6", "7", "8"}
	for _, tt := range faults {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			f.server.save("a", 1, chunks...)
			f.cfg.Concurrency = len(chunks)
			synctest.Test(t, func(t *testing.T) {
				f.t = t
				down := during(0, 9*time.Minute, tt.fault)
				var began time.Time
				f.cfg.client = (&network{handler: f.server.serve, fault: func(n int, r *http.Request) (*http.Response, error) {
					// The first request fails too, which has a warning of its own.
					if n == 1 {
						return unavailable(r)
					}
					if n == 2 {
						// The downloads all start once it's answered.
						began = time.Now()
						return nil, nil
					}
					return down(n, r)
				}}).use
				m := f.mustRun()
				f.wantSnapshot(m, []string{"file a", "list a 1"}, chunks...)
				// One for the first request, one as the outage starts, and one
				// 5 minutes later.
				if f.warnings() != 3 {
					t.Fatalf("%d warnings, want 3:\n%s", f.warnings(), f.log.String())
				}
				for _, w := range f.retryWarnings()[1:] {
					want := 10*time.Minute - w.at.Sub(began)
					if w.left%time.Second != 0 || (w.left-want).Abs() > 510*time.Millisecond {
						t.Errorf("%v into the outage, for_up_to = %v, want %v in whole seconds", w.at.Sub(began), w.left, want)
					}
				}
			})
		})
	}
}

// TestTwoOutages has the server go down for a minute, work for a minute and go
// down for another, and checks that both outages are logged.
func TestTwoOutages(t *testing.T) {
	for _, tt := range []struct{ downloads, chunks int }{{1, 40}, {8, 250}} {
		t.Run(fmt.Sprintf("%d at a time", tt.downloads), func(t *testing.T) {
			f := newFixture(t)
			var chunks []string
			for i := range tt.chunks {
				chunks = append(chunks, strconv.Itoa(i))
			}
			f.server.save("a", 1, chunks...)
			f.cfg.Concurrency = tt.downloads
			synctest.Test(t, func(t *testing.T) {
				f.t = t
				start := time.Now()
				first := during(time.Minute, 2*time.Minute, refusesConnection)
				second := during(3*time.Minute, 4*time.Minute, unavailable)
				f.cfg.client = (&network{handler: f.server.serve, fault: func(n int, r *http.Request) (*http.Response, error) {
					if resp, err := first(n, r); resp != nil || err != nil {
						return resp, err
					}
					if resp, err := second(n, r); resp != nil || err != nil {
						return resp, err
					}
					return nil, sleep(r.Context(), 5*time.Second)
				}}).use
				f.mustRun()
				if took := time.Since(start); took < 4*time.Minute {
					t.Fatalf("it took %v, want it to go on past the second outage", took)
				}
				if log := f.log.String(); f.warnings() != 2 || !strings.Contains(log, "connection refused") || !strings.Contains(log, "answered 503") {
					t.Errorf("%d warnings, want one of each outage:\n%s", f.warnings(), log)
				}
			})
		})
	}
}

// clientOver returns a client that sends its requests through n, and logs
// to f.
func (f *fixture) clientOver(n *network) *client {
	f.t.Helper()
	c, _, err := newClient(f.cfg.Server, "dev", testServiceKey, 1, f.cfg.Logger)
	if err != nil {
		f.t.Fatal(err)
	}
	n.use(c)
	return c
}

// TestHalfOfRequestsRefused checks that a server that refuses half of the
// requests for 30 minutes doesn't flood the log.
func TestHalfOfRequestsRefused(t *testing.T) {
	f := newFixture(t)
	synctest.Test(t, func(t *testing.T) {
		f.t = t
		c := f.clientOver(&network{handler: func(http.ResponseWriter, *http.Request) {}, fault: func(_ int, r *http.Request) (*http.Response, error) {
			if err := sleep(r.Context(), time.Second); err != nil {
				return nil, err
			}
			if rand.IntN(2) == 0 {
				return unavailable(r)
			}
			return nil, nil
		}})
		start := time.Now()
		var wg sync.WaitGroup
		for range 8 {
			wg.Go(func() {
				for time.Since(start) < 30*time.Minute {
					if _, err := c.get(t.Context(), "export", nil, 1); err != nil {
						t.Error(err)
						return
					}
				}
			})
		}
		wg.Wait()
		// One as it starts and one every 5 minutes, and a few more if the
		// failures happen to pause for 30 seconds.
		if f.warnings() < 5 || f.warnings() > 15 {
			t.Errorf("%d warnings, want about 7:\n%s", f.warnings(), f.log.String())
		}
	})
}

// TestAnswerBetweenFailures checks which answers end an outage, with two
// failures 40 seconds apart.
func TestAnswerBetweenFailures(t *testing.T) {
	for _, tt := range []struct {
		name     string
		status   int
		warnings int
	}{
		{"a whole answer", http.StatusOK, 2},
		{"a refusal, whose body isn't read", http.StatusNotFound, 1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			synctest.Test(t, func(t *testing.T) {
				f.t = t
				c := f.clientOver(&network{
					handler: func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(tt.status) },
					fault: func(n int, r *http.Request) (*http.Response, error) {
						if n == 2 || n == 4 {
							return unavailable(r)
						}
						return nil, nil
					},
				})
				for i := range 3 {
					if i == 2 {
						time.Sleep(40 * time.Second)
					}
					if _, err := c.get(t.Context(), "export", nil, 1); err != nil {
						t.Fatal(err)
					}
				}
				if f.warnings() != tt.warnings {
					t.Errorf("%d warnings, want %d:\n%s", f.warnings(), tt.warnings, f.log.String())
				}
			})
		})
	}
}

// TestAnswerAskedForBeforeAFailure checks that a request that started before
// another failed doesn't end the outage by succeeding after it.
func TestAnswerAskedForBeforeAFailure(t *testing.T) {
	f := newFixture(t)
	synctest.Test(t, func(t *testing.T) {
		f.t = t
		c := f.clientOver(&network{
			handler: func(http.ResponseWriter, *http.Request) {},
			fault: func(n int, r *http.Request) (*http.Response, error) {
				switch n {
				case 2:
					return nil, sleep(r.Context(), 10*time.Second)
				case 3, 4:
					return unavailable(r)
				}
				return nil, nil
			},
		})
		get := func(ctx context.Context) error {
			_, err := c.get(ctx, "export", nil, 1)
			return err
		}
		if err := get(t.Context()); err != nil {
			t.Fatal(err)
		}
		slow := make(chan error, 1)
		go func() { slow <- get(t.Context()) }()
		time.Sleep(5 * time.Second)
		// It stops before it tries again, as that try would end the outage.
		ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
		defer cancel()
		if err := get(ctx); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("err = %v, want it to be stopped", err)
		}
		if err := <-slow; err != nil {
			t.Fatal(err)
		}
		time.Sleep(30 * time.Second)
		if err := get(t.Context()); err != nil {
			t.Fatal(err)
		}
		if f.warnings() != 1 {
			t.Errorf("%d warnings, want 1:\n%s", f.warnings(), f.log.String())
		}
	})
}

// TestOutagesApart checks which failed tries are logged as the start of an
// outage.
func TestOutagesApart(t *testing.T) {
	type step struct {
		// after is how long after the step before it this one is.
		after time.Duration
		// succeeds is whether a try succeeds, rather than fails, and took how
		// long ago it started.
		succeeds bool
		took     time.Duration
		// want is whether a failed try is logged.
		want bool
	}
	for _, tt := range []struct {
		name  string
		steps []step
	}{
		{"no success", []step{
			{want: true},
			{after: time.Second},
			{after: 90 * time.Second},
			{after: 2 * time.Minute, want: true},
			{after: time.Second},
		}},
		{"a success since", []step{
			{want: true},
			{after: 10 * time.Second, succeeds: true, took: 9 * time.Second},
			{after: 20 * time.Second, want: true},
			// That success was before the last failure.
			{after: 40 * time.Second},
		}},
		{"a success, but a failure within 30 seconds", []step{
			{want: true},
			{after: 10 * time.Second, succeeds: true, took: time.Second},
			{after: 19 * time.Second},
			{after: 40 * time.Second},
		}},
		{"a success that started before the last failure", []step{
			{want: true},
			{after: 10 * time.Second, succeeds: true, took: 11 * time.Second},
			{after: 40 * time.Second},
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var o outage
				for i, s := range tt.steps {
					time.Sleep(s.after)
					if s.succeeds {
						o.succeeded(time.Now().Add(-s.took))
					} else if got := o.shouldWarn(); got != s.want {
						t.Errorf("step %d: shouldWarn() = %t, want %t", i, got, s.want)
					}
				}
			})
		})
	}
}

func TestInterruptedWhileRetrying(t *testing.T) {
	for _, answered := range []bool{false, true} {
		for _, tt := range faults {
			if !answered && tt.reason == "" {
				continue
			}
			t.Run(fmt.Sprintf("%s, answered before = %t", tt.name, answered), func(t *testing.T) {
				f := newFixture(t)
				f.server.save("a", 1, "one")
				synctest.Test(t, func(t *testing.T) {
					f.cfg.client = (&network{handler: f.server.serve, fault: func(n int, r *http.Request) (*http.Response, error) {
						if answered && n == 1 {
							return nil, nil
						}
						return tt.fault(r)
					}}).use
					ctx, cancel := context.WithCancel(t.Context())
					time.AfterFunc(10*time.Second, cancel)
					start := time.Now()
					err := Run(ctx, f.cfg)
					if took := time.Since(start); !errors.Is(err, context.Canceled) || took != 10*time.Second {
						t.Errorf("it ended with %v after %v, want it to stop at once at 10s", err, took)
					}
				})
			})
		}
	}
}

func TestRefusedKey(t *testing.T) {
	f := newFixture(t)
	f.cfg.ServiceKey = "flarefs_sa_revoked"
	if err := f.run(); !errors.Is(err, ErrRefused) {
		t.Fatalf("err = %v, want ErrRefused", err)
	}
	if f.server.requests != 1 {
		t.Errorf("%d requests, want it not to try again", f.server.requests)
	}
	// The folder is still usable with another key.
	f.cfg.ServiceKey = testServiceKey
	f.server.save("a", 1, "one")
	f.mustRun()
}

func TestFetchesWhatTheFolderLost(t *testing.T) {
	f := newFixture(t)
	f.server.save("a", 1, "one", "two", "three")
	f.mustRun()
	f.server.took()
	if err := os.Remove(f.chunkFile("two")); err != nil {
		t.Fatal(err)
	}
	f.mustRun()
	f.wantFetched("two")
	f.wantChunk("two")

	// As a run killed before it wrote the checksums leaves them.
	for _, file := range f.files("checksums/*") {
		if err := os.Remove(file); err != nil {
			t.Fatal(err)
		}
	}
	f.mustRun()
	f.wantFetched("one", "two", "three")
	f.mustRun()
	f.wantFetched()
}

func TestMasterKeyChange(t *testing.T) {
	f := newFixture(t)
	f.server.save("a", 1, "one")
	f.mustRun()
	f.mustRun()
	if strings.Contains(f.log.String(), "master key has changed") {
		t.Error("it says the master key changed when it didn't")
	}
	f.server.masterID = "master2"
	if m := f.mustRun(); m.MasterKeyID != "master2" {
		t.Errorf("the manifest names %q", m.MasterKeyID)
	}
	if !strings.Contains(f.log.String(), "master key has changed") || !strings.Contains(f.log.String(), "was=master1") {
		t.Errorf("the log doesn't say the master key changed:\n%s", f.log.String())
	}
	if got := len(f.files("keys/*.json")); got != 2 {
		t.Errorf("%d wrapped keys, want both", got)
	}
}

// TestMasterKeyChangeWhileInterrupted checks that a run that finishes an
// interrupted snapshot has the key as it's wrapped now: the operator may
// throw the old master key away once it succeeds.
func TestMasterKeyChangeWhileInterrupted(t *testing.T) {
	for _, tooOld := range []bool{false, true} {
		t.Run(fmt.Sprintf("the export can't go on = %t", tooOld), func(t *testing.T) {
			f := newFixture(t)
			f.server.save("a", 1, "one", "two", "three")
			f.interrupt()
			started := f.clock
			f.server.masterID = "master2"
			if tooOld {
				f.server.oldest = 100
			}
			m := f.mustRun()
			if !m.Started.Equal(started) || m.MasterKeyID != "master2" {
				t.Errorf("the snapshot started at %v under %q, want the interrupted one under master2", m.Started, m.MasterKeyID)
			}
			if got := len(f.files("keys/master2.json")); got != 1 {
				t.Errorf("the folder has %d wrappings by the new master key, want 1", got)
			}
			f.wantSnapshot(m, []string{"file a", "list a 1"}, "one", "two", "three")
		})
	}
}

// TestChunkSealedAgain checks the checksums after the folder lost a chunk
// that the server has sealed again meanwhile, as other bytes.
func TestChunkSealedAgain(t *testing.T) {
	f := newFixture(t)
	f.server.save("a", 1, "one", "two")
	f.server.save("b", 1, "three")
	f.mustRun()
	// Each in a checksum file of its own, one of which loses its only chunk.
	f.server.save("c", 1, "four")
	f.mustRun()
	f.server.save("d", 1, "five")
	f.mustRun()
	for _, content := range []string{"one", "two", "four"} {
		if err := os.Remove(f.chunkFile(content)); err != nil {
			t.Fatal(err)
		}
	}
	for _, content := range []string{"two", "four"} {
		name, _ := chunkOf(content)
		f.server.chunks[name] = []byte("sealed again: " + content)
	}
	f.mustRun()
	for _, content := range []string{"two", "four"} {
		if got, err := os.ReadFile(f.chunkFile(content)); err != nil || string(got) != "sealed again: "+content {
			t.Errorf("the chunk is %q, %v", got, err)
		}
	}
	seen := map[string]int{}
	for _, line := range f.checksumLines() {
		sum, path, _ := strings.Cut(line, "  ")
		b, err := os.ReadFile(filepath.Join(f.dir, filepath.FromSlash(path)))
		if got := sha256.Sum256(b); err != nil || hex.EncodeToString(got[:]) != sum {
			t.Errorf("%q doesn't match its file: %v", line, err)
		}
		seen[path]++
	}
	if len(seen) != 5 || slices.Max(slices.Collect(maps.Values(seen))) != 1 {
		t.Errorf("checksums for %v, want one for each of 5 chunks", seen)
	}
}

// TestOldChecksumsComeBack checks the run after a power cut that brought
// back the checksum files an earlier one had removed, with a chunk copied
// again but its new checksum not written. Windows can't sync a folder, so a
// removed file's name may return there, but only with what was last synced.
func TestOldChecksumsComeBack(t *testing.T) {
	f := newFixture(t)
	f.server.save("a", 1, "one", "two")
	f.mustRun()
	f.server.save("b", 1, "three")
	f.mustRun()
	// A second name for each file keeps what's on the disk after the first
	// is removed.
	kept := t.TempDir()
	old := f.files("checksums/*.sha256")
	if len(old) != 2 {
		t.Fatalf("%d checksum files, want 2", len(old))
	}
	for _, file := range old {
		if err := os.Link(file, filepath.Join(kept, filepath.Base(file))); err != nil {
			t.Fatal(err)
		}
	}
	for _, content := range []string{"two", "three"} {
		if err := os.Remove(f.chunkFile(content)); err != nil {
			t.Fatal(err)
		}
	}
	d, err := openFolder(t.Context(), f.dir, "dev", f.cfg.Logger)
	if err != nil {
		t.Fatal(err)
	}
	lacking, err := d.lacking(t.Context(), namesOf("one", "two", "three"))
	if err != nil || !slices.Equal(lacking, namesOf("two", "three")) {
		t.Errorf("%d chunks lacking, %v; want two and three", len(lacking), err)
	}
	for _, content := range []string{"two", "three"} {
		name, _ := chunkOf(content)
		f.server.chunks[name] = []byte("sealed again: " + content)
		if err := d.writeChunk(t.Context(), checksum{name: name}, f.server.chunks[name]); err != nil {
			t.Fatal(err)
		}
	}
	d.close(t.Context())
	for _, file := range old {
		if err := os.Rename(filepath.Join(kept, filepath.Base(file)), file); err != nil {
			t.Fatal(err)
		}
	}

	f.server.took()
	f.mustRun()
	f.wantFetched("two", "three")
	seen := map[string]int{}
	for _, line := range f.checksumLines() {
		sum, path, _ := strings.Cut(line, "  ")
		b, err := os.ReadFile(filepath.Join(f.dir, filepath.FromSlash(path)))
		if got := sha256.Sum256(b); err != nil || hex.EncodeToString(got[:]) != sum {
			t.Errorf("%q doesn't match its file: %v", line, err)
		}
		seen[path]++
	}
	if len(seen) != 3 || slices.Max(slices.Collect(maps.Values(seen))) != 1 {
		t.Errorf("checksums for %v, want one for each of 3 chunks", seen)
	}
}

// checksumLines returns every line of the checksum files.
func (f *fixture) checksumLines() []string {
	f.t.Helper()
	var lines []string
	for _, file := range f.files("checksums/*.sha256") {
		b, err := os.ReadFile(file)
		if err != nil {
			f.t.Fatal(err)
		}
		lines = append(lines, strings.Split(strings.TrimSuffix(string(b), "\n"), "\n")...)
	}
	return lines
}

func TestDamagedChecksums(t *testing.T) {
	sum := strings.Repeat("a", 64)
	name, _ := chunkOf("one")
	path := "chunks/" + name.String()[:2] + "/" + name.String()
	tests := []struct {
		name, line string
		ok         bool
	}{
		{"whole", sum + "  " + path, true},
		{"a digest that isn't hex", "g" + sum[1:] + "  " + path, false},
		{"a digest in upper case", strings.ToUpper(sum) + "  " + path, false},
		{"one space", sum + " " + path, false},
		{"another folder", sum + "  " + strings.Replace(path, "chunks/", "chunkz/", 1), false},
		{"the wrong folder for its name", sum + "  chunks/zz/" + name.String(), false},
		{"cut short", sum + "  " + path[:70], false},
		{"very long", strings.Repeat("a", 100_000) + "  " + path, false},
		{"empty", "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			f.server.save("a", 1, "one")
			f.mustRun()
			f.server.took()
			if err := os.WriteFile(f.files("checksums/*")[0], []byte(tt.line+"\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			f.mustRun()
			if tt.ok {
				f.wantFetched()
			} else {
				f.wantFetched("one")
			}
		})
	}
}

// TestRunsInTheSameSecond checks that a run doesn't replace the checksums
// of one that was stopped within the same second.
func TestRunsInTheSameSecond(t *testing.T) {
	f := newFixture(t)
	d, err := openFolder(t.Context(), f.dir, "dev", f.cfg.Logger)
	if err != nil {
		t.Fatal(err)
	}
	defer d.close(t.Context())
	if err := d.bind(t.Context(), "https://flarefs.example.com", "dev", "volume-key"); err != nil {
		t.Fatal(err)
	}
	for _, content := range []string{"one", "two"} {
		name, b := chunkOf(content)
		if err := d.writeSums(t.Context(), "20270101T000000Z", []checksum{{sum: sha256.Sum256(b), name: name}}); err != nil {
			t.Fatal(err)
		}
	}
	if names, err := d.summed(t.Context()); err != nil || !slices.Equal(names, namesOf("one", "two")) {
		t.Errorf("checksums for %d chunks, %v; want both", len(names), err)
	}
}

// TestFirstRunStopped checks that a run goes on from wherever a first one
// was stopped.
func TestFirstRunStopped(t *testing.T) {
	for _, left := range [][]string{{"lock"}, {"lock", "backup.json.new"}, {"lock", "backup.json"}, {"lock", "backup.json", "tmp", "keys"}} {
		t.Run(strings.Join(left, " "), func(t *testing.T) {
			whole := newFixture(t)
			whole.server.save("a", 1, "one")
			whole.mustRun()
			f := newFixture(t)
			f.server.save("a", 1, "one")
			for _, name := range left {
				b, err := os.ReadFile(filepath.Join(whole.dir, name))
				switch name {
				case "backup.json.new":
					b, err = []byte("half"), nil
				case "tmp", "keys":
					if err := os.Mkdir(filepath.Join(f.dir, name), 0o700); err != nil {
						t.Fatal(err)
					}
					continue
				}
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(f.dir, name), b, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			f.wantSnapshot(f.mustRun(), []string{"file a", "list a 1"}, "one")
		})
	}
}

// TestLeavesOtherFoldersAlone checks that a folder that isn't a Backup's
// keeps all it had, and gets nothing.
func TestLeavesOtherFoldersAlone(t *testing.T) {
	f := newFixture(t)
	photo := filepath.Join(f.dir, "tmp", "photo.jpg")
	if err := os.Mkdir(filepath.Dir(photo), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(photo, []byte("mine"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := f.run(); err == nil || !strings.Contains(err.Error(), "isn't a Backup") {
		t.Errorf("err = %v, want it refused", err)
	}
	if b, err := os.ReadFile(photo); err != nil || string(b) != "mine" {
		t.Errorf("the photo is %q, %v", b, err)
	}
	if left := f.files("*"); len(left) != 1 {
		t.Errorf("the folder holds %q, want only tmp", left)
	}
}

func TestInterruptedOnDisk(t *testing.T) {
	f := newFixture(t)
	f.server.save("a", 1, "one")
	m := f.mustRun()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	d := f.onDisk()
	file, refs, names, err := d.records(t.Context(), m)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = file.Close() }()
	steps := map[string]func() error{
		"reading the records":    func() error { _, _, _, err := d.records(ctx, m); return err },
		"finding those in use":   func() error { _, err := inUse(ctx, refs); return err },
		"writing the records":    func() error { _, err := writeRecords(ctx, &bytes.Buffer{}, refs); return err },
		"finding what's lacking": func() error { _, err := d.lacking(ctx, names); return err },
	}
	for name, step := range steps {
		if err := step(); !errors.Is(err, context.Canceled) {
			t.Errorf("%s after the run was stopped: %v", name, err)
		}
	}
}

// TestRefusesBadPages checks that nothing from a page that isn't right
// reaches the folder.
func TestRefusesBadPages(t *testing.T) {
	record := func() *flarefsv1.ExportRecord {
		return &flarefsv1.ExportRecord{Key: keyOf("x"), Sealed: []byte("x"), Root: true}
	}
	tests := []struct {
		name  string
		spoil func(p *flarefsv1.ExportPage)
		want  string
	}{
		{"no key", func(p *flarefsv1.ExportPage) { p.Key = nil }, "no valid wrapped key"},
		{"a master key ID that's a path", func(p *flarefsv1.ExportPage) { p.Key.MasterId = "../../x" }, "no valid wrapped key"},
		{"a record with a short key", func(p *flarefsv1.ExportPage) { p.Records[0].Key = []byte("x") }, "wrong length"},
		{"a record with half a chunk's name", func(p *flarefsv1.ExportPage) { p.Records[0].Chunks = make([]byte, 48) }, "wrong length"},
		{"a record that needs one never given", func(p *flarefsv1.ExportPage) { p.Records[0].Records = keyOf("y") }, "never gave"},
		{"no word of the next page", func(p *flarefsv1.ExportPage) { p.Progress = nil }, "whether it's the last"},
		{"an empty token", func(p *flarefsv1.ExportPage) { p.Progress = &flarefsv1.ExportPage_Finished{} }, "no token"},
		{"a cursor that goes nowhere", func(p *flarefsv1.ExportPage) { p.Progress = &flarefsv1.ExportPage_Cursor{Cursor: "same"} }, "where the next one starts"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			f.server.setAnswer(func(w http.ResponseWriter, _ *http.Request, _ int) bool {
				p := &flarefsv1.ExportPage{
					Key:      &flarefsv1.WrappedKey{Id: "volume-key", Wrapped: []byte("x"), MasterId: "master1"},
					Records:  []*flarefsv1.ExportRecord{record()},
					Progress: &flarefsv1.ExportPage_Finished{Finished: "1"},
				}
				tt.spoil(p)
				b, _ := proto.Marshal(p)
				_, _ = w.Write(b)
				return true
			})
			if err := f.run(); err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("err = %v, want one mentioning %q", err, tt.want)
			}
			if left := append(f.files("snapshots/*"), f.files("keys/*")...); len(left) != 0 {
				t.Errorf("it wrote %q", left)
			}
		})
	}
}

func TestDamagedSnapshots(t *testing.T) {
	t.Run("the newest manifest", func(t *testing.T) {
		f := newFixture(t)
		f.server.save("a", 1, "one")
		f.mustRun()
		f.server.save("a", 2, "two")
		second := f.mustRun()
		if err := os.WriteFile(filepath.Join(f.dir, "snapshots", second.ID+".json"), []byte("{"), 0o600); err != nil {
			t.Fatal(err)
		}
		f.server.took()
		// It builds on the one before.
		third := f.mustRun()
		if pages, _ := f.server.took(); !slices.Equal(pages, []string{"from=2"}) {
			t.Errorf("asked for the pages %q, want what changed since the first snapshot", pages)
		}
		f.wantSnapshot(third, []string{"file a", "list a 2"}, "two")
		if !strings.Contains(f.log.String(), "can't be read") {
			t.Errorf("the log doesn't say so:\n%s", f.log.String())
		}
	})
	t.Run("an interrupted one's records", func(t *testing.T) {
		f := newFixture(t)
		f.server.save("a", 1, "one", "two", "three")
		f.interrupt()
		if err := os.Truncate(f.files("snapshots/*.records")[0], 30); err != nil {
			t.Fatal(err)
		}
		if m := f.mustRun(); !m.Started.Equal(f.clock) {
			t.Errorf("the snapshot started at %v, want a new one", m.Started)
		}
	})
	t.Run("one whose run stopped before it tidied up", func(t *testing.T) {
		f := newFixture(t)
		f.server.save("a", 1, "one")
		m := f.mustRun()
		if err := f.onDisk().writeJSON(t.Context(), m, snapshotsDir+"/"+m.ID+".partial.json"); err != nil {
			t.Fatal(err)
		}
		if next := f.mustRun(); next.ID == m.ID {
			t.Error("it finished the same snapshot again")
		}
		if left := f.files("snapshots/*.partial.json"); len(left) != 0 {
			t.Errorf("it left %q", left)
		}
	})
}

// TestChunkThatCantBeWritten checks that trouble with the disk fails the
// run, rather than count the chunk as missing.
func TestChunkThatCantBeWritten(t *testing.T) {
	f := newFixture(t)
	f.server.save("a", 1, "one")
	f.mustRun()
	f.server.save("a", 2, "two")
	inTheWay := filepath.Dir(f.chunkFile("two"))
	if err := os.WriteFile(inTheWay, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := f.run(); err == nil || errors.Is(err, ErrIncomplete) {
		t.Fatalf("err = %v, want the run to fail", err)
	}
	if err := os.Remove(inTheWay); err != nil {
		t.Fatal(err)
	}
	f.wantSnapshot(f.mustRun(), []string{"file a", "list a 2"}, "two")
}

func TestServerThatIsntThere(t *testing.T) {
	f := newFixture(t)
	f.server.Close()
	if err := f.run(); err == nil || !strings.Contains(err.Error(), "gave up after") || strings.Contains(err.Error(), "/backup/export") {
		t.Errorf("err = %v, want it to give up, without the URL", err)
	}
}

func TestFolderChecks(t *testing.T) {
	tests := []struct {
		name    string
		prepare func(t *testing.T, f *fixture)
		want    string
	}{
		{"a folder that isn't there", func(_ *testing.T, f *fixture) { f.cfg.Folder = filepath.Join(f.dir, "nope") }, "doesn't exist"},
		{"a folder with something else in it", func(t *testing.T, f *fixture) {
			if err := os.WriteFile(filepath.Join(f.dir, "photo.jpg"), nil, 0o600); err != nil {
				t.Fatal(err)
			}
		}, "isn't empty"},
		{"another Volume's", func(t *testing.T, f *fixture) { f.mustRun(); f.cfg.Volume = "other" }, "is a Backup of the Volume \"dev\""},
		{"one of a Volume whose ID was used again", func(t *testing.T, f *fixture) { f.mustRun(); f.server.keyID = "another" }, "its key was a different one"},
		{"a newer format", func(t *testing.T, f *fixture) {
			f.mustRun()
			if err := os.WriteFile(filepath.Join(f.dir, "backup.json"), []byte(`{"format":2,"volume":"dev"}`), 0o600); err != nil {
				t.Fatal(err)
			}
		}, "use a newer client"},
		{"a damaged identity", func(t *testing.T, f *fixture) {
			f.mustRun()
			if err := os.WriteFile(filepath.Join(f.dir, "backup.json"), []byte("{"), 0o600); err != nil {
				t.Fatal(err)
			}
		}, "backup.json"},
		{"an answer that isn't an export", func(_ *testing.T, f *fixture) {
			f.server.setAnswer(func(w http.ResponseWriter, _ *http.Request, _ int) bool {
				_, _ = w.Write([]byte("<html>"))
				return true
			})
		}, "decoding a page"},
		{"one in use", func(t *testing.T, f *fixture) {
			f.mustRun()
			held, err := openFolder(t.Context(), f.dir, "dev", f.cfg.Logger)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { held.close(context.Background()) })
		}, "another flarefs backup"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			f.server.save("a", 1, "one")
			tt.prepare(t, f)
			snapshots := len(f.files("snapshots/*"))
			if err := f.run(); err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("err = %v, want one mentioning %q", err, tt.want)
			}
			if got := len(f.files("snapshots/*")); got != snapshots {
				t.Errorf("it changed the folder: %d files in snapshots, then %d", snapshots, got)
			}
		})
	}

	t.Run("the same Volume at another address", func(t *testing.T) {
		f := newFixture(t)
		f.server.save("a", 1, "one")
		f.mustRun()
		other := httptest.NewServer(f.server.Config.Handler)
		t.Cleanup(other.Close)
		server, err := url.Parse(other.URL)
		if err != nil {
			t.Fatal(err)
		}
		f.cfg.Server = server
		f.mustRun()
		if !strings.Contains(f.log.String(), "another address") {
			t.Errorf("the log doesn't say so:\n%s", f.log.String())
		}
	})
}

func TestWarnsWhenBehind(t *testing.T) {
	f := newFixture(t)
	f.server.save("a", 1, "one", "two")
	f.mustRun()
	behind := func() bool { return strings.Contains(f.log.String(), "bucket lock") }
	f.clock = f.clock.Add(6 * 24 * time.Hour)
	if f.mustRun(); behind() {
		t.Errorf("it warns 7 days after the last:\n%s", f.log.String())
	}
	f.clock = f.clock.Add(6*24*time.Hour + time.Minute)
	name, stored := chunkOf("three")
	f.server.save("b", 1, "three")
	delete(f.server.chunks, name)
	if err := f.run(); !errors.Is(err, ErrIncomplete) || !behind() {
		t.Errorf("err = %v, want it incomplete and late:\n%s", err, f.log.String())
	}
	// An incomplete one doesn't count.
	f.server.chunks[name] = stored
	if f.mustRun(); !behind() {
		t.Errorf("it doesn't warn after an incomplete one:\n%s", f.log.String())
	}
	if f.mustRun(); behind() {
		t.Errorf("it still warns after a complete one:\n%s", f.log.String())
	}
}

// TestClockGoesBack checks that snapshots stay in the order they were taken.
func TestClockGoesBack(t *testing.T) {
	f := newFixture(t)
	f.server.save("a", 1, "one")
	first := f.mustRun()
	f.clock = f.clock.Add(-72 * time.Hour)
	f.server.save("a", 2, "two")
	second := f.mustRun()
	if second.ID <= first.ID {
		t.Errorf("the second snapshot is %s, after %s", second.ID, first.ID)
	}
	f.wantSnapshot(second, []string{"file a", "list a 2"}, "two")
}

func TestManyChunksAtOnce(t *testing.T) {
	f := newFixture(t)
	var chunks []string
	for i := range 300 {
		chunks = append(chunks, strconv.Itoa(i))
	}
	f.server.save("a", 1, chunks...)
	f.cfg.Concurrency = 8
	f.wantSnapshot(f.mustRun(), []string{"file a", "list a 1"}, chunks...)
	f.wantFetched(chunks...)
}

func TestMerge(t *testing.T) {
	refs := func(s string) []recordRef {
		var out []recordRef
		for _, part := range strings.Fields(s) {
			out = append(out, recordRef{key: recordKey{part[0]}, at: int64(len(part)), gone: strings.HasSuffix(part, "-")})
		}
		return out
	}
	tests := []struct{ name, base, changes, want string }{
		{"nothing", "", "", ""},
		{"only a base", "a b", "", "a b"},
		{"only changes", "", "a b- c", "a c"},
		{"added before, between and after", "b d", "a c e", "a b c d e"},
		{"changed", "a b c", "b!", "a b! c"},
		{"gone", "a b c", "a- c-", "b"},
		{"gone and never there", "b", "a- c-", "b"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got, want := merge(refs(tt.base), refs(tt.changes)), refs(tt.want); !slices.Equal(got, want) {
				t.Errorf("merge = %v, want %v", got, want)
			}
		})
	}
}

func TestDamagedRecordsFile(t *testing.T) {
	good := func() []byte {
		b := []byte(recordsMagic)
		for _, key := range []byte{1, 2} {
			m, err := proto.Marshal(&flarefsv1.ExportRecord{Key: append(make([]byte, 15), key), Sealed: []byte("x"), Root: true})
			if err != nil {
				t.Fatal(err)
			}
			b = append(binary.AppendUvarint(b, uint64(len(m))), m...)
		}
		return b
	}
	tests := []struct {
		name  string
		spoil func(b []byte) []byte
		count int
		ok    bool
	}{
		{"whole", func(b []byte) []byte { return b }, 2, true},
		{"a huge count in the manifest", func(b []byte) []byte { return b }, 1 << 60, false},
		{"empty", func([]byte) []byte { return nil }, 2, false},
		{"another format", func(b []byte) []byte { b[len(recordsMagic)-2] = '2'; return b }, 2, false},
		{"cut short", func(b []byte) []byte { return b[:len(b)-1] }, 2, false},
		{"a record missing", func(b []byte) []byte { return b[:len(recordsMagic)+(len(b)-len(recordsMagic))/2] }, 2, false},
		{"a huge length", func(b []byte) []byte { return append(b[:len(recordsMagic)], 0xff, 0xff, 0xff, 0xff, 0x7f) }, 2, false},
		{"a byte changed", func(b []byte) []byte { b[len(b)-3] ^= 1; return b }, 2, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			sum := sha256.Sum256(good())
			path := filepath.Join(t.TempDir(), "records")
			if err := os.WriteFile(path, tt.spoil(good()), 0o600); err != nil {
				t.Fatal(err)
			}
			f, err := os.Open(path)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = f.Close() }()
			if _, _, err := readRecords(t.Context(), f, recordsInfo{Count: tt.count, SHA256: hex.EncodeToString(sum[:])}); (err == nil) != tt.ok {
				t.Errorf("err = %v, want ok = %t", err, tt.ok)
			}
		})
	}
}

func TestParseDigest(t *testing.T) {
	sum := sha256.Sum256([]byte("x"))
	b64 := base64.StdEncoding.EncodeToString(sum[:])
	tests := map[string]bool{
		"sha-256=:" + b64 + ":":                 true,
		"sha-512=:AAAA:, sha-256=:" + b64 + ":": true,
		"":                                      false,
		"sha-256=:AAAA:":                        false,
		"sha-256=:not base64:":                  false,
		"sha-512=:" + b64 + ":":                 false,
	}
	for _, header := range slices.Sorted(maps.Keys(tests)) {
		if got, ok := parseDigest(header); ok != tests[header] || (ok && got != sum) {
			t.Errorf("parseDigest(%q) = %x, %t", header, got, ok)
		}
	}
}

// TestRateLimitIsNotAStall reads an answer whose waits for the rate limit
// are each longer than a stall.
func TestRateLimitIsNotAStall(t *testing.T) {
	requests := 0
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests++
		_, _ = w.Write(make([]byte, 60<<10))
	}))
	t.Cleanup(s.Close)
	server, err := url.Parse(s.URL)
	if err != nil {
		t.Fatal(err)
	}
	c := &client{server: server, volume: "dev", http: s.Client(), limit: newLimiter(100 << 10), retryFor: time.Second, startFor: time.Second, backoff: time.Millisecond, stall: 100 * time.Millisecond}
	start := time.Now()
	a, err := c.get(t.Context(), "export", nil, 1<<20)
	if err != nil || len(a.body) != 60<<10 || requests != 1 {
		t.Errorf("read %d bytes in %d requests, %v; want all of them in one", len(a.body), requests, err)
	}
	// The last read counts too.
	if took := time.Since(start); took < 580*time.Millisecond {
		t.Errorf("60 KiB at 100 KiB/s took %v", took)
	}
}

// TestRateLimitCountsASmallAnswer reads one that arrives whole in a single
// read, as many chunks do.
func TestRateLimitCountsASmallAnswer(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Length", "1024")
		_, _ = w.Write(make([]byte, 1024))
	}))
	t.Cleanup(s.Close)
	server, err := url.Parse(s.URL)
	if err != nil {
		t.Fatal(err)
	}
	c := &client{server: server, volume: "dev", http: s.Client(), limit: newLimiter(4 << 10), retryFor: time.Second, startFor: time.Second, backoff: time.Millisecond, stall: time.Second}
	start := time.Now()
	if _, err := c.get(t.Context(), "export", nil, 1<<20); err != nil {
		t.Fatal(err)
	}
	if took := time.Since(start); took < 240*time.Millisecond {
		t.Errorf("1 KiB at 4 KiB/s took %v", took)
	}
}

func TestLimiter(t *testing.T) {
	var none *limiter
	if err := none.wait(t.Context(), 1<<30); err != nil || newLimiter(0) != nil {
		t.Errorf("no limit waits: %v", err)
	}
	l := newLimiter(1 << 20)
	start := time.Now()
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() { _ = l.wait(t.Context(), 50<<10) })
	}
	wg.Wait()
	// 200 KiB at 1 MiB/s, shared by all four.
	if took := time.Since(start); took < 190*time.Millisecond {
		t.Errorf("200 KiB at 1 MiB/s took %v", took)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := l.wait(ctx, 1<<30); !errors.Is(err, context.Canceled) {
		t.Errorf("a cancelled wait returned %v", err)
	}
}
