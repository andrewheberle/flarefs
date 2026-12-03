package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// A result is one operation at one chunk size and parallelism.
type result struct {
	Label    string         `json:"label"`
	Mode     string         `json:"mode"`
	Op       string         `json:"op"`
	Size     int            `json:"size"`
	Parallel int            `json:"parallel"`
	Count    int            `json:"count"`
	Failed   int            `json:"failed"`
	P50ms    float64        `json:"p50_ms"`
	P90ms    float64        `json:"p90_ms"`
	P99ms    float64        `json:"p99_ms"`
	MiBps    float64        `json:"mib_per_s"`
	Statuses map[string]int `json:"statuses"`
	Error    string         `json:"error,omitempty"`
}

type transportConfig struct {
	url, volume, token, mode, label string
	client                          *http.Client
}

func transport(args []string) error {
	fs := flag.NewFlagSet("transport", flag.ExitOnError)
	url := fs.String("url", "", "the Worker, such as https://flarefs.example.com")
	volume := fs.String("volume", "", "the Volume ID")
	tokenFile := fs.String("token-file", "", "a file holding the token")
	sizes := fs.String("sizes", "256K,1M,4M", "chunk sizes")
	parallel := fs.String("parallel", "1,4,8,16", "requests in flight")
	count := fs.Int("count", 32, "chunks per size and parallelism")
	mode := fs.String("mode", "buffered", `upload mode: "buffered", or "stream" for the Worker's temporary S4 switch`)
	label := fs.String("label", "", "where this ran, such as home or office")
	out := fs.String("out", "", "append results as JSON lines to this file")
	dns := fs.String("dns", "", "resolve names with this DNS server, such as 1.1.1.1, rather than the system's")
	_ = fs.Parse(args)
	if *url == "" || *volume == "" || *tokenFile == "" {
		return errors.New("-url, -volume and -token-file are required")
	}
	if *mode != "buffered" && *mode != "stream" {
		return fmt.Errorf("-mode %q: want buffered or stream", *mode)
	}
	tok, err := os.ReadFile(*tokenFile)
	if err != nil {
		return err
	}
	sz, err := parseSizes(*sizes)
	if err != nil {
		return err
	}
	var par []int
	for _, p := range strings.Split(*parallel, ",") {
		n, err := strconv.Atoi(strings.TrimSpace(p))
		if err != nil || n < 1 {
			return fmt.Errorf("-parallel %q: want a positive number", p)
		}
		par = append(par, n)
	}
	cfg := transportConfig{
		url: strings.TrimRight(*url, "/"), volume: *volume, token: strings.TrimSpace(string(tok)),
		mode: *mode, label: *label, client: &http.Client{Timeout: 2 * time.Minute, Transport: httpTransport(*dns)},
	}
	var w io.Writer = io.Discard
	if *out != "" {
		f, err := os.OpenFile(*out, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
		if err != nil {
			return err
		}
		defer f.Close()
		w = f
	}
	enc := json.NewEncoder(w)
	fmt.Printf("%-10s %-8s %-10s %8s %3s %5s %8s %8s %8s %9s  %s\n",
		"label", "mode", "op", "size", "par", "fail", "p50 ms", "p90 ms", "p99 ms", "MiB/s", "statuses")
	ctx := context.Background()
	for _, size := range sz {
		for _, p := range par {
			chunks := make([][]byte, *count)
			for i := range chunks {
				chunks[i] = make([]byte, size)
				_, _ = rand.Read(chunks[i])
			}
			for _, op := range []string{"put-new", "put-existing", "get-first", "get-again"} {
				r := cfg.run(ctx, op, chunks, p)
				fmt.Printf("%-10s %-8s %-10s %8s %3d %5d %8.0f %8.0f %8.0f %9.1f  %v\n",
					r.Label, r.Mode, r.Op, sizeName(r.Size), r.Parallel, r.Failed, r.P50ms, r.P90ms, r.P99ms, r.MiBps, r.Statuses)
				if r.Error != "" {
					fmt.Printf("           first error: %s\n", r.Error)
				}
				if err := enc.Encode(r); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// run does op on every chunk, p at a time.
func (c transportConfig) run(ctx context.Context, op string, chunks [][]byte, p int) result {
	var (
		mu        sync.Mutex
		latencies []time.Duration
		statuses  = map[string]int{}
		failed    int
		firstErr  string
		bytesDone int
	)
	jobs := make(chan []byte)
	var wg sync.WaitGroup
	start := time.Now()
	for range p {
		wg.Go(func() {
			for chunk := range jobs {
				t := time.Now()
				status, err := c.do(ctx, op, chunk)
				d := time.Since(t)
				mu.Lock()
				latencies = append(latencies, d)
				statuses[status]++
				if err != nil {
					failed++
					if firstErr == "" {
						firstErr = err.Error()
					}
				} else {
					bytesDone += len(chunk)
				}
				mu.Unlock()
			}
		})
	}
	for _, chunk := range chunks {
		jobs <- chunk
	}
	close(jobs)
	wg.Wait()
	elapsed := time.Since(start)
	slices.Sort(latencies)
	return result{
		Label: c.label, Mode: c.mode, Op: op, Size: len(chunks[0]), Parallel: p, Count: len(chunks), Failed: failed,
		P50ms: ms(pct(latencies, 50)), P90ms: ms(pct(latencies, 90)), P99ms: ms(pct(latencies, 99)),
		MiBps: float64(bytesDone) / (1 << 20) / elapsed.Seconds(), Statuses: statuses, Error: firstErr,
	}
}

// do makes one request, and returns its status with the cache status for a
// GET, such as "201" or "200 miss".
func (c transportConfig) do(ctx context.Context, op string, chunk []byte) (string, error) {
	sum := sha256.Sum256(chunk)
	u := c.url + "/v1/volumes/" + c.volume + "/chunks/" + hex.EncodeToString(sum[:])
	put := strings.HasPrefix(op, "put")
	method := http.MethodGet
	var body io.Reader
	if put {
		method, body = http.MethodPut, bytes.NewReader(chunk)
	}
	req, err := http.NewRequestWithContext(ctx, method, u, body)
	if err != nil {
		return "error", err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	if put && c.mode == "stream" {
		req.Header.Set("X-FlareFS-S4-Upload", "stream")
	}
	resp, err := c.client.Do(req)
	if err != nil {
		return "error", err
	}
	defer resp.Body.Close()
	status := fmt.Sprint(resp.StatusCode)
	if !put {
		status += " " + resp.Header.Get("X-FlareFS-Cache")
	}
	want := map[string]int{"put-new": 201, "put-existing": 200, "get-first": 200, "get-again": 200}[op]
	if put {
		_, _ = io.Copy(io.Discard, resp.Body)
		if resp.StatusCode != want {
			return status, fmt.Errorf("status %d", resp.StatusCode)
		}
		return status, nil
	}
	h := sha256.New()
	n, err := io.Copy(h, resp.Body)
	if err != nil {
		return status, err
	}
	if resp.StatusCode != want || n != int64(len(chunk)) || !bytes.Equal(h.Sum(nil), sum[:]) {
		return status, fmt.Errorf("status %d, %d bytes", resp.StatusCode, n)
	}
	return status, nil
}

// httpTransport is Go's default, which uses HTTP/2 as the client does, with
// names resolved by dns if it's set.
func httpTransport(dns string) http.RoundTripper {
	t := http.DefaultTransport.(*http.Transport).Clone()
	if dns != "" {
		d := &net.Dialer{Timeout: 30 * time.Second, Resolver: &net.Resolver{
			PreferGo: true,
			Dial: func(ctx context.Context, network, _ string) (net.Conn, error) {
				return (&net.Dialer{}).DialContext(ctx, network, net.JoinHostPort(dns, "53"))
			},
		}}
		t.DialContext = d.DialContext
	}
	return t
}

func pct(sorted []time.Duration, p int) time.Duration {
	if len(sorted) == 0 {
		return 0
	}
	i := (len(sorted)*p+99)/100 - 1
	return sorted[max(i, 0)]
}

func ms(d time.Duration) float64 { return float64(d) / float64(time.Millisecond) }

func parseSizes(s string) ([]int, error) {
	var out []int
	for _, f := range strings.Split(s, ",") {
		f = strings.TrimSpace(f)
		mult := 1
		switch {
		case strings.HasSuffix(f, "K"):
			mult, f = 1<<10, strings.TrimSuffix(f, "K")
		case strings.HasSuffix(f, "M"):
			mult, f = 1<<20, strings.TrimSuffix(f, "M")
		}
		n, err := strconv.Atoi(f)
		if err != nil || n < 1 {
			return nil, fmt.Errorf("size %q: want a number with K or M", f)
		}
		out = append(out, n*mult)
	}
	return out, nil
}

func sizeName(n int) string {
	switch {
	case n >= 1<<20 && n%(1<<20) == 0:
		return fmt.Sprintf("%dM", n>>20)
	case n >= 1<<10 && n%(1<<10) == 0:
		return fmt.Sprintf("%dK", n>>10)
	}
	return fmt.Sprint(n)
}
