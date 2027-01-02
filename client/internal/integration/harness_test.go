//go:build integration

package integration

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/andrewheberle/flarefs/client/internal/device"
	"github.com/andrewheberle/flarefs/client/internal/oauth"
	"github.com/andrewheberle/flarefs/client/internal/oauth/oauthtest"
	"github.com/andrewheberle/flarefs/client/internal/userdir"
)

// volume is the Volume wrangler.jsonc serves locally.
const volume = "dev"

// smallVolume is a Volume with a size of smallVolumeSize bytes (ADR 0037),
// for the tests of a full Volume.
const (
	smallVolume     = "small"
	smallVolumeSize = 256 << 10
)

// env is shared by every test: the server, the proxy in front of it, and
// the client binary.
var env struct {
	tmp string
	bin string
	// adminToken is the admin routes' token.
	adminToken string
	// provider is the identity provider the server signs users in through
	// (ADR 0034).
	provider *provider
	// signIn is the sign-in the mounts use, made the first time one is needed.
	mu     sync.Mutex
	signIn *harnessSignIn
	// checkout is the server that wrangler dev runs, a test's own included.
	checkout serverCheckout
	// server is wrangler dev's address, and proxy is in front of it, adding
	// latency and injecting faults.
	server string
	proxy  *proxy
	// profile shapes the proxy's traffic (FLAREFS_PROXY_PROFILE), with
	// jitter drawn from seed (FLAREFS_PROXY_SEED).
	profile profile
	seed    uint64
	// wrangler is wrangler dev's process, with its children.
	wrangler int
}

// suiteWorker is the Worker file the harness's own wrangler dev runs, from
// the server's folder, or empty for the real one that wrangler.jsonc names.
// The scenario suite's build sets it, to count rows. A test's own server is
// always the real one.
var suiteWorker string

func TestMain(m *testing.M) {
	os.Exit(run(m))
}

// run keeps the harness's own files, the client binary, wrangler dev's
// state and the mount caches, in a folder under FLAREFS_INTEGRATION_TMP,
// or the system temp folder if that's unset. CI points it at a Dev Drive
// (#119), while t.TempDir, and so the share checks' NTFS folder, stays on
// the system drive.
func run(m *testing.M) int {
	tmp, err := os.MkdirTemp(os.Getenv("FLAREFS_INTEGRATION_TMP"), "flarefs-integration-")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	defer func() { _ = os.RemoveAll(tmp) }()
	env.tmp = tmp
	err = setUp(tmp)
	defer tearDown()
	if err != nil {
		fmt.Fprintln(os.Stderr, "setting up:", err)
		return 1
	}
	code := m.Run()
	if code != 0 {
		if b, err := os.ReadFile(filepath.Join(tmp, "wrangler.log")); err == nil {
			fmt.Fprintf(os.Stderr, "--- wrangler dev's log:\n%s\n", b)
		}
		// A failure under jitter is a finding, not noise (#395).
		fmt.Fprintf(os.Stderr, "--- the proxy ran profile %s with jitter seed %d. To replay it, run from client/, naming the failed tests:\n\t%s\n", env.profile.name, env.seed, replay())
	}
	return code
}

// tearDown stops what setUp started, and what the mounts left behind.
func tearDown() {
	tearDownSignIns()
	if env.proxy != nil {
		env.proxy.close()
	}
	if env.wrangler != 0 {
		killTree(env.wrangler)
	}
	if env.provider != nil {
		env.provider.close()
	}
}

