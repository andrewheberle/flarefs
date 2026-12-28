package backup

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"iter"
	"log/slog"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/andrewheberle/flarefs/client/internal/printable"
	"github.com/andrewheberle/flarefs/client/internal/tracing"
)

// ErrSkipped is a restore that finished without some of the files.
var ErrSkipped = errors.New("some files couldn't be restored")

// RestoreConfig says where and how to restore.
type RestoreConfig struct {
	// To is the folder to write into. It has to exist.
	To string
	// DryRun is whether to write nothing, and only check that each file's
	// chunks are there, without reading them.
	DryRun bool
	Each   EachFunc
	Logger *slog.Logger

	// link replaces os.Root.Link in tests.
	link func(root *os.Root, from, to string) error
}

// EachFunc is told of every file and folder, with its path from the Volume's
// root: with a nil error and what was done once it's restored, and otherwise
// with why it was skipped.
type EachFunc func(path []string, e Entry, did Action, err error)

// Action is what a restore did with a file or folder, or a dry run would do.
type Action int

// What a restore can do. One to a local folder only creates.
const (
	// Created is one that wasn't there.
	Created Action = iota
	// Replaced is a file that was there, whose content is now the Backup's.
	Replaced
	// Unchanged is a folder that was there, or a file that already had the
	// same content.
	Unchanged
)

// Restored counts what a restore did, or a dry run would do.
type Restored struct {
	// Files counts the files created and replaced, whose content is Bytes
	// long, and Folders the folders created.
	Files, Folders, Skipped int
	Bytes                   uint64
	// Replaced is how many of Files were there already, and Unchanged how
	// many more files were, with the same content.
	Replaced, Unchanged int
	// Uploaded is how many chunks the Volume lacked, and UploadedBytes their
	// size.
	Uploaded      int
	UploadedBytes uint64
}

// skipError is why one file or folder can't be restored. Any other error
// stops the restore.
type skipError struct{ err error }

func (e skipError) Error() string { return e.err.Error() }
func (e skipError) Unwrap() error { return e.err }

var errTaken = errors.New("something with its name is there already")

// walk goes through what a restore is of, wherever it restores to.
type walk struct {
	s    *Snapshot
	each EachFunc
	log  *slog.Logger
	done Restored
}

// restore is a restore to a local folder in progress.
type restore struct {
	walk

	cfg RestoreConfig
	// root is the folder to write into. Nothing outside it can be reached
	// through it, whatever a name says.
	root *os.Root
	// tmp is the name a file has until it's whole, in the folder it's for.
	tmp string
}

// Restore writes the file or folder at into cfg.To under its own name, with
// everything in it, or all that the root folder holds. It replaces nothing:
// if any name it would write in cfg.To itself is taken, it writes nothing.
// It returns ErrSkipped if it had to leave any file out.
func (s *Snapshot) Restore(ctx context.Context, at Found, cfg RestoreConfig) (_ Restored, err error) {
	ctx, span := tracing.Start(ctx, "backup restore")
	defer tracing.End(span, &err)
	root, err := os.OpenRoot(cfg.To)
	if errors.Is(err, fs.ErrNotExist) {
		return Restored{}, fmt.Errorf("the folder %s doesn't exist: make it first", cfg.To)
	}
	if err != nil {
		return Restored{}, fmt.Errorf("opening the folder to restore to: %w", err)
	}
	defer func() { _ = root.Close() }()
	if s.dir != "" {
		if inside, err := isInside(root, s.dir); err != nil {
			return Restored{}, err
		} else if inside {
			return Restored{}, fmt.Errorf("the folder %s is in the Backup itself: restore to another", cfg.To)
		}
	}
	if cfg.link == nil {
		cfg.link = (*os.Root).Link
	}
	var suffix [8]byte
	_, _ = rand.Read(suffix[:])
	r := &restore{walk: walk{s: s, each: cfg.Each, log: cfg.Logger}, cfg: cfg, root: root, tmp: ".flarefs-restore-" + hex.EncodeToString(suffix[:])}
	if err := r.checkFree(at); err != nil {
		return Restored{}, err
	}
	return r.all(ctx, at, at.Name, 1, r.one)
}

