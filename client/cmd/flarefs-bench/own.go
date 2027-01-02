package main

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

const (
	// mountWithin is how long a mount has to come up. flarefs gives up on a
	// server that doesn't answer after 30 s, and says so.
	mountWithin = time.Minute
	// stopWithin is how long a mount has to unmount once it's asked to.
	stopWithin = 30 * time.Second
	// removeWithin is how long a removal is tried for, as a file closed a
	// moment ago can still be in use, on Windows most of all.
	removeWithin = 10 * time.Second
)

// ownMounts are mounts of one Volume that flarefs-bench starts, restarts and
// stops itself, one for each Session. Everything they keep on this machine is
// in root, a folder it made, and it removes only what it put there.
type ownMounts struct {
	flarefs, server, volume string
	stderr                  io.Writer
	root                    string
	mounts                  []*ownMount
	// folder is the run's working folder, relative to each mount's root, or ""
	// until it's made.
	folder string
	// stopWithin is the constant of that name, which a test can shorten.
	stopWithin time.Duration
	// dirs and urls are the config's mounts and metrics, which hold each
	// Session's while its mount is up.
	dirs, urls map[string]string
}

// ownMount is one Session's mount.
type ownMount struct {
	session string
	cache   string
	point   mountpoint
	// proc is the flarefs process, or nil if it has been stopped.
	proc *process
}

// mountpoint is where a mount goes.
type mountpoint struct {
	// dir is the mount's root, and arg what flarefs mount is given for it,
	// with flags: the same folder on Linux, X:\ and X: on Windows.
	dir, arg string
	flags    []string
	// made is the folder made for it, or "" if it needs none.
	made string
}

// newOwnMounts makes the folders for a mount for each of sessions, without
// starting them. close removes them.
func newOwnMounts(cfg *config, sessions []string, stderr io.Writer) (_ *ownMounts, err error) {
	flarefs, err := exec.LookPath(cfg.flarefs)
	if err != nil {
		return nil, fmt.Errorf("-flarefs: %w", err)
	}
	root, err := os.MkdirTemp("", "flarefs-bench-")
	if err != nil {
		return nil, fmt.Errorf("making a folder for the mounts: %w", err)
	}
	o := &ownMounts{flarefs: flarefs, server: cfg.server, volume: cfg.volume, stderr: stderr, root: root, stopWithin: stopWithin, dirs: cfg.mounts, urls: cfg.metrics}
	defer func() {
		if err != nil {
			err = errors.Join(err, o.close())
		}
	}()
	var taken []string
	for _, s := range sessions {
		cache := filepath.Join(root, "cache-"+s)
		if err := os.Mkdir(cache, 0o700); err != nil {
			return nil, fmt.Errorf("making a cache folder: %w", err)
		}
		m := &ownMount{session: s, cache: cache}
		o.mounts = append(o.mounts, m)
		if m.point, err = newMountpoint(filepath.Join(root, "mount-"+s), taken); err != nil {
			return nil, err
		}
		taken = append(taken, m.point.arg)
	}
	return o, nil
}

// ensure starts each mount that isn't running.
func (o *ownMounts) ensure(ctx context.Context) error {
	for _, m := range o.mounts {
		if err := o.ensureOne(ctx, m); err != nil {
			return err
		}
	}
	return nil
}

// ensureOne starts m if it isn't running, and says why if it ended by itself.
func (o *ownMounts) ensureOne(ctx context.Context, m *ownMount) error {
	if p := m.proc; p != nil {
		if p.up && o.running(ctx, m) {
			return nil
		}
		ended := p.ended()
		gone := p.up && !ended
		switch {
		case ended:
			_, _ = fmt.Fprintf(o.stderr, "flarefs-bench: the mount of Session %s ended by itself: %s\n", m.session, p.out.why())
		case gone:
			if err := ctx.Err(); err != nil {
				return err
			}
			_, _ = fmt.Fprintf(o.stderr, "flarefs-bench: the mount of Session %s stopped answering, so it's being replaced\n", m.session)
		}
		// One that ended, or never came up, may still have to be cleared.
		if err := o.stop(m); err != nil {
			if !gone {
				return err
			}
			// It has ended now, and how is no reason not to replace it.
			_, _ = fmt.Fprintf(o.stderr, "flarefs-bench: %v\n", err)
		}
	}
	if err := o.start(ctx, m); err != nil {
		return fmt.Errorf("starting the mount of Session %s: %w", m.session, err)
	}
	return nil
}

