package scenario

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io/fs"
	mrand "math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

// Target is where a scenario runs: a plain folder, or a mount of a Volume
// through one or two Sessions.
type Target interface {
	// Dir is the folder session works in. Every Session's folder is the
	// same folder of the Volume.
	Dir(session string) string
	// Counts returns session's running totals, or nil if the target has
	// no metrics, as a plain folder hasn't, and what it has in progress.
	Counts(ctx context.Context, session string) (Counts, InFlight, error)
	// Restart starts every Session again, keeping their folders: with an
	// empty cache for a cold run, or with the cache it had if keep is set,
	// for a kept one. A target that can't does nothing.
	Restart(ctx context.Context, keep bool) error
}

// RowCounter is a Target whose server counts the rows it reads and writes,
// as the integration harness's does. A real server doesn't.
type RowCounter interface {
	// Rows returns the Volume's running totals.
	Rows(ctx context.Context) (*Rows, error)
}

// Options adjust a Run.
type Options struct {
	// Repeat, if above zero, replaces the scenario's repeat count. The
	// scenario's warmup still applies, keeping at least one run measured.
	Repeat int
	// Quiet is how long a target's counts must stay the same, with nothing
	// in progress, before an action counts as finished: long enough for
	// what the client does next to begin, and for pushes to reach the other
	// Session, which nothing in progress shows. Zero means DefaultQuiet.
	Quiet time.Duration
	// Gap is how long to wait before each action, once the counts have
	// settled. Longer than the kernel caches names and attributes (1 s on
	// FUSE), it makes each action start with them expired, so its counts
	// don't depend on how quickly the step before it finished.
	Gap time.Duration
	// Logf, if set, is told of each run.
	Logf func(format string, args ...any)
}

// DefaultQuiet is the Quiet a Run uses unless told otherwise: a few round
// trips from Perth.
const DefaultQuiet = 300 * time.Millisecond

// settleWithin is how long an action's counts may keep changing, or what it
// started stay in progress, before the run gives up on them.
const settleWithin = 30 * time.Second

// Result is what a Run measured.
type Result struct {
	Scenario string         `json:"scenario"`
	Office   string         `json:"office,omitempty"`
	Cache    string         `json:"cache"`
	Runs     int            `json:"runs"`
	Actions  []ActionResult `json:"actions"`
	// NotOverlapped are the foreground operations, in any run, that
	// started after their action's background had ended, so their action's
	// time doesn't show what the scenario is for.
	NotOverlapped []NotOverlapped `json:"not_overlapped,omitempty"`
}

// NotOverlapped is a foreground operation that started too late to overlap
// its action's background.
type NotOverlapped struct {
	Run    int    `json:"run"`
	Action string `json:"action"`
	Line   int    `json:"line"`
	Kind   Kind   `json:"kind"`
}

func (n NotOverlapped) String() string {
	return fmt.Sprintf("run %d, %s, %s: the background had already ended, so its time means nothing", n.Run, n.Action, Op{Line: n.Line, Kind: n.Kind})
}

// ActionResult is what one action took, over the measured runs.
type ActionResult struct {
	Name string `json:"name"`
	// Counts are each Session's counts in the first measured run, or nil
	// against a target without metrics. With a RowCounter, the Volume's are
	// there too, from the first run whose rows count.
	Counts map[string]Counts `json:"counts,omitempty"`
	// Rows splits the Volume's rows in that run by kind of call. No budget
	// checks the split.
	Rows *Rows `json:"rows,omitempty"`
	// Varied names the Sessions whose counts weren't the same in every
	// run, or Volume if its rows weren't, and PerRun then holds every
	// measured run's counts, with the rows of those whose rows count.
	Varied map[string]bool     `json:"varied,omitempty"`
	PerRun []map[string]Counts `json:"per_run,omitempty"`
	// Times are how long each measured run of the action's foreground
	// took, without its waits, the rest of the background, or the wait for
	// its counts to settle.
	TimesMS  []float64 `json:"times_ms"`
	MedianMS float64   `json:"median_ms"`
	P90MS    float64   `json:"p90_ms"`
}

