//go:build !windows

package credential

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestFileStore(t *testing.T) {
	path := filepath.Join(t.TempDir(), "flarefs", "credentials.json")
	s := FileStore{Path: path}
	const a, b = "https://a.example.com", "https://b.example.com"

	if _, err := s.Get(a); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Get with no file = %v, want ErrNotFound", err)
	}
	if err := s.Delete(a); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Delete with no file = %v, want ErrNotFound", err)
	}
	steps := []struct {
		name string
		do   func() error
		want map[string]string
	}{
		{"store one", func() error { return s.Set(a, "token-a") }, map[string]string{a: "token-a"}},
		{"store another", func() error { return s.Set(b, "token-b") }, map[string]string{a: "token-a", b: "token-b"}},
		{"replace one", func() error { return s.Set(a, "token-a2") }, map[string]string{a: "token-a2", b: "token-b"}},
		{"remove one", func() error { return s.Delete(b) }, map[string]string{a: "token-a2"}},
	}
	for _, st := range steps {
		t.Run(st.name, func(t *testing.T) {
			if err := st.do(); err != nil {
				t.Fatal(err)
			}
			for server, want := range st.want {
				if got, err := s.Get(server); err != nil || got != want {
					t.Errorf("Get(%s) = %q, %v, want %q", server, got, err, want)
				}
			}
			for _, server := range []string{a, b} {
				if _, ok := st.want[server]; !ok {
					if _, err := s.Get(server); !errors.Is(err, ErrNotFound) {
						t.Errorf("Get(%s) = %v, want ErrNotFound", server, err)
					}
				}
			}
			info, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			if info.Mode().Perm() != 0o600 {
				t.Errorf("mode = %v, want 0600", info.Mode().Perm())
			}
			dir, err := os.Stat(filepath.Dir(path))
			if err != nil {
				t.Fatal(err)
			}
			if dir.Mode().Perm() != 0o700 {
				t.Errorf("folder mode = %v, want 0700", dir.Mode().Perm())
			}
		})
	}
}

func TestFileStoreRefuses(t *testing.T) {
	tests := []struct {
		name    string
		content string
		mode    os.FileMode
		wantErr string
	}{
		{"readable by others", "{}", 0o644, "chmod 600"},
		{"not an object", "[]", 0o600, "isn't a JSON object of strings"},
		{"a value that isn't a string", `{"https://a.example.com": 1}`, 0o600, "isn't a JSON object of strings"},
		{"two values", "{} {}", 0o600, "more after its JSON object"},
		{"a stray bracket after the object", `{"https://a.example.com": "token"}]`, 0o600, "more after its JSON object"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "credentials.json")
			if err := os.WriteFile(path, []byte(tt.content), tt.mode); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(path, tt.mode); err != nil {
				t.Fatal(err)
			}
			_, err := FileStore{Path: path}.Get("https://a.example.com")
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("Get = %v, want an error containing %q", err, tt.wantErr)
			}
		})
	}
}

// TestFileStoreConcurrentSets checks that Sets at once each keep their
// credential, as each holds the lock from its read to its write.
func TestFileStoreConcurrentSets(t *testing.T) {
	s := FileStore{Path: filepath.Join(t.TempDir(), "credentials.json")}
	const n = 20
	var wg sync.WaitGroup
	errs := make(chan error, n)
	for i := range n {
		wg.Go(func() {
			// Each through its own open of the lock file, as separate
			// processes would.
			errs <- s.Set(fmt.Sprintf("https://%d.example.com", i), fmt.Sprintf("token-%d", i))
		})
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	creds, err := s.read()
	if err != nil {
		t.Fatal(err)
	}
	if len(creds) != n {
		t.Errorf("%d credentials kept of %d set at once", len(creds), n)
	}
}

func TestFileStoreReplace(t *testing.T) {
	s := FileStore{Path: filepath.Join(t.TempDir(), "flarefs", "credentials.json")}
	testReplace(t, s, "https://flarefs.example.com")
}

func TestFileStoreConcurrentReplaces(t *testing.T) {
	s := FileStore{Path: filepath.Join(t.TempDir(), "credentials.json")}
	testConcurrentReplaces(t, s, "https://flarefs.example.com", 20)
}

func TestFileStoreRenew(t *testing.T) {
	s := FileStore{Path: filepath.Join(t.TempDir(), "flarefs", "credentials.json")}
	testRenew(t, s, "https://flarefs.example.com")
}

func TestFileStoreConcurrentRenewals(t *testing.T) {
	s := FileStore{Path: filepath.Join(t.TempDir(), "credentials.json")}
	testConcurrentRenewals(t, s, "https://flarefs.example.com", 20)
}

func TestFileStoreRenewWaitGivesUp(t *testing.T) {
	path := filepath.Join(t.TempDir(), "credentials.json")
	testRenewWaitGivesUp(t, FileStore{Path: path}, FileStore{Path: path}, "https://flarefs.example.com")
}

func TestFileStoreRenewHoldsOnlyItsServer(t *testing.T) {
	path := filepath.Join(t.TempDir(), "credentials.json")
	testRenewHoldsOnlyItsServer(t, FileStore{Path: path}, FileStore{Path: path}, "https://a.example.com", "https://b.example.com")
}

func TestFileStoreRemove(t *testing.T) {
	s := FileStore{Path: filepath.Join(t.TempDir(), "flarefs", "credentials.json")}
	testRemove(t, s, "https://flarefs.example.com")
}

// TestFileStoreRemoveNothing checks that a Remove with nothing stored makes
// no folder.
func TestFileStoreRemoveNothing(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "flarefs")
	err := FileStore{Path: filepath.Join(dir, "credentials.json")}.Remove(t.Context(), "https://flarefs.example.com", func(string) {})
	if !errors.Is(err, ErrNotFound) {
		t.Errorf("Remove = %v, want ErrNotFound", err)
	}
	if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the folder after Remove: %v, want none", err)
	}
}

func TestFileStoreRemoveTakesTurns(t *testing.T) {
	path := filepath.Join(t.TempDir(), "credentials.json")
	testRemoveTakesTurns(t, FileStore{Path: path}, FileStore{Path: path}, "https://a.example.com", "https://b.example.com")
}