// running reports whether m, which has been up, still is: its process is
// running, and the working folder can be seen through it. A mount goes before
// its process ends, so if the folder can't be seen, running waits for the
// process to end, until stopWithin has passed or ctx is done.
func (o *ownMounts) running(ctx context.Context, m *ownMount) bool {
	p := m.proc
	if o.folder == "" || p.ended() {
		return !p.ended()
	}
	// On its own goroutine, as a mount that has stopped answering can hold
	// the call up until its process ends.
	seen := make(chan bool, 1)
	folder := filepath.Join(m.point.dir, o.folder)
	go func() {
		_, err := os.Stat(folder)
		seen <- err == nil
	}()
	timeout := time.After(o.stopWithin)
	for {
		select {
		case ok := <-seen:
			if ok {
				return !p.ended()
			}
		case <-p.done:
			return false
		case <-ctx.Done():
			return false
		case <-timeout:
			return false
		}
	}
}

// restart stops every mount, and starts it again with an empty cache, or the
// one it had if keep is set.
func (o *ownMounts) restart(ctx context.Context, keep bool) error {
	for _, m := range o.mounts {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := o.stop(m); err != nil {
			return err
		}
		if keep {
			continue
		}
		if err := removeAll(m.cache); err != nil {
			return fmt.Errorf("emptying the cache of Session %s's mount: %w", m.session, err)
		}
		if err := os.Mkdir(m.cache, 0o700); err != nil {
			return fmt.Errorf("emptying the cache of Session %s's mount: %w", m.session, err)
		}
	}
	return o.ensure(ctx)
}

// start starts m, and returns once the Volume is mounted. If it fails, m.proc
// may still be running, for stop.
func (o *ownMounts) start(ctx context.Context, m *ownMount) error {
	// The flags a Volume's section in the user's config file could set that
	// matter here are all given, so what it says for the everyday mount
	// changes nothing.
	args := []string{
		"mount", "--cache-dir", m.cache, "--ignore-device-settings", "--metrics-addr", "127.0.0.1:0", "--metrics-path", "/metrics",
		"--cache-size", "10Gi", "--log-level", "info", "--log-file=", "--reconnect-timeout", "30s",
		"--trace=false", "--trace-file=", "--trace-names=false", "--logs=false", "--metrics=false",
	}
	args = append(args, m.point.flags...)
	if o.server != "" {
		args = append(args, o.server)
	}
	args = append(args, o.volume, m.point.arg)
	p := &process{cmd: exec.Command(o.flarefs, args...), out: newMountLog(), done: make(chan struct{})}
	p.cmd.Stderr = p.out
	// In a process group of its own, so a Ctrl-C meant for flarefs-bench
	// leaves the mounts up until it has removed its folder from the Volume.
	ownProcessGroup(p.cmd)
	if err := p.cmd.Start(); err != nil {
		return err
	}
	m.proc = p
	go func() {
		p.err = p.cmd.Wait()
		close(p.done)
	}()
	select {
	case <-p.out.mounted:
	case <-p.done:
		return errors.New(mountHint(p.out.why()))
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(mountWithin):
		return fmt.Errorf("not mounted after %v: %s", mountWithin, p.out.why())
	}
	addr, refused := p.out.state()
	if refused != "" {
		return errors.New(refused)
	}
	if addr == "" {
		return errors.New("it didn't say where it serves its metrics")
	}
	p.up = true
	o.dirs[m.session], o.urls[m.session] = m.point.dir, metricsURL(addr)
	return nil
}

// stop unmounts m, if it's running, and waits for it to end.
func (o *ownMounts) stop(m *ownMount) error {
	p := m.proc
	if p == nil {
		return nil
	}
	m.proc = nil
	var err error
	if !p.ended() {
		// An interrupted flarefs unmounts cleanly, which releases its Handles.
		wait := o.stopWithin
		asked := interrupt(p.cmd.Process)
		if asked != nil {
			wait = time.Second // as it may have just ended
		}
		select {
		case <-p.done:
			// One that wasn't up yet may have had nothing to take the signal.
			if p.up && p.err != nil {
				err = fmt.Errorf("the mount of Session %s didn't stop cleanly (%w): %s", m.session, p.err, p.out.why())
			}
		case <-time.After(wait):
			_ = p.cmd.Process.Kill()
			<-p.done
			err = fmt.Errorf("the mount of Session %s didn't stop within %v, so it was killed, and the server may keep its Handles for 90 s: %w",
				m.session, wait, cmp.Or(asked, errors.New(p.out.why())))
		}
	}
	if p.err != nil {
		clearMountpoint(m.point)
	}
	return err
}

