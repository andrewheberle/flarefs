package volume

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/andrewheberle/flarefs/spikes/s3-windows/api"
)

// Errors for Share mode and delete-pending refusals.
var (
	ErrSharingViolation = errors.New("sharing violation")
	ErrDeletePending    = errors.New("delete pending")
)

// Refusal is a refused open, rename or delete, with a description of the
// conflict for the server log. It unwraps to the error the client sees.
type Refusal struct {
	Err    error
	Detail string
}

func (r *Refusal) Error() string { return r.Err.Error() + ": " + r.Detail }
func (r *Refusal) Unwrap() error { return r.Err }

// handleRec is one Handle: an open of a file or folder held by a Session,
// with the access kinds it was granted and its Share mode (both as Share
// bits). Only opens whose access can conflict are recorded.
type handleRec struct {
	id      uint64
	session string
	node    *node
	kinds   uint32
	share   uint32
}

func (h *handleRec) describe() string {
	return fmt.Sprintf("handle %d of session %q (access %s, share %s)", h.id, h.session, kindString(h.kinds), kindString(h.share))
}

// kindString shows a set of Share bits as "RWD", with "-" for missing ones.
func kindString(k uint32) string {
	b := []byte("---")
	if k&api.ShareRead != 0 {
		b[0] = 'R'
	}
	if k&api.ShareWrite != 0 {
		b[1] = 'W'
	}
	if k&api.ShareDelete != 0 {
		b[2] = 'D'
	}
	return string(b)
}

