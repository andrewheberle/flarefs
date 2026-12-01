// Command s3-summary reads s3-client trace CSVs and reports what each marked
// user action cost (#15): WinFsp callbacks by operation, server calls, and
// time. Each trace is summarised on its own.
//
// Rows belong to the action whose MARK row (see s3-mark) most recently
// precedes them by start time; rows before the first mark are reported as
// "(before first mark)". For each action it reports:
//
//   - callback time: the sum of the callbacks' durations;
//   - elapsed: from the mark to the end of the action's last callback.
//
// Elapsed includes any pause before the action started and anything else
// running in the background, such as Explorer refreshing, so mark just
// before acting and leave the next mark close behind.
//
//	s3-summary trace-VM1-X.csv
//	s3-summary -csv trace-*.csv > summary.csv
package main

import (
	"encoding/csv"
	"flag"
	"fmt"
	"io"
	"os"
	"sort"
	"strconv"
	"text/tabwriter"
	"time"

	"github.com/andrewheberle/flarefs/spikes/s3-windows/trace"
)

// row is one trace row.
type row struct {
	start       time.Time
	machine     string
	session     string
	operation   string
	path        string
	serverCalls int
	duration    time.Duration
}

// opStats accumulates the rows of one operation within an action.
type opStats struct {
	callbacks   int
	serverCalls int
	duration    time.Duration
}

// action is one marked user action and the rows that belong to it.
type action struct {
	name    string
	start   time.Time // the mark's time; zero before the first mark
	end     time.Time // end of the last callback
	ops     map[string]*opStats
	total   opStats
	machine string
	session string
}

const beforeFirstMark = "(before first mark)"

func main() {
	asCSV := flag.Bool("csv", false, "write CSV (file, action, operation, callbacks, server_calls, callback_us, elapsed_us) instead of tables")
	flag.Usage = func() {
		fmt.Fprintln(os.Stderr, "usage: s3-summary [-csv] trace.csv...")
		flag.PrintDefaults()
	}
	flag.Parse()
	if flag.NArg() == 0 {
		flag.Usage()
		os.Exit(2)
	}

	var cw *csv.Writer
	if *asCSV {
		cw = csv.NewWriter(os.Stdout)
		_ = cw.Write([]string{"file", "action", "operation", "callbacks", "server_calls", "callback_us", "elapsed_us"})
	}
	for _, path := range flag.Args() {
		rows, err := readTrace(path)
		if err != nil {
			fmt.Fprintf(os.Stderr, "%s: %v\n", path, err)
			os.Exit(1)
		}
		actions := summarise(rows)
		if cw != nil {
			writeCSV(cw, path, actions)
		} else {
			writeText(os.Stdout, path, actions)
		}
	}
	if cw != nil {
		cw.Flush()
		if err := cw.Error(); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	}
}

// readTrace reads a trace CSV, checking its header.
func readTrace(path string) ([]row, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	r := csv.NewReader(f)
	r.FieldsPerRecord = len(trace.Header)
	header, err := r.Read()
	if err != nil {
		return nil, fmt.Errorf("reading header: %w", err)
	}
	for i, h := range trace.Header {
		if header[i] != h {
			return nil, fmt.Errorf("not a spike trace: column %d is %q, expected %q", i+1, header[i], h)
		}
	}
	var rows []row
	for line := 2; ; line++ {
		rec, err := r.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		start, err := time.Parse(time.RFC3339Nano, rec[0])
		if err != nil {
			return nil, fmt.Errorf("line %d: time: %w", line, err)
		}
		calls, err := strconv.Atoi(rec[5])
		if err != nil {
			return nil, fmt.Errorf("line %d: server_calls: %w", line, err)
		}
		us, err := strconv.ParseInt(rec[6], 10, 64)
		if err != nil {
			return nil, fmt.Errorf("line %d: duration_us: %w", line, err)
		}
		rows = append(rows, row{start, rec[1], rec[2], rec[3], rec[4], calls, time.Duration(us) * time.Microsecond})
	}
	return rows, nil
}

