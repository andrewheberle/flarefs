//go:build integration

package integration

import (
	"bufio"
	"bytes"
	"io"
	"math"
	"math/rand/v2"
	"net"
	"net/http"
	"net/http/httptest"
	"runtime/pprof"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// TestProxyShapes checks that the proxy charges each kind of request its
// cost and bandwidth, against a stand-in server.
func TestProxyShapes(t *testing.T) {
	const chunk = 256 << 10
	// arrivals has the time each upload's body reached the server.
	arrivals := make(chan time.Time, 16)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Header.Get("Upgrade") == "websocket":
			hj, _ := w.(http.Hijacker)
			c, rw, err := hj.Hijack()
			if err != nil {
				return
			}
			defer func() { _ = c.Close() }()
			_, _ = rw.WriteString("HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\n\r\n")
			_ = rw.Flush()
			_, _ = io.Copy(c, rw)
		case r.Method == http.MethodPut:
			_, _ = io.Copy(io.Discard, r.Body)
			arrivals <- time.Now()
			// The Worker answers 200 to an upload of a chunk it already has.
			if r.URL.Path == "/v1/volumes/dev/chunks/d" {
				w.WriteHeader(http.StatusOK)
				return
			}
			w.WriteHeader(http.StatusCreated)
		case r.URL.Path == "/v1/volumes/dev/chunks/a" || r.URL.Path == "/v1/volumes/dev/chunks/b" || r.URL.Path == "/v1/volumes/dev/chunks/d":
			_, _ = w.Write(make([]byte, chunk))
		default:
			w.WriteHeader(http.StatusNoContent)
		}
	}))
	defer srv.Close()
	prof := profile{name: "test", oneWay: ms(20, 0),
		put: ms(100, 0), get: ms(80, 0), cached: ms(10, 0),
		up: 1 * mib, down: 4 * mib}
	p, err := newProxy(srv.Listener.Addr().String(), prof)
	if err != nil {
		t.Fatal(err)
	}
	defer p.close()
	base := "http://" + p.addr()
	// transfer is how long n bytes take at rate.
	transfer := func(n int, rate float64) time.Duration {
		return time.Duration(float64(n) / rate * float64(time.Second))
	}
	do := func(t *testing.T, method, path string, body int) time.Duration {
		t.Helper()
		var r io.Reader
		if body > 0 {
			r = bytes.NewReader(make([]byte, body))
		}
		req, err := http.NewRequestWithContext(t.Context(), method, base+path, r)
		if err != nil {
			t.Fatal(err)
		}
		start := time.Now()
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = io.Copy(io.Discard, resp.Body)
		_ = resp.Body.Close()
		return time.Since(start)
	}

	for _, tc := range []struct {
		name         string
		method, path string
		body         int
		want         time.Duration
	}{
		{"an upload pays its cost and the uplink", http.MethodPut, "/v1/volumes/dev/chunks/c", 2 * chunk, prof.put.p50 + transfer(2*chunk, prof.up)},
		{"a download pays its cost and the downlink", http.MethodGet, "/v1/volumes/dev/chunks/a", 0, prof.get.p50 + transfer(chunk, prof.down)},
		{"a repeat download costs the cache's", http.MethodGet, "/v1/volumes/dev/chunks/a", 0, prof.cached.p50 + transfer(chunk, prof.down)},
		{"other requests cost a round trip", http.MethodGet, "/v1/other", 0, 2 * prof.oneWay.p50},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := do(t, tc.method, tc.path, tc.body)
			if got < tc.want || got > tc.want+150*time.Millisecond {
				t.Errorf("%s %s took %s, want %s", tc.method, tc.path, got, tc.want)
			}
		})
	}
	for len(arrivals) > 0 {
		<-arrivals
	}

	// A Commit sent alongside its chunks is held until the chunks are
	// recorded (ADR 0021), so an upload must reach the server when it
	// would over the network: after its cost, less the one way its
	// response takes back. Reaching it at once let the Commit's reply
	// overtake the upload by nearly its whole cost (#504).
	t.Run("an upload reaches the server one way before its response returns", func(t *testing.T) {
		start := time.Now()
		got := do(t, http.MethodPut, "/v1/volumes/dev/chunks/e", chunk)
		arrived := (<-arrivals).Sub(start)
		if want := prof.put.p50 - prof.oneWay.p50 + transfer(chunk, prof.up); arrived < want {
			t.Errorf("the upload reached the server after %s, want at least %s", arrived, want)
		}
		if want := prof.put.p50 + transfer(chunk, prof.up); got < want || got > want+150*time.Millisecond {
			t.Errorf("the upload took %s, want %s", got, want)
		}
	})

	t.Run("a first download of an uploaded chunk costs the cache's", func(t *testing.T) {
		do(t, http.MethodPut, "/v1/volumes/dev/chunks/b", chunk)
		// Halfway between a hit and a miss.
		mid := (prof.cached.p50+prof.get.p50)/2 + transfer(chunk, prof.down)
		if got := do(t, http.MethodGet, "/v1/volumes/dev/chunks/b", 0); got >= mid {
			t.Errorf("the download took %s, want a cache hit under %s", got, mid)
		}
	})

	t.Run("a first download of a chunk an upload found already there comes from R2", func(t *testing.T) {
		do(t, http.MethodPut, "/v1/volumes/dev/chunks/d", chunk)
		<-arrivals
		if got, want := do(t, http.MethodGet, "/v1/volumes/dev/chunks/d", 0), prof.get.p50+transfer(chunk, prof.down); got < want {
			t.Errorf("the download took %s, want at least %s", got, want)
		}
	})

	t.Run("a download after forgetting the cache comes from R2", func(t *testing.T) {
		p.forgetCache()
		got, want := do(t, http.MethodGet, "/v1/volumes/dev/chunks/a", 0), prof.get.p50+transfer(chunk, prof.down)
		if got < want {
			t.Errorf("the download took %s, want at least %s", got, want)
		}
	})

	t.Run("a new test starts with an empty cache", func(t *testing.T) {
		// Halfway between a hit and a miss.
		mid := (prof.cached.p50+prof.get.p50)/2 + transfer(chunk, prof.down)
		p.startTest("one")
		do(t, http.MethodGet, "/v1/volumes/dev/chunks/b", 0)
		p.startTest("one")
		if got := do(t, http.MethodGet, "/v1/volumes/dev/chunks/b", 0); got >= mid {
			t.Errorf("a repeat download in the same test took %s, want a cache hit under %s", got, mid)
		}
		p.startTest("two")
		if got := do(t, http.MethodGet, "/v1/volumes/dev/chunks/b", 0); got < mid {
			t.Errorf("the first download in a new test took %s, want a miss over %s", got, mid)
		}
	})

	t.Run("uploads share the uplink", func(t *testing.T) {
		var wg sync.WaitGroup
		start := time.Now()
		for range 2 {
			wg.Go(func() { do(t, http.MethodPut, "/v1/volumes/dev/chunks/d", chunk) })
		}
		wg.Wait()
		if got, want := time.Since(start), prof.put.p50+transfer(2*chunk, prof.up); got < want {
			t.Errorf("two uploads at once took %s, want at least %s", got, want)
		}
	})

	t.Run("an upgrade becomes a pump with the profile's latency", func(t *testing.T) {
		c, err := net.Dial("tcp", p.addr())
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = c.Close() }()
		start := time.Now()
		_, _ = io.WriteString(c, "GET /v1/volumes/dev/session HTTP/1.1\r\nHost: x\r\nUpgrade: websocket\r\nConnection: Upgrade\r\n\r\n")
		br := bufio.NewReader(c)
		resp, err := http.ReadResponse(br, nil)
		if err != nil {
			t.Fatal(err)
		}
		if resp.StatusCode != http.StatusSwitchingProtocols {
			t.Fatalf("upgrade: %s", resp.Status)
		}
		if got := time.Since(start); got < 2*prof.oneWay.p50 {
			t.Errorf("the upgrade took %s, want at least a round trip of %s", got, 2*prof.oneWay.p50)
		}
		start = time.Now()
		_, _ = io.WriteString(c, "ping")
		got := make([]byte, 4)
		if _, err := io.ReadFull(br, got); err != nil {
			t.Fatal(err)
		}
		if string(got) != "ping" {
			t.Errorf("echoed %q, want ping", got)
		}
		if took := time.Since(start); took < 2*prof.oneWay.p50 {
			t.Errorf("the echo took %s, want at least a round trip of %s", took, 2*prof.oneWay.p50)
		}
	})
}

