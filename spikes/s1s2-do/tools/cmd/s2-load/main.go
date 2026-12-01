// Command s2-load seeds an S2 Durable Object with a generated Volume and
// measures how much metadata work it sustains (spike S2, #30, #34).
//
//	export SPIKE_TOKEN=...
//	s2-load seed    -url URL -vol v1m -hint oc -total 1000000
//	s2-load profile -url URL -vol v1m -hint oc
//	s2-load run     -url URL -vol v1m -hint oc
//	s2-load stats   -url URL -vol v1m -hint oc -counts
//	s2-load reset   -url URL -vol v1m -hint oc -yes
//
// Time spent inside a deployed Durable Object can't be read from its clock
// (it only advances on I/O), so:
//   - profile measures each operation's service time as its latency minus a
//     no-op's, both at concurrency 1, interleaved, so the network cancels out;
//   - run measures capacity: operations per second as concurrency doubles,
//     with the operation mix, until the Durable Object reports overload;
//   - rows read and written per operation come from the Durable Object's
//     own counters (the SQL cursors).
//
// The hint only matters when a Volume's Durable Object is first created:
// use S1's chosen placement for every subcommand.
package main

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"math/rand/v2"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"text/tabwriter"
	"time"

	"github.com/andrewheberle/flarefs/spikes/s1s2-do/tools/internal/spike"
)

// defaultMix is #30 decision 5: lookups 45%, file information 15%, listings
// 15%, Handles 15% (register and release), create/rename/delete 5%,
// Commits 5%.
const defaultMix = "lookup=45,getattr=15,readdir=15,register=7.5,release=7.5,create=1.7,rename=1.7,delete=1.6,commit=5"

type common struct {
	url, vol, hint, out string
}

func (c *common) flags(fs *flag.FlagSet) {
	fs.StringVar(&c.url, "url", "", "spike Worker URL (required)")
	fs.StringVar(&c.vol, "vol", "", "Volume name: one Durable Object per name (required)")
	fs.StringVar(&c.hint, "hint", "oc", "location hint used when the Durable Object is first created (S1's choice)")
	fs.StringVar(&c.out, "out", ".", "folder for CSV files")
}

func (c *common) check(fs *flag.FlagSet) {
	if c.url == "" || c.vol == "" {
		fs.Usage()
		os.Exit(2)
	}
}

func (c *common) query(extra url.Values) url.Values {
	q := url.Values{"vol": {c.vol}, "hint": {c.hint}}
	for k, v := range extra {
		q[k] = v
	}
	return q
}

func main() {
	if len(os.Args) < 2 {
		usage()
	}
	cmd, args := os.Args[1], os.Args[2:]
	switch cmd {
	case "seed":
		seed(args)
	case "profile":
		profile(args)
	case "run":
		run(args)
	case "stats":
		stats(args)
	case "reset":
		reset(args)
	default:
		usage()
	}
}

func usage() {
	fmt.Fprintln(os.Stderr, "usage: s2-load seed|profile|run|stats|reset -url URL -vol NAME [-hint oc] [flags]; add -h for each")
	os.Exit(2)
}

func fatal(err error) {
	fmt.Fprintln(os.Stderr, err)
	os.Exit(1)
}

// --- seed ----------------------------------------------------------------------