// RowsCounted reports whether the run counted the server's rows.
func (r *Result) RowsCounted() bool {
	return slices.ContainsFunc(r.Actions, func(a ActionResult) bool { return a.Counts[Volume] != nil })
}

// Varied names the actions whose counts weren't the same in every run, which
// can't be a budget.
func (r *Result) Varied() []string {
	var names []string
	for _, a := range r.Actions {
		if len(a.Varied) > 0 {
			names = append(names, a.Name)
		}
	}
	return names
}

// ResultError says an operation gave a different result from the one the
// scenario records.
type ResultError struct {
	Scenario, Action string
	Run              int
	Op               Op
	Got              Status
}

func (e *ResultError) Error() string {
	return fmt.Sprintf("%s, run %d, %s, %s: want %s, got %s", e.Scenario, e.Run, e.Action, e.Op, e.Op.Want, e.Got)
}

// Run runs sc against tgt. Each run works in a new folder of its own,
// named run1, run2 and so on, inside the target's folder. All are made
// before the first run, with a spare after the last, as the rows a listing
// reads depend on the folders there are. It stops at the
// first operation whose result differs from the scenario's, with a
// *ResultError.
func Run(ctx context.Context, sc *Scenario, tgt Target, opt Options) (*Result, error) {
	runs := sc.Repeat
	if opt.Repeat > 0 {
		runs = opt.Repeat
	}
	warmup := min(sc.Warmup, runs-1)
	if opt.Quiet == 0 {
		opt.Quiet = DefaultQuiet
	}
	var seed [32]byte
	if !sc.FixedContent {
		_, _ = rand.Read(seed[:])
	}
	res := &Result{Scenario: sc.Name, Office: sc.Office, Cache: sc.Cache.String(), Runs: runs - warmup}
	perRun := make([][]map[string]Counts, len(sc.Actions))
	perRunRows := make([][]*Rows, len(sc.Actions))
	times := make([][]time.Duration, len(sc.Actions))
	// As many as the scenario's own count, if there are fewer runs, so that
	// its budget still holds.
	for i := range max(runs, sc.Repeat) {
		if err := os.Mkdir(filepath.Join(tgt.Dir("a"), runFolder(i+1)), 0o755); err != nil {
			return nil, fmt.Errorf("making the folder for run %d: %w", i+1, err)
		}
	}
	if err := os.Mkdir(filepath.Join(tgt.Dir("a"), "spare"), 0o755); err != nil {
		return nil, fmt.Errorf("making the spare folder: %w", err)
	}
	// A run that stops early still closes its Handles, so its folder can
	// be removed: Windows refuses to delete a file open without delete
	// sharing.
	var r *run
	defer func() {
		if r != nil {
			r.closeAll()
		}
	}()
	for i := range runs {
		r = &run{
			sc: sc, n: i + 1, dirs: map[string]string{}, handles: map[string]*handle{},
			data: mrand.NewChaCha8(seed), backgroundData: mrand.NewChaCha8(backgroundSeed(seed)),
		}
		if !sc.FixedContent {
			seed[0]++
		}
		for _, s := range sc.Sessions {
			r.dirs[s] = filepath.Join(tgt.Dir(s), runFolder(i+1))
		}
		measured := i >= warmup
		// The chunks of fixed content are new to the server in run 1, and
		// there already in every later one. More runs than the scenario's own
		// count make more folders, and so other rows than its budget's.
		rowsCount := measured && (i > 0 || !sc.FixedContent) && runs <= sc.Repeat
		counts, err := r.do(ctx, "setup", sc.Setup, tgt, opt)
		if err != nil {
			return nil, err
		}
		if sc.Cache != Warm {
			if err := tgt.Restart(ctx, sc.Cache == Kept); err != nil {
				return nil, fmt.Errorf("restarting for run %d: %w", r.n, err)
			}
			if counts, err = settle(ctx, tgt, sc.Sessions, opt.Quiet); err != nil {
				return nil, err
			}
		}
		rows, err := rowsOf(ctx, tgt)
		if err != nil {
			return nil, err
		}
		for j, a := range sc.Actions {
			if err := sleep(ctx, opt.Gap); err != nil {
				return nil, err
			}
			after, err := r.do(ctx, a.Name, a.Ops, tgt, opt)
			if err != nil {
				return nil, err
			}
			rowsAfter, err := rowsOf(ctx, tgt)
			if err != nil {
				return nil, err
			}
			if rowsCount && rowsAfter != nil {
				perRunRows[j] = append(perRunRows[j], rowsAfter.Sub(rows))
			}
			if measured {
				times[j] = append(times[j], r.took)
				if after != nil {
					d := map[string]Counts{}
					for _, s := range sc.Sessions {
						d[s] = after[s].Sub(counts[s])
					}
					perRun[j] = append(perRun[j], d)
				}
			}
			counts, rows = after, rowsAfter
		}
		r.closeAll()
		res.NotOverlapped = append(res.NotOverlapped, r.notOverlapped...)
		if opt.Logf != nil {
			state := "measured"
			if !measured {
				state = "warmup"
			}
			opt.Logf("%s: run %d of %d (%s) done", sc.Name, r.n, runs, state)
		}
	}
	for j, a := range sc.Actions {
		res.Actions = append(res.Actions, summarise(a.Name, sc.Sessions, perRun[j], perRunRows[j], times[j]))
	}
	return res, nil
}