// TestProxyUnfinished checks that the proxy says how far each unfinished
// request has got, and leaves out idle connections and WebSockets.
func TestProxyUnfinished(t *testing.T) {
	arrived, release := make(chan struct{}, 1), make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut {
			_, _ = io.Copy(io.Discard, r.Body)
			arrived <- struct{}{}
			<-release
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()
	p, err := newProxy(srv.Listener.Addr().String(), profile{name: "test"})
	if err != nil {
		t.Fatal(err)
	}
	defer p.close()
	const path = "/v1/volumes/dev/chunks/a"
	dial := func(t *testing.T, send string) net.Conn {
		t.Helper()
		c, err := net.Dial("tcp", p.addr())
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = c.Close() })
		if _, err := io.WriteString(c, send); err != nil {
			t.Fatal(err)
		}
		return c
	}
	// line waits until the one unfinished request's line has want, and
	// checks that it doesn't have not.
	line := func(t *testing.T, want, not string) {
		t.Helper()
		eventually(t, 5*time.Second, "a line with "+want, func() bool { return strings.Contains(p.unfinished(), want) })
		if got := p.unfinished(); strings.Contains(got, not) || strings.Contains(got, "\n") {
			t.Errorf("got %q, want one line without %q", got, not)
		}
	}
	none := func(t *testing.T) {
		t.Helper()
		eventually(t, 5*time.Second, "nothing unfinished", func() bool { return p.unfinished() == "none" })
	}

	none(t)
	t.Run("a connection without a request", func(t *testing.T) {
		c := dial(t, "")
		line(t, stageDialled, stageHeaders)
		_ = c.Close()
		none(t)
	})
	t.Run("a request whose body is on the way", func(t *testing.T) {
		c := dial(t, "PUT "+path+" HTTP/1.1\r\nHost: x\r\nContent-Length: 4\r\n\r\nab")
		line(t, stageHeaders, stageBody)
		_ = c.Close()
		none(t)
	})
	t.Run("a request the server holds, then answers", func(t *testing.T) {
		p.forgetCache()
		c := dial(t, "PUT "+path+" HTTP/1.1\r\nHost: x\r\nContent-Length: 4\r\n\r\nabcd")
		<-arrived
		line(t, stageForwarded, stageAnswered)
		if got, want := p.unfinished(), "PUT "+path+" for host edge-1.flarefs.test: "; !strings.HasPrefix(got, want) {
			t.Errorf("got %q, want it to start with %q", got, want)
		}
		close(release)
		br := bufio.NewReader(c)
		if _, err := http.ReadResponse(br, nil); err != nil {
			t.Fatal(err)
		}
		none(t)
		// The connection's next request starts afresh.
		if _, err := io.WriteString(c, "PUT "+path+" HTTP/1.1\r\nHost: x\r\nContent-Length: 4\r\n\r\nab"); err != nil {
			t.Fatal(err)
		}
		line(t, stageHeaders, stageAccepted)
	})
}

