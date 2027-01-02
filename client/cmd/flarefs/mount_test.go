package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"math"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/andrewheberle/flarefs/client/internal/credential"
	"github.com/andrewheberle/flarefs/client/internal/data"
	"github.com/andrewheberle/flarefs/client/internal/device"
	flarefsv1 "github.com/andrewheberle/flarefs/client/internal/gen/flarefs/v1"
	"github.com/andrewheberle/flarefs/client/internal/metrics"
	"github.com/andrewheberle/flarefs/client/internal/oauth"
	"github.com/andrewheberle/flarefs/client/internal/otlptest"
	"github.com/andrewheberle/flarefs/client/internal/session"
	"github.com/andrewheberle/flarefs/client/internal/tracing"
	"github.com/andrewheberle/flarefs/client/internal/vfs"
	"github.com/andrewheberle/flarefs/client/internal/volume"
	"github.com/andrewheberle/iecbyte"
	"google.golang.org/protobuf/proto"
)

// testState is the state folder of environments that don't set their own, so
// tests that aren't about the Device's ID share one.
var testState string

func TestMain(m *testing.M) {
	os.Exit(func() int {
		var err error
		if testState, err = os.MkdirTemp("", "flarefs-test-state-"); err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		defer func() { _ = os.RemoveAll(testState) }()
		return m.Run()
	}())
}

// testAccess is the access token of the sign-in fakeEnv stores.
const testAccess = "access-token-0123456789abcdef0123456789"

// everyServer is a credential store holding one sign-in for every server.
type everyServer struct{ value string }

func (e everyServer) Get(string) (string, error) { return e.value, nil }

func (everyServer) Set(string, string) error { return nil }

func (e everyServer) Replace(_, old, _ string) error {
	if old != e.value {
		return credential.ErrChanged
	}
	return nil
}

// Renew renews nothing: what renew returns isn't kept.
func (e everyServer) Renew(_ context.Context, _ string, renew func(string) (string, error)) error {
	_, err := renew(e.value)
	return err
}

// Remove revokes the sign-in, and keeps it.
func (e everyServer) Remove(_ context.Context, _ string, revoke func(string)) error {
	revoke(e.value)
	return nil
}

// signedIn returns a store holding a sign-in for every server, live for a
// day, so a command uses its access token without renewing it.
func signedIn() credentialStore {
	c := oauth.Credential{ClientID: "cli", TokenEndpoint: "https://flarefs.example.com/oauth/token", Resource: "https://flarefs.example.com/v1",
		AccessToken: testAccess, RefreshToken: "refresh-token", Expiry: time.Now().Add(24 * time.Hour)}
	return everyServer{value: c.Encode()}
}

// fakeEnv returns an environment with no config file, and with a sign-in
// stored for every server if signIn is set, or nothing stored otherwise.
func fakeEnv(signIn bool, stderr *bytes.Buffer) environment {
	store := func(string) credentialStore { return memStore{} }
	if signIn {
		store = func(string) credentialStore { return signedIn() }
	}
	return environment{
		getenv:       func(string) string { return "" },
		readFile:     func(string) ([]byte, error) { return nil, fs.ErrNotExist },
		userCacheDir: func() (string, error) { return "/home/u/.cache", nil },
		// No config file.
		userConfigDir: func() (string, error) { return filepath.Join(os.TempDir(), "flarefs-no-such-config"), nil },
		stateDir:      func() (string, error) { return testState, nil },
		credentials:   store,
		openBrowser:   func(context.Context, string) error { return errors.New("no browser") },
		hostname:      func() (string, error) { return "test-host", nil },
		newDialer:     func(mountConfig) session.Dialer { return &helloDialer{} },
		newFetcher:    func(mountConfig, func(bool), data.PassSource, *slog.Logger) chunkClient { return noFetcher{} },
		serve: func(context.Context, mountConfig, *volume.Volume, *slog.Logger, opObserver) error {
			return errNotImplemented
		},
		stderr: stderr,
	}
}

// noFetcher has no chunks, and takes none.
type noFetcher struct{}

func (noFetcher) Fetch(context.Context, [32]byte) ([]byte, error) { return nil, data.ErrNoChunk }

func (noFetcher) Upload(context.Context, [32]byte, []byte) error { return errors.New("no uploads") }

// helloDialer's connections answer Hello, and record the machine name and
// device ID. They answer with a cache key, as a server since ADR 0024
// does, unless noCacheKey is set.
type helloDialer struct {
	err        error
	noCacheKey bool
	// down is how many dials fail, as an unreachable server's do, before
	// the server answers.
	down    atomic.Int32
	machine atomic.Value
	device  atomic.Value
	// settings are the Device settings each Hello is answered with.
	settings *flarefsv1.DeviceSettings
	// incarnation is the Volume's Incarnation, a string, if it's set.
	incarnation atomic.Value
	// seq, if set, is the seq of the Volume's latest change, which each
	// Hello is answered with (ADR 0048).
	seq *uint64
	// since is what the last Hello asked to catch up from: its since_seq
	// and Incarnation, or "none".
	since atomic.Value
	// resume is the Session the last Hello offered to resume, or "".
	resume atomic.Value
	// file, if set, is the content of the one file in the Volume's root, as
	// one chunk, which listings and reads are answered with.
	file string
	// ttl, if set, is how long after it each Hello and Renew says the sign-in
	// expires. Every call after that but a Renew is refused.
	ttl time.Duration
}

