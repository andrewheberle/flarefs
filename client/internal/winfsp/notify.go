package winfsp

import (
	"context"
	"log/slog"
	"strings"
	"sync"
	"unicode"
	"unicode/utf16"

	"github.com/andrewheberle/flarefs/client/internal/vfs"
)

// Windows' FILE_NOTIFY_CHANGE_* filters and FILE_ACTION_* actions, from
// winnt.h.
const (
	notifyFileName   = 0x01
	notifyDirName    = 0x02
	notifyAttributes = 0x04
	notifySize       = 0x08
	notifyLastWrite  = 0x10

	actionAdded    = 1
	actionRemoved  = 2
	actionModified = 3
)

// Notification is a change to report to Windows, so Explorer and other
// watchers of a folder see it, and WinFsp drops what it cached of the file.
type Notification struct {
	// Path is from the root, such as `\Docs\a.txt`, with names as stored.
	Path   string
	Filter uint32
	Action uint32
}

// pathFinder finds where a file or folder is, with names as stored.
// volume.FS implements it.
type pathFinder interface {
	Path(ctx context.Context, id uint64) ([]string, error)
}

// Notifier turns the changes other Sessions make into Notifications, on a
// goroutine of its own, and sends them. Working out a new name can need a
// call to the server, and sending can wait on a rename, so neither may run
// on the Session's goroutine.
type Notifier struct {
	ctx   context.Context
	fsys  vfs.Classic
	paths pathFinder
	send  func([]Notification) error
	log   *slog.Logger

	mu     sync.Mutex
	closed bool
	queue  chan []vfs.Change
	done   chan struct{}
}

// NewNotifier starts turning changes into Notifications for send. Without
// a pathFinder, only changes whose old path the cache knew are reported.
func NewNotifier(ctx context.Context, fsys vfs.Classic, send func([]Notification) error, logger *slog.Logger) *Notifier {
	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}
	paths, _ := fsys.(pathFinder)
	n := &Notifier{ctx: ctx, fsys: fsys, paths: paths, send: send, log: logger,
		queue: make(chan []vfs.Change, 256), done: make(chan struct{})}
	go n.run()
	return n
}

// Changed implements vfs.ChangeObserver. It doesn't block: if the queue is
// full, the changes aren't reported, which costs only a refresh.
func (n *Notifier) Changed(changes []vfs.Change) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.closed {
		return
	}
	select {
	case n.queue <- changes:
	default:
		n.log.Debug("dropped change notifications: the queue is full")
	}
}

// Close stops the Notifier once it has sent what's queued.
func (n *Notifier) Close() {
	n.mu.Lock()
	if !n.closed {
		n.closed = true
		close(n.queue)
	}
	n.mu.Unlock()
	<-n.done
}

func (n *Notifier) run() {
	defer close(n.done)
	for changes := range n.queue {
		ns := n.notifications(changes)
		if len(ns) == 0 {
			continue
		}
		if err := n.send(ns); err != nil {
			n.log.Debug("change notifications failed", slog.Any("err", err))
		}
	}
}

