package oauth

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/andrewheberle/flarefs/client/internal/oauth/oauthtest"
)

// memStore is a Store in memory, which can be made to fail.
type memStore struct {
	mu    sync.Mutex
	value string
	fail  error
	sets  int
	// onGet, if set, is called with the number of each Get before it
	// reads the value, as another process would change it.
	onGet func(m *memStore, n int)
	gets  int
	// lock stands for the lock processes renewing the sign-in take.
	lock sync.Mutex
}

func (m *memStore) Get() (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.gets++
	if m.onGet != nil {
		m.onGet(m, m.gets)
	}
	if m.value == "" {
		return "", ErrNotStored
	}
	return m.value, nil
}

func (m *memStore) Renew(_ context.Context, renew func(string) (string, error)) error {
	m.lock.Lock()
	defer m.lock.Unlock()
	v, err := m.Get()
	if err != nil {
		return err
	}
	next, err := renew(v)
	if err != nil || next == v {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.fail != nil {
		return m.fail
	}
	m.value = next
	m.sets++
	return nil
}

// set stores v, as another process would.
func (m *memStore) set(v string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.value = v
}

func (m *memStore) stored(t *testing.T) Credential {
	t.Helper()
	m.mu.Lock()
	defer m.mu.Unlock()
	c, err := Decode(m.value)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// newTestSource returns a Source whose access token expires in expiresIn,
// with its refresh token live at f, and the clock now.
func newTestSource(t *testing.T, f *oauthtest.Server, expiresIn time.Duration, opts SourceOptions) (*Source, *memStore, time.Time) {
	t.Helper()
	now := time.Date(2026, 12, 12, 12, 0, 0, 0, time.UTC)
	f.Grant("refresh-0", "device")
	c := Credential{ClientID: oauthtest.ClientID, TokenEndpoint: f.URL + "/token", Resource: f.URL + "/v1",
		AccessToken: "access-0", RefreshToken: "refresh-0", Expiry: now.Add(expiresIn)}
	store := &memStore{value: c.Encode()}
	s := NewSource(c, store, opts)
	s.now = func() time.Time { return now }
	return s, store, now
}

func TestSourceToken(t *testing.T) {
	tests := []struct {
		name      string
		expiresIn time.Duration
		renews    bool
	}{
		{name: "fresh", expiresIn: time.Hour},
		{name: "within the margin", expiresIn: RefreshMargin - time.Second, renews: true},
		{name: "expired", expiresIn: -time.Minute, renews: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := oauthtest.NewServer(t)
			s, store, _ := newTestSource(t, f, tt.expiresIn, SourceOptions{})
			got, err := s.Token(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			if !tt.renews {
				if got != "access-0" || f.Refreshes() != 0 {
					t.Errorf("Token = %q after %d refreshes, want access-0 and none", got, f.Refreshes())
				}
				return
			}
			if got == "access-0" || f.Refreshes() != 1 {
				t.Errorf("Token = %q after %d refreshes, want a new token after one", got, f.Refreshes())
			}
			// The renewed credential is stored, refresh token and all,
			// before its access token is handed out.
			if c := store.stored(t); c.AccessToken != got || c.RefreshToken == "refresh-0" {
				t.Errorf("stored %+v, want the renewed credential", c)
			}
		})
	}
}

func TestSourceRefreshAfterRefusal(t *testing.T) {
	f := oauthtest.NewServer(t)
	s, _, _ := newTestSource(t, f, time.Hour, SourceOptions{})
	got, err := s.Refresh(t.Context(), "access-0")
	if err != nil {
		t.Fatal(err)
	}
	if got == "access-0" || f.Refreshes() != 1 {
		t.Fatalf("Refresh = %q after %d refreshes, want a new token after one", got, f.Refreshes())
	}
	// Another request refused with the old token takes the renewed one,
	// without renewing again.
	again, err := s.Refresh(t.Context(), "access-0")
	if err != nil || again != got || f.Refreshes() != 1 {
		t.Errorf("Refresh again = %q, %v after %d refreshes, want %q after one", again, err, f.Refreshes(), got)
	}
}

func TestSourceStoresBeforeUse(t *testing.T) {
	f := oauthtest.NewServer(t)
	s, store, _ := newTestSource(t, f, 0, SourceOptions{})
	store.fail = errors.New("the disk is full")
	if got, err := s.Token(t.Context()); err == nil {
		t.Fatalf("Token = %q, want an error while the renewed credential can't be stored", got)
	}
	// The renewed refresh token isn't lost: it's stored at the next call,
	// without renewing again.
	store.fail = nil
	got, err := s.Token(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if f.Refreshes() != 1 || store.stored(t).AccessToken != got {
		t.Errorf("after %d refreshes, stored %+v, handed out %q", f.Refreshes(), store.stored(t), got)
	}
}

func TestSourceTooLongToStore(t *testing.T) {
	f := oauthtest.NewServer(t)
	s, _, _ := newTestSource(t, f, 0, SourceOptions{MaxLength: 10})
	if _, err := s.Token(t.Context()); err == nil || !strings.Contains(err.Error(), "can be stored") {
		t.Errorf("Token = %v, want it refused as too long to store", err)
	}
}

func TestSourceRefused(t *testing.T) {
	tests := []struct {
		name      string
		errors    []string
		refused   bool
		refreshes int
	}{
		{name: "invalid_grant", errors: []string{"invalid_grant"}, refused: true, refreshes: 1},
		{name: "access_denied twice", errors: []string{"access_denied", "access_denied"}, refused: true, refreshes: 2},
		// A refusal can be a race with another refresh of the Grant, which
		// the provider rotated its token for (ADR 0034).
		{name: "access_denied once", errors: []string{"access_denied"}, refreshes: 2},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := oauthtest.NewServer(t)
			f.FailRefreshes(tt.errors...)
			var calls []error
			s, _, _ := newTestSource(t, f, 0, SourceOptions{OnRefused: func(err error) { calls = append(calls, err) }})
			_, err := s.Token(t.Context())
			if f.Refreshes() != tt.refreshes {
				t.Errorf("%d refreshes, want %d", f.Refreshes(), tt.refreshes)
			}
			if !tt.refused {
				if err != nil || len(calls) != 0 {
					t.Errorf("Token = %v, OnRefused called %d times; want a token", err, len(calls))
				}
				return
			}
			if !errors.Is(err, ErrRefused) || len(calls) != 1 || !errors.Is(calls[0], ErrRefused) {
				t.Fatalf("Token = %v, OnRefused got %v; want ErrRefused once", err, calls)
			}
			// It stays refused, without asking again.
			if _, err := s.Refresh(t.Context(), "access-0"); !errors.Is(err, ErrRefused) || f.Refreshes() != tt.refreshes || len(calls) != 1 {
				t.Errorf("Refresh = %v after %d refreshes, want ErrRefused with no more", err, f.Refreshes())
			}
		})
	}
}

func TestSourceTransientFailure(t *testing.T) {
	tests := []struct {
		name      string
		expiresIn time.Duration
		errors    []string
		wantOld   bool
	}{
		{name: "down, while the token lasts", expiresIn: time.Minute, errors: []string{"500"}, wantOld: true},
		{name: "unavailable, while the token lasts", expiresIn: time.Minute, errors: []string{"temporarily_unavailable"}, wantOld: true},
		{name: "down, once it's expired", expiresIn: -time.Minute, errors: []string{"500"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := oauthtest.NewServer(t)
			f.FailRefreshes(tt.errors...)
			s, _, _ := newTestSource(t, f, tt.expiresIn, SourceOptions{})
			got, err := s.Token(t.Context())
			if errors.Is(err, ErrRefused) {
				t.Fatalf("Token = %v, want a failure that may pass", err)
			}
			if tt.wantOld != (err == nil && got == "access-0") {
				t.Errorf("Token = %q, %v; want the old token: %v", got, err, tt.wantOld)
			}
			// It tries again at the next call.
			if got, err := s.Token(t.Context()); err != nil || got == "access-0" {
				t.Errorf("Token after the server's back = %q, %v, want a new token", got, err)
			}
		})
	}
}

func TestSourceTakesUpAnotherRenewal(t *testing.T) {
	f := oauthtest.NewServer(t)
	s, store, now := newTestSource(t, f, 0, SourceOptions{})
	// Another mount of the server renewed the sign-in, spending refresh-0.
	f.Grant("refresh-other", "device")
	c := store.stored(t)
	c.AccessToken, c.RefreshToken, c.Expiry = "access-other", "refresh-other", now.Add(time.Hour)
	store.value = c.Encode()
	got, err := s.Token(t.Context())
	if err != nil || got != "access-other" || f.Refreshes() != 0 {
		t.Errorf("Token = %q, %v after %d refreshes, want access-other after none", got, err, f.Refreshes())
	}
}

func TestSourceTakesUpAnotherRenewalAfterRefusal(t *testing.T) {
	f := oauthtest.NewServer(t)
	s, store, now := newTestSource(t, f, time.Hour, SourceOptions{})
	// Another mount spent refresh-0 between this one reading the store and
	// using it; it stored what replaced it, which is near expiry.
	f.Spend("refresh-0")
	f.Grant("refresh-other", "device")
	c := Credential{ClientID: oauthtest.ClientID, TokenEndpoint: f.URL + "/token", Resource: f.URL + "/v1",
		AccessToken: "access-0", RefreshToken: "refresh-other", Expiry: now}
	store.value = c.Encode()
	got, err := s.Refresh(t.Context(), "access-0")
	if err != nil || got == "access-0" {
		t.Fatalf("Refresh = %q, %v, want a new token", got, err)
	}
	if f.Refreshes() != 1 || store.stored(t).AccessToken != got {
		t.Errorf("after %d refreshes, stored %+v", f.Refreshes(), store.stored(t))
	}
}

func TestSourceAfterLoginOrLogout(t *testing.T) {
	// Another process changes the store before this Source renews. It
	// can't between the renewal and its write, which take the store's
	// lock.
	newer := func(f *oauthtest.Server, now time.Time) string {
		return Credential{ClientID: oauthtest.ClientID, TokenEndpoint: f.URL + "/token", Resource: f.URL + "/v1",
			AccessToken: "access-new", RefreshToken: "refresh-new", Expiry: now.Add(time.Hour)}.Encode()
	}
	// A sign-in through another command line client the server registers.
	anotherClient := func(f *oauthtest.Server, now time.Time) string {
		return Credential{ClientID: "another-cli", TokenEndpoint: f.URL + "/token", Resource: f.URL + "/v1",
			AccessToken: "access-other", RefreshToken: "refresh-other", Expiry: now.Add(time.Hour)}.Encode()
	}
	none := func(*oauthtest.Server, time.Time) string { return "" }
	tests := []struct {
		name string
		// stored is what the other process leaves in the store: "" for
		// none, or a value from newer.
		stored  func(f *oauthtest.Server, now time.Time) string
		want    string
		refused bool
	}{
		{name: "logout before the renewal", stored: none, refused: true},
		{name: "login with a token before the renewal",
			stored: func(*oauthtest.Server, time.Time) string { return "a-shared-token-of-at-least-32-characters" }, refused: true},
		{name: "login before the renewal", stored: newer, want: "access-new"},
		{name: "login through another client before the renewal", stored: anotherClient, want: "access-other"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := oauthtest.NewServer(t)
			var refusals int
			s, store, now := newTestSource(t, f, 0, SourceOptions{OnRefused: func(error) { refusals++ }})
			after := tt.stored(f, now)
			store.onGet = func(m *memStore, n int) {
				if n == 1 {
					m.value = after
				}
			}
			got, err := s.Token(t.Context())
			if tt.refused {
				if !errors.Is(err, ErrRefused) || refusals != 1 {
					t.Errorf("Token = %q, %v with %d refusals, want ErrRefused once", got, err, refusals)
				}
			} else if err != nil || got != tt.want {
				t.Errorf("Token = %q, %v, want %q", got, err, tt.want)
			}
			// What the other process stored is left as it is.
			if store.value != after || store.sets != 0 {
				t.Errorf("after %d sets the store holds %q, want %q", store.sets, store.value, after)
			}
		})
	}
}