func (d *helloDialer) Dial(context.Context) (session.Transport, error) {
	if d.err != nil {
		return nil, d.err
	}
	if d.down.Add(-1) >= 0 {
		return nil, errors.New("dial tcp: connect: network is unreachable")
	}
	return &helloTransport{d: d, replies: make(chan []byte, 1), closed: make(chan struct{})}, nil
}

type helloTransport struct {
	d       *helloDialer
	replies chan []byte
	closed  chan struct{}
	once    sync.Once
	// expires is when the sign-in does, if the dialer has a ttl.
	expires time.Time
}

func (t *helloTransport) Read(ctx context.Context) ([]byte, error) {
	select {
	case b := <-t.replies:
		return b, nil
	case <-t.closed:
		return nil, errors.New("closed")
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// Write refuses a message once the connection is closed, as a real one
// does, rather than answering it: a reply to a message sent after the drop
// would let a call succeed on a connection that has gone.
func (t *helloTransport) Write(_ context.Context, b []byte) error {
	if t.isClosed() {
		return errors.New("closed")
	}
	var m flarefsv1.ClientMessage
	if err := proto.Unmarshal(b, &m); err != nil {
		return err
	}
	if h := m.GetHello(); h != nil {
		t.d.machine.Store(h.GetMachine())
		t.d.device.Store(h.GetDeviceId())
		since := "none"
		if h.SinceSeq != nil {
			since = fmt.Sprintf("%d %s", h.GetSinceSeq(), h.GetIncarnation())
		}
		t.d.since.Store(since)
		t.d.resume.Store(h.GetResume().GetSession())
	}
	reply := t.d.answerFile(&m)
	if m.GetHello() == nil && !t.expires.IsZero() && !time.Now().Before(t.expires) {
		reply = &flarefsv1.Reply{Id: m.GetId(), Result: &flarefsv1.Reply_Error{Error: &flarefsv1.Error{Code: flarefsv1.Code_CODE_SIGN_IN_EXPIRED}}}
	}
	if m.GetRenew() != nil && t.d.ttl != 0 {
		reply = &flarefsv1.Reply{Id: m.GetId(), Result: &flarefsv1.Reply_Renew{Renew: &flarefsv1.RenewResult{ExpiresMs: t.extend()}}}
	}
	if reply != nil {
		b, err := proto.Marshal(&flarefsv1.ServerMessage{Kind: &flarefsv1.ServerMessage_Reply{Reply: reply}})
		if err != nil {
			return err
		}
		t.replies <- b
		return nil
	}
	result := &flarefsv1.HelloResult{Session: "s1", VolumeLabel: "Home", ResumeSecret: []byte("secret"), DeviceSettings: t.d.settings, Seq: t.d.seq}
	if i, ok := t.d.incarnation.Load().(string); ok {
		result.Incarnation = []byte(i)
	}
	if t.d.ttl != 0 {
		result.ExpiresMs = t.extend()
	}
	if !t.d.noCacheKey {
		result.CacheKey = bytes.Repeat([]byte{7}, session.CacheKeyLength)
	}
	hello, err := proto.Marshal(&flarefsv1.ServerMessage{Kind: &flarefsv1.ServerMessage_Reply{Reply: &flarefsv1.Reply{
		Id:     m.GetId(),
		Result: &flarefsv1.Reply_Hello{Hello: result},
	}}})
	if err != nil {
		return err
	}
	t.replies <- hello
	return nil
}

// extend has the sign-in last the dialer's ttl from now, and returns when it
// then expires, for the answer.
func (t *helloTransport) extend() *uint64 {
	t.expires = time.Now().Add(t.d.ttl)
	ms := uint64(t.expires.UnixMilli())
	return &ms
}

// answerFile answers a listing or a read of the Volume's one file, and
// returns nil for any other message, or if there's no file.
func (d *helloDialer) answerFile(m *flarefsv1.ClientMessage) *flarefsv1.Reply {
	if d.file == "" {
		return nil
	}
	switch m.GetCall().(type) {
	case *flarefsv1.ClientMessage_ReadDir:
		return &flarefsv1.Reply{Id: m.GetId(), Result: &flarefsv1.Reply_ReadDir{ReadDir: &flarefsv1.ReadDirResult{Entries: []*flarefsv1.Entry{
			{Id: 2, Parent: vfs.RootID, Name: "a.txt", Kind: flarefsv1.Kind_KIND_FILE, Size: uint64(len(d.file)), Generation: 1},
		}}}}
	case *flarefsv1.ClientMessage_GetExtents:
		hash := sha256.Sum256([]byte(d.file))
		return &flarefsv1.Reply{Id: m.GetId(), Result: &flarefsv1.Reply_GetExtents{GetExtents: &flarefsv1.GetExtentsResult{
			Generation: 1, Size: uint64(len(d.file)), Extents: []*flarefsv1.Extent{{Sha256: hash[:], Length: uint32(len(d.file))}},
		}}}
	default:
		return nil
	}
}

// isClosed is whether Close has been called.
func (t *helloTransport) isClosed() bool {
	select {
	case <-t.closed:
		return true
	default:
		return false
	}
}

func (t *helloTransport) Ping(context.Context) error { return nil }

func (t *helloTransport) Close() error {
	t.once.Do(func() { close(t.closed) })
	return nil
}

func defaultFlags() mountFlags {
	return mountFlags{logLevel: "info", reconnectTimeout: defaultReconnectTimeout, cacheSize: iecbyte.NewFlag(defaultCacheSize), metricsPath: defaultMetricsPath, exemplarLabel: metrics.DefaultExemplarLabel}
}

func TestNewMountConfig(t *testing.T) {
	validArgs := []string{"https://flarefs.example.com", "home", "/mnt/flarefs"}

	tests := []struct {
		name  string
		args  []string
		flags func(*mountFlags)
		// signIn is whether a sign-in is stored.
		signIn  bool
		check   func(*testing.T, mountConfig)
		wantErr string
	}{
		{
			name:   "the stored sign-in, with defaults",
			args:   validArgs,
			signIn: true,
			check: func(t *testing.T, c mountConfig) {
				t.Helper()
				if c.signIn == nil || c.signIn.cred.AccessToken != testAccess || c.service != nil {
					t.Errorf("sign-in %+v, service key %+v; want the stored sign-in", c.signIn, c.service)
				}
				if want := filepath.Join("/home/u/.cache", "flarefs"); c.cacheDir != want {
					t.Errorf("cacheDir = %q, want %q", c.cacheDir, want)
				}
				if c.logLevel != slog.LevelInfo {
					t.Errorf("logLevel = %v, want info", c.logLevel)
				}
				if c.cacheSize != 10<<30 {
					t.Errorf("cacheSize = %d, want 10Gi", c.cacheSize)
				}
				if c.reconnectTimeout != 30*time.Second {
					t.Errorf("reconnectTimeout = %v, want 30s", c.reconnectTimeout)
				}
				if c.server.String() != "https://flarefs.example.com" || c.volume != "home" || c.mountpoint != "/mnt/flarefs" {
					t.Errorf("got %v %q %q", c.server, c.volume, c.mountpoint)
				}
				if c.uncName != "home" {
					t.Errorf("uncName = %q, want the volume ID", c.uncName)
				}
				if c.trace != nil {
					t.Errorf("trace = %+v, want tracing off", *c.trace)
				}
				if c.metricsAddr != "" || c.metricsPath != "/metrics" {
					t.Errorf("metrics at %q%q, want none, at /metrics", c.metricsAddr, c.metricsPath)
				}
				if c.exemplarLabel != "trace_id" {
					t.Errorf("exemplarLabel = %q, want trace_id", c.exemplarLabel)
				}
			},
		},
		{
			name:    "no sign-in",
			args:    validArgs,
			wantErr: "no sign-in for https://flarefs.example.com: run \"flarefs login https://flarefs.example.com\"",
		},
		{
			name:   "explicit cache dir, log level and timeout",
			args:   validArgs,
			signIn: true,
			flags: func(f *mountFlags) {
				f.cacheDir = "/var/cache/flarefs"
				f.logLevel = "DEBUG"
				f.reconnectTimeout = 5 * time.Second
			},
			check: func(t *testing.T, c mountConfig) {
				t.Helper()
				if c.cacheDir != "/var/cache/flarefs" || c.logLevel != slog.LevelDebug || c.reconnectTimeout != 5*time.Second {
					t.Errorf("got %q %v %v", c.cacheDir, c.logLevel, c.reconnectTimeout)
				}
			},
		},
		{
			name:   "http server URL with a trailing slash",
			args:   []string{"http://127.0.0.1:8787/", "home", "/mnt/flarefs"},
			signIn: true,
			check: func(t *testing.T, c mountConfig) {
				t.Helper()
				if c.server.String() != "http://127.0.0.1:8787" {
					t.Errorf("server = %v", c.server)
				}
			},
		},
		{
			name:    "server URL without a scheme",
			args:    []string{"flarefs.example.com", "home", "/mnt"},
			signIn:  true,
			wantErr: "must start with https://",
		},
		{
			name:    "server URL with a path",
			args:    []string{"https://flarefs.example.com/v1", "home", "/mnt"},
			signIn:  true,
			wantErr: "only a scheme and host",
		},
		{
			name:    "volume ID with capitals",
			args:    []string{"https://flarefs.example.com", "Home", "/mnt"},
			signIn:  true,
			wantErr: "volume ID",
		},
		{
			name:    "empty mountpoint",
			args:    []string{"https://flarefs.example.com", "home", ""},
			signIn:  true,
			wantErr: "mountpoint is empty",
		},
		{
			name:   "UNC name",
			args:   validArgs,
			signIn: true,
			flags:  func(f *mountFlags) { f.uncName = "Home_2.b" },
			check: func(t *testing.T, c mountConfig) {
				t.Helper()
				if c.uncName != "Home_2.b" {
					t.Errorf("uncName = %q, want the flag's", c.uncName)
				}
			},
		},
		{
			name:   "file info timeout",
			args:   validArgs,
			signIn: true,
			flags:  func(f *mountFlags) { f.fileInfoTimeout = time.Minute },
			check: func(t *testing.T, c mountConfig) {
				t.Helper()
				if c.fileInfoTimeout != time.Minute {
					t.Errorf("fileInfoTimeout = %v, want the flag's", c.fileInfoTimeout)
				}
			},
		},
		{
			name:    "UNC name with a backslash",
			args:    validArgs,
			signIn:  true,
			flags:   func(f *mountFlags) { f.uncName = `home\b` },
			wantErr: "UNC name",
		},
		{
			name:    "UNC name starting with a dot",
			args:    validArgs,
			signIn:  true,
			flags:   func(f *mountFlags) { f.uncName = ".home" },
			wantErr: "UNC name",
		},
		{
			name:    "bad log level",
			args:    validArgs,
			signIn:  true,
			flags:   func(f *mountFlags) { f.logLevel = "loud" },
			wantErr: "log level",
		},
		{
			name:   "cache size",
			args:   validArgs,
			signIn: true,
			flags:  func(f *mountFlags) { f.cacheSize = iecbyte.NewFlag(512 * iecbyte.Megabyte) },
			check: func(t *testing.T, c mountConfig) {
				t.Helper()
				if c.cacheSize != 512<<20 {
					t.Errorf("cacheSize = %d", c.cacheSize)
				}
			},
		},
		{
			name:    "cache size too small",
			args:    validArgs,
			signIn:  true,
			flags:   func(f *mountFlags) { f.cacheSize = iecbyte.NewFlag(iecbyte.Megabyte) },
			wantErr: "below the minimum",
		},
		{
			name:    "cache size too large",
			args:    validArgs,
			signIn:  true,
			flags:   func(f *mountFlags) { f.cacheSize = iecbyte.NewFlag(math.MaxInt64 + 1) },
			wantErr: "too large",
		},
		{
			name:    "zero reconnect timeout",
			args:    validArgs,
			signIn:  true,
			flags:   func(f *mountFlags) { f.reconnectTimeout = 0 },
			wantErr: "must be positive",
		},
		{
			name:   "tracing over OTLP",
			args:   validArgs,
			signIn: true,
			flags: func(f *mountFlags) {
				f.trace = true
				f.traceMinDuration = tracing.DefaultMinDuration
			},
			check: func(t *testing.T, c mountConfig) {
				t.Helper()
				want := tracing.Options{MinDuration: tracing.DefaultMinDuration}
				if c.trace == nil || !reflect.DeepEqual(*c.trace, want) {
					t.Errorf("trace = %+v, want %+v", c.trace, want)
				}
			},
		},
		{
			name:   "a trace file turns tracing on",
			args:   validArgs,
			signIn: true,
			flags: func(f *mountFlags) {
				f.traceFile = "-"
				f.traceNames = true
			},
			check: func(t *testing.T, c mountConfig) {
				t.Helper()
				want := tracing.Options{File: "-"}
				if c.trace == nil || !reflect.DeepEqual(*c.trace, want) {
					t.Errorf("trace = %+v, want %+v", c.trace, want)
				}
				if !c.names {
					t.Error("names = false, want true")
				}
			},
		},
		{
			name:   "metrics address and path",
			args:   validArgs,
			signIn: true,
			flags: func(f *mountFlags) {
				f.metricsAddr = "127.0.0.1:9464"
				f.metricsPath = "/flarefs/metrics"
			},
			check: func(t *testing.T, c mountConfig) {
				t.Helper()
				if c.metricsAddr != "127.0.0.1:9464" || c.metricsPath != "/flarefs/metrics" {
					t.Errorf("metrics at %q%q", c.metricsAddr, c.metricsPath)
				}
			},
		},
		{
			name:   "exemplar label",
			args:   validArgs,
			signIn: true,
			flags:  func(f *mountFlags) { f.exemplarLabel = "traceID" },
			check: func(t *testing.T, c mountConfig) {
				t.Helper()
				if c.exemplarLabel != "traceID" {
					t.Errorf("exemplarLabel = %q, want traceID", c.exemplarLabel)
				}
			},
		},
		{
			name:    "exemplar label that carries the span ID",
			args:    validArgs,
			signIn:  true,
			flags:   func(f *mountFlags) { f.exemplarLabel = "span_id" },
			wantErr: "carries the span's ID",
		},
		{
			name:   "metrics pushed",
			args:   validArgs,
			signIn: true,
			flags:  func(f *mountFlags) { f.metrics, f.metricsSet = true, true },
			check: func(t *testing.T, c mountConfig) {
				t.Helper()
				if !c.metrics || !c.metricsSet || c.metricsAddr != "" {
					t.Errorf("metrics = %v, metricsSet = %v, metricsAddr = %q, want a push and no endpoint", c.metrics, c.metricsSet, c.metricsAddr)
				}
			},
		},
		{
			name:    "exemplar label starting with a digit",
			args:    validArgs,
			signIn:  true,
			flags:   func(f *mountFlags) { f.exemplarLabel = "1trace" },
			wantErr: "must be a Prometheus label name",
		},
		{
			name:    "exemplar label reserved by Prometheus",
			args:    validArgs,
			signIn:  true,
			flags:   func(f *mountFlags) { f.exemplarLabel = "__trace" },
			wantErr: "must be a Prometheus label name",
		},
		{
			name:    "exemplar label with a dot",
			args:    validArgs,
			signIn:  true,
			flags:   func(f *mountFlags) { f.exemplarLabel = "trace.id" },
			wantErr: "must be a Prometheus label name",
		},
		{
			name:    "empty exemplar label",
			args:    validArgs,
			signIn:  true,
			flags:   func(f *mountFlags) { f.exemplarLabel = "" },
			wantErr: "must be a Prometheus label name",
		},
		{
			name:    "metrics address without a port",
			args:    validArgs,
			signIn:  true,
			flags:   func(f *mountFlags) { f.metricsAddr = "127.0.0.1" },
			wantErr: "must be host:port",
		},
		{
			name:    "metrics path without a slash",
			args:    validArgs,
			signIn:  true,
			flags:   func(f *mountFlags) { f.metricsPath = "metrics" },
			wantErr: "must start with /",
		},
		{
			name:    "metrics path with a pattern wildcard",
			args:    validArgs,
			signIn:  true,
			flags:   func(f *mountFlags) { f.metricsPath = "/{x}" },
			wantErr: "no spaces or braces",
		},
		{
			name:   "names without tracing",
			args:   validArgs,
			signIn: true,
			flags:  func(f *mountFlags) { f.traceNames = true },
			check: func(t *testing.T, c mountConfig) {
				t.Helper()
				if c.trace != nil || !c.names {
					t.Errorf("trace = %+v, names = %v; want no tracing, with names", c.trace, c.names)
				}
			},
		},
		{
			name:   "negative trace minimum duration",
			args:   validArgs,
			signIn: true,
			flags: func(f *mountFlags) {
				f.trace = true
				f.traceMinDuration = -time.Millisecond
			},
			wantErr: "must not be negative",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			flags := defaultFlags()
			if tt.flags != nil {
				tt.flags(&flags)
			}
			got, err := newMountConfig(tt.args, flags, fakeEnv(tt.signIn, &bytes.Buffer{}))
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("err = %v, want one containing %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("err = %v", err)
			}
			tt.check(t, got)
		})
	}
}

func TestRunMount(t *testing.T) {
	tests := []struct {
		name    string
		args    []string
		wantErr string
	}{
		{
			name:    "valid arguments reach the not-yet-implemented mount",
			args:    []string{"mount", "https://flarefs.example.com", "home", "/mnt/flarefs", "--reconnect-timeout", "10s"},
			wantErr: errNotImplemented.Error(),
		},
		{
			name:    "a cache size with a suffix",
			args:    []string{"mount", "https://flarefs.example.com", "home", "/mnt/flarefs", "--cache-size", "512Mi"},
			wantErr: errNotImplemented.Error(),
		},
		{
			name:    "a cache size that isn't one",
			args:    []string{"mount", "https://flarefs.example.com", "home", "/mnt/flarefs", "--cache-size", "1GiB"},
			wantErr: `invalid argument "1GiB"`,
		},
		{
			name:    "a cache size below the minimum",
			args:    []string{"mount", "https://flarefs.example.com", "home", "/mnt/flarefs", "--cache-size", "1Mi"},
			wantErr: "below the minimum",
		},
		{
			name:    "too few arguments",
			args:    []string{"mount", "home"},
			wantErr: "accepts between 2 and 3 arg(s)",
		},
		{
			name:    "unknown flag",
			args:    []string{"mount", "https://flarefs.example.com", "home", "/mnt", "--token", "x"},
			wantErr: "unknown flag",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stderr bytes.Buffer
			env := fakeEnv(true, &stderr)
			env.userCacheDir = func() (string, error) { return t.TempDir(), nil }
			err := run(context.Background(), tt.args, env)
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("err = %v, want one containing %q", err, tt.wantErr)
			}
			if strings.Contains(stderr.String(), testAccess) {
				t.Errorf("the token was logged: %s", stderr.String())
			}
		})
	}
}

