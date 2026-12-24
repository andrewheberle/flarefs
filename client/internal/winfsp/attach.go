package winfsp

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"slices"
	"strings"
	"time"
	"unicode"

	flarefsv1 "github.com/andrewheberle/flarefs/client/internal/gen/flarefs/v1"
	"github.com/andrewheberle/flarefs/client/internal/session"
	"github.com/andrewheberle/flarefs/client/internal/tracing"
	"github.com/andrewheberle/flarefs/client/internal/vfs"
)

// WinFsp's driver keeps one FileNode for each name with an open file, and
// every open of the name joins it, sharing its data section: what a mapped
// view shows, and which open its writes reach. The driver doesn't hear of
// another Session's rename, so an open of the file that Session put at the
// name would join the FileNode of the file it moved away (#580). The FS
// follows which file each name is attached to, as the driver does, and
// refuses such an open. A name is attached from an open until the driver
// lets go of it, which it does at:
//   - the open's Close, not its Cleanup, as a view can outlive its handle;
//   - a Cleanup with FspCleanupDelete, for every open of the name;
//   - a rename on this machine onto the name, for every open of the file
//     that was there.
//
// A rename on this machine takes its attached opens to the new name.
//
// The opens of one file share its data section too, whichever version of it
// each is on. So once another Session has saved a file, a view of it mapped
// here shows the older version for as long as a view of that one is left
// (#630). WinFsp doesn't say what's mapped, but an open that has had its
// Cleanup and not its Close may have left a view, so the FS refuses an open
// that could be mapped while there's one of another version. An older open
// that hasn't had its Cleanup may be mapped as well, but new opens are let
// through beside it, as most aren't (#648).

// closeWait is how long an open that would be refused waits for the Close
// of opens that have been cleaned up. The driver reports a Close some time
// after it, so a program that closes the old file and opens the new one at
// once would be refused without the wait.
const closeWait = 250 * time.Millisecond

// Stats are an FS's counts since it started.
type Stats struct {
	// ReplacedRefusals is how many opens were refused because their name
	// was still attached to a file that has been replaced or moved away.
	ReplacedRefusals uint64
	// OlderViewRefusals is how many opens were refused because a view of an
	// older version of their file may still have been mapped.
	OlderViewRefusals uint64
}

// Stats returns the FS's counts.
func (f *FS) Stats() Stats {
	return Stats{ReplacedRefusals: f.replacedRefusals.Load(), OlderViewRefusals: f.olderViewRefusals.Load()}
}

// nameKey is the name path has in the driver's table, which ignores case.
func nameKey(path []string) string {
	return strings.Map(func(r rune) rune {
		if r > 0xFFFF {
			return r
		}
		if u := unicode.ToUpper(r); u <= 0xFFFF {
			return u
		}
		return r
	}, winPath(path))
}

// attachedLocked returns the attached opens of files other than id at key,
// with f.mu held. Folders have no data section, so they don't count.
func (f *FS) attachedLocked(key string, id uint64) []uintptr {
	var out []uintptr
	for fc, fl := range f.files {
		if !fl.detached && !fl.folder && fl.id != id && fl.key == key {
			out = append(out, fc)
		}
	}
	return out
}

// olderViewsLocked returns the attached opens of the file id at key that a
// view may have outlived, and that are on another version than h, a new open
// of it, with f.mu held.
func (f *FS) olderViewsLocked(key string, id uint64, h vfs.Handle) []uintptr {
	v, ok := h.(vfs.Versioned)
	if !ok {
		return nil
	}
	var out []uintptr
	for fc, fl := range f.files {
		// Opens that haven't had their Cleanup don't count (#648). Nor are
		// they asked for their version, which an Overwrite could be changing.
		if !fl.cleaned || fl.detached || fl.folder || fl.id != id || fl.key != key {
			continue
		}
		if old, ok := fl.h.(vfs.Versioned); ok && old.Version() != v.Version() {
			out = append(out, fc)
		}
	}
	return out
}

// mappable reports whether a file can be mapped through an open for access
// with createOptions: one that reads or executes it. The driver decides on
// one that overwrites or supersedes it, as it knows what's mapped.
func mappable(access vfs.Access, createOptions uint32) bool {
	switch createOptions >> 24 {
	case fileOverwrite, fileOverwriteIf, fileSupersede:
		return false
	}
	return access.Read
}

// detachLocked notes that the driver has let go of fl's name, with f.mu
// held.
func detachLocked(fl *file) {
	if !fl.detached {
		fl.detached = true
		close(fl.gone)
	}
}