func seed(args []string) {
	fs := flag.NewFlagSet("seed", flag.ExitOnError)
	var c common
	c.flags(fs)
	total := fs.Int("total", 0, "inodes in the Volume, including the root (required)")
	batch := fs.Int("batch", 5000, "inodes per request")
	from := fs.Int("from", 1, "first inode to generate: resume an interrupted seed with the last printed value")
	_ = fs.Parse(args)
	c.check(fs)
	if *total < 10 {
		fatal(errors.New("-total must be at least 10"))
	}
	client := spike.NewClient(c.url, spike.TokenFromEnv(), 2)
	ctx := context.Background()
	start := time.Now()
	next := *from
	lastPrint := time.Time{}
	for {
		var r struct {
			Next int  `json:"next"`
			Done bool `json:"done"`
		}
		q := c.query(url.Values{"total": {strconv.Itoa(*total)}, "from": {strconv.Itoa(next)}, "count": {strconv.Itoa(*batch)}})
		var err error
		for attempt := 1; attempt <= 5; attempt++ {
			if _, err = client.JSON(ctx, http.MethodPost, "/s2/seed", q, &r); err == nil {
				break
			}
			fmt.Fprintf(os.Stderr, "batch from %d failed (attempt %d): %v\n", next, attempt, err)
			time.Sleep(time.Duration(attempt*attempt) * time.Second)
		}
		if err != nil {
			fatal(fmt.Errorf("giving up; resume with -from %d", next))
		}
		next = r.Next
		if time.Since(lastPrint) > 5*time.Second || r.Done {
			done := next - 1
			rate := float64(done-*from+1) / time.Since(start).Seconds()
			fmt.Fprintf(os.Stderr, "%d / %d inodes (%.0f%%), %.0f inodes/s; resume with -from %d\n", done, *total, 100*float64(done)/float64(*total), rate, next)
			lastPrint = time.Now()
		}
		if r.Done {
			break
		}
	}
	fmt.Printf("seeded %d inodes into %q in %s\n", *total, c.vol, time.Since(start).Round(time.Second))
}

// --- profile -------------------------------------------------------------------

var profileOps = []string{"lookup", "getattr", "readdir", "readdir_big", "register", "release", "create", "rename", "delete", "commit"}

func profile(args []string) {
	fs := flag.NewFlagSet("profile", flag.ExitOnError)
	var c common
	c.flags(fs)
	n := fs.Int("n", 100, "calls per operation (each paired with a no-op)")
	_ = fs.Parse(args)
	c.check(fs)
	client := spike.NewClient(c.url, spike.TokenFromEnv(), 2)
	ctx := context.Background()
	before := fetchStats(ctx, client, &c)

	type row struct {
		op                    string
		op50, op90, noop50    time.Duration
		service50             time.Duration
		rowsRead, rowsWritten float64
		entries               float64
	}
	var rows []row
	// Warm the connection and the Durable Object first.
	for i := 0; i < 5; i++ {
		_, _ = client.JSON(ctx, http.MethodPost, "/s2/op/noop", c.query(nil), nil)
	}
	for _, op := range profileOps {
		var opT, noopT spike.Durations
		for i := 0; i < *n; i++ {
			r, err := client.JSON(ctx, http.MethodPost, "/s2/op/noop", c.query(nil), nil)
			if err != nil {
				fatal(err)
			}
			noopT = append(noopT, r.Elapsed)
			r, err = client.JSON(ctx, http.MethodPost, "/s2/op/"+op, c.query(nil), nil)
			if err != nil {
				fatal(fmt.Errorf("%s: %w", op, err))
			}
			opT = append(opT, r.Elapsed)
		}
		rows = append(rows, row{op: op, op50: opT.Percentile(50), op90: opT.Percentile(90), noop50: noopT.Percentile(50),
			service50: max(0, opT.Percentile(50)-noopT.Percentile(50))})
		fmt.Fprintf(os.Stderr, "%-12s p50 %.1f ms (no-op %.1f ms)\n", op, spike.Ms(opT.Percentile(50)), spike.Ms(noopT.Percentile(50)))
	}
	after := fetchStats(ctx, client, &c)
	if after.Started != before.Started {
		fmt.Fprintln(os.Stderr, "note: the Durable Object restarted during the profile; rows per operation are partial")
	}
	for i := range rows {
		d := after.Ops[rows[i].op].minus(before.Ops[rows[i].op])
		if d.Count > 0 {
			rows[i].rowsRead = float64(d.RowsRead) / float64(d.Count)
			rows[i].rowsWritten = float64(d.RowsWritten) / float64(d.Count)
			rows[i].entries = float64(d.Entries) / float64(d.Count)
		}
	}

	path := filepath.Join(c.out, fmt.Sprintf("s2-%s-profile-%s.csv", c.vol, time.Now().Format("20060102-150405")))
	f, err := os.Create(path)
	if err != nil {
		fatal(err)
	}
	w := csv.NewWriter(f)
	_ = w.Write([]string{"vol", "op", "calls", "p50_ms", "p90_ms", "noop_p50_ms", "service_p50_ms", "rows_read_per_op", "rows_written_per_op", "entries_per_op"})
	tw := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', tabwriter.AlignRight)
	fmt.Fprintf(os.Stdout, "\nS2 profile of %q (concurrency 1; service = p50 minus the no-op's p50)\n\n", c.vol)
	fmt.Fprintln(tw, "op\tp50 ms\tp90 ms\tservice ms\trows read\trows written\tentries\t")
	for _, r := range rows {
		_ = w.Write([]string{c.vol, r.op, strconv.Itoa(*n), f1(r.op50), f1(r.op90), f1(r.noop50), f1(r.service50), f2(r.rowsRead), f2(r.rowsWritten), f2(r.entries)})
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\t%s\t\n", r.op, f1(r.op50), f1(r.op90), f1(r.service50), f2(r.rowsRead), f2(r.rowsWritten), f2(r.entries))
	}
	tw.Flush()
	w.Flush()
	if err := f.Close(); err != nil {
		fatal(err)
	}
	fmt.Printf("\nwritten to %s\n", path)
}

