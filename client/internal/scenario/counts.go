package scenario

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"maps"
	"net/http"
	"strconv"
	"strings"
)

// Counts are a Session's running totals, by counter:
//   - a server call's kind, as the call oneof in proto/ names it, such as
//     open, commit or release;
//   - upload and download, chunk transfers, and upload_bytes and
//     download_bytes, their content;
//   - changes, changes by other Sessions pushed to this one;
//   - fs/ and an operation's name, the file system operations the mount
//     answered. These depend on the kernel's caching, so budgets leave
//     them out.
//
// The Volume's, under Volume, are the rows its server read and wrote,
// rows_read and rows_written.
type Counts map[string]int64

// bytesSuffix ends the counters of chunk transfers' bytes.
const bytesSuffix = "_bytes"

// Volume stands in a Session's place for what's counted for the whole
// Volume: the rows its server read and wrote.
const Volume = "volume"

// RowCount is rows read and written, as Cloudflare bills them.
type RowCount struct {
	Read    int64 `json:"read"`
	Written int64 `json:"written"`
}

// Rows are the rows a Volume's server has read and written, by what it was
// doing.
type Rows struct {
	// Calls is by kind of call, with connect for a Session's WebSocket
	// opening, upload for a chunk's, which lands the Commit waiting for it,
	// and other for one the server's counter doesn't know.
	Calls map[string]RowCount `json:"calls"`
	// Apart is work outside a call, such as garbage collection's, which no
	// budget covers.
	Apart map[string]RowCount `json:"apart,omitempty"`
}

// Sub returns r minus before, leaving out what didn't change.
func (r *Rows) Sub(before *Rows) *Rows {
	sub := func(after, before map[string]RowCount) map[string]RowCount {
		d := map[string]RowCount{}
		for k, v := range after {
			if n := (RowCount{v.Read - before[k].Read, v.Written - before[k].Written}); n != (RowCount{}) {
				d[k] = n
			}
		}
		return d
	}
	return &Rows{Calls: sub(r.Calls, before.Calls), Apart: sub(r.Apart, before.Apart)}
}

// counts returns the calls' rows added up, without counters of zero.
func (r *Rows) counts() Counts {
	c := Counts{}
	for _, n := range r.Calls {
		c["rows_read"] += n.Read
		c["rows_written"] += n.Written
	}
	return c.Sub(nil)
}

// FSPrefix starts the counters of file system operations.
const FSPrefix = "fs/"

// Sub returns c minus before, leaving out counters that didn't change.
func (c Counts) Sub(before Counts) Counts {
	d := Counts{}
	for k, v := range c {
		if n := v - before[k]; n != 0 {
			d[k] = n
		}
	}
	return d
}

// Equal reports whether c and o hold the same counts.
func (c Counts) Equal(o Counts) bool { return maps.Equal(c, o) }

// Budgeted returns the counters a budget covers: c without fs/.
func (c Counts) Budgeted() Counts {
	d := Counts{}
	for k, v := range c {
		if !strings.HasPrefix(k, FSPrefix) {
			d[k] = v
		}
	}
	return d
}

// InFlight is what a Session has in progress: server calls made and not yet
// answered, and chunk transfers that haven't finished. Counts has them only
// once they end.
type InFlight struct {
	Calls, Uploads, Downloads int64
}

func (f InFlight) String() string {
	return fmt.Sprintf("server calls %d, chunk uploads %d, chunk downloads %d", f.Calls, f.Uploads, f.Downloads)
}

// Scrape reads a mount's metrics from url, its /metrics endpoint. What's in
// progress is nil if the mount doesn't say, as an older client doesn't.
func Scrape(ctx context.Context, client *http.Client, url string) (Counts, *InFlight, error) {
	all, err := scrape(ctx, client, url, counter, inFlight)
	if err != nil {
		return nil, nil, err
	}
	return all[0], inFlightOf(all[1]), nil
}

// scrape returns the counts of each of sets.
func scrape(ctx context.Context, client *http.Client, url string, sets ...counters) ([]Counts, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, fmt.Errorf("scraping metrics: %w", err)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("scraping metrics: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("scraping metrics from %s: %s", url, resp.Status)
	}
	return parseMetrics(resp.Body, sets...)
}