// runFolder is the name of run n's folder.
func runFolder(n int) string { return fmt.Sprintf("run%d", n) }

// rowsOf returns the rows tgt's server has read and written, or nil if tgt
// can't count them.
func rowsOf(ctx context.Context, tgt Target) (*Rows, error) {
	c, ok := tgt.(RowCounter)
	if !ok {
		return nil, nil
	}
	return c.Rows(ctx)
}

func summarise(name string, sessions []string, perRun []map[string]Counts, rows []*Rows, times []time.Duration) ActionResult {
	ar := ActionResult{Name: name}
	for _, t := range times {
		ar.TimesMS = append(ar.TimesMS, float64(t.Microseconds())/1000)
	}
	ar.MedianMS, ar.P90MS = percentile(ar.TimesMS, 0.5), percentile(ar.TimesMS, 0.9)
	if len(perRun) == 0 {
		return ar
	}
	ar.Counts = map[string]Counts{}
	vary := func(s string) {
		if ar.Varied == nil {
			ar.Varied = map[string]bool{}
		}
		ar.Varied[s] = true
	}
	for _, s := range sessions {
		ar.Counts[s] = perRun[0][s]
		for _, r := range perRun[1:] {
			if !r[s].Budgeted().Equal(perRun[0][s].Budgeted()) {
				vary(s)
			}
		}
	}
	if len(rows) > 0 {
		ar.Rows, ar.Counts[Volume] = rows[0], rows[0].counts()
		// Those left out are the first of the measured runs.
		for i, r := range perRun[len(perRun)-len(rows):] {
			r[Volume] = rows[i].counts()
			if !r[Volume].Equal(ar.Counts[Volume]) {
				vary(Volume)
			}
		}
	}
	if ar.Varied != nil {
		ar.PerRun = perRun
	}
	return ar
}

// percentile is the nearest-rank percentile p of v.
func percentile(v []float64, p float64) float64 {
	if len(v) == 0 {
		return 0
	}
	s := slices.Sorted(slices.Values(v))
	i := int(float64(len(s))*p+0.999999) - 1
	return s[max(0, min(i, len(s)-1))]
}

// backgroundSeed is the seed of what a run's background writes, given the
// run's own.
func backgroundSeed(seed [32]byte) [32]byte {
	seed[31] ^= 0xff
	return seed
}

// run is one run of a scenario: its folders, and the Handles open in it.
type run struct {
	sc   *Scenario
	n    int
	dirs map[string]string
	// data and backgroundData are what the foreground and the background
	// write: one each, so what a write writes doesn't depend on how the two
	// interleave.
	data, backgroundData *mrand.ChaCha8
	// took is how long the last do's foreground took, without its waits.
	took time.Duration
	// notOverlapped are the foreground operations that started after their
	// background had ended.
	notOverlapped []NotOverlapped

	// mu guards handles, which both sides of an action use. A Handle is
	// used by one side only, so it needs no guard of its own.
	mu      sync.Mutex
	handles map[string]*handle
}