// notifications describes changes as Windows sees them: a name added to or
// removed from a folder (renames as both), with the folder's written time
// changed by it (#406), or a file modified. A change it can't place is
// left out: nothing on this machine looked at it.
func (n *Notifier) notifications(changes []vfs.Change) []Notification {
	var out []Notification
	add := func(path []string, filter, action uint32) {
		nt := Notification{Path: winPath(path), Filter: filter, Action: action}
		if !strings.EqualFold(nt.Path, `\`) && !containsNotification(out, nt) {
			out = append(out, nt)
		}
	}
	// A folder whose names changed has a new written time, as on NTFS.
	folderChanged := func(path []string) {
		if path != nil {
			add(path, notifyLastWrite, actionModified)
		}
	}
	for _, ch := range changes {
		switch ch.Kind {
		case vfs.ChangeCreated, vfs.ChangeRenamedTo:
			if path, folder, ok := n.newPath(ch); ok {
				add(path, nameFilter(folder), actionAdded)
			}
			folderChanged(n.folderPath(ch.Parent))
		case vfs.ChangeRenamedFrom, vfs.ChangeUnlinked:
			if ch.OldPath != nil {
				filter := uint32(notifyFileName | notifyDirName)
				if ch.Folder {
					filter = notifyDirName
				}
				add(ch.OldPath, filter, actionRemoved)
				folderChanged(ch.OldPath[:len(ch.OldPath)-1])
			} else {
				folderChanged(n.folderPath(ch.Parent))
			}
		case vfs.ChangeInfo, vfs.ChangeContent:
			path := ch.OldPath
			if path == nil && n.paths != nil {
				path, _ = n.paths.Path(n.ctx, ch.ID)
			}
			if path == nil && ch.Parent != 0 {
				// The cache can't place a file whose listing it didn't
				// keep, as when this change arrived while the listing
				// for its creation was in flight: find it in its folder.
				path, _, _ = n.newPath(ch)
			}
			if path != nil {
				add(path, notifyAttributes|notifySize|notifyLastWrite, actionModified)
			}
		}
	}
	return out
}

// folderPath returns where folder is, or nil if it can't place it.
func (n *Notifier) folderPath(folder uint64) []string {
	if n.paths == nil || folder == 0 {
		return nil
	}
	path, err := n.paths.Path(n.ctx, folder)
	if err != nil {
		return nil
	}
	return path
}

// newPath finds where a created or renamed file or folder now is, by
// listing its new folder.
func (n *Notifier) newPath(ch vfs.Change) (path []string, folder, ok bool) {
	if n.paths == nil {
		return nil, false, false
	}
	parent, err := n.paths.Path(n.ctx, ch.Parent)
	if err != nil {
		return nil, false, false
	}
	entries, err := n.fsys.ReadDir(n.ctx, ch.Parent)
	if err != nil {
		return nil, false, false
	}
	for _, e := range entries {
		if e.ID == ch.ID {
			return append(parent, e.Name), e.Folder, true
		}
	}
	return nil, false, false
}

func nameFilter(folder bool) uint32 {
	if folder {
		return notifyDirName
	}
	return notifyFileName
}

func containsNotification(ns []Notification, n Notification) bool {
	for _, x := range ns {
		if x == n {
			return true
		}
	}
	return false
}

// winPath is path as Windows writes it from the root, such as `\Docs\a.txt`.
func winPath(path []string) string {
	return `\` + strings.Join(path, `\`)
}

// NormalizedName returns the path of the open file fc with its names as
// stored, if it matches opened, the path as Windows opened it, in all but
// case. It returns it even when the two are the same: on a case-insensitive
// volume, WinFsp upper-cases the name of an open given no normalized name,
// and a watched folder's name must match the change notifications' paths
// exactly. WinFsp keeps the name for the open. It refuses any other
// difference, such as another Unicode normalization (ADR 0011), by failing
// the open, so then none is returned and the opened name is upper-cased.
func (f *FS) NormalizedName(fc uintptr, opened string) (string, bool) {
	paths, ok := f.fsys.(pathFinder)
	if !ok {
		return "", false
	}
	fl, err := f.file(fc)
	if err != nil {
		return "", false
	}
	path, err := paths.Path(f.ctx, fl.id)
	if err != nil {
		return "", false
	}
	stored := winPath(path)
	if !sameButCase(stored, opened) {
		return "", false
	}
	return stored, true
}

// sameButCase reports whether a and b differ only in the case of their
// UTF-16 code units, as WinFsp compares them.
func sameButCase(a, b string) bool {
	ua, ub := utf16.Encode([]rune(a)), utf16.Encode([]rune(b))
	if len(ua) != len(ub) {
		return false
	}
	for i := range ua {
		if ua[i] != ub[i] && upcase(ua[i]) != upcase(ub[i]) {
			return false
		}
	}
	return true
}

// upcase upper-cases one UTF-16 code unit, leaving surrogates as they are.
func upcase(u uint16) uint16 {
	if utf16.IsSurrogate(rune(u)) {
		return u
	}
	if r := unicode.ToUpper(rune(u)); r <= 0xFFFF {
		return uint16(r)
	}
	return u
}