// removeFolder removes the working folder from the Volume, through a mount
// that's running, or else one it starts.
func (o *ownMounts) removeFolder() error {
	// Not the run's context, as the run may have been interrupted, which can
	// also be while the mounts were restarting.
	m := o.mounts[0]
	err := o.ensureOne(context.Background(), m)
	folder := filepath.Join(m.point.dir, o.folder)
	if err == nil {
		// Removing what isn't there succeeds, so a mount that was just
		// started has to show the folder first.
		if _, err := os.Stat(folder); err != nil {
			return fmt.Errorf("looking for the working folder to remove, so %s may still be in the Volume's root: %w", o.folder, err)
		}
		err = removeAll(folder)
	}
	if err != nil {
		return fmt.Errorf("removing the working folder, so %s is still in the Volume's root: %w", o.folder, err)
	}
	return nil
}

// close stops the mounts, and removes the folders made for them.
func (o *ownMounts) close() error {
	var errs []error
	for _, m := range o.mounts {
		errs = append(errs, o.stop(m), removeAll(m.cache))
		if m.point.made != "" {
			// Never what's in it: if the Volume were still mounted there,
			// that would be the Volume's own files.
			errs = append(errs, os.Remove(m.point.made))
		}
	}
	// As above, nothing flarefs-bench didn't put there.
	errs = append(errs, os.Remove(o.root))
	if err := errors.Join(errs...); err != nil {
		return fmt.Errorf("cleaning up %s: %w", o.root, err)
	}
	return nil
}

// removeAll removes path, trying again for a while if it's in use.
func removeAll(path string) error {
	deadline := time.Now().Add(removeWithin)
	for {
		err := os.RemoveAll(path)
		if err == nil || time.Now().After(deadline) {
			return err
		}
		time.Sleep(250 * time.Millisecond)
	}
}

// process is a flarefs mount process.
type process struct {
	cmd *exec.Cmd
	out *mountLog
	// done is closed once it has ended, with err.
	done chan struct{}
	err  error
	// up is set once the Volume is mounted.
	up bool
}

func (p *process) ended() bool {
	select {
	case <-p.done:
		return true
	default:
		return false
	}
}

var (
	metricsLine = regexp.MustCompile(`msg="serving metrics" addr=(\S+)`)
	// refusedLine is what a mount logs when the server turns it away, which
	// it stays up after (ADR 0044).
	refusedLine = regexp.MustCompile(`msg="((?:signed out|no access): .*)`)
)

// mountLog takes in what a mount writes to standard error: its log, and the
// error it ends with.
type mountLog struct {
	// mounted is closed once the log says the Volume is mounted.
	mounted chan struct{}

	mu      sync.Mutex
	partial []byte
	isUp    bool
	// addr is where it serves metrics, refused why the server turned it
	// away, last its last line, and failure the error it ended with.
	addr, refused, last, failure string
}

func newMountLog() *mountLog { return &mountLog{mounted: make(chan struct{})} }

func (l *mountLog) Write(b []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.partial = append(l.partial, b...)
	for {
		i := bytes.IndexByte(l.partial, '\n')
		if i < 0 {
			return len(b), nil
		}
		l.line(strings.TrimSpace(string(l.partial[:i])))
		l.partial = l.partial[i+1:]
	}
}

func (l *mountLog) line(s string) {
	if s == "" {
		return
	}
	l.last = s
	if found := metricsLine.FindStringSubmatch(s); found != nil {
		l.addr = found[1]
	}
	if found := refusedLine.FindStringSubmatch(s); found != nil {
		l.refused = found[1]
	}
	if text, ok := strings.CutPrefix(s, "flarefs: "); ok {
		l.failure = text
	}
	if strings.Contains(s, "msg=mounted ") && !l.isUp {
		l.isUp = true
		close(l.mounted)
	}
}

// state returns where the mount serves metrics, and why the server turned it
// away, if it did.
func (l *mountLog) state() (addr, refused string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.addr, l.refused
}

// why returns the best the mount has said about what went wrong.
func (l *mountLog) why() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return cmp.Or(l.failure, l.refused, l.last, "it said nothing")
}
