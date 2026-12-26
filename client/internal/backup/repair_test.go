package backup

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"testing/synctest"
	"time"
)

const testAdminToken = "test-admin-token"

// repairServer serves a Volume's lost chunks as the Worker's admin routes do.
type repairServer struct {
	*httptest.Server

	key string
	// lost are the chunks it lists, two to a page, by their content.
	lost []string
	// answers are what it answers a chunk with, rather than 201.
	answers map[string]int

	mu       sync.Mutex
	sent     map[string][]byte
	pages    int
	failures int
}

func newRepairServer(t *testing.T, lost ...string) *repairServer {
	t.Helper()
	s := &repairServer{key: "volume-key", lost: lost, answers: map[string]int{}, sent: map[string][]byte{}}
	s.Server = httptest.NewServer(http.HandlerFunc(s.serve))
	t.Cleanup(s.Close)
	return s
}

// A chunk's ref is "ref-" and its content, and a cursor is "at-" and the
// number of chunks before it.
func (s *repairServer) serve(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if r.Header.Get("Authorization") != "Bearer "+testAdminToken {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	if s.failures > 0 {
		s.failures--
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	const path = "/v1/admin/volumes/dev/lost-chunks"
	if ref, ok := strings.CutPrefix(r.URL.Path, path+"/ref-"); ok && r.Method == http.MethodPut {
		b, _ := io.ReadAll(r.Body)
		if int64(len(b)) != r.ContentLength {
			w.WriteHeader(http.StatusLengthRequired)
			return
		}
		s.sent[ref] = b
		if status, ok := s.answers[ref]; ok {
			w.WriteHeader(status)
			return
		}
		w.WriteHeader(http.StatusCreated)
		return
	}
	if r.URL.Path != path || r.Method != http.MethodGet {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	s.pages++
	at := 0
	if cursor := r.URL.Query().Get("cursor"); cursor != "" {
		at = int(cursor[len("at-")] - '0')
	}
	end := min(at+2, len(s.lost))
	chunks := []map[string]string{}
	for _, c := range s.lost[at:end] {
		name, _ := chunkOf(c)
		chunks = append(chunks, map[string]string{"name": name.String(), "ref": "ref-" + c})
	}
	var next any
	if end < len(s.lost) {
		next = "at-" + string(rune('0'+end))
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"key": s.key, "chunks": chunks, "next": next})
}

// repair repairs the server's Volume from the fixture's Backup.
func (f *fixture) repair(s *repairServer, token string, dryRun bool) (Repaired, error) {
	f.t.Helper()
	r, err := Open(f.t.Context(), f.dir, f.cfg.Logger)
	if err != nil {
		f.t.Fatal(err)
	}
	return f.repairFrom(r, s, token, dryRun)
}

func (f *fixture) repairFrom(r *Reader, s *repairServer, token string, dryRun bool) (Repaired, error) {
	f.t.Helper()
	server, err := url.Parse(s.URL)
	if err != nil {
		f.t.Fatal(err)
	}
	f.log.Reset()
	return r.Repair(f.t.Context(), RepairConfig{
		Server: server, AdminToken: token, Concurrency: 3, DryRun: dryRun,
		client: func(c *client) {
			c.backoff, c.retryFor, c.stall = time.Millisecond, 200*time.Millisecond, 5*time.Second
		},
	})
}

// tree returns every file in the folder, with its content.
func tree(t *testing.T, dir string) map[string]string {
	t.Helper()
	files := map[string]string{}
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := os.ReadFile(path)
		files[path] = string(b)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

// sizeOf is how many bytes the Backup holds for these chunks.
func sizeOf(chunks ...string) (n int64) {
	for _, c := range chunks {
		_, b := chunkOf(c)
		n += int64(len(b))
	}
	return n
}

func TestRepair(t *testing.T) {
	tests := []struct {
		name string
		lost []string
		// spoil changes the Backup, or what the server answers, first.
		spoil func(t *testing.T, f *fixture, s *repairServer)
		want  Repaired
		// sent are the chunks sent, unless it's a dry run.
		sent    []string
		wantErr error
		wantLog string
		// dry is what a dry run returns, if not the same.
		dry *Repaired
	}{
		{name: "nothing is lost"},
		{
			name: "every chunk, over several pages", lost: []string{"one", "two", "three", "four", "five"},
			want: Repaired{Lost: 5, Repaired: 5, Bytes: sizeOf("one", "two", "three", "four", "five")},
			sent: []string{"one", "two", "three", "four", "five"},
		},
		{
			name: "one listed twice", lost: []string{"one", "two", "one"},
			want: Repaired{Lost: 2, Repaired: 2, Bytes: sizeOf("one", "two")}, sent: []string{"one", "two"},
		},
		{
			name: "one the Backup lacks", lost: []string{"one", "never"},
			want: Repaired{Lost: 2, Repaired: 1, Bytes: sizeOf("one"), Lacking: 1}, sent: []string{"one"},
			wantErr: ErrUnrepaired, wantLog: "the Backup can't repair a lost chunk",
		},
		{
			name: "one damaged in the Backup", lost: []string{"one", "two"},
			spoil: func(t *testing.T, f *fixture, _ *repairServer) {
				if err := os.WriteFile(f.chunkFile("two"), []byte("sealed twO"), 0o600); err != nil {
					t.Fatal(err)
				}
			},
			want: Repaired{Lost: 2, Repaired: 1, Bytes: sizeOf("one"), Lacking: 1}, sent: []string{"one"},
			wantErr: ErrUnrepaired, wantLog: errDamaged.Error(),
		},
		{
			name: "chunks without checksums", lost: []string{"one"},
			spoil: func(t *testing.T, f *fixture, _ *repairServer) {
				if err := os.RemoveAll(filepath.Join(f.dir, checksumsDir)); err != nil {
					t.Fatal(err)
				}
			},
			want: Repaired{Lost: 1, Lacking: 1}, wantErr: ErrUnrepaired, wantLog: errNoChecksum.Error(),
		},
		{
			name: "one that matches the newer of two checksums", lost: []string{"one"},
			spoil: func(t *testing.T, f *fixture, _ *repairServer) {
				name, _ := chunkOf("one")
				old := checksum{name: name, sum: [32]byte{1}}
				if err := os.WriteFile(filepath.Join(f.dir, checksumsDir, "20260101T000000Z-000001"+checksumSuffix), linesOf([]checksum{old}), 0o600); err != nil {
					t.Fatal(err)
				}
			},
			want: Repaired{Lost: 1, Repaired: 1, Bytes: sizeOf("one")}, sent: []string{"one"},
		},
		{
			name: "one that is no longer lost", lost: []string{"one", "two"},
			spoil: func(_ *testing.T, _ *fixture, s *repairServer) { s.answers["two"] = http.StatusConflict },
			want:  Repaired{Lost: 2, Repaired: 1, Bytes: sizeOf("one"), NotLost: 1}, sent: []string{"one", "two"},
			dry: &Repaired{Lost: 2, Repaired: 2, Bytes: sizeOf("one", "two")},
		},
		{
			name: "one the bucket lock holds", lost: []string{"one", "two"},
			spoil: func(_ *testing.T, _ *fixture, s *repairServer) { s.answers["two"] = http.StatusLocked },
			want:  Repaired{Lost: 2, Repaired: 1, Bytes: sizeOf("one"), Locked: 1}, sent: []string{"one", "two"},
			wantErr: ErrUnrepaired, dry: &Repaired{Lost: 2, Repaired: 2, Bytes: sizeOf("one", "two")},
		},
		{
			name: "one the Volume's key doesn't open", lost: []string{"one"},
			spoil: func(_ *testing.T, _ *fixture, s *repairServer) { s.answers["one"] = http.StatusUnprocessableEntity },
			want:  Repaired{Lost: 1, Lacking: 1}, sent: []string{"one"}, wantErr: ErrUnrepaired, wantLog: "doesn't open",
			dry: &Repaired{Lost: 1, Repaired: 1, Bytes: sizeOf("one")},
		},
		{
			name: "a server that fails for a moment", lost: []string{"one"},
			spoil: func(_ *testing.T, _ *fixture, s *repairServer) { s.failures = 2 },
			want:  Repaired{Lost: 1, Repaired: 1, Bytes: sizeOf("one")}, sent: []string{"one"},
		},
	}
	for _, tt := range tests {
		for _, dryRun := range []bool{false, true} {
			name := tt.name
			if dryRun {
				name += ", dry run"
			}
			t.Run(name, func(t *testing.T) {
				f := newFixture(t)
				f.server.save("a", 1, "one", "two", "three", "four", "five")
				f.mustRun()
				s := newRepairServer(t, tt.lost...)
				if tt.spoil != nil {
					tt.spoil(t, f, s)
				}
				before := tree(t, f.dir)
				want, wantErr, sent := tt.want, tt.wantErr, tt.sent
				if dryRun {
					sent = nil
					if tt.dry != nil {
						want, wantErr = *tt.dry, nil
					}
				}
				got, err := f.repair(s, testAdminToken, dryRun)
				if !errors.Is(err, wantErr) {
					t.Fatalf("err = %v, want %v", err, wantErr)
				}
				if got != want {
					t.Errorf("it did %+v, want %+v", got, want)
				}
				if len(s.sent) != len(sent) {
					t.Errorf("it sent %d chunks, want %d", len(s.sent), len(sent))
				}
				for _, c := range sent {
					if _, want := chunkOf(c); !bytes.Equal(s.sent[c], want) {
						t.Errorf("it sent %q for the chunk %q, want %q", s.sent[c], c, want)
					}
				}
				if !dryRun && !strings.Contains(f.log.String(), tt.wantLog) {
					t.Errorf("the log doesn't mention %q:\n%s", tt.wantLog, f.log.String())
				}
				after := tree(t, f.dir)
				if len(after) != len(before) {
					t.Errorf("the folder had %d files, and has %d", len(before), len(after))
				}
				for path, content := range before {
					if after[path] != content {
						t.Errorf("it changed %s", path)
					}
				}
			})
		}
	}
}

func TestRepairFails(t *testing.T) {
	tests := []struct {
		name    string
		token   string
		spoil   func(s *repairServer)
		wantIs  error
		wantErr string
		// sends is whether it gets as far as sending chunks.
		sends bool
	}{
		{name: "the admin token is refused", token: "wrong", wantIs: ErrAdminRefused, wantErr: "refused the admin token"},
		{name: "the Volume has another key", token: testAdminToken, spoil: func(s *repairServer) { s.key = "another" }, wantErr: "isn't the one the Backup is of"},
		{name: "the server has no such route", token: testAdminToken, spoil: func(s *repairServer) { s.Config.Handler = http.NotFoundHandler() }, wantErr: "older than this client"},
		{name: "the server keeps failing", token: testAdminToken, spoil: func(s *repairServer) { s.failures = 1 << 30 }, wantErr: "gave up"},
		{name: "a chunk keeps failing", token: testAdminToken, spoil: func(s *repairServer) { s.answers["one"] = http.StatusServiceUnavailable }, wantErr: "sending a chunk: gave up", sends: true},
		{name: "a chunk is refused for another reason", token: testAdminToken, spoil: func(s *repairServer) { s.answers["one"] = http.StatusBadRequest }, wantErr: "400", sends: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			f.server.save("a", 1, "one", "two")
			f.mustRun()
			s := newRepairServer(t, "one", "two")
			if tt.spoil != nil {
				tt.spoil(s)
			}
			_, err := f.repair(s, tt.token, false)
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) || (tt.wantIs != nil && !errors.Is(err, tt.wantIs)) {
				t.Errorf("err = %v, want one mentioning %q", err, tt.wantErr)
			}
			if errors.Is(err, ErrUnrepaired) {
				t.Errorf("err = %v, which says that it finished", err)
			}
			if !tt.sends && len(s.sent) > 0 {
				t.Errorf("it sent %d chunks", len(s.sent))
			}
		})
	}
}

// TestRepairReadsChecksumsARunReplaces has a run replace the file of
// checksums just as it's read.
func TestRepairReadsChecksumsARunReplaces(t *testing.T) {
	for _, tt := range []struct {
		name string
		// left is whether the old file is still there, emptied.
		left bool
	}{{name: "emptied, and not yet removed", left: true}, {name: "removed"}} {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			f.server.save("a", 1, "one")
			f.mustRun()
			r, err := Open(t.Context(), f.dir, f.cfg.Logger)
			if err != nil {
				t.Fatal(err)
			}
			replaced := false
			r.files = openHook{FS: r.files, before: func(name string) {
				if !strings.HasSuffix(name, checksumSuffix) || replaced {
					return
				}
				replaced = true
				old := filepath.Join(f.dir, filepath.FromSlash(name))
				if err := os.Rename(old, filepath.Join(f.dir, checksumsDir, "20990101T000000Z-000001"+checksumSuffix)); err != nil {
					t.Error(err)
				}
				if tt.left {
					if err := os.WriteFile(old, nil, 0o600); err != nil {
						t.Error(err)
					}
				}
			}}
			name, sealed := chunkOf("one")
			lost := []lostChunk{{name: name}}
			if err := r.addSums(t.Context(), lost); err != nil {
				t.Fatal(err)
			}
			if !replaced {
				t.Fatal("no file of checksums was read")
			}
			if b, err := r.sealedChunk(t.Context(), lost[0]); err != nil || !slices.Equal(b, sealed) {
				t.Errorf("the chunk is %q, %v", b, err)
			}
		})
	}
}