// setUp builds the client, starts wrangler dev, and puts the proxy in
// front of it.
func setUp(tmp string) error {
	if err := isolateState(tmp); err != nil {
		return err
	}
	// Before the build, so that a wrong folder fails at once.
	var err error
	if env.checkout, err = serverToTest(os.Getenv); err != nil {
		return err
	}
	fmt.Fprintf(os.Stderr, "the server is %s\n", env.checkout)
	env.bin = filepath.Join(tmp, "flarefs"+exeSuffix)
	build := exec.Command("go", "build", "-o", env.bin, "./cmd/flarefs")
	build.Dir = "../.."
	build.Env = append(os.Environ(), "CGO_ENABLED=0")
	if out, err := build.CombinedOutput(); err != nil {
		return fmt.Errorf("building the client: %w\n%s", err, out)
	}

	b := make([]byte, 32)
	_, _ = rand.Read(b)
	env.adminToken = hex.EncodeToString(b)
	// The OAuth server signs users in through the stand-in provider.
	if env.provider, err = startProvider(); err != nil {
		return err
	}
	// A grace shorter than the server's 90 s (ADR 0040), so tests of a drop
	// past it don't wait that long.
	if env.server, env.wrangler, err = startWrangler(env.checkout, tmp, "", fmt.Sprintf("FLAREFS_SESSION_GRACE:%d", int(sessionGrace/time.Second))); err != nil {
		return err
	}
	if env.profile, err = proxyProfile(); err != nil {
		return err
	}
	fmt.Fprintf(os.Stderr, "proxy profile %s\n", env.profile)
	if env.proxy, err = newProxy(env.server, env.profile); err != nil {
		return err
	}
	if env.seed, err = proxySeed(); err != nil {
		return err
	}
	env.proxy.withJitter(env.seed)
	fmt.Fprintf(os.Stderr, "proxy jitter seed %d\n", env.seed)
	return nil
}

// startWrangler starts a wrangler dev that runs checkout and serves the Volumes
// every test uses, signing users in through env.provider, with vars
// ("NAME:value") added to its variables. Its log and state go under tmp, named
// after name, with "" for the harness's own: wrangler.log and state. It
// returns its address and process ID, which killTree stops.
func startWrangler(checkout serverCheckout, tmp, name string, vars ...string) (string, int, error) {
	port, err := freePort()
	if err != nil {
		return "", 0, err
	}
	_, state := wranglerFiles(tmp, name)
	// A master key of its own (ADR 0023), in the Secrets Store wrangler dev
	// emulates in that state, under the names server/wrangler.jsonc binds.
	key := make([]byte, 32)
	_, _ = rand.Read(key)
	seed := wranglerCommand(checkout.dir, "secrets-store", "secret", "create", "flarefs-dev",
		"--name", "flarefs-master-key", "--value", base64.StdEncoding.EncodeToString(key),
		"--scopes", "workers", "--persist-to", state)
	seed.Dir = checkout.dir
	if out, err := seed.CombinedOutput(); err != nil {
		return "", 0, fmt.Errorf("creating the master key: %w\n%s", err, out)
	}
	if err := os.WriteFile(masterKeyFile(tmp, name), []byte(base64.StdEncoding.EncodeToString(key)), 0o600); err != nil {
		return "", 0, err
	}
	return runWrangler(checkout, tmp, name, port, vars...)
}

// wranglerFiles returns where startWrangler, given the same tmp and name, puts
// the server's log and state.
func wranglerFiles(tmp, name string) (log, state string) {
	if name == "" {
		return filepath.Join(tmp, "wrangler.log"), filepath.Join(tmp, "state")
	}
	return filepath.Join(tmp, "wrangler-"+name+".log"), filepath.Join(tmp, "state-"+name)
}

// runWrangler runs the wrangler dev startWrangler describes at port, on the
// state that's there already.
func runWrangler(checkout serverCheckout, tmp, name string, port int, vars ...string) (string, int, error) {
	logName, state := wranglerFiles(tmp, name)
	log, err := os.OpenFile(logName, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return "", 0, err
	}
	// The OAuth server, for Volumes that let testUser in.
	oidc := fmt.Sprintf(`{"origin":"http://127.0.0.1:%d","provider":{"issuer":%q,"clientId":%q}}`, port, env.provider.issuer, providerClientID)
	volumes := fmt.Sprintf(`[{"id":%q,"label":"FlareFS dev","users":[%q,%q]},{"id":%q,"label":"Small","users":[%q],"size":%d},{"id":%q,"label":"Backed up","users":[%q,%q]},{"id":%q,"label":"Backed up to buckets","users":[%q,%q]},{"id":%q,"label":"Restored","users":[%q,%q],"size":%d},{"id":%q,"label":"Whole","users":[%q,%q]},{"id":%q,"label":"New","users":[%q]}]`,
		volume, testUser, "svc:"+serviceAccount, smallVolume, testUser, smallVolumeSize, backedUpVolume, testUser, "svc:"+backupAccount,
		bucketVolume, testUser, "svc:"+backupAccount,
		restoredVolume, testUser, "svc:"+backupAccount, restoredVolumeSize,
		wholeVolume, testUser, "svc:"+backupAccount, newVolume, testUser)
	args := []string{"dev"}
	if name == "" && suiteWorker != "" {
		args = append(args, suiteWorker)
	}
	// Its own token, from --var rather than .dev.vars, and its own state,
	// so a developer's local Volume is left alone.
	args = append(args,
		"--ip", "127.0.0.1", "--port", fmt.Sprint(port),
		"--persist-to", state,
		"--var", "FLAREFS_ADMIN_TOKEN:"+env.adminToken,
		"--var", "FLAREFS_VOLUMES:"+volumes,
		"--var", "FLAREFS_OIDC:"+oidc,
		"--var", "FLAREFS_OIDC_CLIENT_SECRET:"+providerSecret,
		// Chunk passes on (ADR 0046), so the client's chunk requests meet a
		// server that issues them.
		"--var", "FLAREFS_CHUNK_PASS_KEY:"+rand.Text()+rand.Text())
	for _, v := range vars {
		args = append(args, "--var", v)
	}
	w := wranglerCommand(checkout.dir, args...)
	w.Dir = checkout.dir
	w.Stdout, w.Stderr = log, log
	// Its own process group, so killTree stops workerd too.
	newProcessGroup(w)
	if err := w.Start(); err != nil {
		return "", 0, fmt.Errorf("starting wrangler dev: %w", err)
	}
	go func() { _ = w.Wait() }()
	addr := fmt.Sprintf("127.0.0.1:%d", port)
	if err := waitForServer("http://" + addr); err != nil {
		killTree(w.Process.Pid)
		return "", 0, err
	}
	return addr, w.Process.Pid, nil
}

