package data

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
)

// fakeHolder holds chunks in memory, as a chunk cache would.
type fakeHolder map[[32]byte][]byte

func (f fakeHolder) Cached(_ context.Context, hash [32]byte) ([]byte, error) {
	b, ok := f[hash]
	if !ok {
		return nil, ErrNotCached
	}
	return b, nil
}

// fakeUploader records the chunks uploaded, failing those in fail.
type fakeUploader struct {
	mu       sync.Mutex
	uploaded map[[32]byte][]byte
	fail     map[[32]byte]bool
}

func (f *fakeUploader) Upload(_ context.Context, hash [32]byte, chunk []byte) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.fail[hash] {
		// As HTTPFetcher.Upload words a refusal.
		return errors.New("uploading a chunk: 403 Forbidden")
	}
	if f.uploaded == nil {
		f.uploaded = map[[32]byte][]byte{}
	}
	f.uploaded[hash] = slices.Clone(chunk)
	return nil
}

func TestHealerUploadsTheLostChunksItHolds(t *testing.T) {
	held := []byte("a chunk this Device still holds")
	failing := []byte("a chunk whose upload fails")
	notHeld := sha256.Sum256([]byte("a chunk this Device never had"))
	heldHash, failingHash := sha256.Sum256(held), sha256.Sum256(failing)
	tests := []struct {
		name   string
		hashes [][]byte
		want   map[[32]byte][]byte
	}{
		{"uploads a held chunk", [][]byte{heldHash[:]}, map[[32]byte][]byte{heldHash: held}},
		{"ignores a chunk it doesn't hold", [][]byte{notHeld[:]}, nil},
		{"ignores a bad hash", [][]byte{{1, 2, 3}}, nil},
		{"carries on past a failed upload", [][]byte{failingHash[:], notHeld[:], heldHash[:]}, map[[32]byte][]byte{heldHash: held}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			up := &fakeUploader{fail: map[[32]byte]bool{failingHash: true}}
			h := NewHealer(fakeHolder{heldHash: held, failingHash: failing}, up, nil)
			h.Heal(t.Context(), tt.hashes)
			h.Wait()
			if len(up.uploaded) != len(tt.want) {
				t.Fatalf("uploaded %d chunks, want %d", len(up.uploaded), len(tt.want))
			}
			for hash, b := range tt.want {
				if !bytes.Equal(up.uploaded[hash], b) {
					t.Errorf("uploaded %q for %x, want %q", up.uploaded[hash], hash, b)
				}
			}
		})
	}
}

func TestHealerKeepsHashesOutOfItsLog(t *testing.T) {
	failing := []byte("a chunk whose upload fails")
	hash := sha256.Sum256(failing)
	var log bytes.Buffer
	// The real one, as its error is what's logged.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusForbidden) }))
	t.Cleanup(srv.Close)
	u, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	up := HTTPFetcher{Server: u, Volume: "vol", Tokens: staticTokens("secret")}
	h := NewHealer(fakeHolder{hash: failing}, up, slog.New(slog.NewTextHandler(&log, nil)))
	h.Heal(t.Context(), [][]byte{hash[:]})
	h.Wait()
	if strings.Contains(log.String(), hex.EncodeToString(hash[:])) {
		t.Errorf("the log names the chunk:\n%s", log.String())
	}
	if !strings.Contains(log.String(), "403 Forbidden") {
		t.Errorf("the log doesn't say why the upload failed:\n%s", log.String())
	}
}

func TestHealerStopsWithItsContext(t *testing.T) {
	held := []byte("held")
	hash := sha256.Sum256(held)
	up := &fakeUploader{}
	h := NewHealer(fakeHolder{hash: held}, up, nil)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	h.Heal(ctx, [][]byte{hash[:]})
	h.Wait()
	if len(up.uploaded) != 0 {
		t.Errorf("uploaded %d chunks after the context ended", len(up.uploaded))
	}
}

func TestStoreCached(t *testing.T) {
	chunk := []byte("a cached chunk")
	hash := sha256.Sum256(chunk)
	t.Run("returns a chunk it holds", func(t *testing.T) {
		s := openStore(t, t.TempDir(), 1<<20, newFakeFetcher())
		if err := s.Put(hash, chunk); err != nil {
			t.Fatal(err)
		}
		got, err := s.Cached(t.Context(), hash)
		if err != nil || !bytes.Equal(got, chunk) {
			t.Fatalf("Cached = %q, %v", got, err)
		}
	})
	t.Run("never fetches one it doesn't hold", func(t *testing.T) {
		f := newFakeFetcher(chunk)
		s := openStore(t, t.TempDir(), 1<<20, f)
		if _, err := s.Cached(t.Context(), hash); !errors.Is(err, ErrNotCached) {
			t.Fatalf("Cached err = %v, want ErrNotCached", err)
		}
		if f.total() != 0 {
			t.Errorf("fetched %d chunks", f.total())
		}
	})
	t.Run("drops a damaged copy", func(t *testing.T) {
		s := openStore(t, t.TempDir(), 1<<20, newFakeFetcher())
		if err := s.Put(hash, chunk); err != nil {
			t.Fatal(err)
		}
		k, err := s.key()
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(s.path(k.name(hash)), []byte("damaged"), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := s.Cached(t.Context(), hash); !errors.Is(err, ErrNotCached) {
			t.Fatalf("Cached err = %v, want ErrNotCached", err)
		}
		if s.Has(hash) {
			t.Error("the damaged copy is still cached")
		}
	})
	t.Run("drops a copy that opens but holds other content", func(t *testing.T) {
		s := openStore(t, t.TempDir(), 1<<20, newFakeFetcher())
		// Put takes the caller's word for the hash.
		if err := s.Put(hash, []byte("other content!")); err != nil {
			t.Fatal(err)
		}
		if !s.Has(hash) {
			t.Fatal("the wrong copy isn't cached")
		}
		if got, err := s.Cached(t.Context(), hash); !errors.Is(err, ErrNotCached) {
			t.Fatalf("Cached = %q, %v, want ErrNotCached", got, err)
		}
		if s.Has(hash) {
			t.Error("the wrong copy is still cached")
		}
	})
	t.Run("forgets a copy removed behind its back", func(t *testing.T) {
		s := openStore(t, t.TempDir(), 1<<20, newFakeFetcher())
		if err := s.Put(hash, chunk); err != nil {
			t.Fatal(err)
		}
		k, err := s.key()
		if err != nil {
			t.Fatal(err)
		}
		if err := os.Remove(s.path(k.name(hash))); err != nil {
			t.Fatal(err)
		}
		if _, err := s.Cached(t.Context(), hash); !errors.Is(err, ErrNotCached) {
			t.Fatalf("Cached err = %v, want ErrNotCached", err)
		}
		if s.Has(hash) {
			t.Error("the removed copy is still cached")
		}
	})
}
