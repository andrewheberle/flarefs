//go:build integration && linux

package integration

import (
	"bytes"
	"io"
	"net"
	"sync"
	"time"
)

// proxy forwards TCP to the server with added latency, and injects faults:
// it can cut every connection, refuse new ones, hold traffic, or cut when it
// sees a chunk upload.
type proxy struct {
	ln     net.Listener
	target string
	delay  time.Duration // each way

	mu      sync.Mutex
	conns   map[net.Conn]struct{}
	down    bool
	stalled bool
	// onUpload runs once, the next time a chunk upload starts.
	onUpload func()
}

func newProxy(target string, delay time.Duration) (*proxy, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	p := &proxy{ln: ln, target: target, delay: delay, conns: map[net.Conn]struct{}{}}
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
	done := make(chan struct{}, 2)
	go func() { p.pump(s, c, true); done <- struct{}{} }()
	go func() { p.pump(c, s, false); done <- struct{}{} }()
	<-done
	_ = c.Close()
	_ = s.Close()
	p.mu.Lock()
	delete(p.conns, c)
	delete(p.conns, s)
	p.mu.Unlock()
}

type packet struct {
	b  []byte
	at time.Time
}

// pump copies src to dst, each read delivered p.delay after it arrived,
// and held while the proxy is stalled. upstream marks the client's side,
// where uploads are spotted.
func (p *proxy) pump(dst, src net.Conn, upstream bool) {
	packets := make(chan packet, 4096)
	go func() {
		defer close(packets)
		buf := make([]byte, 64<<10)
		for {
			n, err := src.Read(buf)
			if n > 0 {
				b := bytes.Clone(buf[:n])
				if upstream && bytes.Contains(b, []byte("PUT /v1/volumes/")) {
					p.uploadSeen()
				}
				packets <- packet{b, time.Now()}
			}
			if err != nil {
				return
			}
		}
	}()
	for pk := range packets {
		time.Sleep(time.Until(pk.at.Add(p.delay)))
		for p.isStalled() {
			time.Sleep(10 * time.Millisecond)
		}
		if _, err := dst.Write(pk.b); err != nil {
			_ = src.Close()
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