// TestProxyAcceptsOnItsOwnThread checks that a proxy's accepts have a thread
// nothing else uses. Without one, on Windows, this process's file calls on a
// mount could block the thread an accept needs to complete, and wait for that
// accept in turn (#575). That depends on which threads Go picks, so this
// checks the goroutine rather than the deadlock, which list-folder's seeding
// hit in about 1 run in 6 of its CI job.
func TestProxyAcceptsOnItsOwnThread(t *testing.T) {
	p, err := newProxy("127.0.0.1:1", profile{name: "test"})
	if err != nil {
		t.Fatal(err)
	}
	defer p.close()
	// accepting has the first line of each goroutine in serve, such as
	// "goroutine 7 [IO wait, locked to thread]:".
	accepting := func() []string {
		var dump strings.Builder
		if err := pprof.Lookup("goroutine").WriteTo(&dump, 2); err != nil {
			t.Fatal(err)
		}
		var found []string
		for g := range strings.SplitSeq(dump.String(), "\n\n") {
			if strings.Contains(g, "(*proxy).serve(") && strings.Contains(g, ".Accept(") {
				first, _, _ := strings.Cut(g, "\n")
				found = append(found, first)
			}
		}
		return found
	}
	// The harness's proxy, and this one.
	eventually(t, 5*time.Second, "two proxies accepting", func() bool { return len(accepting()) >= 2 })
	for _, g := range accepting() {
		if !strings.Contains(g, "locked to thread") {
			t.Errorf("a proxy accepts on a thread it shares: %s", g)
		}
	}
}

