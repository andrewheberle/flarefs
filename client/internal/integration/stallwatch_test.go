//go:build integration && bench

package integration

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// TestScenariosStallWatch checks that the stall watch fails a scenario that
// stops making progress, and shows the requests the proxy hasn't finished
// (#575). Its name has CI's scenario jobs run it, on Linux and Windows.
func TestScenariosStallWatch(t *testing.T) {
	arrived, release := make(chan struct{}), make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		close(arrived)
		<-release
	}))
	defer srv.Close()
	defer close(release)
	p, err := newProxy(srv.Listener.Addr().String(), profile{name: "test"})
	if err != nil {
		t.Fatal(err)
	}
	defer p.close()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPut, "http://"+p.addr()+"/v1/volumes/dev/chunks/held", strings.NewReader("abcd"))
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		if resp, err := http.DefaultClient.Do(req); err == nil {
			_ = resp.Body.Close()
		}
	}()
	<-arrived

	var log stallRecorder
	w := newStallWatch(&log, &mountsTarget{}, func() []*proxy { return []*proxy{p} }, 50*time.Millisecond, 10*time.Millisecond)
	defer w.stop()
	eventually(t, 5*time.Second, "the watch to end", func() bool {
		return strings.Contains(log.text(), "wrangler dev's log")
	})
	got := log.text()
	for _, want := range []string{
		"FAIL: no run finished for ",
		"1 connections accepted",
		"PUT /v1/volumes/dev/chunks/held for host ",
		stageForwarded,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("the watch logged no %q:\n%s", want, got)
		}
	}
}

// stallRecorder keeps what a stallWatch logs.
type stallRecorder struct {
	mu  sync.Mutex
	out strings.Builder
}

func (r *stallRecorder) Helper() {}

func (r *stallRecorder) Logf(format string, args ...any) {
	r.mu.Lock()
	defer r.mu.Unlock()
	fmt.Fprintf(&r.out, format+"\n", args...)
}

func (r *stallRecorder) Errorf(format string, args ...any) { r.Logf("FAIL: "+format, args...) }

func (r *stallRecorder) text() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.out.String()
}