func f1(d time.Duration) string { return fmt.Sprintf("%.1f", spike.Ms(d)) }
func f2(x float64) string       { return strconv.FormatFloat(x, 'f', 2, 64) }

// --- run -----------------------------------------------------------------------

type mixEntry struct {
	op     string
	weight float64
}

func parseMix(s string) ([]mixEntry, error) {
	var mix []mixEntry
	total := 0.0
	for _, part := range strings.Split(s, ",") {
		op, w, ok := strings.Cut(strings.TrimSpace(part), "=")
		if !ok {
			return nil, fmt.Errorf("mix entry %q: want op=weight", part)
		}
		weight, err := strconv.ParseFloat(w, 64)
		if err != nil || weight < 0 {
			return nil, fmt.Errorf("mix entry %q: bad weight", part)
		}
		mix = append(mix, mixEntry{op, weight})
		total += weight
	}
	if total <= 0 {
		return nil, errors.New("mix weights sum to zero")
	}
	for i := range mix {
		mix[i].weight /= total
	}
	return mix, nil
}

func pick(mix []mixEntry, r *rand.Rand) string {
	x := r.Float64()
	for _, m := range mix {
		if x < m.weight {
			return m.op
		}
		x -= m.weight
	}
	return mix[len(mix)-1].op
}

type stepResult struct {
	concurrency            int
	ok, overloaded, errors int
	opsPerSec              float64
	p50, p99               time.Duration
	byOp                   map[string]spike.Durations
	firstError             string
}