// TestRepairGivesUpOnChecksumsItCantOpen checks that a file of checksums
// that's always listed and never there doesn't keep a repair going for good.
func TestRepairGivesUpOnChecksumsItCantOpen(t *testing.T) {
	name, _ := chunkOf("one")
	r := &Reader{files: neverThere{fstest.MapFS{checksumsDir + "/a" + checksumSuffix: {}}}}
	if err := r.addSums(t.Context(), []lostChunk{{name: name}}); err == nil || !strings.Contains(err.Error(), "can't be opened") {
		t.Errorf("err = %v", err)
	}
}

// neverThere lists files of checksums, and says none is there when opened.
type neverThere struct{ fs.FS }

func (n neverThere) Open(name string) (fs.File, error) {
	if strings.HasSuffix(name, checksumSuffix) {
		return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrNotExist}
	}
	return n.FS.Open(name) //nolint:wrapcheck // it stands in for the FS.
}

// openHook calls before with the name of each file as it's opened.
type openHook struct {
	fs.FS
	before func(name string)
}

func (h openHook) Open(name string) (fs.File, error) {
	h.before(name)
	return h.FS.Open(name) //nolint:wrapcheck // it stands in for the FS.
}

// TestSealedChunkRefuses checks what a repair refuses to send, and that it
// doesn't read a chunk it has no checksum for.
func TestSealedChunkRefuses(t *testing.T) {
	name, sealed := chunkOf("one")
	dir, base := chunkPath(name)
	file := path.Join(chunksDir, dir, base)
	long := make([]byte, maxSealedChunk+1)
	for _, tt := range []struct {
		what    string
		content []byte
		sums    [][sha256.Size]byte
		want    error
	}{
		{what: "one without a checksum", content: sealed, want: errNoChecksum},
		{what: "one that doesn't match", content: sealed, sums: [][sha256.Size]byte{{}}, want: errDamaged},
		{what: "one that's too long, though it matches", content: long, sums: [][sha256.Size]byte{sha256.Sum256(long)}, want: errTooLong},
	} {
		r := &Reader{files: fstest.MapFS{file: {Data: tt.content}}}
		if _, err := r.sealedChunk(t.Context(), lostChunk{name: name, sums: tt.sums}); !errors.Is(err, tt.want) {
			t.Errorf("%s: %v, want %v", tt.what, err, tt.want)
		}
	}
	r := &Reader{files: fstest.MapFS{}}
	if _, err := r.sealedChunk(t.Context(), lostChunk{name: name}); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("one that isn't there: %v", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := r.sealedChunk(ctx, lostChunk{name: name}); !errors.Is(err, context.Canceled) {
		t.Errorf("when cancelled: %v", err)
	}
}

// repairOver repairs from the fixture's Backup over n, with the client's real
// timings, and returns how long it took too.
func (f *fixture) repairOver(server *url.URL, n *network) (Repaired, time.Duration, error) {
	f.t.Helper()
	r, err := Open(f.t.Context(), f.dir, f.cfg.Logger)
	if err != nil {
		f.t.Fatal(err)
	}
	f.log.Reset()
	start := time.Now()
	done, err := r.Repair(f.t.Context(), RepairConfig{Server: server, AdminToken: testAdminToken, Concurrency: 3, client: n.use})
	return done, time.Since(start), err
}

func TestRepairServerNeverReached(t *testing.T) {
	f := newFixture(t)
	f.server.save("a", 1, "one")
	f.mustRun()
	server := &url.URL{Scheme: "https", Host: "flarefs.example.com"}
	t.Run("a host that isn't found", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			f.t = t
			_, took, err := f.repairOver(server, &network{fault: during(0, forever, noSuchHost)})
			if err == nil || !strings.Contains(err.Error(), `"flarefs.example.com"`) || took != 0 {
				t.Errorf("err = %v after %v, want one naming the host at once", err, took)
			}
		})
	})
	for _, tt := range faults {
		if tt.reason == "" {
			continue
		}
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f.t = t
				_, took, err := f.repairOver(server, &network{fault: during(0, forever, tt.fault)})
				f.wantGaveUp(err, took, tt.reason)
			})
		})
	}
}

func TestRepairOutageAfterAnAnswer(t *testing.T) {
	chunks := []string{"one", "two"}
	for _, tt := range faults {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			f.server.save("a", 1, chunks...)
			f.mustRun()
			s := newRepairServer(t, chunks...)
			synctest.Test(t, func(t *testing.T) {
				f.t = t
				down := during(0, 4*time.Minute, tt.fault)
				done, _, err := f.repairOver(&url.URL{Scheme: "https", Host: "flarefs.example.com"}, &network{handler: s.serve, fault: func(n int, r *http.Request) (*http.Response, error) {
					if n == 1 {
						return nil, nil
					}
					return down(n, r)
				}})
				if err != nil || done.Repaired != len(chunks) {
					t.Errorf("repaired %+v, %v; want both chunks", done, err)
				}
				if f.warnings() != 1 {
					t.Errorf("%d warnings, want 1:\n%s", f.warnings(), f.log.String())
				}
			})
		})
	}
}
