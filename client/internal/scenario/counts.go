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
//   - upload and download, chunk transfers;
//   - changes, changes by other Sessions pushed to this one;
//   - fs/ and an operation's name, the file system operations the mount
//     answered. These depend on the kernel's caching, so budgets leave
//     them out.
type Counts map[string]int64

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

// Scrape reads a mount's metrics from url, its /metrics endpoint.
func Scrape(ctx context.Context, client *http.Client, url string) (Counts, error) {
	return scrape(ctx, client, url, counter)
}

func scrape(ctx context.Context, client *http.Client, url string, counter counters) (Counts, error) {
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
	return parseMetrics(resp.Body, counter)
}

// counters says which counter each metric's samples go to, from their labels.
type counters map[string]func(labels map[string]string) string

// counter is the counters a scenario's budget and report are about.
var counter = counters{
	"flarefs_server_call_duration_seconds_count":    func(l map[string]string) string { return l["call"] },
	"flarefs_chunk_transfer_duration_seconds_count": func(l map[string]string) string { return l["direction"] },
	"flarefs_session_changes_applied_total":         func(map[string]string) string { return "changes" },
	"flarefs_fs_operation_duration_seconds_count":   func(l map[string]string) string { return FSPrefix + l["op"] },
}

// ParseMetrics reads the counts from metrics in Prometheus's text format,
// summing each counter's samples over the labels it doesn't keep, such as
// a call's outcome.
func ParseMetrics(r io.Reader) (Counts, error) { return parseMetrics(r, counter) }

func parseMetrics(r io.Reader, counter counters) (Counts, error) {
	c := Counts{}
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
		key, ok := counter[name]
		if !ok {
			continue
		}
		v, err := strconv.ParseFloat(value, 64)
		if err != nil {
			return nil, fmt.Errorf("metric %s: %q isn't a number", name, value)
		}
		c[key(labels)] += int64(v)
	}
	if err := s.Err(); err != nil {
		return nil, fmt.Errorf("reading metrics: %w", err)
	}
	return c, nil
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
