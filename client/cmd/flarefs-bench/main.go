// Command flarefs-bench runs the scenario suite (#162) against a real
// Volume, and reports each action's server calls and times as the
// integration harness does. It's a developer tool, apart from the flarefs
// command line.
//
//	flarefs-bench -volume VOLUME -flarefs PATH -results out.json
//
// It mounts the Volume itself, with the flarefs program it's given, and
// stops the mounts at the end. Or it uses mounts that are already running:
//
//	flarefs-bench -a /mnt/flarefs -a-metrics 127.0.0.1:9464 -results out.json
//
// It works in a new folder in the root of the Volume, which it refuses if
// it already exists and removes at the end. Each mount must serve metrics
// (flarefs mount --metrics-addr), which is where the counts come from.
//
// flarefs-bench convert turns a Process Monitor capture of Office into a
// scenario file, flarefs-bench budget writes budgets from a results file,
// flarefs-bench series turns a results file into the JSON
// that bench-data's history of scenario times records, flarefs-bench
// compare reports the actions whose times changed against main's latest
// runs (#576), and flarefs-bench chart draws headline actions over time as
// an SVG (#390).
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/andrewheberle/flarefs/client/internal/scenario"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := run(ctx, os.Args[1:], os.Stdout, os.Stderr)
	stop()
	switch {
	case errors.Is(err, flag.ErrHelp):
		os.Exit(2)
	case err != nil:
		fmt.Fprintf(os.Stderr, "flarefs-bench: %v\n", err)
		os.Exit(1)
	}
}

// config is what the command line asks for.
type config struct {
	// mounts and metrics are each Session's mount and the URL its metrics
	// are served at. Session a is required; b is for scenarios that need
	// a second Session. They're empty until flarefs-bench has started its
	// own mounts, if it does.
	mounts, metrics map[string]string
	// volume is the Volume to mount, with the program flarefs and the server
	// at server, or "" to use mounts that are already running. With server
	// "", flarefs works it out.
	volume, flarefs, server string
	// folder is the working folder, relative to each mount's root.
	folder  string
	match   *regexp.Regexp
	repeat  int
	gap     time.Duration
	quiet   time.Duration
	restart string
	results string
	target  string
}

// defaultGap is longer than the 1 s FUSE lets the kernel cache names and
// attributes, as in the integration harness.
const defaultGap = 1100 * time.Millisecond

