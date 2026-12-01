// Command s1-latency measures round-trip times to the spike Worker from where
// it runs (spike S1, #30, #33). Run it from each place FlareFS will be used,
// with a label naming the place:
//
//	SPIKE_TOKEN=... s1-latency -url https://flarefs-spike.<you>.workers.dev -label home
//
// For each path (the Worker alone; the Worker plus a Durable Object over
// HTTP; a WebSocket echo through a Durable Object) and each placement (the
// -hints list), it times one cold request on a fresh connection, then
// -samples warm ones, and reports p50/p90/p99. It records which Cloudflare
// data centre answered and where each Durable Object lives, and writes every
// sample and the summary to CSV files named after the label.
package main

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"flag"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/coder/websocket"

	"github.com/andrewheberle/flarefs/spikes/s1s2-do/tools/internal/spike"
)

type sample struct {
	path, hint, kind string // kind: cold or warm
	seq              int
	elapsed          time.Duration
	colo             string
}

type summary struct {
	path, hint    string
	cold          time.Duration
	warm          spike.Durations
	colos         map[string]int
	doColo, doLoc string
	failed        string
}

func main() {
	base := flag.String("url", "", "spike Worker URL, such as https://flarefs-spike.<you>.workers.dev (required)")
	label := flag.String("label", "", "name of this location, such as home or office (required)")
	samples := flag.Int("samples", 200, "warm samples per path and placement")
	hints := flag.String("hints", "none,oc,apac", "Durable Object placements to measure (location hints; none = no hint)")
	outDir := flag.String("out", ".", "folder for the CSV files")
	flag.Parse()
	if *base == "" || *label == "" {
		flag.Usage()
		os.Exit(2)
	}
	token := spike.TokenFromEnv()
	ctx := context.Background()
	stamp := time.Now().Format("20060102-150405")

	var all []sample
	var sums []*summary
	run := func(s *summary, f func(*summary) []sample) {
		fmt.Fprintf(os.Stderr, "%-8s %-5s ...", s.path, s.hint)
		got := f(s)
		all = append(all, got...)
		sums = append(sums, s)
		if s.failed != "" {
			fmt.Fprintf(os.Stderr, " FAILED: %s\n", s.failed)
		} else {
			fmt.Fprintf(os.Stderr, " p50 %.1f ms\n", spike.Ms(s.warm.Percentile(50)))
		}
	}

	run(&summary{path: "worker", hint: "-"}, func(s *summary) []sample {
		return httpPath(ctx, *base, token, "/ping", nil, *samples, s)
	})
	for _, hint := range strings.Split(*hints, ",") {
		hint = strings.TrimSpace(hint)
		q := url.Values{"hint": {hint}}
		run(&summary{path: "do-http", hint: hint}, func(s *summary) []sample {
			out := httpPath(ctx, *base, token, "/s1/ping", q, *samples, s)
			locate(ctx, *base, token, q, s)
			return out
		})
		run(&summary{path: "do-ws", hint: hint}, func(s *summary) []sample {
			out := wsPath(ctx, *base, token, q, *samples, s)
			locate(ctx, *base, token, q, s)
			return out
		})
	}

	samplesFile := filepath.Join(*outDir, fmt.Sprintf("s1-%s-%s.csv", *label, stamp))
	summaryFile := filepath.Join(*outDir, fmt.Sprintf("s1-%s-%s-summary.csv", *label, stamp))
	if err := writeSamples(samplesFile, *label, all); err != nil {
		fatal(err)
	}
	if err := writeSummary(summaryFile, *label, sums); err != nil {
		fatal(err)
	}
	printSummary(*label, sums)
	fmt.Printf("\nsamples: %s\nsummary: %s\n", samplesFile, summaryFile)
}

func fatal(err error) {
	fmt.Fprintln(os.Stderr, err)
	os.Exit(1)
}

// httpPath times one cold request on a fresh client, discards one warm-up
// on the shared client (its own connection setup), then times n warm ones.
func httpPath(ctx context.Context, base, token, path string, q url.Values, n int, s *summary) []sample {
	s.colos = map[string]int{}
	var out []sample
	colo := func(r spike.Result) string {
		var b struct {
			Colo string `json:"colo"`
		}
		_ = json.Unmarshal(r.Body, &b)
		return b.Colo
	}
	cold := spike.NewClient(base, token, 1)
	r, err := cold.JSON(ctx, http.MethodGet, path, q, nil)
	if err != nil {
		s.failed = err.Error()
		return nil
	}
	s.cold = r.Elapsed
	out = append(out, sample{s.path, s.hint, "cold", 0, r.Elapsed, colo(r)})
	cold.HTTP.CloseIdleConnections()

	warm := spike.NewClient(base, token, 4)
	if _, err := warm.JSON(ctx, http.MethodGet, path, q, nil); err != nil {
		s.failed = err.Error()
		return out
	}
	for i := 1; i <= n; i++ {
		r, err := warm.JSON(ctx, http.MethodGet, path, q, nil)
		if err != nil {
			s.failed = fmt.Sprintf("sample %d: %v", i, err)
			return out
		}
		c := colo(r)
		s.colos[c]++
		s.warm = append(s.warm, r.Elapsed)
		out = append(out, sample{s.path, s.hint, "warm", i, r.Elapsed, c})
	}
	warm.HTTP.CloseIdleConnections()
	return out
}

