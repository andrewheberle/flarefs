//go:build integration && linux

package integration

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// volume is the Volume wrangler.jsonc serves locally.
const volume = "dev"

// env is shared by every test: the server, the proxy in front of it, and
// the client binary.
var env struct {
	tmp   string
	bin   string
	token string
	proxy *proxy
	// wrangler is wrangler dev's process group.
	wrangler int
}

func TestMain(m *testing.M) {
	os.Exit(run(m))
}

func run(m *testing.M) int {
	tmp, err := os.MkdirTemp("", "flarefs-integration-")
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
	}
	return code
}

// tearDown stops the proxy and wrangler dev.
func tearDown() {
	if env.proxy != nil {
		env.proxy.close()
	}
	if env.wrangler != 0 {
		_ = syscall.Kill(-env.wrangler, syscall.SIGKILL)
	}
}

// setUp builds the client, starts wrangler dev, and puts the proxy in
// front of it.
func setUp(tmp string) error {
	env.bin = filepath.Join(tmp, "flarefs")
	build := exec.Command("go", "build", "-o", env.bin, "./cmd/flarefs")
	build.Dir = "../.."
	build.Env = append(os.Environ(), "CGO_ENABLED=0")
	if out, err := build.CombinedOutput(); err != nil {
		return fmt.Errorf("building the client: %w\n%s", err, out)
	}

	b := make([]byte, 32)
	_, _ = rand.Read(b)
	env.token = hex.EncodeToString(b)
	port, err := freePort()
	if err != nil {
		return err
	}
	log, err := os.Create(filepath.Join(tmp, "wrangler.log"))
	if err != nil {
		return err
	}
	// Its own token, from --var rather than .dev.vars, and its own state,
	// so a developer's local Volume is left alone.
	server, err := filepath.Abs("../../../server")
	if err != nil {
		return err
	}
	w := exec.Command(filepath.Join(server, "node_modules", ".bin", "wrangler"), "dev",
		"--ip", "127.0.0.1", "--port", fmt.Sprint(port),
		"--persist-to", filepath.Join(tmp, "state"),
		"--var", "FLAREFS_TOKEN:"+env.token)
	w.Dir = server
	w.Stdout, w.Stderr = log, log
	// Its own process group, so tearDown stops workerd too.
	w.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := w.Start(); err != nil {
		return fmt.Errorf("starting wrangler dev: %w", err)
	}
	env.wrangler = w.Process.Pid
	go func() { _ = w.Wait() }()
	addr := fmt.Sprintf("127.0.0.1:%d", port)
	if err := waitForServer("http://" + addr); err != nil {
		return err
	}
	env.proxy, err = newProxy(addr, 30*time.Millisecond)
	if err != nil {
		return err
	}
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
	t     *testing.T
	dir   string
	cache string
	log   string
	cmd   *exec.Cmd
	done  chan struct{}
}

// startMount mounts the Volume through the proxy, with its cache in cache
// (a new one if empty), and unmounts it when the test ends.
func startMount(t *testing.T, cache string, flags ...string) *mount {
	t.Helper()
	if cache == "" {
		cache = t.TempDir()
	}
	m := &mount{t: t, dir: t.TempDir(), cache: cache, done: make(chan struct{})}
	logFile, err := os.CreateTemp(t.TempDir(), "mount-*.log")
	if err != nil {
		t.Fatal(err)
	}
	m.log = logFile.Name()
	args := append([]string{"mount", "--cache-dir", cache, "--log-level", "debug"}, flags...)
	args = append(args, "http://"+env.proxy.addr(), volume, m.dir)
	m.cmd = exec.Command(env.bin, args...)
	m.cmd.Env = append(os.Environ(), "FLAREFS_TOKEN="+env.token)
	m.cmd.Stdout, m.cmd.Stderr = logFile, logFile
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
	return m
}

func (m *mount) logText() string {
	b, _ := os.ReadFile(m.log)
	return string(b)
}

func (m *mount) path(name string) string { return filepath.Join(m.dir, name) }

// stop unmounts, and shows the log if the test failed.
func (m *mount) stop() {
	select {
	case <-m.done:
	default:
		_ = exec.Command("fusermount3", "-u", m.dir).Run()
		select {
		case <-m.done:
		case <-time.After(10 * time.Second):
			_ = m.cmd.Process.Kill()
			<-m.done
		}
	}
	_ = exec.Command("fusermount3", "-u", "-z", m.dir).Run()
	if m.t.Failed() {
		m.t.Logf("--- the log of the mount on %s:\n%s", m.dir, m.logText())
	}
}

// kill ends the client with SIGKILL, as a crash would, and clears the
// mountpoint it leaves behind.
func (m *mount) kill() {
	_ = m.cmd.Process.Signal(syscall.SIGKILL)
	<-m.done
	_ = exec.Command("fusermount3", "-u", "-z", m.dir).Run()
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
