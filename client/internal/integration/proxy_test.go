//go:build integration

package integration

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"math"
	"math/rand/v2"
	"net"
	"net/http"
	"os"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

// latency is a delay's median and 99th percentile. With jitter, each
// delay is drawn from a log-normal distribution fitted to the two; without
// it, or with p99 no more than p50, every delay is p50.
type latency struct {
	p50, p99 time.Duration
}

// z99 is the standard normal distribution's 99th percentile.
const z99 = 2.3263478740408408

// draw is a delay from l, with r's next normal variate, or l.p50 if r is
// nil.
func (l latency) draw(r *rand.Rand) time.Duration {
	if r == nil || l.p99 <= l.p50 || l.p50 <= 0 {
		return l.p50
	}
	sigma := math.Log(float64(l.p99)/float64(l.p50)) / z99
	return time.Duration(float64(l.p50) * math.Exp(sigma*r.NormFloat64()))
}

// scaled is l with its median set to p50, and its p99 keeping its ratio to
// the median.
func (l latency) scaled(p50 time.Duration) latency {
	if l.p50 <= 0 {
		return latency{p50: p50, p99: p50}
	}
	return latency{p50: p50, p99: time.Duration(float64(p50) * float64(l.p99) / float64(l.p50))}
}

func (l latency) String() string {
	if l.p99 <= l.p50 {
		return l.p50.String()
	}
	return fmt.Sprintf("%s (p99 %s)", l.p50, l.p99)
}

// profile is how the proxy shapes traffic: the latency of the Session's
// messages, the fixed cost of each chunk request, and the bandwidth each
// way, fitted to a place's measurements (#395).
type profile struct {
	name string
	// oneWay is how long the Session's messages take each way: half S1's
	// WebSocket round trip. HTTP that isn't a chunk costs a round trip.
	oneWay latency
	// put, get and cached are what a chunk request costs beyond sending
	// its bytes: an upload, a download from R2, and a download the edge
	// cache answers. Each is S4's time for a 256 KiB chunk at one in
	// flight, less the time to send it at the profile's bandwidth.
	put, get, cached latency
	// up and down are the bandwidth each way, in bytes a second, shared by
	// every connection. Zero is unlimited.
	up, down float64
}

const mib = 1 << 20

// profiles are the ones FLAREFS_PROXY_PROFILE names. When a change to
// common's figures, or to anything else in the test setup, moves the
// scenario times with no change to FlareFS, add it to setupChanges in
// cmd/flarefs-bench/setup.go in the same pull request, so the README's
// charts mark it.
var profiles = map[string]profile{
	// fixed is the proxy before #395: 30 ms each way for everything, with
	// no jitter.
	"fixed": {name: "fixed", oneWay: ms(30, 30),
		put: ms(60, 60), get: ms(60, 60), cached: ms(60, 60)},
	// common is from home, in Perth: S1's WebSocket p50 of 51.2 ms (p99
	// 53.8 ms), and S4's first GET of 180 ms (262 ms) and repeat GET of
	// 22 ms (28 ms). The uplink is the slope of S4's PUT time against size
	// (6.2 MiB/s), and the downlink S4's best GET throughput (32 MiB/s).
	//
	// The PUT is measured again since ADR 0020 had the Volume's object
	// write chunks to R2, which S4 predates (#504). Workers traces from
	// 2026-12-14 to 2026-12-19 put a lone small upload at 207-211 ms in
	// the Worker (the R2 put in Sydney 126-136 ms, the rest the round trip
	// to the object), and the client's round trip to the edge at a median
	// of 17-25 ms: about 230 ms. The p99 is the small uploads' 645 ms, the
	// Worker's time and the client's round trip, which includes those that
	// waited about 300 ms to check their token in KV (#519).
	"common": {name: "common", oneWay: ms(25.6, 26.9),
		put: ms(230, 640), get: ms(172, 254), cached: ms(14, 20),
		up: 6.2 * mib, down: 32 * mib},
	// limited is from the office, in Perth: S1's WebSocket p50 of 58.1 ms
	// (p99 79.7 ms), and S4's 256 KiB PUT of 428 ms (p99 601 ms), first GET
	// of 206 ms (271 ms) and repeat GET of 43 ms. S4's repeat GET p99 of
	// 363 ms was most likely the office's overloaded NAT gateway, not the
	// edge cache, so the cached GET's p99 keeps common's ratio to its
	// median instead. The uplink is the slope of PUT time against size
	// (1.0 MiB/s), and the downlink S4's best GET throughput (7.6 MiB/s).
	// The fixed cost of a PUT comes out smaller than from home: most of
	// the office's PUT time is the uplink. Unlike common's, it hasn't been
	// measured again since ADR 0020 (#504).
	"limited": {name: "limited", oneWay: ms(29.05, 39.85),
		put: ms(175, 348), get: ms(173, 238), cached: ms(10, 14.3),
		up: 1.0 * mib, down: 7.6 * mib},
}