// TestRunMountFileInfoTimeout checks that the hidden --file-info-timeout
// reaches the mount, and that --help doesn't list it.
func TestRunMountFileInfoTimeout(t *testing.T) {
	var stderr bytes.Buffer
	env := fakeEnv(true, &stderr)
	env.userCacheDir = func() (string, error) { return t.TempDir(), nil }
	var got time.Duration
	env.serve = func(_ context.Context, cfg mountConfig, _ *volume.Volume, _ *slog.Logger, _ opObserver) error {
		got = cfg.fileInfoTimeout
		return errNotImplemented
	}
	err := run(t.Context(), []string{"mount", "https://flarefs.example.com", "home", "/mnt/flarefs", "--file-info-timeout", "1m"}, env)
	if !errors.Is(err, errNotImplemented) {
		t.Fatalf("err = %v, want the mount reached", err)
	}
	if got != time.Minute {
		t.Errorf("the mount got a file info timeout of %v, want 1m", got)
	}

	// Cobra writes help to the process's standard output.
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout := os.Stdout
	os.Stdout = w
	err = run(t.Context(), []string{"mount", "--help"}, env)
	os.Stdout = stdout
	_ = w.Close()
	help, _ := io.ReadAll(r)
	if err != nil {
		t.Fatalf("--help = %v", err)
	}
	if !strings.Contains(string(help), "--unc-name") {
		t.Fatalf("the help lists no flags:\n%s", help)
	}
	if strings.Contains(string(help), "file-info-timeout") {
		t.Errorf("the help lists the hidden --file-info-timeout:\n%s", help)
	}
}