func parseFlags(args []string, stderr io.Writer) (*config, error) {
	fs := flag.NewFlagSet("flarefs-bench", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() {
		_, _ = fmt.Fprint(stderr, `Usage: flarefs-bench -volume VOLUME -flarefs PATH [flags]
       flarefs-bench -a MOUNT -a-metrics ADDR [flags]
       flarefs-bench convert [flags] CAPTURE.csv
       flarefs-bench budget [flags] RESULTS.json
       flarefs-bench series [flags] RESULTS.json
       flarefs-bench compare [flags] DATA.js RESULTS-DIR
       flarefs-bench chart -platform linux|windows -actions A,B,... [flags] DATA.js

Runs the scenario suite against a Volume, in a new folder in its root, and
removes the folder at the end. With -volume, it mounts the Volume itself, with
the sign-in flarefs login stored, and stops the mounts at the end. With -a, it
uses mounts that are already running: cold-cache scenarios then run only with
-restart, and two-Session scenarios only with -b. Differences from the committed
budgets, and operations that didn't overlap their action's background, are
reported, but don't fail the run.

`)
		fs.PrintDefaults()
	}
	cfg := &config{mounts: map[string]string{}, metrics: map[string]string{}}
	var a, aMetrics, b, bMetrics, match string
	fs.StringVar(&cfg.volume, "volume", "", "the ID of a Volume to mount, twice if the scenarios need two Sessions, rather than use running mounts")
	fs.StringVar(&cfg.flarefs, "flarefs", "", "the flarefs program to mount with (required with -volume)")
	fs.StringVar(&cfg.server, "server", "", "the server of -volume's Volume (default: the one flarefs mount would use)")
	fs.StringVar(&a, "a", "", "the root of Session a's mount (required without -volume)")
	fs.StringVar(&aMetrics, "a-metrics", "", "where Session a's mount serves metrics: its --metrics-addr, or a URL (required with -a)")
	fs.StringVar(&b, "b", "", "the root of Session b's mount of the same Volume, for scenarios with two Sessions")
	fs.StringVar(&bMetrics, "b-metrics", "", "where Session b's mount serves metrics (required with -b)")
	fs.StringVar(&cfg.folder, "folder", "flarefs-bench-"+time.Now().UTC().Format("20060102-150405"), "the working folder to make in the root of each mount; it mustn't exist")
	fs.StringVar(&match, "run", "", "run only the scenarios whose names match this regular expression")
	fs.IntVar(&cfg.repeat, "repeat", 0, "how many runs of each scenario, in place of the scenario's own count")
	fs.DurationVar(&cfg.gap, "gap", defaultGap, "how long to wait before each action, so the kernel's caches have expired")
	fs.DurationVar(&cfg.quiet, "quiet", scenario.DefaultQuiet, "how long a mount's counts must stay the same, with nothing in progress, before an action counts as finished")
	fs.StringVar(&cfg.restart, "restart", "", "a shell command that restarts every mount with an empty cache, for cold-cache scenarios; it must return once the old mounts have stopped, and each mount must serve metrics at the same address again")
	fs.StringVar(&cfg.results, "results", "", "a file to write the results to, as JSON")
	fs.StringVar(&cfg.target, "target", "a mount, with flarefs-bench", "what the results file says the suite ran against")
	if err := fs.Parse(args); err != nil {
		return nil, err
	}
	if fs.NArg() > 0 {
		return nil, fmt.Errorf("unexpected arguments: %s", strings.Join(fs.Args(), " "))
	}
	switch {
	case cfg.volume != "":
		if a != "" || aMetrics != "" || b != "" || bMetrics != "" || cfg.restart != "" {
			return nil, errors.New("-volume has flarefs-bench start its own mounts, so it can't go with -a, -b or -restart")
		}
		if cfg.flarefs == "" {
			return nil, errors.New("-volume needs -flarefs, the program to mount with")
		}
	case cfg.flarefs != "" || cfg.server != "":
		return nil, errors.New("-flarefs and -server go with -volume")
	case a == "" || aMetrics == "":
		return nil, errors.New("-a and -a-metrics are required, or -volume and -flarefs")
	default:
		cfg.mounts["a"], cfg.metrics["a"] = a, metricsURL(aMetrics)
	}
	switch {
	case b != "" && bMetrics != "":
		cfg.mounts["b"], cfg.metrics["b"] = b, metricsURL(bMetrics)
	case b != "" || bMetrics != "":
		return nil, errors.New("-b and -b-metrics go together")
	}
	if !filepath.IsLocal(cfg.folder) {
		return nil, fmt.Errorf("-folder %q isn't a path inside the mount", cfg.folder)
	}
	var err error
	if cfg.match, err = regexp.Compile(match); err != nil {
		return nil, fmt.Errorf("-run: %w", err)
	}
	if cfg.repeat < 0 {
		return nil, errors.New("-repeat can't be below zero")
	}
	return cfg, nil
}

// metricsURL turns a mount's --metrics-addr into the URL of its metrics,
// and leaves a URL as it is.
func metricsURL(addr string) string {
	if strings.Contains(addr, "://") {
		return addr
	}
	return "http://" + addr + "/metrics"
}

// skipReason says why sc can't run with cfg, or returns "" if it can.
func skipReason(sc *scenario.Scenario, cfg *config) string {
	if !sc.RunsOn(runtime.GOOS) {
		return fmt.Sprintf("runs on %s only", strings.Join(sc.Platforms, " and "))
	}
	if cfg.volume != "" {
		return "" // its own mounts do for every scenario
	}
	for _, s := range sc.Sessions {
		if cfg.mounts[s] == "" {
			return fmt.Sprintf("needs Session %s's mount (-%s)", s, s)
		}
	}
	if sc.Cache == scenario.Cold && cfg.restart == "" {
		return "needs a cold cache, which needs -restart"
	}
	if sc.Cache == scenario.Kept {
		// -restart empties the cache, and this one must survive it.
		return "needs a restart that keeps the cache, which flarefs-bench makes only with -volume"
	}
	return ""
}

func run(ctx context.Context, args []string, stdout, stderr io.Writer) (err error) {
	if len(args) > 0 {
		switch args[0] {
		case "convert":
			return runConvert(args[1:], stdout, stderr)
		case "budget":
			return runBudget(args[1:], stdout, stderr)
		case "series":
			return runSeries(ctx, args[1:], stdout, stderr)
		case "compare":
			return runCompare(ctx, args[1:], stdout, stderr)
		case "chart":
			return runChart(ctx, args[1:], stdout, stderr)
		}
	}
	cfg, err := parseFlags(args, stderr)
	if err != nil {
		return err
	}
	all, err := scenario.All()
	if err != nil {
		return err
	}
	var todo []*scenario.Scenario
	for _, sc := range all {
		if !cfg.match.MatchString(sc.Name) {
			continue
		}
		if why := skipReason(sc, cfg); why != "" {
			_, _ = fmt.Fprintf(stdout, "skipping %s: it %s\n", sc.Name, why)
			continue
		}
		todo = append(todo, sc)
	}
	if len(todo) == 0 {
		return errors.New("no scenario to run")
	}

	var own *ownMounts
	if cfg.volume != "" {
		if own, err = newOwnMounts(cfg, sessionsOf(todo), stderr); err != nil {
			return err
		}
		defer func() { err = errors.Join(err, own.close()) }()
		if err := own.ensure(ctx); err != nil {
			return err
		}
	}

	metrics := &metricsReader{client: &http.Client{Timeout: 10 * time.Second}, urls: cfg.metrics, stderr: stderr, warned: map[string]bool{}}
	for s := range cfg.metrics {
		if _, _, err := metrics.scrape(ctx, s); err != nil {
			return fmt.Errorf("the mount of Session %s: %w", s, err)
		}
	}
	work := filepath.Join(cfg.mounts["a"], cfg.folder)
	if err := os.Mkdir(work, 0o755); err != nil {
		if errors.Is(err, os.ErrExist) {
			return fmt.Errorf("the working folder %s already exists: name a new one with -folder", work)
		}
		if own != nil && errors.Is(err, os.ErrPermission) {
			return fmt.Errorf("the server refused to make a folder in the Volume's root, which the suite works in: you're probably a Viewer of the Volume, and have to be an Editor: %w", err)
		}
		return fmt.Errorf("making the working folder: %w", err)
	}
	if own != nil {
		own.folder = cfg.folder
	}
	defer func() {
		if own != nil {
			err = errors.Join(err, own.removeFolder(cfg.folder))
			return
		}
		if err := os.RemoveAll(work); err != nil {
			_, _ = fmt.Fprintf(stderr, "flarefs-bench: removing the working folder: %v\n", err)
		}
	}()

	results := &scenario.Results{Platform: runtime.GOOS, Target: cfg.target, CPU: scenario.CPU(), Started: time.Now().UTC()}
	var failed []string
	for _, sc := range todo {
		r, err := runOne(ctx, sc, cfg, own, metrics, stderr)
		if err != nil {
			_, _ = fmt.Fprintf(stdout, "%s failed: %v\n", sc.Name, err)
			failed = append(failed, sc.Name)
			if ctx.Err() != nil {
				break
			}
			if own != nil {
				// The next scenario must never work in a bare mountpoint.
				if err := own.ensure(ctx); err != nil {
					_, _ = fmt.Fprintf(stdout, "stopping: %v\n", err)
					break
				}
			}
			continue
		}
		results.Scenarios = append(results.Scenarios, r)
		if err := writeReport(stdout, r); err != nil {
			return err
		}
	}
	if cfg.results != "" {
		if err := results.WriteFile(cfg.results); err != nil {
			return err
		}
	}
	if len(failed) > 0 {
		return fmt.Errorf("%d of %d scenarios failed: %s", len(failed), len(todo), strings.Join(failed, ", "))
	}
	return nil
}

// sessionsOf returns the Sessions that scenarios need, in order.
func sessionsOf(scenarios []*scenario.Scenario) []string {
	var sessions []string
	for _, sc := range scenarios {
		sessions = append(sessions, sc.Sessions...)
	}
	slices.Sort(sessions)
	return slices.Compact(sessions)
}

// writeReport writes r, then the operations that didn't overlap their action's
// background and the differences from the budget, neither of which is an
// error, and whether the budget's rows went unchecked.
func writeReport(w io.Writer, r *scenario.Result) error {
	if err := scenario.Report(w, r); err != nil {
		return err
	}
	for _, n := range r.NotOverlapped {
		_, _ = fmt.Fprintf(w, "  didn't overlap: %s\n", n)
	}
	budget, err := scenario.LoadBudget(r.Scenario)
	if err != nil {
		return err
	}
	for _, m := range budget.Check(runtime.GOOS, r) {
		_, _ = fmt.Fprintf(w, "  differs from the budget: %s\n", m)
	}
	if !r.RowsCounted() {
		_, _ = fmt.Fprintln(w, "  not checked: the rows the server read and wrote, which only the integration harness's server counts")
	}
	return nil
}

// runOne runs sc in a folder of its own inside the working folder.
func runOne(ctx context.Context, sc *scenario.Scenario, cfg *config, own *ownMounts, metrics *metricsReader, stderr io.Writer) (*scenario.Result, error) {
	tgt := &mounts{cfg: cfg, own: own, metrics: metrics, sc: sc, stderr: stderr}
	if err := os.Mkdir(tgt.Dir("a"), 0o755); err != nil {
		return nil, fmt.Errorf("making the scenario's folder: %w", err)
	}
	return scenario.Run(ctx, sc, tgt, scenario.Options{
		Repeat: cfg.repeat, Gap: cfg.gap, Quiet: cfg.quiet,
		Logf: func(format string, args ...any) { _, _ = fmt.Fprintf(stderr, format+"\n", args...) },
	})
}