// isInside reports whether root is the folder parent, or anywhere in it.
func isInside(root *os.Root, parent string) (bool, error) {
	want, err := os.Stat(parent)
	if err != nil {
		return false, fmt.Errorf("checking the Backup's folder: %w", err)
	}
	dir, err := filepath.Abs(root.Name())
	if err == nil {
		dir, err = filepath.EvalSymlinks(dir)
	}
	if err != nil {
		return false, fmt.Errorf("checking the folder to restore to: %w", err)
	}
	// The path has to lead to the folder that's open, as that's what's
	// written to, and it may have changed since.
	opened, err := root.Stat(".")
	if err != nil {
		return false, fmt.Errorf("checking the folder to restore to: %w", err)
	}
	if found, err := os.Stat(dir); err != nil || !os.SameFile(found, opened) {
		return false, fmt.Errorf("the folder %s was replaced as the restore started", root.Name())
	}
	for {
		if info, err := os.Stat(dir); err == nil && os.SameFile(info, want) {
			return true, nil
		}
		up := filepath.Dir(dir)
		if up == dir {
			return false, nil
		}
		dir = up
	}
}

// checkFree refuses if a name the restore would write in the folder itself
// is taken.
func (r *restore) checkFree(at Found) error {
	top := []Entry{at.Entry}
	if at.ID == r.s.root.ID {
		top = r.s.children(at.ID)
	}
	for _, e := range top {
		if checkName(e.Name) != nil {
			continue // It's skipped later, with the reason.
		}
		if _, err := r.root.Lstat(e.Name); err == nil {
			return fmt.Errorf("%s is there already, and a restore never overwrites: nothing was written", filepath.Join(r.cfg.To, printable.Line(e.Name)))
		}
	}
	return nil
}

// checkName refuses a name that isn't a plain one on this machine. The
// server allows none of them, so this is for a Backup that's wrong.
func checkName(name string) error {
	if name == "." || strings.ContainsAny(name, "/\\\x00") || !filepath.IsLocal(name) ||
		(runtime.GOOS == "windows" && strings.TrimRight(name, ". ") != name) {
		return fmt.Errorf("this machine can't have a file named %q", name)
	}
	return nil
}

// tree yields what to restore for at, each with its path from the folder
// it's restored to, where at itself is called name.
func (w *walk) tree(at Found, name string) iter.Seq2[[]string, Entry] {
	if at.ID == w.s.root.ID {
		return w.s.Walk(at.Entry)
	}
	return func(yield func([]string, Entry) bool) {
		if !yield([]string{name}, at.Entry) {
			return
		}
		for under, e := range w.s.Walk(at.Entry) {
			if !yield(slices.Concat([]string{name}, under), e) {
				return
			}
		}
	}
}

// ahead is how many files and folders can be restored, or on the way, after
// one that's still being restored.
const ahead = 1024

// job is a file or folder to restore.
type job struct {
	to []string
	e  Entry
	// done is closed once did and err are set.
	done chan struct{}
	did  Action
	err  error
	// told is closed once each has been told of it.
	told chan struct{}
}