// shortTokenTTL is how long the access tokens of a server that a test starts
// for that last, in seconds: FLAREFS_ACCESS_TOKEN_TTL's least. It's less than
// oauth.RefreshMargin, so a mount renews its sign-in before every call.
const shortTokenTTL = 60

// startOwnServer starts a wrangler dev of the test's own, with vars set, and
// returns its address, the file with its master key, and a function that
// stops it. It's stopped when the test ends, after its mounts, if it hasn't
// been.
func startOwnServer(t *testing.T, name string, vars ...string) (addr, key string, stop func()) {
	t.Helper()
	// A directory of its own each time, as each start makes a new master
	// key, which can't open the Volume key an earlier run's state holds.
	dir, err := os.MkdirTemp(env.tmp, name+"-")
	if err != nil {
		t.Fatal(err)
	}
	addr, pid, err := startWrangler(env.checkout, dir, name, vars...)
	if err != nil {
		t.Fatal(err)
	}
	stop = sync.OnceFunc(func() { killTree(pid) })
	t.Cleanup(func() {
		// Not t.TempDir, as Windows may not let go of its files at once.
		defer func() { _ = os.RemoveAll(dir) }()
		stop()
		if t.Failed() {
			if b, err := os.ReadFile(filepath.Join(dir, "wrangler-"+name+".log")); err == nil {
				t.Logf("its wrangler dev's log:\n%s", b)
			}
		}
	})
	return addr, masterKeyFile(dir, name), stop
}

// restartOwnServer starts the server that startOwnServer returned addr and key
// for again, at the same address and on the same state, once its stop has been
// called. vars come after those it always has, so they can replace them.
func restartOwnServer(t *testing.T, name, addr, key string, vars ...string) (stop func()) {
	t.Helper()
	_, p, err := net.SplitHostPort(addr)
	if err != nil {
		t.Fatal(err)
	}
	port, err := strconv.Atoi(p)
	if err != nil {
		t.Fatal(err)
	}
	eventually(t, 20*time.Second, "the stopped server letting go of its port", func() bool {
		ln, err := net.Listen("tcp", addr)
		if err == nil {
			_ = ln.Close()
		}
		return err == nil
	})
	_, pid, err := runWrangler(env.checkout, filepath.Dir(key), name, port, vars...)
	if err != nil {
		t.Fatal(err)
	}
	stop = sync.OnceFunc(func() { killTree(pid) })
	t.Cleanup(stop)
	return stop
}

// masterKeyFile is where startWrangler, given the same tmp and name, puts
// the server's master key.
func masterKeyFile(tmp, name string) string { return filepath.Join(tmp, "master-key"+name) }

