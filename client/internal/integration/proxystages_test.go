//go:build integration

package integration

import (
	"cmp"
	"fmt"
	"net"
	"net/http"
	"slices"
	"strings"
	"time"
)

// The stages a proxied request passes, in order. The first two are its
// connection's, so only a connection's first request has them.
const (
	stageAccepted  = "accepted"
	stageDialled   = "dialled"
	stageHeaders   = "headers read"
	stageBody      = "body read"
	stageForwarded = "forwarded"
	stageAnswered  = "answered"
)

// stageTime is when a request reached a stage.
type stageTime struct {
	stage string
	at    time.Time
}

// proxied is a connection through the proxy, and how far its latest
// request has got, so a stall shows where the request is held (#575).
// proxy.mu guards it.
type proxied struct {
	// request is the request's method, path and host, or empty until one
	// has been read.
	request string
	// from is the client's end of the connection, and to the proxy's end
	// of the one to the server.
	from, to string
	reached  []stageTime
	// finished says the latest request was answered in full, or became a
	// WebSocket, so nothing is waiting.
	finished bool
}

// track records c as accepted, until untrack.
func (p *proxy) track(c net.Conn) *proxied {
	x := &proxied{from: c.RemoteAddr().String(), reached: []stageTime{{stageAccepted, time.Now()}}}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.tracked[x] = struct{}{}
	return x
}

func (p *proxy) untrack(x *proxied) {
	p.mu.Lock()
	defer p.mu.Unlock()
	delete(p.tracked, x)
}

// reach records that x's request has got to stage.
func (p *proxy) reach(x *proxied, stage string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	x.reached = append(x.reached, stageTime{stage, time.Now()})
}

// begin records that req's headers have been read from x. Its body may
// still be on the way.
func (p *proxy) begin(x *proxied, req *http.Request) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if x.finished {
		x.reached, x.finished = nil, false
	}
	x.request = fmt.Sprintf("%s %s for host %s", req.Method, req.URL.Path, req.Host)
	x.reached = append(x.reached, stageTime{stageHeaders, time.Now()})
}

// finish records that x's request is done.
func (p *proxy) finish(x *proxied) {
	p.mu.Lock()
	defer p.mu.Unlock()
	x.finished = true
}

// hopsReport says, for each proxy, how many connections it has accepted and
// which requests it hasn't finished. A request its client has sent that no
// proxy lists hasn't been accepted. It leaves out proxies whose connections
// have all closed, such as those of mounts since replaced.
func hopsReport(hops []*proxy) string {
	var b strings.Builder
	for _, p := range hops {
		p.mu.Lock()
		accepted, open := p.accepted, len(p.tracked)
		p.mu.Unlock()
		if accepted > 0 && open == 0 {
			continue
		}
		fmt.Fprintf(&b, "%s to %s, %d connections accepted, unfinished:\n%s\n", p.addr(), p.target, accepted, p.unfinished())
	}
	return b.String()
}

// unfinished describes each request the proxy hasn't answered in full, and
// each connection that has yet to send one, oldest first, a line each: the
// stages it has reached, and how long it has been at the last.
func (p *proxy) unfinished() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	var open []*proxied
	for x := range p.tracked {
		if !x.finished {
			open = append(open, x)
		}
	}
	if len(open) == 0 {
		return "none"
	}
	slices.SortFunc(open, func(a, b *proxied) int {
		return cmp.Or(a.reached[0].at.Compare(b.reached[0].at), cmp.Compare(a.from, b.from))
	})
	now := time.Now()
	lines := make([]string, len(open))
	for i, x := range open {
		first, last := x.reached[0], x.reached[len(x.reached)-1]
		var b strings.Builder
		fmt.Fprintf(&b, "%s: %s at %s", cmp.Or(x.request, "no request yet"), first.stage, first.at.UTC().Format("15:04:05.000"))
		for _, s := range x.reached[1:] {
			fmt.Fprintf(&b, ", %s +%s", s.stage, s.at.Sub(first.at).Round(time.Millisecond))
		}
		fmt.Fprintf(&b, "; there for %s (client %s, to the server from %s)", now.Sub(last.at).Round(time.Millisecond), x.from, cmp.Or(x.to, "nowhere yet"))
		lines[i] = b.String()
	}
	return strings.Join(lines, "\n")
}