func TestRunMountOpensSession(t *testing.T) {
	tests := []struct {
		name       string
		dialErr    error
		down       int32
		noCacheKey bool
		hostname   func() (string, error)
		wantErr    error
		wantName   string
	}{
		{
			name:     "says hello, then stops",
			hostname: func() (string, error) { return "test-host", nil },
			wantErr:  errNotImplemented,
			wantName: "test-host",
		},
		{
			name:     "no host name",
			hostname: func() (string, error) { return "", errors.New("no name") },
			wantErr:  errNotImplemented,
			wantName: "unknown",
		},
		{
			name:     "long host name is cut",
			hostname: func() (string, error) { return strings.Repeat("h", 300), nil },
			wantErr:  errNotImplemented,
			wantName: strings.Repeat("h", 255),
		},
		{
			name:     "a server that answers after the network comes up",
			hostname: func() (string, error) { return "test-host", nil },
			down:     2,
			wantErr:  errNotImplemented,
			wantName: "test-host",
		},
		{
			name:     "rejected",
			hostname: func() (string, error) { return "test-host", nil },
			dialErr:  session.ErrRejected,
			wantErr:  session.ErrRejected,
		},
		{
			name:       "a server that sends no cache key",
			hostname:   func() (string, error) { return "test-host", nil },
			noCacheKey: true,
			wantErr:    session.ErrNoCacheKey,
			wantName:   "test-host",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d := &helloDialer{err: tt.dialErr, noCacheKey: tt.noCacheKey}
			d.down.Store(tt.down)
			env := fakeEnv(true, &bytes.Buffer{})
			cacheRoot := t.TempDir()
			env.userCacheDir = func() (string, error) { return cacheRoot, nil }
			env.hostname = tt.hostname
			env.newDialer = func(mountConfig) session.Dialer { return d }
			err := run(context.Background(), []string{"mount", "https://flarefs.example.com", "home", "/mnt"}, env)
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("err = %v, want %v", err, tt.wantErr)
			}
			if tt.wantName != "" {
				if got, _ := d.machine.Load().(string); got != tt.wantName {
					t.Errorf("Hello's machine = %q, want %q", got, tt.wantName)
				}
				kept, err := device.ID(t.Context(), testState, "")
				if err != nil {
					t.Fatal(err)
				}
				if got, _ := d.device.Load().(string); got != kept {
					t.Errorf("Hello's device ID = %q, want %q", got, kept)
				}
			}
		})
	}
}

