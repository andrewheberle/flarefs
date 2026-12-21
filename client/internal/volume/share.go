package volume

import "github.com/andrewheberle/flarefs/client/internal/vfs"

// shareMode is an open's access and Share mode, as Windows' Share mode rule
// takes them.
type shareMode struct {
	access, share vfs.Access
}

// keptShareMode is the access and Share mode the kernel keeps for the
// classic open req, to check this machine's later opens against: the
// access it was granted, without what an overwrite or supersede implies.
func keptShareMode(req vfs.OpenRequest) shareMode {
	a, i := req.Access, req.Implied
	return shareMode{
		access: vfs.Access{Read: a.Read && !i.Read, Write: a.Write && !i.Write, Delete: a.Delete && !i.Delete},
		share:  req.Share,
	}
}

// conflicts reports whether an open asking for wanted conflicts with an
// existing open of the same file, by Windows' Share mode rule as the
// kernel's IoCheckShareAccess applies it: whether either asks for access
// the other's Share mode doesn't allow. An open asking for none of read,
// write and delete takes no part, either way. The server's conflicts, in
// server/src/volume/share.ts, is the same rule.
func conflicts(existing, wanted shareMode) bool {
	if !anyAccess(existing.access) || !anyAccess(wanted.access) {
		return false
	}
	return denies(existing.share, wanted.access) || denies(wanted.share, existing.access)
}

// anyAccess reports whether a has any of read, write and delete.
func anyAccess(a vfs.Access) bool {
	return a.Read || a.Write || a.Delete
}

// denies reports whether the Share mode share denies some of access.
func denies(share, access vfs.Access) bool {
	return access.Read && !share.Read || access.Write && !share.Write || access.Delete && !share.Delete
}

// clashesWithOwn reports whether req clashes with this Session's own opens
// of the file, by the Share mode rule, so that it can be refused at once
// (#515). The server checks other Sessions' Handles only, and WinFsp's
// kernel checks this machine's own opens once Open returns (ADR 0006): it
// would refuse req then, after the server had registered a Handle that
// Close then releases.
//
// Only an open that reads alone is refused here, as Word's own second open
// of a document is. An open that writes, deletes or replaces is sent, as
// before: when another Session's open clashes with it too, the server's
// refusal drops the folder's listing, so that Office finds the owner file
// the other machine made, and the kernel breaks an oplock on a delete's
// way, which this check can't.
//
// It answers from the cache alone, so it makes no call, and says no
// wherever the server would refuse req for another reason first, so a
// refusal stays the one the server gives. An open still under way, which
// has no handle yet, isn't counted, and neither is one being cleaned up,
// which the kernel stops counting at Cleanup: a clash it misses, the
// kernel refuses. ADR 0006 lists where it refuses what NTFS wouldn't.
func (f *FS) clashesWithOwn(req vfs.OpenRequest) bool {
	if !readsAlone(req) {
		return false
	}
	e, ok := f.Cached(req.Path)
	if !ok || check(e, req.Want) != nil {
		return false
	}
	wanted := shareMode{access: req.Access, share: req.Share}
	f.hmu.Lock()
	defer f.hmu.Unlock()
	for _, h := range f.handles[e.ID] {
		if !h.cleaning.Load() && conflicts(h.kept, wanted) {
			return true
		}
	}
	return false
}

// readsAlone reports whether req opens an existing file to read it and
// nothing more: read access, without write or delete, and a disposition
// that neither creates the file nor replaces it.
func readsAlone(req vfs.OpenRequest) bool {
	a := req.Access
	return a.Read && !a.Write && !a.Delete &&
		req.Disposition != vfs.DispositionCreate && !replaces(req.Disposition)
}