// do runs ops, those in the background alongside the others, then waits
// for the target's counts to settle and returns them, or nil if the target
// has none. When either side fails, the other stops after the operation
// it's at, and do returns once both have.
func (r *run) do(ctx context.Context, action string, ops []Op, tgt Target, opt Options) (map[string]Counts, error) {
	var foreground, background []Op
	for _, op := range ops {
		if op.Background {
			background = append(background, op)
		} else {
			foreground = append(foreground, op)
		}
	}
	both, stop := context.WithCancelCause(ctx)
	defer stop(nil)
	// ended is closed when the background ends, and stays nil without one.
	var ended chan struct{}
	if background != nil {
		ended = make(chan struct{})
		go func() {
			defer close(ended)
			for _, op := range background {
				if err := r.step(both, action, op); err != nil {
					stop(err)
					return
				}
			}
		}()
	}
	var waited time.Duration
	start := time.Now()
	for _, op := range foreground {
		opStart := time.Now()
		if op.Kind != OpWait {
			select {
			case <-ended:
				r.notOverlapped = append(r.notOverlapped, NotOverlapped{Run: r.n, Action: action, Line: op.Line, Kind: op.Kind})
			default:
			}
		}
		if err := r.step(both, action, op); err != nil {
			stop(err)
			break
		}
		if op.Kind == OpWait {
			waited += time.Since(opStart)
		}
	}
	r.took = time.Since(start) - waited
	if ended != nil {
		<-ended
	}
	if both.Err() != nil {
		// The first side to fail, or ctx, stopped both.
		return nil, context.Cause(both)
	}
	return settle(ctx, tgt, r.sc.Sessions, opt.Quiet)
}

// step makes op, and returns a *ResultError if its result differs from the
// scenario's, or ctx's error if ctx is done.
func (r *run) step(ctx context.Context, action string, op Op) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if op.Kind == OpWait {
		return sleep(ctx, time.Duration(op.Length)*time.Millisecond)
	}
	if got := r.exec(op); got != op.Want {
		return &ResultError{Scenario: r.sc.Name, Action: action, Run: r.n, Op: op, Got: got}
	}
	return nil
}

// exec makes op and returns its result.
func (r *run) exec(op Op) Status {
	p := r.path(op.Session, op.Path)
	switch op.Kind {
	case OpOpen:
		h, got := openHandle(p, op)
		if got == OK {
			h.path, h.deleteOnClose = p, op.DeleteOnClose
			r.mu.Lock()
			r.handles[op.Handle] = h
			r.mu.Unlock()
		}
		return got
	case OpStat:
		_, err := os.Lstat(p)
		return resultOf(err)
	case OpList:
		_, err := os.ReadDir(p)
		return resultOf(err)
	case OpFind:
		return find(p)
	case OpMkdir:
		return resultOf(os.Mkdir(p, 0o755))
	case OpSeed:
		return resultOf(os.WriteFile(p, r.bytes(op), 0o644))
	case OpSeeds:
		return r.seeds(p, op)
	}
	r.mu.Lock()
	h := r.handles[op.Handle]
	if op.Kind == OpClose {
		delete(r.handles, op.Handle)
	}
	r.mu.Unlock()
	switch op.Kind {
	case OpClose:
		return h.close()
	case OpRead:
		return h.read(op.Offset, op.Length)
	case OpWrite:
		return h.write(op.Offset, r.bytes(op))
	case OpTruncate:
		return h.truncate(op.Length)
	case OpSetBasic:
		return h.setBasic(time.Now())
	case OpQuery:
		return h.query()
	case OpFlush:
		return h.flush()
	case OpRename:
		return h.rename(r.path(op.Session, op.Path), op.Replace)
	case OpDelete:
		return h.setDelete(op.Delete)
	}
	return Status("unknown operation " + string(op.Kind))
}

// path is the platform path of a scenario path in session's run folder.
func (r *run) path(session, p string) string {
	if p == "" || p == "." {
		return r.dirs[session]
	}
	return filepath.Join(r.dirs[session], filepath.FromSlash(p))
}