// ms is a latency of p50 and p99 milliseconds.
func ms(p50, p99 float64) latency {
	return latency{
		p50: time.Duration(p50 * float64(time.Millisecond)),
		p99: time.Duration(p99 * float64(time.Millisecond)),
	}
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
		{"FLAREFS_PROXY_RTT", func(d time.Duration) { pr.oneWay = pr.oneWay.scaled(d / 2) }},
		{"FLAREFS_PROXY_PUT_COST", func(d time.Duration) { pr.put = pr.put.scaled(d) }},
		{"FLAREFS_PROXY_GET_COST", func(d time.Duration) { pr.get = pr.get.scaled(d) }},
		{"FLAREFS_PROXY_CACHED_COST", func(d time.Duration) { pr.cached = pr.cached.scaled(d) }},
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
	return fmt.Sprintf("%s: one way %s, PUT %s, GET %s, cached GET %s, uplink %s, downlink %s",
		pr.name, pr.oneWay, pr.put, pr.get, pr.cached, rate(pr.up), rate(pr.down))
}

// proxy forwards TCP to the server, shaped by a profile, and injects
// faults: it can cut every connection, refuse new ones, hold traffic, or
// cut when it sees a chunk upload.
//
// It reads each connection as HTTP/1.1, a request at a time, so each
// chunk request pays its own cost. A request reaches the server after its
// bytes have crossed the uplink and its cost has passed, less the one way
// its response takes back, so what the server does in reply, such as
// landing a Commit held for an uploaded chunk (ADR 0021), happens when it
// would over the network (#504). A WebSocket upgrade, such as the
// Session's, turns the connection into a byte pump with the profile's
// latency each way. With jitter, each cost and latency is drawn afresh.
type proxy struct {
	ln     net.Listener
	target string
	prof   profile
	// up and down are the links every connection shares.
	upLink, downLink *link

	mu    sync.Mutex
	conns map[net.Conn]struct{}
	// tracked are the open connections, and how far each one's request has
	// got.
	tracked map[*proxied]struct{}
	// accepted counts the connections accepted.
	accepted int
	down     bool
	stalled  bool
	// holding holds what the server sends on the Session's connections,
	// and holdAtUpload sets it as the next chunk upload starts.
	holding, holdAtUpload bool
	// onUpload runs once, the next time a chunk upload starts.
	onUpload func()
	// served are the chunks the edge cache has, which answers their GETs:
	// those a GET has had, and those an upload created, as the Worker
	// caches both.
	// servedFor is the test they were served for.
	served    map[string]bool
	servedFor string
	// forgotten counts the times forgetCache emptied the edge cache. The
	// Worker keys its cache by the request's host, so a chunk request gets
	// a new one each time, and misses wrangler dev's cache as well.
	forgotten int

	// jitter draws the delays, while jitterOn; nil is no jitter.
	jitter   *rand.Rand
	jitterOn bool
}

func newProxy(target string, prof profile) (*proxy, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	p := &proxy{
		ln: ln, target: target, prof: prof,
		upLink: &link{rate: prof.up}, downLink: &link{rate: prof.down},
		conns: map[net.Conn]struct{}{}, tracked: map[*proxied]struct{}{}, served: map[string]bool{},
	}
	go p.serve()
	return p, nil
}

// withJitter draws every delay from the profile's distributions, with
// seed, from now on.
func (p *proxy) withJitter(seed uint64) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.jitter = rand.New(rand.NewPCG(seed, seed))
	p.jitterOn = true
}

// setJitter turns jitter off or back on, returning whether it was on.
func (p *proxy) setJitter(on bool) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	was := p.jitterOn
	p.jitterOn = on && p.jitter != nil
	return was
}

// delay is a delay drawn from l.
func (p *proxy) delay(l latency) time.Duration {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.jitterOn {
		return l.draw(nil)
	}
	return l.draw(p.jitter)
}

func (p *proxy) addr() string { return p.ln.Addr().String() }

func (p *proxy) close() {
	_ = p.ln.Close()
	p.cut()
}