// wsPath times connecting plus the first echo as the cold sample, then n
// echoes on the same WebSocket.
func wsPath(ctx context.Context, base, token string, q url.Values, n int, s *summary) []sample {
	c := spike.NewClient(base, token, 1)
	u := c.WebSocketURL("/s1/ws", q)
	start := time.Now()
	ws, _, err := websocket.Dial(ctx, u, &websocket.DialOptions{
		HTTPClient: c.HTTP,
		HTTPHeader: http.Header{"Authorization": {"Bearer " + token}},
	})
	if err != nil {
		s.failed = err.Error()
		return nil
	}
	defer ws.Close(websocket.StatusNormalClosure, "done")
	echo := func(i int) (time.Duration, error) {
		msg := []byte("ping " + strconv.Itoa(i))
		t := time.Now()
		if err := ws.Write(ctx, websocket.MessageText, msg); err != nil {
			return 0, err
		}
		_, got, err := ws.Read(ctx)
		if err != nil {
			return 0, err
		}
		if string(got) != string(msg) {
			return 0, fmt.Errorf("echo %q, sent %q", got, msg)
		}
		return time.Since(t), nil
	}
	if _, err := echo(0); err != nil {
		s.failed = err.Error()
		return nil
	}
	s.cold = time.Since(start)
	out := []sample{{s.path, s.hint, "cold", 0, s.cold, ""}}
	for i := 1; i <= n; i++ {
		d, err := echo(i)
		if err != nil {
			s.failed = fmt.Sprintf("echo %d: %v", i, err)
			return out
		}
		s.warm = append(s.warm, d)
		out = append(out, sample{s.path, s.hint, "warm", i, d, ""})
	}
	return out
}

// locate asks where the Durable Object for a placement runs.
func locate(ctx context.Context, base, token string, q url.Values, s *summary) {
	var w struct {
		DurableObject struct {
			Colo  string `json:"colo"`
			Loc   string `json:"loc"`
			Error string `json:"error"`
		} `json:"durableObject"`
	}
	if _, err := spike.NewClient(base, token, 1).JSON(ctx, http.MethodGet, "/s1/where", q, &w); err != nil {
		s.doColo = "?"
		return
	}
	s.doColo, s.doLoc = w.DurableObject.Colo, w.DurableObject.Loc
}

func colosString(m map[string]int) string {
	var keys []string
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var parts []string
	for _, k := range keys {
		parts = append(parts, fmt.Sprintf("%s:%d", k, m[k]))
	}
	return strings.Join(parts, " ")
}

func writeSamples(path, label string, all []sample) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	w := csv.NewWriter(f)
	_ = w.Write([]string{"label", "path", "hint", "kind", "seq", "ms", "colo"})
	for _, s := range all {
		_ = w.Write([]string{label, s.path, s.hint, s.kind, strconv.Itoa(s.seq), fmt.Sprintf("%.3f", spike.Ms(s.elapsed)), s.colo})
	}
	w.Flush()
	if err := w.Error(); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

func writeSummary(path, label string, sums []*summary) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	w := csv.NewWriter(f)
	_ = w.Write([]string{"label", "path", "hint", "cold_ms", "p50_ms", "p90_ms", "p99_ms", "min_ms", "max_ms", "samples", "worker_colos", "do_colo", "do_loc", "failed"})
	for _, s := range sums {
		_ = w.Write([]string{label, s.path, s.hint,
			fmt.Sprintf("%.1f", spike.Ms(s.cold)),
			fmt.Sprintf("%.1f", spike.Ms(s.warm.Percentile(50))),
			fmt.Sprintf("%.1f", spike.Ms(s.warm.Percentile(90))),
			fmt.Sprintf("%.1f", spike.Ms(s.warm.Percentile(99))),
			fmt.Sprintf("%.1f", spike.Ms(s.warm.Min())),
			fmt.Sprintf("%.1f", spike.Ms(s.warm.Max())),
			strconv.Itoa(len(s.warm)), colosString(s.colos), s.doColo, s.doLoc, s.failed})
	}
	w.Flush()
	if err := w.Error(); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

func printSummary(label string, sums []*summary) {
	fmt.Printf("\nS1 latency from %q (ms; warm percentiles over the samples)\n\n", label)
	tw := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "path\thint\tcold\tp50\tp90\tp99\tsamples\tworker colo\tDO colo\tDO loc\t")
	for _, s := range sums {
		if s.failed != "" {
			fmt.Fprintf(tw, "%s\t%s\tFAILED: %s\t\t\t\t\t\t\t\t\n", s.path, s.hint, s.failed)
			continue
		}
		fmt.Fprintf(tw, "%s\t%s\t%.1f\t%.1f\t%.1f\t%.1f\t%d\t%s\t%s\t%s\t\n", s.path, s.hint,
			spike.Ms(s.cold), spike.Ms(s.warm.Percentile(50)), spike.Ms(s.warm.Percentile(90)), spike.Ms(s.warm.Percentile(99)),
			len(s.warm), colosString(s.colos), s.doColo, s.doLoc)
	}
	tw.Flush()
}
