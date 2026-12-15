//go:build integration

package integration

import (
	"bufio"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

// profile is how the proxy shapes traffic: the latency of the Session's
// messages, the fixed cost of each chunk request, and the bandwidth each
// way, fitted to a place's measurements (#395).
type profile struct {
	name string
	// oneWay is how long the Session's messages take each way: half S1's
	// WebSocket round trip. HTTP that isn't a chunk costs a round trip.
	oneWay time.Duration
	// put, get and cached are what a chunk request costs beyond sending
	// its bytes: an upload, a download from R2, and a download the edge
	// cache answers. Each is S4's time for a 256 KiB chunk at one in
	// flight, less the time to send it at the profile's bandwidth.
	put, get, cached time.Duration
	// up and down are the bandwidth each way, in bytes a second, shared by
	// every connection. Zero is unlimited.
	up, down float64
}

const mib = 1 << 20

// profiles are the ones FLAREFS_PROXY_PROFILE names.
var profiles = map[string]profile{
	// fixed is the proxy before #395: 30 ms each way for everything.
	"fixed": {name: "fixed", oneWay: 30 * time.Millisecond,
		put: 60 * time.Millisecond, get: 60 * time.Millisecond, cached: 60 * time.Millisecond},
	// common is from home, in Perth: S1's WebSocket p50 of 51.2 ms, and
	// S4's 256 KiB PUT of 468 ms, first GET of 180 ms and repeat GET of
	// 22 ms. The uplink is the slope of PUT time against size (6.2 MiB/s),
	// and the downlink S4's best GET throughput (32 MiB/s).
	"common": {name: "common", oneWay: 25600 * time.Microsecond,
		put: 428 * time.Millisecond, get: 172 * time.Millisecond, cached: 14 * time.Millisecond,
		up: 6.2 * mib, down: 32 * mib},
	// limited is from the office, in Perth: S1's WebSocket p50 of 58.1 ms,
	// and S4's 256 KiB PUT of 428 ms, first GET of 206 ms and repeat GET
	// of 43 ms. The uplink is the slope of PUT time against size
	// (1.0 MiB/s), and the downlink S4's best GET throughput (7.6 MiB/s).
	// The fixed cost of a PUT comes out smaller than from home: most of
	// the office's PUT time is the uplink.
	"limited": {name: "limited", oneWay: 29050 * time.Microsecond,
		put: 175 * time.Millisecond, get: 173 * time.Millisecond, cached: 10 * time.Millisecond,
		up: 1.0 * mib, down: 7.6 * mib},
}

// proxyProfile is the profile FLAREFS_PROXY_PROFILE names, common if it's
// unset, with any of its figures the overrides set replaced.
func proxyProfile() (profile, error) {
	return profileFrom(os.Getenv)
}

// profileFrom is proxyProfile, reading the environment with getenv.
func profileFrom(getenv func(string) string) (profile, error) {
	name := getenv("FLAREFS_PROXY_PROFILE")
	if name == "" {
		name = "common"
	}
	pr, ok := profiles[name]
	if !ok {
		return profile{}, fmt.Errorf("FLAREFS_PROXY_PROFILE: no profile %q, want fixed, common or limited", name)
	}
	overridden := false
	for _, d := range []struct {
		env string
		set func(time.Duration)
	}{
		{"FLAREFS_PROXY_RTT", func(d time.Duration) { pr.oneWay = d / 2 }},
		{"FLAREFS_PROXY_PUT_COST", func(d time.Duration) { pr.put = d }},
		{"FLAREFS_PROXY_GET_COST", func(d time.Duration) { pr.get = d }},
		{"FLAREFS_PROXY_CACHED_COST", func(d time.Duration) { pr.cached = d }},
	} {
		v := getenv(d.env)
		if v == "" {
			continue
		}
		dur, err := time.ParseDuration(v)
		if err != nil || dur < 0 {
			return profile{}, fmt.Errorf("%s: %q isn't a duration such as 60ms", d.env, v)
		}
		d.set(dur)
		overridden = true
	}
	for _, r := range []struct {
		env string
		set func(float64)
	}{
		{"FLAREFS_PROXY_UPLINK", func(r float64) { pr.up = r * mib }},
		{"FLAREFS_PROXY_DOWNLINK", func(r float64) { pr.down = r * mib }},
	} {
		v := getenv(r.env)
		if v == "" {
			continue
		}
		rate, err := strconv.ParseFloat(v, 64)
		if err != nil || rate < 0 || math.IsInf(rate, 0) || math.IsNaN(rate) {
			return profile{}, fmt.Errorf("%s: %q isn't a rate in MiB/s, or 0 for unlimited", r.env, v)
		}
		r.set(rate)
		overridden = true
	}
	if overridden {
		pr.name += " with overrides"
	}
	return pr, nil
}

// String gives the profile's figures, for the log.
func (pr profile) String() string {
	rate := func(r float64) string {
		if r == 0 {
			return "unlimited"
		}
		return fmt.Sprintf("%.2g MiB/s", r/mib)
	}
	return fmt.Sprintf("%s: round trip %s, PUT %s, GET %s, cached GET %s, uplink %s, downlink %s",
		pr.name, 2*pr.oneWay, pr.put, pr.get, pr.cached, rate(pr.up), rate(pr.down))
}

// proxy forwards TCP to the server, shaped by a profile, and injects
// faults: it can cut every connection, refuse new ones, hold traffic, or
// cut when it sees a chunk upload.
//
// It reads each connection as HTTP/1.1, a request at a time, so each
// chunk request pays its own cost. A WebSocket upgrade, such as the
// Session's, turns the connection into a byte pump with the profile's
// latency each way.
type proxy struct {
	ln     net.Listener
	target string
	prof   profile
	// up and down are the links every connection shares.
	upLink, downLink *link

	mu      sync.Mutex
	conns   map[net.Conn]struct{}
	down    bool
	stalled bool
	// onUpload runs once, the next time a chunk upload starts.
	onUpload func()
	// served are the chunks a GET has had, which the edge cache answers
	// from then on, and servedFor is the test they were served for.
	served    map[string]bool
	servedFor string
}

func newProxy(target string, prof profile) (*proxy, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	p := &proxy{
		ln: ln, target: target, prof: prof,
		upLink: &link{rate: prof.up}, downLink: &link{rate: prof.down},
		conns: map[net.Conn]struct{}{}, served: map[string]bool{},
	}
	go p.serve()
	return p, nil
}

func (p *proxy) addr() string { return p.ln.Addr().String() }

func (p *proxy) close() {
	_ = p.ln.Close()
	p.cut()
}

func (p *proxy) serve() {
	for {
		c, err := p.ln.Accept()
		if err != nil {
			return
		}
		go p.handle(c)
	}
}

func (p *proxy) handle(c net.Conn) {
	p.mu.Lock()
	down := p.down
	p.mu.Unlock()
	if down {
		_ = c.Close()
		return
	}
	s, err := net.Dial("tcp", p.target)
	if err != nil {
		_ = c.Close()
		return
	}
	p.mu.Lock()
	p.conns[c], p.conns[s] = struct{}{}, struct{}{}
	p.mu.Unlock()
	p.exchange(c, s)
	_ = c.Close()
	_ = s.Close()
	p.mu.Lock()
	delete(p.conns, c)
	delete(p.conns, s)
	p.mu.Unlock()
}

// exchange forwards c's requests to s and s's responses to c, a request at
// a time, until either side closes or a WebSocket upgrade hands the
// connection to pump.
func (p *proxy) exchange(c, s net.Conn) {
	cr, sr := bufio.NewReader(c), bufio.NewReader(s)
	toServer, toClient := p.writer(s, p.upLink), p.writer(c, p.downLink)
	for {
		req, err := http.ReadRequest(cr)
		if err != nil {
			return
		}
		kind := requestKind(req)
		if kind == "put" {
			p.uploadSeen()
		}
		key := req.URL.Path
		if kind == "get" && p.isServed(key) {
			kind = "cached"
		}
		if err := req.Write(toServer); err != nil {
			return
		}
		due := time.Now().Add(p.cost(kind))
		resp, err := http.ReadResponse(sr, req)
		if err != nil {
			return
		}
		time.Sleep(time.Until(due))
		if resp.StatusCode == http.StatusSwitchingProtocols {
			// Written by hand: Response.Write would frame a body the
			// upgrade doesn't have.
			head := fmt.Sprintf("HTTP/%d.%d %s\r\n", resp.ProtoMajor, resp.ProtoMinor, resp.Status)
			if _, err := io.WriteString(toClient, head); err != nil {
				return
			}
			if err := resp.Header.Write(toClient); err != nil {
				return
			}
			if _, err := io.WriteString(toClient, "\r\n"); err != nil {
				return
			}
			// Either reader may already hold the first messages.
			done := make(chan struct{}, 2)
			go func() { p.pump(c, sr, s, p.downLink); done <- struct{}{} }()
			go func() { p.pump(s, cr, c, p.upLink); done <- struct{}{} }()
			<-done
			return
		}
		if kind == "get" && resp.StatusCode == http.StatusOK {
			p.markServed(key)
		}
		err = resp.Write(toClient)
		_ = resp.Body.Close()
		if err != nil || resp.Close || req.Close {
			return
		}
	}
}

// requestKind is "put" or "get" for a chunk upload or download, "session"
// for a WebSocket upgrade, and "other" for any other request.
func requestKind(req *http.Request) string {
	if strings.EqualFold(req.Header.Get("Upgrade"), "websocket") {
		return "session"
	}
	if strings.HasPrefix(req.URL.Path, "/v1/volumes/") && strings.Contains(req.URL.Path, "/chunks/") {
		switch req.Method {
		case http.MethodPut:
			return "put"
		case http.MethodGet:
			return "get"
		}
	}
	return "other"
}

// cost is what a request of kind costs beyond sending its bytes.
func (p *proxy) cost(kind string) time.Duration {
	switch kind {
	case "put":
		return p.prof.put
	case "get":
		return p.prof.get
	case "cached":
		return p.prof.cached
	default:
		return 2 * p.prof.oneWay
	}
}

type packet struct {
	b  []byte
	at time.Time
}

// pump copies src to dst over l, each read delivered the profile's
// one-way latency after it arrived. srcConn is src's connection, closed
// when dst fails.
func (p *proxy) pump(dst net.Conn, src io.Reader, srcConn net.Conn, l *link) {
	packets := make(chan packet, 4096)
	go func() {
		defer close(packets)
		buf := make([]byte, 64<<10)
		for {
			n, err := src.Read(buf)
			if n > 0 {
				packets <- packet{append([]byte(nil), buf[:n]...), time.Now()}
			}
			if err != nil {
				return
			}
		}
	}()
	w := p.writer(dst, l)
	for pk := range packets {
		time.Sleep(time.Until(pk.at.Add(p.prof.oneWay)))
		if _, err := w.Write(pk.b); err != nil {
			_ = srcConn.Close()
			for range packets {
			}
			return
		}
	}
	// src is done: pass that on.
	if tc, ok := dst.(*net.TCPConn); ok {
		_ = tc.CloseWrite()
	} else {
		_ = dst.Close()
	}
	_, _ = io.Copy(io.Discard, src)
}

// link is one direction of the connection to the server, which every
// proxied connection shares: bytes cross it one after another, at rate.
type link struct {
	rate float64 // bytes a second; zero is unlimited

	mu sync.Mutex
	// free is when the link will have sent everything queued so far.
	free time.Time
}

// send waits until n bytes have crossed the link, after those queued
// before them.
func (l *link) send(n int) {
	if l.rate == 0 {
		return
	}
	l.mu.Lock()
	start := time.Now()
	if l.free.After(start) {
		start = l.free
	}
	l.free = start.Add(time.Duration(float64(n) / l.rate * float64(time.Second)))
	done := l.free
	l.mu.Unlock()
	time.Sleep(time.Until(done))
}

// linkPiece is how much one connection sends before the others get a
// turn on a link.
const linkPiece = 16 << 10

// writer writes to dst over l, holding writes while the proxy is
// stalled.
func (p *proxy) writer(dst net.Conn, l *link) io.Writer {
	return writerFunc(func(b []byte) (int, error) {
		written := 0
		for len(b) > 0 {
			n := min(len(b), linkPiece)
			for p.isStalled() {
				time.Sleep(10 * time.Millisecond)
			}
			l.send(n)
			m, err := dst.Write(b[:n])
			written += m
			if err != nil {
				return written, err
			}
			b = b[n:]
		}
		return written, nil
	})
}

type writerFunc func([]byte) (int, error)

func (f writerFunc) Write(b []byte) (int, error) { return f(b) }

func (p *proxy) isServed(key string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.served[key]
}

func (p *proxy) markServed(key string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.served[key] = true
}

// forgetCache empties the edge cache, so the next download of every chunk
// comes from R2, as in a cold run.
func (p *proxy) forgetCache() {
	p.mu.Lock()
	defer p.mu.Unlock()
	clear(p.served)
}

// startTest empties the edge cache if test isn't the one it was filled
// for, so no test is answered from chunks an earlier one downloaded.
func (p *proxy) startTest(test string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if test != p.servedFor {
		clear(p.served)
		p.servedFor = test
	}
}

func (p *proxy) uploadSeen() {
	p.mu.Lock()
	fn := p.onUpload
	p.onUpload = nil
	p.mu.Unlock()
	if fn != nil {
		go fn()
	}
}

// whenUploading runs fn once, as the next chunk upload starts.
func (p *proxy) whenUploading(fn func()) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.onUpload = fn
}

func (p *proxy) isStalled() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.stalled
}

// stall holds all traffic, or lets it go again.
func (p *proxy) stall(on bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.stalled = on
}

// cut closes every open connection.
func (p *proxy) cut() {
	p.mu.Lock()
	defer p.mu.Unlock()
	for c := range p.conns {
		_ = c.Close()
	}
}

// setDown cuts every connection and refuses new ones, or accepts them
// again.
func (p *proxy) setDown(down bool) {
	p.mu.Lock()
	p.down = down
	p.mu.Unlock()
	if down {
		p.cut()
	}
}

// outage takes the proxy down for d.
func (p *proxy) outage(d time.Duration) {
	p.setDown(true)
	time.Sleep(d)
	p.setDown(false)
}