// bytes returns new content for op to write, so every write uploads new
// chunks.
func (r *run) bytes(op Op) []byte {
	data := r.data
	if op.Background {
		data = r.backgroundData
	}
	b := make([]byte, op.Length)
	_, _ = data.Read(b)
	return b
}

// seeds writes op's files into dir, named f001, f002 and so on, 8 at a
// time, and returns the first failure's status.
func (r *run) seeds(dir string, op Op) Status {
	n := int(op.Offset)
	content := make([][]byte, n)
	for i := range content {
		content[i] = r.bytes(op)
	}
	statuses := make([]Status, n)
	var g sync.WaitGroup
	sem := make(chan struct{}, 8)
	for i := range n {
		g.Go(func() {
			sem <- struct{}{}
			defer func() { <-sem }()
			statuses[i] = resultOf(os.WriteFile(filepath.Join(dir, fmt.Sprintf("f%03d", i+1)), content[i], 0o644))
		})
	}
	g.Wait()
	for _, s := range statuses {
		if s != OK {
			return s
		}
	}
	return OK
}

// closeAll closes the Handles a run left open. Neither side of an action
// may be running.
func (r *run) closeAll() {
	for k, h := range r.handles {
		h.close()
		delete(r.handles, k)
	}
}

// settle waits until, for quiet, no Session has had anything in progress and
// none's budgeted counts have changed, and returns the counts, or nil if the
// target has no metrics.
func settle(ctx context.Context, tgt Target, sessions []string, quiet time.Duration) (map[string]Counts, error) {
	// busy says what the Sessions have in progress, or is empty.
	scrape := func() (all map[string]Counts, busy string, err error) {
		all = map[string]Counts{}
		var by []string
		for _, s := range sessions {
			c, f, err := tgt.Counts(ctx, s)
			if err != nil || c == nil {
				return nil, "", err
			}
			all[s] = c
			if f != (InFlight{}) {
				by = append(by, fmt.Sprintf("Session %s: %s", s, f))
			}
		}
		return all, strings.Join(by, "; "), nil
	}
	same := func(x, y map[string]Counts) bool {
		for _, s := range sessions {
			if !x[s].Budgeted().Equal(y[s].Budgeted()) {
				return false
			}
		}
		return true
	}
	last, wasBusy, err := scrape()
	if last == nil || err != nil {
		return nil, err
	}
	start, stable := time.Now(), time.Now()
	for {
		if err := sleep(ctx, 25*time.Millisecond); err != nil {
			return nil, err
		}
		cur, busy, err := scrape()
		if err != nil {
			return nil, err
		}
		switch {
		// The quiet time starts at the first scrape with nothing in progress.
		case busy != "" || wasBusy != "" || !same(cur, last):
			last, wasBusy, stable = cur, busy, time.Now()
		case time.Since(stable) >= quiet:
			return cur, nil
		}
		if time.Since(start) > settleWithin {
			if busy != "" {
				return nil, fmt.Errorf("still in progress after %s: %s", settleWithin, busy)
			}
			return nil, fmt.Errorf("the counts were still changing after %s", settleWithin)
		}
	}
}

// Folder is a Target that's a plain folder, with no metrics: for checking
// that a scenario's recorded results match the local file system.
type Folder string

// Dir returns the folder, for every Session.
func (f Folder) Dir(string) string { return string(f) }

// Counts returns nil: a plain folder has no metrics.
func (Folder) Counts(context.Context, string) (Counts, InFlight, error) {
	return nil, InFlight{}, nil
}

// Restart does nothing: a plain folder has no cache to empty.
func (Folder) Restart(context.Context, bool) error { return nil }

// resultOf maps an error onto a Status: first by the platform's own
// codes, as fs.ErrExist also matches a folder that isn't empty.
func resultOf(err error) Status {
	if err == nil {
		return OK
	}
	if r := platformResult(err); r != "" {
		return r
	}
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return NotFound
	case errors.Is(err, fs.ErrExist):
		return Exists
	}
	return Status(fmt.Sprintf("error(%v)", err))
}

// sleep waits for d, or until ctx is done.
func sleep(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}
