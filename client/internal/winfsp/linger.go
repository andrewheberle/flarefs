package winfsp

import (
	"context"
	"log/slog"
	"strings"
	"sync"
	"time"
)

const (
	// firstPrompt is how long after its Cleanup a file's Close is first
	// prompted. A Close normally follows at once.
	firstPrompt = 500 * time.Millisecond
	// maxPrompt is the longest gap between prompts, which double from
	// twice firstPrompt, and so the longest a change waits to be saved
	// once its view is unmapped.
	maxPrompt = 30 * time.Second
	// lingerAtUnmount is how long an unmount waits for prompted files to
	// close, the prompts included.
	lingerAtUnmount = 2 * time.Second
)

// lingering keeps the files that WinFsp has cleaned up but not closed, and
// prompts it to close them: those open for writing, and those that keep a
// file another Session put at their name, or a newer version of their own,
// from being opened (attach.go).
//
// Windows holds a file open while a view of it is mapped, and afterwards
// for as long as it keeps the file's pages cached, which has no limit. The
// changes made through the view are saved at Close (ADR 0047), so a file
// that lingers is named to WinFsp's driver as changed. The driver writes
// back what's cached of it and drops it, which it can only do once nothing
// is mapped, and that lets Windows close the file. The prompt gives no
// kind of change, so folder watchers aren't told of one.
type lingering struct {
	mu sync.Mutex
	// send sends notifications to the driver; nil to prompt for nothing.
	// It's set once, before any file lingers.
	send func([]Notification) error
	// ctx is the prompts', which cancel ends at an unmount.
	ctx    context.Context
	cancel context.CancelFunc
	files  map[uintptr]*lingerer
	// finished is set once nothing more is to be prompted, and sending
	// counts the prompts being sent.
	finished bool
	sending  sync.WaitGroup
	// empty, if set, is closed once no file lingers.
	empty chan struct{}
}

// lingerer is a file that lingers.
type lingerer struct {
	timer *time.Timer
	gap   time.Duration // until the prompt after the next
	// hurries counts the times hurry took over the prompts.
	hurries int
}

// promptWith has files that linger after Cleanup prompted through send.
// Files cleaned up before it's called aren't.
func (f *FS) promptWith(send func([]Notification) error) {
	f.linger.mu.Lock()
	defer f.linger.mu.Unlock()
	f.linger.send = send
	f.linger.ctx, f.linger.cancel = context.WithCancel(f.ctx)
}

// lingers notes that fc has been cleaned up, and prompts for its Close
// until it comes. It does nothing if the Close has come already.
func (f *FS) lingers(fc uintptr) {
	l := &f.linger
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.files[fc] == nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.send == nil || l.finished || l.files[fc] != nil {
		return
	}
	if l.files == nil {
		l.files = map[uintptr]*lingerer{}
	}
	l.files[fc] = &lingerer{gap: 2 * firstPrompt, timer: time.AfterFunc(firstPrompt, func() { f.prompt(fc) })}
}

// hurry prompts for fc's Close at once, as an open waits for it, and then
// again as for any file that lingers. It leaves prompts that are already
// close together as they are, so that opens tried over and over don't put
// them off.
func (f *FS) hurry(fc uintptr) {
	l := &f.linger
	f.lingers(fc)
	l.mu.Lock()
	defer l.mu.Unlock()
	file := l.files[fc]
	if l.finished || file == nil || file.gap == 0 || file.hurries > 0 && file.gap <= 2*firstPrompt {
		return
	}
	file.hurries++
	file.gap = 2 * firstPrompt
	file.timer.Reset(0)
}

// closing stops the prompts for fc, as its Close has come. The file counts
// as lingering until the function returned is called, once it's saved.
func (f *FS) closing(fc uintptr) func() {
	l := &f.linger
	l.mu.Lock()
	defer l.mu.Unlock()
	file := l.files[fc]
	if file == nil {
		return func() {}
	}
	file.timer.Stop()
	file.gap = 0
	return func() {
		l.mu.Lock()
		defer l.mu.Unlock()
		delete(l.files, fc)
		if len(l.files) == 0 && l.empty != nil {
			close(l.empty)
			l.empty = nil
		}
	}
}

// prompt prompts for fc's Close, and again later if it hasn't come.
func (f *FS) prompt(fc uintptr) {
	l := &f.linger
	l.mu.Lock()
	file := l.files[fc]
	if l.finished || file == nil || file.gap == 0 {
		l.mu.Unlock()
		return
	}
	hurries := file.hurries
	l.sending.Add(1)
	l.mu.Unlock()
	f.sendPrompt(fc)
	l.sending.Done()

	l.mu.Lock()
	defer l.mu.Unlock()
	// If hurry came while this was being sent, its own prompt sets the
	// timer for the next.
	if l.finished || file.gap == 0 || file.hurries != hurries {
		return
	}
	file.timer.Reset(file.gap)
	file.gap = min(2*file.gap, maxPrompt)
}

// sendPrompt names fc's file to the driver. The driver finds it by the
// name it knows it by: the one it was opened under, or that this machine
// last renamed it to. That isn't where the file is if another Session has
// moved it, so it's sent both. Finding where it is can wait on the server, so
// nothing is sent once the prompts' context has ended: the file system may
// be gone soon after.
func (f *FS) sendPrompt(fc uintptr) {
	fl, err := f.file(fc)
	if err != nil {
		return
	}
	f.mu.Lock()
	names := []Notification{{Path: fl.name}}
	f.mu.Unlock()
	if paths, ok := f.fsys.(pathFinder); ok {
		if path, err := paths.Path(f.linger.ctx, fl.id); err == nil && !strings.EqualFold(winPath(path), names[0].Path) {
			names = append(names, Notification{Path: winPath(path)})
		}
	}
	if f.linger.ctx.Err() != nil {
		return
	}
	if err := f.linger.send(names); err != nil {
		f.log.DebugContext(f.ctx, "prompting for a file's close", slog.Uint64("id", fl.id), slog.Any("err", err))
	}
}

// finishLingering prompts for every file that lingers, for an unmount, and
// waits a little for them to close. What's still mapped then isn't saved to
// the file, as its program may be half way through a change: it's recovered
// at the next start (ADR 0014). Nothing is prompted for once it returns. The
// wait covers sending the prompts, but for one already with the driver,
// which gives up by itself soon after (promptWait).
func (f *FS) finishLingering() {
	l := &f.linger
	l.mu.Lock()
	var fcs []uintptr
	for fc, file := range l.files {
		if file.timer.Stop(); file.gap != 0 {
			fcs = append(fcs, fc)
		}
	}
	l.finished = true
	var empty chan struct{}
	if len(l.files) > 0 {
		empty = make(chan struct{})
		l.empty = empty
	}
	l.mu.Unlock()
	if empty != nil {
		l.sending.Go(func() {
			for _, fc := range fcs {
				f.sendPrompt(fc)
			}
		})
		select {
		case <-empty:
		case <-time.After(lingerAtUnmount):
		}
	}
	if l.cancel != nil {
		l.cancel()
	}
	l.sending.Wait()
}
