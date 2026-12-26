package backup

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"path"
	"slices"
	"strings"
	"sync"
	"time"
)

// A bucket has no lock that goes when a run dies, and "create only if it
// isn't there" doesn't work on every service. So each run writes a small lock
// object of its own, and then looks for others (ADR 0028). Listings show every
// object written before them, so of two runs that start together, at least
// the second to write sees the other and stops. Both may.
//
// Each renewal is a new object, as a bucket that locks objects may refuse to
// replace one. How old others' locks are is between times the bucket gave.
const (
	// locksDir holds the lock objects: <run>-<number>, <run>-done for a run
	// that ended but couldn't remove the others, and <run>-time, which isn't
	// a lock but tells what the time is in the bucket.
	locksDir   = "locks"
	doneSuffix = "done"
	timeSuffix = "time"

	lockText = "A flarefs backup run is using this Backup, or was. A lock that isn't renewed for 30 minutes no longer counts.\n"
)

// lockTimes are how long a bucket's lock lasts.
type lockTimes struct {
	// renew is how often a run renews its lock, and again how soon it tries
	// again if it can't.
	renew, again time.Duration
	// stop is when a run that can't renew its lock stops. It's before dead,
	// when others take it for dead, to leave time for requests under way.
	stop, dead time.Duration
	// release is how long to try to remove the lock at the end.
	release time.Duration
}

var bucketLockTimes = lockTimes{renew: 5 * time.Minute, again: 30 * time.Second, stop: 25 * time.Minute, dead: 30 * time.Minute, release: 30 * time.Second}

// errLockLost is a run whose lock others may take for dead.
var errLockLost = errors.New("the run couldn't renew its lock on the bucket in time, so another may have started: run it again, which goes on from here")

// inUseError is another run with a live lock.
type inUseError struct {
	// age is how long ago it renewed its lock.
	age, dead time.Duration
}

func (e inUseError) Error() string {
	return fmt.Sprintf("another flarefs backup is using the bucket: it renewed its lock %s ago, and if it was killed, the lock stops counting after %s", max(e.age, 0).Round(time.Second), e.dead)
}

func (e inUseError) Is(target error) bool { return target == errInUse }

// bucketLock is a run's lock on a Backup in a bucket.
type bucketLock struct {
	store store
	times lockTimes
	log   *slog.Logger
	// run is the start of its objects' names.
	run string
	// end stops the renewals, and ended is closed once they have.
	end   context.CancelFunc
	ended chan struct{}

	// Only one goroutine at a time uses these.
	count int
	// mine are the objects written and not yet removed. kept is whether the
	// bucket refused to remove one.
	mine []string
	kept bool
	// modified is when the bucket says the lock was last renewed.
	modified time.Time

	mu sync.Mutex
	// renewed is when the last renewal that succeeded began, on this machine.
	renewed time.Time
	// lost is why the run has to stop, or nil.
	lost error
}

// takeLock takes the lock on the Backup in s. The context it returns ends if
// the lock is lost, and the caller releases it.
func takeLock(ctx context.Context, s store, times lockTimes, log *slog.Logger) (_ *bucketLock, _ context.Context, err error) {
	var id [16]byte
	_, _ = rand.Read(id[:]) // It never fails.
	l := &bucketLock{store: s, times: times, log: log, run: hex.EncodeToString(id[:]), ended: make(chan struct{})}
	defer func() {
		if err != nil {
			l.remove(ctx)
		}
	}()
	// First without a lock of its own, so that a run started by mistake
	// doesn't stop the one that's under way.
	if err := l.lookFirst(ctx); err != nil {
		return nil, nil, err
	}
	if err := l.renew(ctx); err != nil {
		return nil, nil, fmt.Errorf("taking the lock: %w", err)
	}
	l.clear(ctx)
	held, lose := context.WithCancelCause(ctx)
	renewing, end := context.WithCancel(ctx)
	l.end = end
	go func() {
		defer close(l.ended)
		l.keep(renewing, lose)
	}()
	return l, held, nil
}