// TestRunMountKeepsListings checks that a clean unmount keeps the folder
// listings, which the next mount's Hello asks to catch up from (ADR 0048),
// and that a mount that fails keeps none.
func TestRunMountKeepsListings(t *testing.T) {
	seq := uint64(5)
	d := &helloDialer{seq: &seq}
	d.incarnation.Store("one")
	env := fakeEnv(true, &bytes.Buffer{})
	cacheRoot := t.TempDir()
	env.userCacheDir = func() (string, error) { return cacheRoot, nil }
	env.newDialer = func(mountConfig) session.Dialer { return d }
	// mount mounts once, serving as given, and returns what its Hello asked
	// to catch up from.
	mount := func(served error) any {
		t.Helper()
		env.serve = func(context.Context, mountConfig, *volume.Volume, *slog.Logger, opObserver) error { return served }
		if err := run(t.Context(), []string{"mount", "https://flarefs.example.com", "home", "/mnt"}, env); !errors.Is(err, served) {
			t.Fatalf("err = %v, want %v", err, served)
		}
		return d.since.Load()
	}
	if got := mount(errNotImplemented); got != "none" {
		t.Errorf("the first mount asked to catch up from %v", got)
	}
	if got := mount(nil); got != "none" {
		t.Errorf("the mount after one that failed asked to catch up from %v", got)
	}
	if got, want := mount(nil), "5 one"; got != want {
		t.Errorf("the mount after a clean unmount asked to catch up from %v, want %s", got, want)
	}
}