// TestProxyProfile checks how FLAREFS_PROXY_PROFILE and the overrides pick
// the proxy's figures.
func TestProxyProfile(t *testing.T) {
	common, fixed := profiles["common"], profiles["fixed"]
	withRTT := common
	withRTT.name, withRTT.oneWay = "common with overrides", common.oneWay.scaled(50*time.Millisecond)
	limitedRates := profiles["limited"]
	limitedRates.name, limitedRates.up, limitedRates.down = "limited with overrides", 2*mib, 0
	costs := fixed
	costs.name = "fixed with overrides"
	costs.put, costs.get, costs.cached = fixed.put.scaled(time.Second), fixed.get.scaled(200*time.Millisecond), fixed.cached.scaled(0)
	for _, tc := range []struct {
		name    string
		env     map[string]string
		want    profile
		wantErr string
	}{
		{"unset is common", nil, common, ""},
		{"a named profile", map[string]string{"FLAREFS_PROXY_PROFILE": "fixed"}, fixed, ""},
		{"an unknown profile", map[string]string{"FLAREFS_PROXY_PROFILE": "custom"}, profile{}, "FLAREFS_PROXY_PROFILE"},
		{"the round trip is halved each way", map[string]string{"FLAREFS_PROXY_RTT": "100ms"}, withRTT, ""},
		{"rates in MiB/s, 0 unlimited", map[string]string{"FLAREFS_PROXY_PROFILE": "limited", "FLAREFS_PROXY_UPLINK": "2", "FLAREFS_PROXY_DOWNLINK": "0"}, limitedRates, ""},
		{"costs", map[string]string{"FLAREFS_PROXY_PROFILE": "fixed", "FLAREFS_PROXY_PUT_COST": "1s", "FLAREFS_PROXY_GET_COST": "200ms", "FLAREFS_PROXY_CACHED_COST": "0s"}, costs, ""},
		{"a duration without a unit", map[string]string{"FLAREFS_PROXY_PUT_COST": "400"}, profile{}, "FLAREFS_PROXY_PUT_COST"},
		{"a negative duration", map[string]string{"FLAREFS_PROXY_RTT": "-1ms"}, profile{}, "FLAREFS_PROXY_RTT"},
		{"a rate that isn't a number", map[string]string{"FLAREFS_PROXY_UPLINK": "fast"}, profile{}, "FLAREFS_PROXY_UPLINK"},
		{"a negative rate", map[string]string{"FLAREFS_PROXY_DOWNLINK": "-1"}, profile{}, "FLAREFS_PROXY_DOWNLINK"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := profileFrom(func(k string) string { return tc.env[k] })
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("got %v, %v; want an error naming %s", got, err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got != tc.want {
				t.Errorf("got %v, want %v", got, tc.want)
			}
		})
	}
}