// proxySeed is the seed FLAREFS_PROXY_SEED gives, or a random one.
func proxySeed() (uint64, error) {
	if v := os.Getenv("FLAREFS_PROXY_SEED"); v != "" {
		seed, err := strconv.ParseUint(v, 10, 64)
		if err != nil {
			return 0, fmt.Errorf("FLAREFS_PROXY_SEED: %q isn't a whole number", v)
		}
		return seed, nil
	}
	var b [8]byte
	_, _ = rand.Read(b[:])
	return binary.LittleEndian.Uint64(b[:]), nil
}

// proxyEnv names the variables that set the proxy's profile and overrides.
var proxyEnv = []string{
	"FLAREFS_PROXY_PROFILE", "FLAREFS_PROXY_RTT",
	"FLAREFS_PROXY_PUT_COST", "FLAREFS_PROXY_GET_COST", "FLAREFS_PROXY_CACHED_COST",
	"FLAREFS_PROXY_UPLINK", "FLAREFS_PROXY_DOWNLINK",
}

// replay is the command that runs the tests again with this run's server,
// profile and jitter seed.
func replay() string {
	var vars []string
	for _, k := range slices.Concat([]string{serverDirEnv, serverReleaseEnv}, proxyEnv) {
		if v := os.Getenv(k); v != "" {
			// Quoted for a shell, as a path can have a space in it.
			vars = append(vars, k+"='"+strings.ReplaceAll(v, "'", `'\''`)+"'")
		}
	}
	vars = append(vars, fmt.Sprintf("FLAREFS_PROXY_SEED=%d", env.seed))
	return strings.Join(vars, " ") + " go test -tags integration -count=1 -run 'TestName' ./internal/integration/"
}

// signInMargin is the least time a sign-in the harness hands a mount has
// left, so the mount doesn't renew it during a test. The Worker's access
// tokens last an hour, and a mount renews one 5 minutes before it expires.
const signInMargin = 40 * time.Minute

// harnessSignIn is a sign-in of the harness's, kept in store.
type harnessSignIn struct {
	src   *oauth.Source
	store *memStore
}

// machineDevice returns the ID of the Device the mounts are, made as they
// make it: one for them all, whatever their caches.
func machineDevice(ctx context.Context) (string, error) {
	dir, err := userdir.StateDir()
	if err != nil {
		return "", err
	}
	cache, err := userdir.CacheDir()
	if err != nil {
		return "", err
	}
	return device.ID(ctx, dir, filepath.Join(cache, "flarefs"))
}

// signedIn returns the mounts' sign-in, as flarefs login stores it, signing
// in the first time, as flarefs login does, through the stand-in provider,
// and renewing it if it has less than signInMargin left. A sign-in works
// only on its Device (ADR 0034), and every mount is the same one.
func signedIn(t *testing.T) string {
	t.Helper()
	ctx := t.Context()
	env.mu.Lock()
	defer env.mu.Unlock()
	if env.signIn == nil {
		id, err := machineDevice(ctx)
		if err != nil {
			t.Fatal(err)
		}
		server, err := url.Parse("http://" + env.server)
		if err != nil {
			t.Fatal(err)
		}
		srv, err := oauth.Discover(ctx, nil, server)
		if err != nil {
			t.Fatal(err)
		}
		cred, err := oauth.SignIn{Server: srv, DeviceID: id, OpenBrowser: oauthtest.Browser, Out: io.Discard}.Run(ctx)
		if err != nil {
			t.Fatalf("signing in: %v", err)
		}
		store := &memStore{value: cred.Encode()}
		env.signIn = &harnessSignIn{src: oauth.NewSource(cred, store, oauth.SourceOptions{}), store: store}
	}
	si := env.signIn
	token, err := si.src.Token(ctx)
	if err != nil {
		t.Fatal(err)
	}
	stored, err := si.store.Get()
	if err != nil {
		t.Fatal(err)
	}
	cred, err := oauth.Decode(stored)
	if err != nil {
		t.Fatal(err)
	}
	if time.Until(cred.Expiry) < signInMargin {
		if _, err := si.src.Refresh(ctx, token); err != nil {
			t.Fatal(err)
		}
		if stored, err = si.store.Get(); err != nil {
			t.Fatal(err)
		}
	}
	return stored
}

// proxyHops returns the proxies mounts' traffic passes.
func proxyHops() []*proxy { return []*proxy{env.proxy} }

// memStore keeps a sign-in in memory.
type memStore struct {
	// lock stands for the lock processes renewing the sign-in take.
	lock  sync.Mutex
	mu    sync.Mutex
	value string
}