// summarise groups rows by the mark that most recently precedes them. Rows
// are written when a callback ends, so they're sorted by start time first.
func summarise(rows []row) []*action {
	sort.SliceStable(rows, func(i, j int) bool { return rows[i].start.Before(rows[j].start) })
	var actions []*action
	var cur *action
	for _, r := range rows {
		if r.operation == trace.MarkOperation {
			cur = &action{name: r.path, start: r.start, end: r.start, ops: map[string]*opStats{}, machine: r.machine, session: r.session}
			actions = append(actions, cur)
			continue
		}
		if cur == nil {
			cur = &action{name: beforeFirstMark, ops: map[string]*opStats{}, machine: r.machine, session: r.session}
			actions = append(actions, cur)
		}
		s := cur.ops[r.operation]
		if s == nil {
			s = &opStats{}
			cur.ops[r.operation] = s
		}
		for _, t := range []*opStats{s, &cur.total} {
			t.callbacks++
			t.serverCalls += r.serverCalls
			t.duration += r.duration
		}
		if end := r.start.Add(r.duration); end.After(cur.end) {
			cur.end = end
		}
		if cur.start.IsZero() {
			cur.start = r.start
		}
	}
	return actions
}

// sortedOps lists an action's operations, most callbacks first.
func sortedOps(a *action) []string {
	names := make([]string, 0, len(a.ops))
	for n := range a.ops {
		names = append(names, n)
	}
	sort.Slice(names, func(i, j int) bool {
		ci, cj := a.ops[names[i]].callbacks, a.ops[names[j]].callbacks
		if ci != cj {
			return ci > cj
		}
		return names[i] < names[j]
	})
	return names
}

func ms(d time.Duration) string {
	return strconv.FormatFloat(float64(d.Microseconds())/1000, 'f', 1, 64)
}

func writeText(w io.Writer, path string, actions []*action) {
	fmt.Fprintf(w, "== %s", path)
	if len(actions) > 0 {
		fmt.Fprintf(w, " (machine %s, session %s)", actions[0].machine, actions[0].session)
	}
	fmt.Fprintln(w)
	for _, a := range actions {
		fmt.Fprintf(w, "\n%s", a.name)
		if a.name != beforeFirstMark {
			fmt.Fprintf(w, "  [marked %s]", a.start.Local().Format("15:04:05.000"))
		}
		fmt.Fprintf(w, "\n  %d callbacks, %d server calls, callback time %s ms, elapsed %s ms\n",
			a.total.callbacks, a.total.serverCalls, ms(a.total.duration), ms(a.end.Sub(a.start)))
		if a.total.callbacks == 0 {
			continue
		}
		tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', tabwriter.AlignRight)
		fmt.Fprintln(tw, "  \toperation\tcallbacks\tserver calls\ttime ms\t")
		for _, n := range sortedOps(a) {
			s := a.ops[n]
			fmt.Fprintf(tw, "  \t%s\t%d\t%d\t%s\t\n", n, s.callbacks, s.serverCalls, ms(s.duration))
		}
		tw.Flush()
	}
	fmt.Fprintln(w)
}

func writeCSV(cw *csv.Writer, path string, actions []*action) {
	for _, a := range actions {
		elapsed := strconv.FormatInt(a.end.Sub(a.start).Microseconds(), 10)
		for _, n := range sortedOps(a) {
			s := a.ops[n]
			_ = cw.Write([]string{path, a.name, n, strconv.Itoa(s.callbacks), strconv.Itoa(s.serverCalls), strconv.FormatInt(s.duration.Microseconds(), 10), ""})
		}
		t := a.total
		_ = cw.Write([]string{path, a.name, "TOTAL", strconv.Itoa(t.callbacks), strconv.Itoa(t.serverCalls), strconv.FormatInt(t.duration.Microseconds(), 10), elapsed})
	}
}