func TestRunMountWritesTraces(t *testing.T) {
	var stdout, stderr bytes.Buffer
	env := fakeEnv(true, &stderr)
	env.stdout = &stdout
	env.userCacheDir = func() (string, error) { return t.TempDir(), nil }
	env.serve = func(ctx context.Context, _ mountConfig, _ *volume.Volume, logger *slog.Logger, _ opObserver) error {
		ctx, span := tracing.Start(ctx, "a file system call")
		logger.InfoContext(ctx, "inside the call")
		span.End()
		return errNotImplemented
	}
	args := []string{"mount", "https://flarefs.example.com", "home", "/mnt", "--trace-file", "-", "--trace-min-duration", "0"}
	if err := run(context.Background(), args, env); !errors.Is(err, errNotImplemented) {
		t.Fatalf("err = %v, want %v", err, errNotImplemented)
	}
	if tracing.Enabled() {
		t.Error("tracing is still on after the mount ended")
	}
	if !strings.Contains(stdout.String(), `"Name":"a file system call"`) {
		t.Errorf("the span wasn't written to standard output: %s", stdout.String())
	}
	if !strings.Contains(stderr.String(), "inside the call") || !strings.Contains(stderr.String(), "trace_id=") {
		t.Errorf("the log line has no trace ID: %s", stderr.String())
	}
}

// servingAddr matches the log line that says where metrics are served.
var servingAddr = regexp.MustCompile(`msg="serving metrics" addr=(\S+)`)

func TestRunMountServesMetrics(t *testing.T) {
	var stderr bytes.Buffer
	var scraped string
	env := fakeEnv(true, &stderr)
	env.userCacheDir = func() (string, error) { return t.TempDir(), nil }
	env.serve = func(ctx context.Context, _ mountConfig, _ *volume.Volume, _ *slog.Logger, obs opObserver) error {
		obs.ObserveOp(ctx, "GetSecurityByName", time.Millisecond, nil)
		m := servingAddr.FindStringSubmatch(stderr.String())
		if m == nil {
			return fmt.Errorf("no address logged: %s", stderr.String())
		}
		resp, err := http.Get("http://" + m[1] + "/custom")
		if err != nil {
			return err
		}
		defer func() { _ = resp.Body.Close() }()
		b, err := io.ReadAll(resp.Body)
		scraped = string(b)
		if err != nil {
			return err
		}
		if resp.StatusCode != http.StatusOK {
			return fmt.Errorf("scrape: %s", resp.Status)
		}
		return errNotImplemented
	}
	args := []string{"mount", "https://flarefs.example.com", "home", "/mnt", "--metrics-addr", "127.0.0.1:0", "--metrics-path", "/custom"}
	if err := run(context.Background(), args, env); !errors.Is(err, errNotImplemented) {
		t.Fatalf("err = %v, want %v", err, errNotImplemented)
	}
	for _, want := range []string{
		`flarefs_mount_info{volume="home"} 1`,
		`flarefs_build_info{`,
		`flarefs_session_connected 1`,
		`flarefs_chunk_cache_limit_bytes 1.073741824e+10`,
		`flarefs_working_copies_open 0`,
		`flarefs_fs_operation_duration_seconds_count{op="getsecuritybyname",outcome="ok"} 1`,
		`go_goroutines `,
	} {
		if !strings.Contains(scraped, want) {
			t.Errorf("the scrape lacks %q:\n%s", want, scraped)
		}
	}
}