func (p *proxy) serve() {
	// On Windows, an accept can stay pending, with connections waiting,
	// while the thread that started it is blocked in a call on a mount. Go
	// lends a waiting goroutine's thread to others, such as a test's file
	// calls on a mount whose traffic comes through here. Then they wait for
	// the mount, the mount for its uploads, and the uploads for this accept
	// (#575). So the accepts get a thread nothing else uses, which ends with
	// this goroutine.
	runtime.LockOSThread()
	for {
		c, err := p.ln.Accept()
		if err != nil {
			return
		}
		p.mu.Lock()
		p.accepted++
		p.mu.Unlock()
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
	x := p.track(c)
	defer p.untrack(x)
	s, err := net.Dial("tcp", p.target)
	if err != nil {
		_ = c.Close()
		return
	}
	p.reach(x, stageDialled)
	p.mu.Lock()
	x.to = s.LocalAddr().String()
	p.conns[c], p.conns[s] = struct{}{}, struct{}{}
	p.mu.Unlock()
	p.exchange(c, s, x)
	_ = c.Close()
	_ = s.Close()
	p.mu.Lock()
	delete(p.conns, c)
	delete(p.conns, s)
	p.mu.Unlock()
}

// exchange forwards c's requests to s and s's responses to c, a request at
// a time, until either side closes or a WebSocket upgrade hands the
// connection to pump. It records in x how far each request gets.
func (p *proxy) exchange(c, s net.Conn, x *proxied) {
	cr, sr := bufio.NewReader(c), bufio.NewReader(s)
	toClient := p.writer(c, p.downLink)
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
		if host := p.edgeHost(); host != "" && (kind == "put" || kind == "get") {
			req.Host = host
		}
		p.begin(x, req)
		if kind == "get" && p.isServed(key) {
			kind = "cached"
		}
		// The request crosses the uplink here, but is held from the
		// server until its cost, less the way back, has passed.
		var held bytes.Buffer
		if err := req.Write(p.writer(&held, p.upLink)); err != nil {
			return
		}
		p.reach(x, stageBody)
		cost := p.cost(kind)
		due := time.Now().Add(cost)
		back := min(p.delay(p.prof.oneWay), cost)
		time.Sleep(cost - back)
		if _, err := p.writer(s, &link{}).Write(held.Bytes()); err != nil {
			return
		}
		p.reach(x, stageForwarded)
		resp, err := http.ReadResponse(sr, req)
		if err != nil {
			return
		}
		p.reach(x, stageAnswered)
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
			p.finish(x)
			// Either reader may already hold the first messages.
			done := make(chan struct{}, 2)
			go func() { p.pump(c, sr, s, p.downLink); done <- struct{}{} }()
			go func() { p.pump(s, cr, c, p.upLink); done <- struct{}{} }()
			<-done
			return
		}
		// The Worker caches a chunk an upload created, but not one it found
		// already there (200), as well as one it read from R2.
		created := kind == "put" && resp.StatusCode == http.StatusCreated
		if created || kind == "get" && resp.StatusCode == http.StatusOK {
			p.markServed(key)
		}
		err = resp.Write(toClient)
		_ = resp.Body.Close()
		if err != nil || resp.Close || req.Close {
			return
		}
		p.finish(x)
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
		return p.delay(p.prof.put)
	case "get":
		return p.delay(p.prof.get)
	case "cached":
		return p.delay(p.prof.cached)
	default:
		return p.delay(p.prof.oneWay) + p.delay(p.prof.oneWay)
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
		// Writing in order keeps the delays from ever going backwards: a
		// short draw after a long one waits for the long one to be sent.
		time.Sleep(time.Until(pk.at.Add(p.delay(p.prof.oneWay))))
		for l == p.downLink && p.isHolding() {
			time.Sleep(10 * time.Millisecond)
		}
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
func (p *proxy) writer(dst io.Writer, l *link) io.Writer {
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
// comes from R2, as in a cold run or another data centre.
func (p *proxy) forgetCache() {
	p.mu.Lock()
	defer p.mu.Unlock()
	clear(p.served)
	p.forgotten++
}

// edgeHost is the host chunk requests are sent on with, or "" for their own.
func (p *proxy) edgeHost() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.forgotten == 0 {
		return ""
	}
	return fmt.Sprintf("edge-%d.flarefs.test", p.forgotten)
}

// startTest empties the edge cache if test isn't the one it was filled
// for, so no test is answered from chunks an earlier one uploaded or downloaded.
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
	if p.holdAtUpload {
		// Before the upload goes on, so no reply after it gets through.
		p.holding, p.holdAtUpload = true, false
	}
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

func (p *proxy) isHolding() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.holding
}

// loseRepliesAtUpload holds what the server sends on the Session's
// connections from the moment the next chunk upload starts, before the
// upload goes on, while what the client sends goes on. Once landed reports
// true, or timeout passes, it cuts every connection: the server acted on
// the calls sent meanwhile, and their replies are lost. Chunk requests and
// their responses go on as usual. The channel reports whether landed did.
func (p *proxy) loseRepliesAtUpload(landed func() bool, timeout time.Duration) <-chan bool {
	done := make(chan bool, 1)
	p.mu.Lock()
	defer p.mu.Unlock()
	p.holdAtUpload = true
	p.onUpload = func() { p.cutOnceLanded(landed, timeout, done) }
	return done
}

// loseReplies is loseRepliesAtUpload from now on, for calls that upload
// nothing, such as a Commit of chunks the Volume has.
func (p *proxy) loseReplies(landed func() bool, timeout time.Duration) <-chan bool {
	done := make(chan bool, 1)
	p.mu.Lock()
	p.holding = true
	p.mu.Unlock()
	go p.cutOnceLanded(landed, timeout, done)
	return done
}

// cutOnceLanded waits until landed reports true, or timeout passes, then
// cuts every connection and stops holding what the server sends, and
// sends done whether landed did.
func (p *proxy) cutOnceLanded(landed func() bool, timeout time.Duration, done chan<- bool) {
	deadline := time.Now().Add(timeout)
	ok := landed()
	for !ok && time.Now().Before(deadline) {
		time.Sleep(50 * time.Millisecond)
		ok = landed()
	}
	p.cut()
	p.mu.Lock()
	p.holding = false
	p.mu.Unlock()
	done <- ok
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
