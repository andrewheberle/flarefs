// Package trace writes one CSV row per filesystem callback, so operation
// counts come from evidence rather than estimates.
package trace

import (
	"encoding/csv"
	"os"
	"strconv"
	"sync"
	"sync/atomic"
	"time"
)

// Header is the CSV header row.
var Header = []string{"time", "machine", "session", "operation", "path", "server_calls", "duration_us", "result"}

// Tracer appends rows to a CSV file. It is safe for concurrent use; each row
// is flushed as it is written so a crash loses nothing.
type Tracer struct {
	mu      sync.Mutex
	f       *os.File
	w       *csv.Writer
	machine string
	session string
}

// New creates (or truncates) the trace file at path and writes the header.
func New(path, machine, session string) (*Tracer, error) {
	f, err := os.Create(path)
	if err != nil {
		return nil, err
	}
	t := &Tracer{f: f, w: csv.NewWriter(f), machine: machine, session: session}
	if err := t.write(Header); err != nil {
		f.Close()
		return nil, err
	}
	return t, nil
}

// Close flushes and closes the trace file.
func (t *Tracer) Close() error {
	if t == nil {
		return nil
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.w.Flush()
	return t.f.Close()
}

func (t *Tracer) write(row []string) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if err := t.w.Write(row); err != nil {
		return err
	}
	t.w.Flush()
	return t.w.Error()
}

// MarkOperation is the operation column of a row that marks the start of a
// named user action. Rows after it, by time, belong to that action until the
// next mark.
const MarkOperation = "MARK"

// Mark writes a row marking the start of a named user action.
func (t *Tracer) Mark(action string) {
	if t == nil {
		return
	}
	_ = t.write([]string{time.Now().Format(time.RFC3339Nano), t.machine, t.session, MarkOperation, action, "0", "0", ""})
}

// Op is one traced callback in progress. It counts the server calls made on
// its behalf.
type Op struct {
	t     *Tracer
	start time.Time
	name  string
	path  string
	calls atomic.Int32
}

// Begin starts tracing a callback. A nil Tracer is allowed and records
// nothing.
func (t *Tracer) Begin(name, path string) *Op {
	return &Op{t: t, start: time.Now(), name: name, path: path}
}

// AddCall records one server call; it satisfies api.CallCounter.
func (o *Op) AddCall() { o.calls.Add(1) }

// End writes the row for this callback with its result.
func (o *Op) End(result string) {
	if o.t == nil {
		return
	}
	_ = o.t.write([]string{
		o.start.Format(time.RFC3339Nano),
		o.t.machine,
		o.t.session,
		o.name,
		o.path,
		strconv.Itoa(int(o.calls.Load())),
		strconv.FormatInt(time.Since(o.start).Microseconds(), 10),
		result,
	})
}
