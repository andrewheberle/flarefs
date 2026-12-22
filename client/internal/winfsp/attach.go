package winfsp

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"slices"
	"strings"
	"time"
	"unicode"

	flarefsv1 "github.com/andrewheberle/flarefs/client/internal/gen/flarefs/v1"
	"github.com/andrewheberle/flarefs/client/internal/logattr"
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
//   - a Cleanup that deletes the file, for every open of it;
//   - a rename on this machine onto the name, for every open of the file
//     that was there.
//
// A rename on this machine takes its attached opens to the new name.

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
}

// Stats returns the FS's counts.
func (f *FS) Stats() Stats {
	return Stats{ReplacedRefusals: f.replacedRefusals.Load()}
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

// detachLocked notes that the driver has let go of fl's name, with f.mu
// held.
func detachLocked(fl *file) {
	if !fl.detached {
		fl.detached = true
		close(fl.gone)
	}
}

// deletedLocked detaches every open of fl's name, as the driver does when a
// Cleanup deletes the file, with f.mu held.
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

// checkVacant refuses to create a file at a name that's still attached to
// another, before the server is asked to: refusing it afterwards would
// leave the new file behind. If the name isn't free, the server's refusal
// stands instead.
func (f *FS) checkVacant(ctx context.Context, path []string) error {
	key := nameKey(path)
	f.mu.Lock()
	attached := len(f.attachedLocked(key, 0)) > 0
	f.mu.Unlock()
	if !attached {
		return nil
	}
	if _, err := f.fsys.Resolve(ctx, path); !errors.Is(err, fs.ErrNotExist) || errors.Is(err, vfs.ErrPathNotFound) {
		return nil //nolint:nilerr // the create meets the same error
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.awaitDetachedLocked(ctx, path, key, 0)
}

// awaitDetachedLocked returns once key is attached to no file but id, or
// refuses the open of path with a Sharing violation. It waits only for
// opens that have been cleaned up, and for no longer than closeWait. It's
// called with f.mu held, and returns with it held, but lets go of it to
// wait.
func (f *FS) awaitDetachedLocked(ctx context.Context, path []string, key string, id uint64) error {
	var timeout <-chan time.Time
	for {
		fcs := f.attachedLocked(key, id)
		if len(fcs) == 0 {
			return nil
		}
		cleaned := true
		for _, fc := range fcs {
			cleaned = cleaned && f.files[fc].cleaned
		}
		gone := f.files[fcs[0]].gone
		if cleaned {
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
				cleaned = false
			case <-ctx.Done():
				cleaned = false
			}
			f.mu.Lock()
		}
		if !cleaned {
			f.replacedRefusals.Add(1)
			return fmt.Errorf("opening %s: %w", tracing.Quote(strings.Join(path, `\`)), &session.RefusalError{
				Code:   flarefsv1.Code_CODE_SHARING_VIOLATION,
				Detail: "this machine still has the file that was here before open or mapped (#580)",
			})
		}
	}
}

// abandon lets go of an open that was made and is now refused. A file it
// created is deleted again: checkVacant catches all but one whose name the
// cache still gave to another file.
func (f *FS) abandon(ctx context.Context, req vfs.OpenRequest, e vfs.Entry, h vfs.Handle) {
	if req.Disposition == vfs.DispositionCreate {
		if err := h.Cleanup(ctx, true); err != nil {
			f.log.WarnContext(ctx, "deleting a file whose create was refused", slog.Uint64("id", e.ID), logattr.Local("err", err))
		}
	}
	if err := h.Close(); err != nil {
		f.log.DebugContext(ctx, "releasing a Handle", slog.Uint64("id", e.ID), slog.Any("err", err))
	}
}
