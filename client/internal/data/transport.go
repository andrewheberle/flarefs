package data

import (
	"net/http"
	"sync"
)

// Transport makes the connections that chunk transfers go over, apart from
// the Session's and the sign-in's, so a stalled one can be left behind.
type Transport struct {
	base *http.Transport

	mu      sync.Mutex
	current *http.Transport
}

// NewTransport returns a Transport whose connections are made as base makes
// its own, with its proxy settings and timeouts, but not shared with it.
func NewTransport(base *http.Transport) *Transport {
	base = base.Clone()
	if base.HTTP2 == nil {
		base.HTTP2 = &http.HTTP2Config{}
	}
	// A frame reaches the reader only once it has all arrived, so one of up
	// to the default 1 MiB could hide a slow download's progress for longer
	// than the stall timeout.
	base.HTTP2.MaxReadFrameSize = maxProgressRead
	return &Transport{base: base, current: base.Clone()}
}

// sharedTransport is what an HTTPFetcher without a Transport uses. It's as
// http.DefaultTransport is.
var sharedTransport = sync.OnceValue(func() *Transport {
	base, ok := http.DefaultTransport.(*http.Transport)
	if !ok {
		// Something replaced it. These are what matters most of it.
		base = &http.Transport{Proxy: http.ProxyFromEnvironment, ForceAttemptHTTP2: true}
	}
	return NewTransport(base)
})

// connections returns what to make the next request with.
func (t *Transport) connections() *http.Transport {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.current
}

// leave has later requests make new connections, once one made with stalled
// has stalled. Cancelling a request needn't close its connection: over
// HTTP/2 it only resets the stream, and the next request would go down the
// same dead connection. Requests under way on stalled's other connections
// carry on.
func (t *Transport) leave(stalled *http.Transport) {
	t.mu.Lock()
	// Of several that stall together, the first replaces it.
	if t.current == stalled {
		t.current = t.base.Clone()
	}
	t.mu.Unlock()
	stalled.CloseIdleConnections()
}