// all calls one to restore each file and folder of at, but nothing in it, to
// the path given. It restores up to atOnce files at a time, but a folder is
// done before anything in it starts. Whatever order they finish in, it counts
// them and tells each in the order of the walk, one at a time, and if atOnce is
// 1 before the next one starts. It returns ErrSkipped if any was skipped. Any
// other error stops those in progress, and all returns once they have.
func (w *walk) all(ctx context.Context, at Found, name string, atOnce int, one func(ctx context.Context, to []string, e Entry) (Action, error)) (Restored, error) {
	above := folderOf(at.Path)
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	// failed is the first error that isn't a skip. The others' may be only that
	// it stopped them.
	var failed error
	var once sync.Once
	jobs := make(chan *job, ahead)
	go func() {
		defer close(jobs)
		w.start(ctx, at, name, atOnce, jobs, func(j *job) {
			defer close(j.done)
			if j.err = ctx.Err(); j.err == nil {
				j.did, j.err = one(ctx, j.to, j.e)
			}
			if j.err != nil && !isSkip(j.err) {
				once.Do(func() { failed = j.err })
				stop()
			}
		})
	}()
	ticks := time.NewTicker(progressEvery)
	defer ticks.Stop()
	stopped := false
	for j := range jobs {
		w.wait(j, ticks.C)
		switch {
		case isSkip(j.err):
			w.done.Skipped++
		case j.err != nil:
			stopped = true
		default:
			w.count(j.e, j.did)
		}
		if w.each != nil && (j.err == nil || isSkip(j.err)) {
			w.each(slices.Concat(above, j.to), j.e, j.did, j.err)
		}
		close(j.told)
	}
	if stopped {
		return w.done, fmt.Errorf("restoring, after %d files: %w", w.done.Files, failed)
	}
	if w.done.Skipped > 0 {
		return w.done, fmt.Errorf("%w: %d skipped", ErrSkipped, w.done.Skipped)
	}
	return w.done, nil
}

// start calls run for each file and folder of at, and sends each to jobs in
// the order of the walk, until ctx ends. run goes on for up to atOnce files at
// once, and may not be done when start returns.
func (w *walk) start(ctx context.Context, at Found, name string, atOnce int, jobs chan<- *job, run func(*job)) {
	slots := make(chan struct{}, atOnce)
	// lost is the last folder that was skipped. What's in it comes next.
	var lost []string
	for to, e := range w.tree(at, name) {
		j := &job{to: to, e: e, done: make(chan struct{}), told: make(chan struct{})}
		jobs <- j
		if ctx.Err() != nil {
			run(j)
			return
		}
		switch {
		case lost != nil && len(to) > len(lost) && slices.Equal(to[:len(lost)], lost):
			j.err = skipError{errors.New("its folder was skipped")}
			close(j.done)
		case e.Folder:
			run(j)
			if isSkip(j.err) {
				lost = to
			}
		default:
			slots <- struct{}{}
			go func() {
				defer func() { <-slots }()
				run(j)
			}()
		}
		if atOnce == 1 {
			<-j.told
		}
	}
}

// wait waits for j to be done, and logs how far the restore has come at each
// tick.
func (w *walk) wait(j *job, ticks <-chan time.Time) {
	for {
		select {
		case <-j.done:
			return
		case <-ticks:
			w.log.Info("restoring files", slog.Int("files", w.done.Files), slog.Uint64("bytes", w.done.Bytes), slog.Int("skipped", w.done.Skipped))
		}
	}
}

func isSkip(err error) bool {
	var skipped skipError
	return errors.As(err, &skipped)
}

// count adds what was done with e.
func (w *walk) count(e Entry, did Action) {
	switch {
	case e.Folder && did == Created:
		w.done.Folders++
	case e.Folder:
	case did == Unchanged:
		w.done.Unchanged++
	default:
		w.done.Files++
		w.done.Bytes += e.Size
		if did == Replaced {
			w.done.Replaced++
		}
	}
}

// folderOf is the path to the folder holding what's at path.
func folderOf(path []string) []string { return path[:max(len(path)-1, 0)] }

// one restores the file or folder e, but nothing in it, to the path to.
func (r *restore) one(ctx context.Context, to []string, e Entry) (Action, error) {
	if err := checkName(e.Name); err != nil {
		return 0, skipError{err}
	}
	name := filepath.Join(to...)
	// This also finds a name that's too long, say, before any work on it.
	if err := r.free(name); err != nil {
		return 0, err
	}
	if !e.Folder {
		return Created, r.file(ctx, name, e)
	}
	if r.cfg.DryRun {
		return Created, nil
	}
	return Created, nameError(r.root.Mkdir(name, 0o700))
}