// deletedLocked detaches every open of fl's name, as the driver does at a
// Cleanup with FspCleanupDelete, with f.mu held.
func (f *FS) deletedLocked(fl *file) {
	if fl.detached {
		return // the name may be another file's by now
	}
	for _, other := range f.files {
		if !other.detached && other.key == fl.key {
			detachLocked(other)
		}
	}
}

// renamed takes the attached opens at fl's name, and at every name under
// it, to target, and detaches those of any file that was there.
func (f *FS) renamed(fl *file, target []string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if fl.detached {
		return
	}
	from, depth := fl.key, len(split(fl.name))
	moved := map[string]bool{}
	movers := map[*file]bool{}
	for _, other := range f.files {
		if other.detached || other.key != from && !strings.HasPrefix(other.key, from+`\`) {
			continue
		}
		path := slices.Concat(target, split(other.name)[depth:])
		other.name, other.key = winPath(path), nameKey(path)
		movers[other], moved[other.key] = true, true
	}
	for _, other := range f.files {
		if !movers[other] && moved[other.key] {
			detachLocked(other)
		}
	}
}

// checkVacant answers a create at a name that's still attached to a file
// without asking the server, unless the name is let go of in time. The
// server might make the file, and refusing it afterwards would leave it
// behind: deleting it again needs access the create may not have asked for,
// and could take what another Session had saved to it meanwhile. So a name
// that's taken is refused as the server would refuse it, going by the
// cache, and one that's free gets a Sharing violation.
//
// An open that attaches the name while the server is making the file isn't
// caught here. The create is still refused then, and leaves an empty file.
func (f *FS) checkVacant(ctx context.Context, path []string) error {
	key := nameKey(path)
	f.mu.Lock()
	attached := len(f.attachedLocked(key, 0)) > 0
	f.mu.Unlock()
	if !attached {
		return nil
	}
	e, err := f.fsys.Resolve(ctx, path)
	switch {
	case err == nil && e.DeletePending:
		return fmt.Errorf("creating %s: %w", tracing.Quote(strings.Join(path, `\`)), vfs.ErrDeletePending)
	case err == nil:
		return fmt.Errorf("creating %s: %w", tracing.Quote(strings.Join(path, `\`)),
			&session.RefusalError{Code: flarefsv1.Code_CODE_EXISTS, Detail: "the name is taken"})
	case !errors.Is(err, fs.ErrNotExist) || errors.Is(err, vfs.ErrPathNotFound):
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.awaitDetachedLocked(ctx, path, key, 0, nil)
}

// awaitDetachedLocked returns once key is attached to no file but id, or
// refuses the open of path with a Sharing violation. If h isn't nil, it's a
// new open of id that could be mapped, which waits for the views of other
// versions to go as well. It waits only for opens that have been cleaned up,
// and for no longer than closeWait. It's called with f.mu held, and returns
// with it held, but lets go of it to wait.
func (f *FS) awaitDetachedLocked(ctx context.Context, path []string, key string, id uint64, h vfs.Handle) error {
	var timeout <-chan time.Time
	waited := false // for as long as it may
	for {
		fcs := f.attachedLocked(key, id)
		refusals, detail := &f.replacedRefusals, "this machine still has the file that was here before open or mapped (#580)"
		if len(fcs) == 0 && h != nil {
			fcs = f.olderViewsLocked(key, id, h)
			refusals, detail = &f.olderViewRefusals, "this machine may still have an older version of the file mapped (#630)"
		}
		if len(fcs) == 0 {
			return nil
		}
		cleaned := true
		for _, fc := range fcs {
			cleaned = cleaned && f.files[fc].cleaned
		}
		gone := f.files[fcs[0]].gone
		if cleaned && !waited {
			if timeout == nil {
				timeout = time.After(closeWait)
			}
			f.mu.Unlock()
			// Windows can hold a file it has cached open for as long as it
			// likes, and only opens that write are prompted otherwise.
			for _, fc := range fcs {
				f.hurry(fc)
			}
			select {
			case <-gone:
			case <-timeout:
				waited = true
			case <-ctx.Done():
				waited = true
			}
			f.mu.Lock()
			continue // the Close may have come by now, even so
		}
		refusals.Add(1)
		return fmt.Errorf("opening %s: %w", tracing.Quote(strings.Join(path, `\`)), &session.RefusalError{
			Code:   flarefsv1.Code_CODE_SHARING_VIOLATION,
			Detail: detail,
		})
	}
}