// path is a node's full path, for log lines. The caller holds v.mu.
func (n *node) path() string {
	var parts []string
	for p := n; p != nil && p.parent != nil; p = p.parent {
		parts = append([]string{p.name}, parts...)
	}
	return `\` + strings.Join(parts, `\`)
}

// otherHandle returns a Handle on n held by a Session other than session,
// for which conflict reports true. The caller holds v.mu.
func (n *node) otherHandle(session string, conflict func(*handleRec) bool) *handleRec {
	for _, h := range n.handles {
		if h.session != session && (conflict == nil || conflict(h)) {
			return h
		}
	}
	return nil
}

// addHandle records a Handle on n. The caller holds v.mu.
func (v *Volume) addHandle(session string, n *node, kinds, share uint32) uint64 {
	if kinds == 0 {
		return 0 // can't conflict with anything: nothing to record
	}
	h := &handleRec{id: v.nextHandle, session: session, node: n, kinds: kinds, share: share & api.ShareAll}
	v.nextHandle++
	if n.handles == nil {
		n.handles = map[uint64]*handleRec{}
	}
	n.handles[h.id] = h
	v.handles[h.id] = h
	return h.id
}

// dropHandle removes a Handle, and removes its file if it was waiting for
// its last Handle to go before being deleted. The caller holds v.mu.
func (v *Volume) dropHandle(h *handleRec) {
	delete(v.handles, h.id)
	delete(h.node.handles, h.id)
	if n := h.node; n.deleteOnRelease && len(n.handles) == 0 {
		v.remove(n)
	}
}

// remove takes a node out of the Volume, with any Handles still on it. The
// caller holds v.mu.
func (v *Volume) remove(n *node) {
	if n.parent != nil && n.parent.children[fold(n.name)] == n {
		delete(n.parent.children, fold(n.name))
		touchFolder(n.parent, time.Now())
	}
	if _, ok := v.byID[n.id]; ok {
		delete(v.byID, n.id)
		v.used -= uint64(len(n.data))
	}
	for id := range n.handles {
		delete(v.handles, id)
	}
	n.handles = nil
}

// Open looks up an existing file or folder and registers a Handle for it.
// The open is checked against other Sessions' Handles only: WinFsp's kernel
// checks this Session's own opens after the callback returns.
func (v *Volume) Open(session string, req api.OpenRequest) (api.Opened, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	n, err := v.lookup(req.Path)
	if err != nil {
		return api.Opened{}, err
	}
	switch {
	case req.Kind == "dir" && !n.dir:
		return api.Opened{}, ErrNotADirectory
	case req.Kind == "file" && n.dir:
		return api.Opened{}, ErrIsADirectory
	}
	if n.deletePending {
		return api.Opened{}, &Refusal{ErrDeletePending, fmt.Sprintf("%s is marked for deletion by session %q", n.path(), n.markedBy)}
	}
	checked := api.Kinds(api.CheckedAccess(req.Access, req.Disposition))
	if h := n.otherHandle(session, func(h *handleRec) bool {
		return api.Conflicts(checked, req.Share, h.kinds, h.share)
	}); h != nil {
		return api.Opened{}, &Refusal{ErrSharingViolation, fmt.Sprintf("open of %s by session %q (access %s, share %s) conflicts with %s",
			n.path(), session, kindString(checked), kindString(req.Share), h.describe())}
	}
	id := v.addHandle(session, n, api.Kinds(req.Access), req.Share)
	return api.Opened{Entry: n.entry(), Handle: id}, nil
}

// CreateOpen creates an empty file or folder and, in the same step,
// registers a Handle for it, so no other Session can open it in between.
func (v *Volume) CreateOpen(session string, req api.CreateRequest) (api.Opened, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	n, err := v.create(req.Path, req.Dir, req.Attributes)
	if err != nil {
		return api.Opened{}, err
	}
	var id uint64
	if req.Register {
		id = v.addHandle(session, n, api.Kinds(req.Access), req.Share)
	}
	return api.Opened{Entry: n.entry(), Handle: id}, nil
}

// Release removes a Handle held by session. Releasing a Handle that's
// already gone (its Session was dropped, or its file deleted) is not an
// error.
func (v *Volume) Release(session string, id uint64) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if h, ok := v.handles[id]; ok && h.session == session {
		v.dropHandle(h)
	}
}

// MarkDelete marks a file, or an empty folder, delete pending: other
// Sessions' opens of it fail until it's deleted or the mark is cleared. It
// runs when WinFsp asks whether the file can be deleted.
func (v *Volume) MarkDelete(session string, id uint64) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	n, ok := v.byID[id]
	if !ok {
		return ErrNameNotFound
	}
	if n == v.root {
		return ErrInvalid
	}
	if n.dir && len(n.children) > 0 {
		return ErrDirNotEmpty
	}
	if !n.deletePending {
		n.deletePending, n.markedBy = true, session
	}
	return nil
}

// Unmark clears a delete-pending mark that session set, when its last open
// of the file closed without deleting it (an undelete). WinFsp doesn't
// report undeletes, so this is the first the server hears of one.
func (v *Volume) Unmark(session string, id uint64) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if n, ok := v.byID[id]; ok && n.deletePending && !n.deleteOnRelease && n.markedBy == session {
		n.deletePending, n.markedBy = false, ""
	}
}

// dropSessionLocked releases a Session's Handles and clears its
// delete-pending marks. Deletes it already asked for still happen. The
// caller holds v.mu.
func (v *Volume) dropSessionLocked(name string) (handles int) {
	for _, h := range v.handles {
		if h.session == name {
			v.dropHandle(h)
			handles++
		}
	}
	for _, n := range v.byID {
		if n.deletePending && !n.deleteOnRelease && n.markedBy == name {
			n.deletePending, n.markedBy = false, ""
		}
	}
	return handles
}

// checkRename applies the classic NTFS rules for a rename against other
// Sessions' Handles: a folder can't be renamed while anything inside it is
// open, and a file can't be replaced while it's open or delete pending. The
// caller holds v.mu.
func (v *Volume) checkRename(session string, src, existing *node) error {
	if src.dir {
		var found *handleRec
		var walk func(*node)
		walk = func(n *node) {
			for _, c := range n.children {
				if found != nil {
					return
				}
				if h := c.otherHandle(session, nil); h != nil {
					found = h
					return
				}
				walk(c)
			}
		}
		walk(src)
		if found != nil {
			return &Refusal{ErrAccessDenied, fmt.Sprintf("rename of folder %s by session %q: %s is open by %s",
				src.path(), session, found.node.path(), found.describe())}
		}
	}
	if existing != nil {
		if existing.deletePending {
			return &Refusal{ErrDeletePending, fmt.Sprintf("rename by session %q onto %s, which is marked for deletion", session, existing.path())}
		}
		if h := existing.otherHandle(session, nil); h != nil {
			return &Refusal{ErrAccessDenied, fmt.Sprintf("rename by session %q onto %s, which is open by %s", session, existing.path(), h.describe())}
		}
	}
	return nil
}