// counters says which counter each metric's samples go to, from their labels.
type counters map[string]func(labels map[string]string) string

// counter is the counters a scenario's budget and report are about.
var counter = counters{
	"flarefs_server_call_duration_seconds_count":    func(l map[string]string) string { return l["call"] },
	"flarefs_chunk_transfer_duration_seconds_count": func(l map[string]string) string { return l["direction"] },
	"flarefs_chunk_transfer_bytes_total":            func(l map[string]string) string { return l["direction"] + bytesSuffix },
	"flarefs_session_changes_applied_total":         func(map[string]string) string { return "changes" },
	"flarefs_fs_operation_duration_seconds_count":   func(l map[string]string) string { return FSPrefix + l["op"] },
}

// inFlight is what InFlight holds. They're gauges, so they're kept apart from
// Counts, which budgets and comparisons between runs are about.
var inFlight = counters{
	"flarefs_server_calls_in_flight":    func(map[string]string) string { return "calls" },
	"flarefs_chunk_transfers_in_flight": func(l map[string]string) string { return l["direction"] },
}

// inFlightOf returns c, the counts of inFlight, or nil if any is missing.
func inFlightOf(c Counts) *InFlight {
	for _, k := range []string{"calls", "upload", "download"} {
		if _, ok := c[k]; !ok {
			return nil
		}
	}
	return &InFlight{Calls: c["calls"], Uploads: c["upload"], Downloads: c["download"]}
}

// ParseMetrics reads the counts, and what's in progress, as Scrape does,
// from metrics in Prometheus's text format. It sums each counter's samples
// over the labels it doesn't keep, such as a call's outcome.
func ParseMetrics(r io.Reader) (Counts, *InFlight, error) {
	all, err := parseMetrics(r, counter, inFlight)
	if err != nil {
		return nil, nil, err
	}
	return all[0], inFlightOf(all[1]), nil
}

// parseMetrics returns the counts of each of sets.
func parseMetrics(r io.Reader, sets ...counters) ([]Counts, error) {
	all := make([]Counts, len(sets))
	for i := range all {
		all[i] = Counts{}
	}
	s := bufio.NewScanner(r)
	s.Buffer(make([]byte, 64<<10), 1<<20)
	for s.Scan() {
		line := s.Text()
		if line == "" || line[0] == '#' {
			continue
		}
		name, labels, value, err := parseSample(line)
		if err != nil {
			return nil, err
		}
		for i, set := range sets {
			key, ok := set[name]
			if !ok {
				continue
			}
			v, err := strconv.ParseFloat(value, 64)
			if err != nil {
				return nil, fmt.Errorf("metric %s: %q isn't a number", name, value)
			}
			all[i][key(labels)] += int64(v)
		}
	}
	if err := s.Err(); err != nil {
		return nil, fmt.Errorf("reading metrics: %w", err)
	}
	return all, nil
}

// parseSample splits a sample line, name{label="value",...} value
// [timestamp], into its parts. Label values the client writes hold no
// quotes or commas, which keeps this simple.
func parseSample(line string) (name string, labels map[string]string, value string, err error) {
	var rest string
	if i := strings.IndexByte(line, '{'); i >= 0 {
		j := strings.IndexByte(line, '}')
		if j < i {
			return "", nil, "", fmt.Errorf("metric line %q: unbalanced braces", line)
		}
		name, rest = line[:i], line[j+1:]
		labels = map[string]string{}
		for pair := range strings.SplitSeq(line[i+1:j], ",") {
			k, v, ok := strings.Cut(pair, "=")
			if !ok {
				continue
			}
			labels[strings.TrimSpace(k)] = strings.Trim(v, `"`)
		}
	} else {
		name, rest, _ = strings.Cut(line, " ")
	}
	fields := strings.Fields(rest)
	if len(fields) == 0 {
		return "", nil, "", fmt.Errorf("metric line %q has no value", line)
	}
	return name, labels, fields[0], nil
}
