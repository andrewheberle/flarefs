//go:build integration && linux

package integration

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/andrewheberle/flarefs/client/internal/device"
	"github.com/andrewheberle/flarefs/client/internal/oauth"
	"github.com/andrewheberle/flarefs/client/internal/oauth/oauthtest"
)

// shortTokenTTL is how long the access tokens of the server
// TestSessionRenewsItsSignIn starts last, in seconds:
// FLAREFS_ACCESS_TOKEN_TTL's least.
const shortTokenTTL = 60

// TestSessionRenewsItsSignIn checks that a mount keeps its Session through
// its sign-in's expiries, renewing it in place (ADR 0041). On a server of
// its own whose access tokens last 60 s, so the harness's other tests and
// the scenario budgets keep tokens that last an hour, a file held open for
// writing across two expiries, one while it's written and one idle, is
// committed to itself, with no reconnect and no Conflicted copy, and another
// Session's open of it for writing is refused throughout (ADR 0043).
//
// Its tokens last less than oauth.RefreshMargin, so the mount renews before
// every call it makes, rather than once an hour.
func TestSessionRenewsItsSignIn(t *testing.T) {
	addr, _, _ := startOwnServer(t, "short-tokens", fmt.Sprintf("FLAREFS_ACCESS_TOKEN_TTL:%d", shortTokenTTL))
	a := mountSignedInAt(t, addr, "--metrics-addr", "127.0.0.1:0")
	b := mountSignedInAt(t, addr)
	found := metricsAddr.FindStringSubmatch(a.logText())
	if found == nil {
		t.Fatalf("no metrics address in the log:\n%s", a.logText())
	}
	metrics := found[1]

	f, err := os.OpenFile(a.path("held.txt"), os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	var want bytes.Buffer
	write := func(line string) {
		t.Helper()
		if _, err := f.WriteAt([]byte(line), int64(want.Len())); err != nil {
			t.Fatalf("writing %q: %v", line, err)
		}
		// Fsync commits, through the Handle held open.
		if err := f.Sync(); err != nil {
			t.Fatalf("committing after %q: %v", line, err)
		}
		want.WriteString(line)
	}
	refused := func(when string) {
		t.Helper()
		g, err := os.OpenFile(b.path("held.txt"), os.O_RDWR, 0)
		if err == nil {
			_ = g.Close()
		}
		if !isBusy(err) {
			t.Errorf("another Session's open for writing %s = %v, want EBUSY: the first Session still has it open", when, err)
		}
	}

	write("before\n")
	refused("before the first expiry")
	// Written steadily across the first expiry.
	start := time.Now()
	for i := 0; time.Since(start) < (shortTokenTTL+10)*time.Second; i++ {
		write(fmt.Sprintf("steady %d\n", i))
		time.Sleep(5 * time.Second)
	}
	refused("after the first expiry")
	renewed := metric(t, metrics, `flarefs_session_renewals_total{result="ok"}`)
	if renewed < 1 {
		t.Errorf("%v renewals, want at least one across the first expiry", renewed)
	}

	// Idle across the second, when the mount sends nothing.
	time.Sleep((shortTokenTTL + 10) * time.Second)
	if idle := metric(t, metrics, `flarefs_session_renewals_total{result="ok"}`); idle != renewed {
		t.Errorf("%v renewals while idle, want none: a Session renews only ahead of a call", idle-renewed)
	}
	write("after idle\n")
	refused("after the second expiry")
	if after := metric(t, metrics, `flarefs_session_renewals_total{result="ok"}`); after <= renewed {
		t.Errorf("no renewal after the second expiry: %v before, %v after", renewed, after)
	}
	if err := f.Close(); err != nil {
		t.Fatalf("closing: %v", err)
	}

	got, err := os.ReadFile(b.path("held.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want.Bytes()) {
		t.Errorf("the other Session reads %q, want %q", got, want.Bytes())
	}
	if n := metric(t, metrics, "flarefs_session_reconnects_total"); n != 0 {
		t.Errorf("%v reconnects, want none: renewing keeps the Session", n)
	}
	if n := metric(t, metrics, `flarefs_session_renewals_total{result="refused"}`); n != 0 {
		t.Errorf("%v renewals refused, want none", n)
	}
	for _, line := range []string{"Conflicted copy", "msg=reconnected", "connection lost"} {
		if strings.Contains(a.logText(), line) {
			t.Errorf("the mount's log has %q, want none:\n%s", line, a.logText())
		}
	}
	if n := strings.Count(a.logText(), `msg="session started"`); n != 1 {
		t.Errorf("%d Sessions started, want 1, with one Hello", n)
	}
}

// startOwnServer starts a wrangler dev of the test's own, with vars set, and
// returns its address, the file with its master key, and a function that
// stops it. It's stopped when the test ends, after its mounts, if it hasn't
// been.
func startOwnServer(t *testing.T, name string, vars ...string) (addr, key string, stop func()) {
	t.Helper()
	// A directory of its own each time, as each start makes a new master
	// key, which can't open the Volume key an earlier run's state holds.
	dir := t.TempDir()
	addr, pid, err := startWrangler(dir, name, vars...)
	if err != nil {
		t.Fatal(err)
	}
	stop = sync.OnceFunc(func() { killTree(pid) })
	t.Cleanup(func() {
		stop()
		if t.Failed() {
			if b, err := os.ReadFile(filepath.Join(dir, "wrangler-"+name+".log")); err == nil {
				t.Logf("its wrangler dev's log:\n%s", b)
			}
		}
	})
	return addr, masterKeyFile(dir, name), stop
}

// mountSignedInAt mounts the dev Volume from the server at addr, with a
// new cache, as a new Device, signed in there as flarefs login does.
func mountSignedInAt(t *testing.T, addr string, flags ...string) *mount {
	t.Helper()
	cache, err := os.MkdirTemp(env.tmp, "cache-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(cache) })
	// A Device of its own: signing in for another's would revoke the sign-in
	// its mounts use.
	state := t.TempDir()
	ctx := t.Context()
	id, err := device.ID(ctx, filepath.Join(state, "flarefs"), "")
	if err != nil {
		t.Fatal(err)
	}
	server, err := url.Parse("http://" + addr)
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
	dir, point, extra := newMountpoint(t)
	environ := append(os.Environ(), "XDG_STATE_HOME="+state)
	environ = append(environ, storeSignIn(t, addr, cred.Encode())...)
	return mountVolumeOn(t, volume, addr, cache, dir, point, extra, environ, flags)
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