func TestSourceStoresOverAnotherEncoding(t *testing.T) {
	// The credential the Source started from, stored with other spacing:
	// it isn't a change, so the renewal replaces it.
	f := oauthtest.NewServer(t)
	s, store, _ := newTestSource(t, f, 0, SourceOptions{})
	store.value += "\n"
	got, err := s.Token(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if c := store.stored(t); c.AccessToken != got || store.sets != 1 {
		t.Errorf("after %d sets, stored %+v, handed out %q", store.sets, c, got)
	}
}

func TestSourceWaitGivesUp(t *testing.T) {
	f := oauthtest.NewServer(t)
	s, _, _ := newTestSource(t, f, time.Hour, SourceOptions{})
	// Another caller holds the Source, as while renewing.
	if err := s.lock(t.Context()); err != nil {
		t.Fatal(err)
	}
	defer s.unlock()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Millisecond)
	defer cancel()
	if got, err := s.Token(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("Token = %q, %v, want it to give up when its context ends", got, err)
	}
	if got, err := s.Refresh(ctx, "access-0"); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("Refresh = %q, %v, want it to give up when its context ends", got, err)
	}
}

// TestSourceCheckStored checks that a refused Source goes on with another
// sign-in once one is stored, and only then.
func TestSourceCheckStored(t *testing.T) {
	f := oauthtest.NewServer(t)
	f.FailRefreshes("invalid_grant")
	calls := 0
	s, store, now := newTestSource(t, f, 0, SourceOptions{OnRefused: func(error) { calls++ }})
	ctx := t.Context()
	if ok, err := s.CheckStored(ctx); !ok || err != nil {
		t.Errorf("CheckStored before a refusal = %t, %v; want true", ok, err)
	}
	if _, err := s.Token(ctx); !errors.Is(err, ErrRefused) {
		t.Fatalf("Token = %v, want ErrRefused", err)
	}
	signIn := func(refresh string, expires time.Duration) {
		t.Helper()
		f.Grant(refresh, "device")
		store.set(Credential{ClientID: oauthtest.ClientID, TokenEndpoint: f.URL + "/token", Resource: f.URL + "/v1",
			AccessToken: "access-of-" + refresh, RefreshToken: refresh, Expiry: now.Add(expires)}.Encode())
	}

	refused := store.value
	for _, tt := range []struct{ name, stored string }{
		{"the sign-in refused", refused},
		{"none", ""},
		{"a shared token", "0123456789abcdef"},
		{"a damaged sign-in", refused[:len(refused)/2]},
	} {
		store.set(tt.stored)
		if ok, _ := s.CheckStored(ctx); ok {
			t.Errorf("CheckStored with %s stored = true, want false", tt.name)
		}
	}
	if _, err := s.Token(ctx); !errors.Is(err, ErrRefused) || f.Refreshes() != 1 {
		t.Errorf("Token = %v after %d refreshes, want ErrRefused after one", err, f.Refreshes())
	}

	signIn("refresh-new", time.Hour)
	// Nothing but CheckStored looks.
	if _, err := s.Token(ctx); !errors.Is(err, ErrRefused) {
		t.Errorf("Token with another sign-in stored = %v, want ErrRefused", err)
	}
	if ok, err := s.CheckStored(ctx); !ok || err != nil {
		t.Fatalf("CheckStored with another sign-in stored = %t, %v; want true", ok, err)
	}
	if got, err := s.Token(ctx); got != "access-of-refresh-new" || err != nil {
		t.Errorf("Token = %q, %v; want the new sign-in's", got, err)
	}
	if calls != 1 {
		t.Errorf("OnRefused called %d times, want once", calls)
	}

	// A sign-in that hasn't been refused gives way to another only when
	// TakeUpStored looks.
	if ok, err := s.TakeUpStored(ctx); ok || err != nil {
		t.Errorf("TakeUpStored with nothing new stored = %t, %v; want false", ok, err)
	}
	signIn("refresh-newer", 0)
	if ok, err := s.CheckStored(ctx); !ok || err != nil {
		t.Fatalf("CheckStored = %t, %v; want true", ok, err)
	}
	if got, err := s.Token(ctx); got != "access-of-refresh-new" || err != nil {
		t.Errorf("Token = %q, %v; want the sign-in it had", got, err)
	}
	if ok, err := s.TakeUpStored(ctx); !ok || err != nil {
		t.Fatalf("TakeUpStored with another sign-in stored = %t, %v; want true", ok, err)
	}

	// A second refusal is told of too.
	f.FailRefreshes("invalid_grant")
	if _, err := s.Token(ctx); !errors.Is(err, ErrRefused) || calls != 2 {
		t.Errorf("Token = %v with OnRefused called %d times, want ErrRefused and twice", err, calls)
	}
}