// lookFirst looks for another run's live lock.
func (l *bucketLock) lookFirst(ctx context.Context) error {
	files, err := l.store.list(ctx, locksDir)
	if err != nil {
		return fmt.Errorf("looking for another run's lock: %w", err)
	}
	// If one would count however long ago it was renewed, how long matters.
	if l.liveIn(files, time.Time{}) == nil {
		return nil
	}
	if _, err := l.look(ctx, timeSuffix); err != nil {
		return fmt.Errorf("looking for another run's lock: %w", err)
	}
	return nil
}

// look writes an object of this run's, and then looks for other runs' live
// locks. It returns when the bucket says the object was written.
func (l *bucketLock) look(ctx context.Context, suffix string) (time.Time, error) {
	name := l.run + "-" + suffix
	// Before it's written, as it may be even if there's an error.
	l.mine = append(l.mine, name)
	if err := l.write(ctx, name); err != nil {
		return time.Time{}, err
	}
	files, err := l.store.list(ctx, locksDir)
	if err != nil {
		return time.Time{}, err //nolint:wrapcheck // the store says what failed.
	}
	i := slices.IndexFunc(files, func(f stored) bool { return f.name == name })
	if i < 0 {
		return time.Time{}, fmt.Errorf("%w: it doesn't list an object that was just written", errStore)
	}
	now := files[i].modified
	return now, l.liveIn(files, now)
}

func (l *bucketLock) write(ctx context.Context, name string) error {
	return l.store.put(ctx, path.Join(locksDir, name), bytes.NewReader([]byte(lockText)), int64(len(lockText))) //nolint:wrapcheck // the store says what failed.
}

// liveIn returns an inUseError if another run's lock in files is live at now,
// or if now is zero, if there's one that wasn't released.
func (l *bucketLock) liveIn(files []stored, now time.Time) error {
	newest, done := map[string]time.Time{}, map[string]bool{}
	for _, f := range files {
		run, suffix, ok := strings.Cut(f.name, "-")
		switch {
		case !ok || run == l.run || suffix == timeSuffix:
		case suffix == doneSuffix:
			done[run] = true
		case f.modified.After(newest[run]) || newest[run].IsZero():
			newest[run] = f.modified
		}
	}
	for run, at := range newest {
		if age := now.Sub(at); !done[run] && (now.IsZero() || age < l.times.dead) {
			return inUseError{age: age, dead: l.times.dead}
		}
	}
	return nil
}

// renew writes a new lock object, checks that no other run has a live one,
// and removes this run's older ones.
func (l *bucketLock) renew(ctx context.Context) error {
	began := time.Now()
	l.count++
	at, err := l.look(ctx, fmt.Sprintf("%06d", l.count))
	if err != nil {
		return err
	}
	if !l.modified.IsZero() && at.Sub(l.modified) >= l.times.dead {
		// As when the machine slept. Another run may have come and gone.
		return errLockLost
	}
	l.modified = at
	l.mu.Lock()
	l.renewed = began
	l.mu.Unlock()
	if !l.kept {
		ctx, cancel := context.WithTimeout(ctx, l.times.release)
		defer cancel()
		l.removeMine(ctx, l.mine[:len(l.mine)-1])
	}
	return nil
}

// removeMine removes some of this run's objects, until the bucket refuses.
func (l *bucketLock) removeMine(ctx context.Context, names []string) {
	for _, name := range slices.Clone(names) {
		err := l.store.delete(ctx, path.Join(locksDir, name))
		if errors.Is(err, errLocked) {
			l.kept = true
			return
		}
		if err != nil {
			return // The next renewal, or the end of the run, tries again.
		}
		l.mine = slices.DeleteFunc(l.mine, func(n string) bool { return n == name })
	}
}

// keep renews the lock until ctx ends, or calls lose if it's lost.
func (l *bucketLock) keep(ctx context.Context, lose context.CancelCauseFunc) {
	stop := func(err error) {
		if ctx.Err() != nil {
			return // The run has ended.
		}
		l.mu.Lock()
		l.lost = err
		l.mu.Unlock()
		lose(err)
	}
	for {
		if sleep(ctx, l.times.renew) != nil {
			return
		}
		for {
			err := l.renewInTime(ctx)
			if err == nil {
				break
			}
			if ctx.Err() != nil {
				return
			}
			if errors.Is(err, errInUse) || errors.Is(err, errLockLost) {
				stop(err)
				return
			}
			l.log.Warn("the run's lock on the bucket can't be renewed: trying again", slog.Any("err", err))
			if l.overdue() {
				stop(errLockLost)
				return
			}
			if sleep(ctx, l.times.again) != nil {
				return
			}
		}
	}
}