func run(args []string) {
	fs := flag.NewFlagSet("run", flag.ExitOnError)
	var c common
	c.flags(fs)
	mixFlag := fs.String("mix", defaultMix, "operation mix as op=weight,...")
	step := fs.Duration("step", 20*time.Second, "duration of each concurrency step")
	maxConc := fs.Int("max", 256, "highest concurrency (doubling from 1)")
	stopAt := fs.Float64("stop-overloaded", 1, "stop after a step where more than this percentage of calls were overloaded")
	_ = fs.Parse(args)
	c.check(fs)
	mix, err := parseMix(*mixFlag)
	if err != nil {
		fatal(err)
	}
	client := spike.NewClient(c.url, spike.TokenFromEnv(), *maxConc+8)
	ctx := context.Background()
	before := fetchStats(ctx, client, &c)
	stamp := time.Now().Format("20060102-150405")

	var results []stepResult
	prevRate := 0.0
	for conc := 1; conc <= *maxConc; conc *= 2 {
		r := runStep(ctx, client, &c, mix, conc, *step)
		results = append(results, r)
		total := r.ok + r.overloaded + r.errors
		overPct := 0.0
		if total > 0 {
			overPct = 100 * float64(r.overloaded) / float64(total)
		}
		fmt.Fprintf(os.Stderr, "concurrency %3d: %7.1f ops/s  p50 %6.1f ms  p99 %7.1f ms  overloaded %d (%.1f%%)  errors %d %s\n",
			conc, r.opsPerSec, spike.Ms(r.p50), spike.Ms(r.p99), r.overloaded, overPct, r.errors, r.firstError)
		if overPct > *stopAt {
			fmt.Fprintf(os.Stderr, "stopping: overloaded above %.1f%%\n", *stopAt)
			break
		}
		if prevRate > 0 && r.opsPerSec < prevRate*1.05 && conc >= 8 {
			fmt.Fprintln(os.Stderr, "note: throughput stopped rising")
		}
		prevRate = r.opsPerSec
	}
	after := fetchStats(ctx, client, &c)

	path := filepath.Join(c.out, fmt.Sprintf("s2-%s-run-%s.csv", c.vol, stamp))
	f, err := os.Create(path)
	if err != nil {
		fatal(err)
	}
	w := csv.NewWriter(f)
	_ = w.Write([]string{"vol", "concurrency", "op", "calls_ok", "overloaded", "errors", "ops_per_sec", "p50_ms", "p99_ms"})
	for _, r := range results {
		_ = w.Write([]string{c.vol, strconv.Itoa(r.concurrency), "ALL", strconv.Itoa(r.ok), strconv.Itoa(r.overloaded), strconv.Itoa(r.errors),
			fmt.Sprintf("%.1f", r.opsPerSec), f1(r.p50), f1(r.p99)})
		var ops []string
		for op := range r.byOp {
			ops = append(ops, op)
		}
		sort.Strings(ops)
		for _, op := range ops {
			d := r.byOp[op]
			_ = w.Write([]string{c.vol, strconv.Itoa(r.concurrency), op, strconv.Itoa(len(d)), "", "", "", f1(d.Percentile(50)), f1(d.Percentile(99))})
		}
	}
	w.Flush()
	if err := f.Close(); err != nil {
		fatal(err)
	}

	fmt.Printf("\nS2 run on %q, mix %s\n\n", c.vol, *mixFlag)
	tw := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', tabwriter.AlignRight)
	fmt.Fprintln(tw, "concurrency\tops/s\tp50 ms\tp99 ms\toverloaded\terrors\t")
	for _, r := range results {
		fmt.Fprintf(tw, "%d\t%.1f\t%s\t%s\t%d\t%d\t\n", r.concurrency, r.opsPerSec, f1(r.p50), f1(r.p99), r.overloaded, r.errors)
	}
	tw.Flush()
	printRows(before, after)
	fmt.Printf("\nwritten to %s\n", path)
}

func runStep(ctx context.Context, client *spike.Client, c *common, mix []mixEntry, conc int, d time.Duration) stepResult {
	res := stepResult{concurrency: conc, byOp: map[string]spike.Durations{}}
	var mu sync.Mutex
	var all spike.Durations
	deadline := time.Now().Add(d)
	var wg sync.WaitGroup
	for i := 0; i < conc; i++ {
		wg.Add(1)
		go func(seed uint64) {
			defer wg.Done()
			r := rand.New(rand.NewPCG(seed, uint64(time.Now().UnixNano())))
			for time.Now().Before(deadline) {
				op := pick(mix, r)
				out, err := client.JSON(ctx, http.MethodPost, "/s2/op/"+op, c.query(nil), nil)
				mu.Lock()
				switch {
				case err == nil:
					res.ok++
					all = append(all, out.Elapsed)
					res.byOp[op] = append(res.byOp[op], out.Elapsed)
				case spike.IsOverloaded(err):
					res.overloaded++
				default:
					res.errors++
					if res.firstError == "" {
						res.firstError = "(" + err.Error() + ")"
					}
				}
				mu.Unlock()
			}
		}(uint64(i + 1))
	}
	wg.Wait()
	res.opsPerSec = float64(res.ok) / d.Seconds()
	res.p50, res.p99 = all.Percentile(50), all.Percentile(99)
	return res
}