// TestLatency checks the delays a latency draws, with and without jitter.
func TestLatency(t *testing.T) {
	l := ms(100, 150)
	t.Run("without jitter every delay is p50", func(t *testing.T) {
		if got := l.draw(nil); got != l.p50 {
			t.Errorf("got %s, want %s", got, l.p50)
		}
	})
	t.Run("with p99 at p50 there's no jitter", func(t *testing.T) {
		r := rand.New(rand.NewPCG(1, 1))
		if got := ms(30, 30).draw(r); got != 30*time.Millisecond {
			t.Errorf("got %s, want 30ms", got)
		}
	})
	t.Run("draws fit p50 and p99", func(t *testing.T) {
		r := rand.New(rand.NewPCG(1, 2))
		const n = 20000
		ds := make([]time.Duration, n)
		for i := range ds {
			ds[i] = l.draw(r)
		}
		slices.Sort(ds)
		for _, q := range []struct {
			name      string
			got, want time.Duration
		}{
			{"p50", ds[n/2], l.p50},
			{"p99", ds[n*99/100], l.p99},
		} {
			if off := math.Abs(float64(q.got-q.want)) / float64(q.want); off > 0.05 {
				t.Errorf("%s is %s, want %s within 5%%", q.name, q.got, q.want)
			}
		}
	})
	t.Run("a seed gives the same delays", func(t *testing.T) {
		a, b := rand.New(rand.NewPCG(7, 7)), rand.New(rand.NewPCG(7, 7))
		for range 10 {
			if x, y := l.draw(a), l.draw(b); x != y {
				t.Fatalf("one seed drew %s and %s", x, y)
			}
		}
	})
	t.Run("scaling keeps p99's ratio to p50", func(t *testing.T) {
		if got, want := l.scaled(200*time.Millisecond), ms(200, 300); got != want {
			t.Errorf("got %v, want %v", got, want)
		}
	})
}

// TestProxyJitter checks that the proxy draws its delays with jitter, and
// that turning jitter off gives p50 again.
func TestProxyJitter(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()
	prof := profile{name: "test", oneWay: ms(10, 40)}
	p, err := newProxy(srv.Listener.Addr().String(), prof)
	if err != nil {
		t.Fatal(err)
	}
	defer p.close()
	p.withJitter(1)
	// spread is the gap between the fastest and slowest of ten requests.
	spread := func(t *testing.T) (fastest, slowest time.Duration) {
		t.Helper()
		fastest = time.Hour
		for range 10 {
			start := time.Now()
			resp, err := http.Get("http://" + p.addr() + "/v1/other")
			if err != nil {
				t.Fatal(err)
			}
			_ = resp.Body.Close()
			took := time.Since(start)
			fastest, slowest = min(fastest, took), max(slowest, took)
		}
		return fastest, slowest
	}
	t.Run("with jitter, delays vary", func(t *testing.T) {
		if fastest, slowest := spread(t); slowest-fastest < 10*time.Millisecond {
			t.Errorf("ten requests took %s to %s, want them spread", fastest, slowest)
		}
	})
	t.Run("without jitter, each is a round trip at p50", func(t *testing.T) {
		if !p.setJitter(false) {
			t.Error("setJitter said jitter was off")
		}
		defer p.setJitter(true)
		fastest, slowest := spread(t)
		if fastest < 2*prof.oneWay.p50 || slowest > 2*prof.oneWay.p50+15*time.Millisecond {
			t.Errorf("ten requests took %s to %s, want each about %s", fastest, slowest, 2*prof.oneWay.p50)
		}
	})
}