// renewInTime is renew, given up once the run has to stop.
func (l *bucketLock) renewInTime(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, max(0, l.times.stop-l.age()))
	defer cancel()
	return l.renew(ctx)
}

// age is how long ago the last renewal began. It takes the longer of what the
// machine's two clocks say, as one of them stands still while it sleeps.
func (l *bucketLock) age() time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	return max(now.Sub(l.renewed), now.Round(0).Sub(l.renewed.Round(0)))
}

func (l *bucketLock) overdue() bool { return l.age() >= l.times.stop }

// check returns an error if the run may no longer change the Backup.
func (l *bucketLock) check() error {
	l.mu.Lock()
	lost := l.lost
	l.mu.Unlock()
	if lost == nil && l.overdue() {
		lost = errLockLost
	}
	return lost
}

// release ends the renewals and removes the lock.
func (l *bucketLock) release(ctx context.Context) {
	l.end()
	<-l.ended
	l.remove(ctx)
}

// remove removes this run's objects. If it can't, it says in one more that
// the run is done. ctx may have ended.
func (l *bucketLock) remove(ctx context.Context) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), l.times.release)
	defer cancel()
	if !l.kept {
		l.removeMine(ctx, l.mine)
	}
	// One that only tells the time holds nothing up.
	if !slices.ContainsFunc(l.mine, func(name string) bool { return !strings.HasSuffix(name, "-"+timeSuffix) }) {
		return
	}
	if err := l.write(ctx, l.run+"-"+doneSuffix); err != nil {
		l.log.Warn("the run's lock on the bucket couldn't be removed: the next run may have to wait until it stops counting",
			slog.Duration("after", l.times.dead), slog.Any("err", err))
	}
}

// clear removes what's left of runs that are over, until the bucket refuses.
// Every object that's older than a lock can be is one.
func (l *bucketLock) clear(ctx context.Context) {
	ctx, cancel := context.WithTimeout(ctx, l.times.release)
	defer cancel()
	files, err := l.store.list(ctx, locksDir)
	if err != nil {
		return // It's only tidying.
	}
	now := l.modified
	files = slices.DeleteFunc(files, func(f stored) bool { return f.folder || now.Sub(f.modified) < l.times.dead })
	slices.SortFunc(files, func(a, b stored) int { return a.modified.Compare(b.modified) })
	for _, f := range files {
		if l.store.delete(ctx, path.Join(locksDir, f.name)) != nil {
			return
		}
	}
}

// lockedStore is a store that can be changed only while the lock is held.
type lockedStore struct {
	store

	lock *bucketLock
}

// checkKey is the context's key for the lock's check, which a bucket makes
// again before each request. A machine that slept in between may have lost
// the lock, and what cancels the run then may not have woken yet.
type checkKey struct{}

// checked returns a context for one change, which ends once a check finds the
// lock lost.
func (s lockedStore) checked(ctx context.Context) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithCancelCause(ctx)
	check := func() error {
		err := s.lock.check()
		if err != nil {
			cancel(err)
		}
		return err
	}
	return context.WithValue(ctx, checkKey{}, check), func() { cancel(nil) }
}

// checkLock returns an error if ctx is of a change that needs a lock that's
// lost.
func checkLock(ctx context.Context) error {
	if check, ok := ctx.Value(checkKey{}).(func() error); ok {
		return check()
	}
	return nil
}

func (s lockedStore) put(ctx context.Context, name string, body io.ReadSeeker, size int64) error {
	if err := s.lock.check(); err != nil {
		return err
	}
	ctx, done := s.checked(ctx)
	defer done()
	return s.store.put(ctx, name, body, size) //nolint:wrapcheck // the store says what failed.
}

func (s lockedStore) delete(ctx context.Context, name string) error {
	if err := s.lock.check(); err != nil {
		return err
	}
	ctx, done := s.checked(ctx)
	defer done()
	return s.store.delete(ctx, name) //nolint:wrapcheck // the store says what failed.
}