// free checks that nothing has the name yet, and that something could.
func (r *restore) free(name string) error {
	_, err := r.root.Lstat(name)
	if err == nil {
		return skipError{errTaken}
	}
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return nameError(err)
}

// nameError returns the error for a name that couldn't be made, or nil if
// err is. If the name is why, only what has it is skipped. Anything else,
// such as a full disk, is the folder's fault, so it stops the restore.
func nameError(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, fs.ErrExist):
		return skipError{errTaken}
	case isBadName(err):
		return skipError{fmt.Errorf("this machine can't have a file with its name: %w", err)}
	default:
		return fmt.Errorf("making a file or folder: %w", err)
	}
}

func (r *restore) file(ctx context.Context, name string, e Entry) (err error) {
	extents, err := r.s.Extents(ctx, e)
	if err != nil {
		return r.unread(ctx, err)
	}
	if r.cfg.DryRun {
		for _, x := range extents {
			if err := r.s.hasChunk(ctx, x); err != nil {
				return r.unread(ctx, err)
			}
		}
		return nil
	}
	// An error in writing is the folder's rather than the file's, so it stops
	// the restore.
	tmp := filepath.Join(filepath.Dir(name), r.tmp)
	f, err := r.root.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return fmt.Errorf("making a file: %w", err)
	}
	defer func() {
		if err != nil {
			_ = f.Close()
			_ = r.root.Remove(tmp)
		}
	}()
	for _, x := range extents {
		b, err := r.s.Chunk(ctx, x)
		if err != nil {
			return r.unread(ctx, err)
		}
		if _, err := f.Write(b); err != nil {
			return fmt.Errorf("writing a file: %w", err)
		}
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("writing a file: %w", err)
	}
	if err := r.root.Chtimes(tmp, time.Time{}, time.Unix(0, e.WrittenNs)); err != nil {
		return fmt.Errorf("setting a file's written time: %w", err)
	}
	return r.publish(tmp, name)
}

// publish gives the whole file tmp its name. Unlike a rename alone, it never
// replaces a file that something else made there meanwhile.
func (r *restore) publish(tmp, name string) error {
	err := r.cfg.link(r.root, tmp, name)
	if err == nil {
		if err := r.root.Remove(tmp); err != nil {
			return fmt.Errorf("removing a file's temporary name: %w", err)
		}
		return nil
	}
	if errors.Is(err, fs.ErrExist) {
		return skipError{errTaken}
	}
	if isDiskFault(err) {
		return fmt.Errorf("naming a file: %w", err)
	}
	// Some file systems, such as FAT or a mounted Volume, have no links.
	// There, take the name with an empty file, which fails if it's taken, and
	// replace that. Only something that replaces or writes to the empty file
	// in between could still lose by it.
	f, err := r.root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return nameError(err)
	}
	if err = f.Close(); err == nil {
		err = r.root.Rename(tmp, name)
	}
	if err != nil {
		_ = r.root.Remove(name)
		return fmt.Errorf("naming a file: %w", err)
	}
	return nil
}

// unread returns the error for a file that the Backup can't give, which is
// a reason to skip it, unless the restore is being stopped, a bucket can't be
// read, or the whole snapshot has gone.
func (w *walk) unread(ctx context.Context, err error) error {
	if ctx.Err() != nil || errors.Is(err, errStore) {
		return err
	}
	if !errors.Is(err, fs.ErrNotExist) {
		return skipError{err}
	}
	_, statErr := fs.Stat(within(ctx, w.s.files), path.Join(snapshotsDir, w.s.ID+manifestSuffix))
	if errors.Is(statErr, errStore) {
		return fmt.Errorf("looking for the snapshot %s: %w", w.s.ID, statErr)
	}
	if errors.Is(statErr, fs.ErrNotExist) {
		return fmt.Errorf("the snapshot %s was removed from the Backup during the restore: %w", w.s.ID, err)
	}
	return skipError{fmt.Errorf("the Backup lacks one of its chunks: %w", err)}
}