func (m *memStore) Get() (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.value == "" {
		return "", oauth.ErrNotStored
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
	if err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.value = next
	return nil
}

func freePort() (int, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer func() { _ = ln.Close() }()
	return ln.Addr().(*net.TCPAddr).Port, nil
}

// waitForServer waits until the server answers an unauthenticated request
// with 401.
func waitForServer(base string) error {
	deadline := time.Now().Add(60 * time.Second)
	for time.Now().Before(deadline) {
		resp, err := http.Get(base + "/v1/volumes/" + volume + "/chunks/x")
		if err == nil {
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusUnauthorized {
				return nil
			}
		}
		time.Sleep(250 * time.Millisecond)
	}
	return errors.New("wrangler dev didn't start within 60 s")
}

// mount is a running flarefs mount.
type mount struct {
	t *testing.T
	// dir is where the Volume is mounted, and point what flarefs mount was
	// given for it: the same on Linux, X:\ and X: on Windows.
	dir   string
	point string
	cache string
	log   string
	cmd   *exec.Cmd
	done  chan struct{}
	// addr, volume, extra, environ and flags are what it was mounted
	// with, for remount.
	addr                  string
	volume                string
	extra, environ, flags []string
}

// startMount mounts the Volume through the proxy, with its cache in cache
// (a new one if empty), and unmounts it when the test ends.
func startMount(t *testing.T, cache string, flags ...string) *mount {
	t.Helper()
	return startMountAt(t, env.proxy.addr(), cache, flags...)
}

// startMountAt mounts the Volume from the server at addr, such as
// env.server to skip the proxy.
func startMountAt(t *testing.T, addr, cache string, flags ...string) *mount {
	t.Helper()
	dir, point, extra := newMountpoint(t)
	return mountOn(t, addr, cache, dir, point, extra, nil, flags)
}

// startMountWith mounts the Volume from the server at addr, as
// startMountAt does, with environ as its whole environment, such as for a
// mount that reads the sign-in flarefs login stored for addr, rather than
// one the harness made.
func startMountWith(t *testing.T, addr, cache string, environ []string, flags ...string) *mount {
	t.Helper()
	dir, point, extra := newMountpoint(t)
	return mountOn(t, addr, cache, dir, point, extra, environ, flags)
}

// startMountOf mounts the Volume vol through the proxy, as startMount
// mounts the dev Volume.
func startMountOf(t *testing.T, vol, cache string, flags ...string) *mount {
	t.Helper()
	dir, point, extra := newMountpoint(t)
	return mountVolumeOn(t, vol, env.proxy.addr(), cache, dir, point, extra, nil, flags)
}

// remount unmounts m, and mounts the Volume again on the same mountpoint,
// from the same server with the same flags, and a new, empty cache, or
// the same cache if keep is set.
func (m *mount) remount(keep bool) *mount {
	m.t.Helper()
	m.stop()
	cache := ""
	if keep {
		cache = m.cache
	}
	return mountVolumeOn(m.t, m.volume, m.addr, cache, m.dir, m.point, m.extra, m.environ, m.flags)
}

// mountOn mounts the Volume on dir, which flarefs mount is given as point
// with the flags extra that newMountpoint returned. With environ nil, it
// mounts with the harness's sign-in.
func mountOn(t *testing.T, addr, cache, dir, point string, extra, environ, flags []string) *mount {
	t.Helper()
	return mountVolumeOn(t, volume, addr, cache, dir, point, extra, environ, flags)
}

// mountVolumeOn mounts the Volume vol, as mountOn mounts the dev Volume.
func mountVolumeOn(t *testing.T, vol, addr, cache, dir, point string, extra, environ, flags []string) *mount {
	t.Helper()
	env.proxy.startTest(t.Name())
	if cache == "" {
		var err error
		if cache, err = os.MkdirTemp(env.tmp, "cache-"); err != nil {
			t.Fatal(err)
		}
		// Registered before m.stop, so it runs after it.
		t.Cleanup(func() { _ = os.RemoveAll(cache) })
	}
	m := &mount{t: t, dir: dir, point: point, cache: cache, done: make(chan struct{}), addr: addr, volume: vol, extra: extra, environ: environ, flags: flags}
	logFile, err := os.CreateTemp(t.TempDir(), "mount-*.log")
	if err != nil {
		t.Fatal(err)
	}
	m.log = logFile.Name()
	args := append([]string{"mount", "--cache-dir", cache, "--log-level", "debug"}, extra...)
	args = append(args, flags...)
	args = append(args, "http://"+addr, vol, m.point)
	m.cmd = exec.Command(env.bin, args...)
	m.cmd.Env = environ
	if environ == nil {
		m.cmd.Env = append(os.Environ(), storeSignIn(t, addr, signedIn(t))...)
	}
	m.cmd.Stdout, m.cmd.Stderr = logFile, logFile
	// Its own process group, so unmount can signal it alone.
	newProcessGroup(m.cmd)
	if err := m.cmd.Start(); err != nil {
		t.Fatal(err)
	}
	go func() {
		_ = m.cmd.Wait()
		_ = logFile.Close()
		close(m.done)
	}()
	t.Cleanup(m.stop)
	deadline := time.Now().Add(20 * time.Second)
	for !strings.Contains(m.logText(), "msg=mounted") {
		select {
		case <-m.done:
			t.Fatalf("the mount exited:\n%s", m.logText())
		default:
		}
		if time.Now().After(deadline) {
			t.Fatalf("not mounted after 20 s:\n%s", m.logText())
		}
		time.Sleep(50 * time.Millisecond)
	}
	// The mounted line names the build, so a log shows which one ran.
	if !regexp.MustCompile(`msg=mounted .*version=`).MatchString(m.logText()) {
		t.Fatalf("the mounted line has no version:\n%s", m.logText())
	}
	return m
}

func (m *mount) logText() string {
	b, _ := os.ReadFile(m.log)
	return string(b)
}

// metric returns the value of the series named, with its labels, in the
// metrics served at addr.
func metric(t *testing.T, addr, series string) float64 {
	t.Helper()
	resp, err := http.Get("http://" + addr + "/metrics")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`(?m)^` + regexp.QuoteMeta(series) + ` (\S+)$`).FindSubmatch(b)
	if m == nil {
		t.Fatalf("no %s in the metrics:\n%s", series, b)
	}
	v, err := strconv.ParseFloat(string(m[1]), 64)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

// lostConnection names the mounts whose logs show they lost their
// connection to the server, or returns "" if none did.
func lostConnection(mounts ...*mount) string {
	var lost []string
	for _, m := range mounts {
		if strings.Contains(m.logText(), `msg="connection lost"`) {
			lost = append(lost, "the mount on "+m.dir+" lost its connection")
		}
	}
	return strings.Join(lost, "; ")
}

// stop unmounts, and shows the log if the test failed.
func (m *mount) stop() {
	select {
	case <-m.done:
	default:
		m.unmount()
		select {
		case <-m.done:
		case <-time.After(10 * time.Second):
			_ = m.cmd.Process.Kill()
			<-m.done
		}
	}
	m.clear()
	if m.t.Failed() {
		m.t.Logf("--- the log of the mount on %s:\n%s", m.dir, m.logText())
	}
}

// eventually polls cond until it's true or within passes.
func eventually(t *testing.T, within time.Duration, what string, cond func() bool) time.Duration {
	t.Helper()
	start := time.Now()
	for !cond() {
		if time.Since(start) > within {
			t.Fatalf("%s: not after %s", what, within)
		}
		time.Sleep(20 * time.Millisecond)
	}
	return time.Since(start)
}

func (m *mount) path(name string) string { return filepath.Join(m.dir, name) }

// randomBytes returns n random bytes.
func randomBytes(n int) []byte {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return b
}

// writeFile writes b to path through the mount, and closes it, which
// commits.
func writeFile(path string, b []byte) error {
	return os.WriteFile(path, b, 0o644)
}

// contentIs reports whether path holds want.
func contentIs(path string, want []byte) bool {
	b, err := os.ReadFile(path)
	return err == nil && string(b) == string(want)
}

// runs describes content as its runs of one byte, such as "5000 o, 3192
// NUL, 11808 n".
func runs(content []byte) string {
	var out []string
	for len(content) > 0 {
		n := len(content) - len(bytes.TrimLeft(content, string(content[:1])))
		name := string(content[:1])
		if content[0] == 0 {
			name = "NUL"
		}
		out = append(out, fmt.Sprintf("%d %s", n, name))
		if len(out) == 10 {
			return strings.Join(out, ", ") + ", …"
		}
		content = content[n:]
	}
	if out == nil {
		return "empty"
	}
	return strings.Join(out, ", ")
}