// --- stats and reset -------------------------------------------------------------

type opStats struct {
	Count       int64 `json:"count"`
	RowsRead    int64 `json:"rowsRead"`
	RowsWritten int64 `json:"rowsWritten"`
	Entries     int64 `json:"entries"`
	Refused     int64 `json:"refused"`
	Missed      int64 `json:"missed"`
}

func (a opStats) minus(b opStats) opStats {
	return opStats{a.Count - b.Count, a.RowsRead - b.RowsRead, a.RowsWritten - b.RowsWritten, a.Entries - b.Entries, a.Refused - b.Refused, a.Missed - b.Missed}
}

type statsReply struct {
	Started      int64              `json:"started"`
	DatabaseSize int64              `json:"databaseSize"`
	Ops          map[string]opStats `json:"ops"`
	Rows         map[string]int64   `json:"rows"`
	Shape        json.RawMessage    `json:"shape"`
}

func fetchStats(ctx context.Context, client *spike.Client, c *common) statsReply {
	var s statsReply
	if _, err := client.JSON(ctx, http.MethodGet, "/s2/stats", c.query(nil), &s); err != nil {
		fatal(fmt.Errorf("stats: %w", err))
	}
	return s
}

func printRows(before, after statsReply) {
	if after.Started != before.Started {
		fmt.Println("\nnote: the Durable Object restarted during the run; its counters are partial")
	}
	var ops []string
	for op := range after.Ops {
		ops = append(ops, op)
	}
	sort.Strings(ops)
	fmt.Println("\nRows per operation during this run (from the Durable Object's SQL cursors):")
	tw := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', tabwriter.AlignRight)
	fmt.Fprintln(tw, "op\tcalls\trows read/op\trows written/op\trefused\tmissed\t")
	for _, op := range ops {
		d := after.Ops[op].minus(before.Ops[op])
		if d.Count <= 0 {
			continue
		}
		fmt.Fprintf(tw, "%s\t%d\t%.2f\t%.2f\t%d\t%d\t\n", op, d.Count, float64(d.RowsRead)/float64(d.Count), float64(d.RowsWritten)/float64(d.Count), d.Refused, d.Missed)
	}
	tw.Flush()
}

func stats(args []string) {
	fs := flag.NewFlagSet("stats", flag.ExitOnError)
	var c common
	c.flags(fs)
	counts := fs.Bool("counts", false, "also count the rows in each table (a full scan)")
	_ = fs.Parse(args)
	c.check(fs)
	q := c.query(nil)
	if *counts {
		q.Set("counts", "1")
	}
	r, err := spike.NewClient(c.url, spike.TokenFromEnv(), 1).JSON(context.Background(), http.MethodGet, "/s2/stats", q, nil)
	if err != nil {
		fatal(err)
	}
	var pretty map[string]any
	_ = json.Unmarshal(r.Body, &pretty)
	out, _ := json.MarshalIndent(pretty, "", "  ")
	fmt.Println(string(out))
}

func reset(args []string) {
	fs := flag.NewFlagSet("reset", flag.ExitOnError)
	var c common
	c.flags(fs)
	yes := fs.Bool("yes", false, "really delete everything in this Volume's Durable Object")
	_ = fs.Parse(args)
	c.check(fs)
	if !*yes {
		fatal(fmt.Errorf("this deletes everything in Volume %q: add -yes to confirm", c.vol))
	}
	if _, err := spike.NewClient(c.url, spike.TokenFromEnv(), 1).JSON(context.Background(), http.MethodPost, "/s2/reset", c.query(nil), nil); err != nil {
		fatal(err)
	}
	fmt.Printf("reset %q\n", c.vol)
}