// TestRunMountMetricsSwitches checks that --metrics pushes and
// --metrics-addr serves, each without the other, or both together.
func TestRunMountMetricsSwitches(t *testing.T) {
	tests := []struct {
		name      string
		flags     []string
		wantPush  bool
		wantServe bool
	}{
		{name: "neither"},
		{name: "push only", flags: []string{"--metrics"}, wantPush: true},
		{name: "serve only", flags: []string{"--metrics-addr", "127.0.0.1:0"}, wantServe: true},
		{name: "both", flags: []string{"--metrics", "--metrics-addr", "127.0.0.1:0"}, wantPush: true, wantServe: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			metricsEnv(t)
			r := otlptest.New(t)
			t.Setenv("OTEL_EXPORTER_OTLP_METRICS_ENDPOINT", r.URL())
			var stderr bytes.Buffer
			env := fakeEnv(true, &stderr)
			env.getenv = os.Getenv
			env.userCacheDir = func() (string, error) { return t.TempDir(), nil }
			var served bool
			env.serve = func(ctx context.Context, _ mountConfig, _ *volume.Volume, _ *slog.Logger, obs opObserver) error {
				obs.ObserveOp(ctx, "lookup", time.Millisecond, nil)
				if m := servingAddr.FindStringSubmatch(stderr.String()); m != nil {
					resp, err := http.Get("http://" + m[1] + defaultMetricsPath)
					if err != nil {
						return err
					}
					_ = resp.Body.Close()
					served = resp.StatusCode == http.StatusOK
				}
				return errNotImplemented
			}
			args := append([]string{"mount", "https://flarefs.example.com", "home", "/mnt"}, tt.flags...)
			if err := run(t.Context(), args, env); !errors.Is(err, errNotImplemented) {
				t.Fatalf("err = %v, want %v", err, errNotImplemented)
			}
			if served != tt.wantServe {
				t.Errorf("served %v, want %v", served, tt.wantServe)
			}
			pushed := r.Metrics()
			if got := pushed != nil; got != tt.wantPush {
				t.Fatalf("pushed %v, want %v", got, tt.wantPush)
			}
			if !tt.wantPush {
				return
			}
			// The last push, at unmount, has what the mount recorded.
			var found bool
			for _, dp := range pushed["flarefs_fs_operation_duration_seconds"].GetHistogram().GetDataPoints() {
				if otlptest.Attributes(dp.GetAttributes())["op"] == "lookup" && dp.GetCount() == 1 {
					found = true
				}
			}
			if !found {
				t.Error("the push lacks the lookup the mount recorded")
			}
			if pushed["flarefs_session_connected"] == nil || pushed["flarefs_mount_info"] == nil {
				t.Error("the push lacks the Session's or the mount's series")
			}
		})
	}
}

func TestRunMountFailsIfMetricsCantListen(t *testing.T) {
	taken, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = taken.Close() }()
	env := fakeEnv(true, &bytes.Buffer{})
	env.userCacheDir = func() (string, error) { return t.TempDir(), nil }
	args := []string{"mount", "https://flarefs.example.com", "home", "/mnt", "--metrics-addr", taken.Addr().String()}
	if err := run(context.Background(), args, env); err == nil || !strings.Contains(err.Error(), "listening for metrics scrapes") {
		t.Fatalf("err = %v, want one listening for metrics scrapes", err)
	}
}

// TestRunMountLogFile checks that --log-file takes the log off standard
// error, and that a file it can't open fails the mount before it starts.
func TestRunMountLogFile(t *testing.T) {
	tests := []struct {
		name    string
		path    func(dir string) string
		wantErr string
	}{
		{
			name: "writes the log",
			path: func(dir string) string { return filepath.Join(dir, "home.log") },
		},
		{
			name:    "fails the mount if it can't open the file",
			path:    func(dir string) string { return filepath.Join(dir, "missing", "home.log") },
			wantErr: "opening the log file",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stderr bytes.Buffer
			env := fakeEnv(true, &stderr)
			env.userCacheDir = func() (string, error) { return t.TempDir(), nil }
			served := false
			env.serve = func(context.Context, mountConfig, *volume.Volume, *slog.Logger, opObserver) error {
				served = true
				return errNotImplemented
			}
			path := tt.path(t.TempDir())
			err := run(t.Context(), []string{"mount", "https://flarefs.example.com", "home", "/mnt/flarefs", "--log-file", path}, env)
			if stderr.Len() > 0 {
				t.Errorf("the log went to standard error: %s", stderr.String())
			}
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("err = %v, want one containing %q", err, tt.wantErr)
				}
				if served {
					t.Error("the mount started")
				}
				return
			}
			if !errors.Is(err, errNotImplemented) {
				t.Fatalf("err = %v, want the mount reached", err)
			}
			b, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(string(b), `msg="mount requested"`) || !strings.Contains(string(b), "level=INFO") {
				t.Errorf("the log file doesn't hold the text log:\n%s", b)
			}
		})
	}
}

// TestRunMountRefusesSharedCache checks that a second mount of a Volume
// fails while another uses its cache folder, leaving what the first is
// writing alone, that a mount of another Volume there doesn't, and that the
// Volume mounts again once the first has ended (#570).
func TestRunMountRefusesSharedCache(t *testing.T) {
	cache := t.TempDir()
	// mount runs a mount of the Volume, calling serve once it's mounted.
	mount := func(ctx context.Context, vol string, serve func(context.Context)) error {
		env := fakeEnv(true, &bytes.Buffer{})
		env.serve = func(ctx context.Context, _ mountConfig, _ *volume.Volume, _ *slog.Logger, _ opObserver) error {
			serve(ctx)
			return nil
		}
		return run(ctx, []string{"mount", "https://flarefs.example.com", vol, "/mnt", "--cache-dir", cache}, env)
	}

	ctx, unmount := context.WithCancel(t.Context())
	defer unmount()
	mounted, ended := make(chan struct{}), make(chan error, 1)
	go func() {
		ended <- mount(ctx, "home", func(ctx context.Context) {
			close(mounted)
			<-ctx.Done()
		})
	}()
	select {
	case <-mounted:
	case err := <-ended:
		t.Fatalf("the first mount ended: %v", err)
	}

	// What opening each folder would clear, as a crash's.
	inUse := []string{
		filepath.Join(cache, "volumes", "home", "sealed", "tmp", "download"),
		filepath.Join(cache, "work", "home", "snapshot-1"),
	}
	for _, path := range inUse {
		if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	err := mount(t.Context(), "home", func(context.Context) { t.Error("the second mount started") })
	if err == nil {
		t.Fatal("the second mount didn't fail")
	}
	for _, want := range []string{"another mount", cache, "--cache-dir"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("err = %v, want one containing %q", err, want)
		}
	}
	for _, path := range inUse {
		if _, err := os.Stat(path); err != nil {
			t.Errorf("the second mount touched the first's files: %v", err)
		}
	}

	other := false
	if err := mount(t.Context(), "work", func(context.Context) { other = true }); err != nil || !other {
		t.Errorf("a mount of another Volume: mounted = %t, err = %v", other, err)
	}

	unmount()
	if err := <-ended; err != nil {
		t.Fatalf("the first mount: %v", err)
	}
	again := false
	if err := mount(t.Context(), "home", func(context.Context) { again = true }); err != nil || !again {
		t.Errorf("a mount once the first ended: mounted = %t, err = %v", again, err)
	}
}

// TestLockVolumeCacheFails checks that a cache folder that can't be locked
// is refused, without blaming another mount.
func TestLockVolumeCacheFails(t *testing.T) {
	tests := []struct {
		name    string
		prepare func(cache string) error
		want    string
	}{
		{"volumes is a file", func(cache string) error {
			return os.WriteFile(filepath.Join(cache, "volumes"), nil, 0o600)
		}, "making the Volume's cache folder"},
		{"the lock is a folder", func(cache string) error {
			return os.MkdirAll(filepath.Join(cache, "volumes", "home", volumeLockFile), 0o700)
		}, "opening the lock"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cache := t.TempDir()
			if err := tt.prepare(cache); err != nil {
				t.Fatal(err)
			}
			_, err := lockVolumeCache(cache, "home")
			if err == nil || !strings.Contains(err.Error(), tt.want) || strings.Contains(err.Error(), "another mount") {
				t.Errorf("err = %v, want one containing %q", err, tt.want)
			}
		})
	}
}

func TestRemoveSharedChunks(t *testing.T) {
	tests := []struct {
		name  string
		files map[string]string // path under the cache directory to content
		want  int64
	}{
		{"none", nil, -1},
		{"empty", map[string]string{"chunks/": ""}, 0},
		{"chunks", map[string]string{"chunks/ab/ab01": "12345", "chunks/cd/cd02": "678", "chunks/tmp/x": "9"}, 9},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			// A Volume's own cache stays.
			kept := filepath.Join(dir, "volumes", "chunks", "chunks", "ab", "ab01")
			if err := os.MkdirAll(filepath.Dir(kept), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(kept, []byte("own"), 0o600); err != nil {
				t.Fatal(err)
			}
			for path, content := range tt.files {
				full := filepath.Join(dir, filepath.FromSlash(path))
				if strings.HasSuffix(path, "/") {
					if err := os.MkdirAll(full, 0o700); err != nil {
						t.Fatal(err)
					}
					continue
				}
				if err := os.MkdirAll(filepath.Dir(full), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(full, []byte(content), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			got, err := removeSharedChunks(dir)
			if err != nil {
				t.Fatal(err)
			}
			if got != tt.want {
				t.Errorf("removeSharedChunks() = %d, want %d", got, tt.want)
			}
			if _, err := os.Stat(filepath.Join(dir, "chunks")); !errors.Is(err, fs.ErrNotExist) {
				t.Errorf("chunks/ is still there: %v", err)
			}
			if _, err := os.Stat(kept); err != nil {
				t.Errorf("a Volume's own cache went: %v", err)
			}
		})
	}
}
