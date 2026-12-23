package winfsp

// WinFsp's driver keeps the mark for deletion on the FileNode, which it
// finds by name, and gives FspCleanupDelete to the last close there. If
// another Session has moved a file away and put another at its name, the two
// can share a FileNode (#573), so the flag can come with the Cleanup of a
// file nobody deleted (#577). The FS refuses most opens that would share one
// (attach.go), but not those of a folder, or of a file at a name where a
// folder is still open.
//
// So the FS keeps the mark itself, by file ID, and a Cleanup deletes only a
// file that's marked. The mark is by ID and not by open, as the last close
// may not be of the open that set it. It's set by a SetDelete that succeeds,
// or at the Cleanup of an open with FILE_DELETE_ON_CLOSE, and goes with a
// SetDelete that clears it or with the last handle to the file.

// mark notes that the file or folder id was marked for deletion on this
// machine, or unmarked.
func (f *FS) mark(id uint64, del bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if del {
		f.marked[id] = true
	} else {
		delete(f.marked, id)
	}
}

// deletesLocked reports whether fl's Cleanup is to delete its file or
// folder, with f.mu held and fl.cleaned set. last is whether it came with
// FspCleanupDelete. Without it, the Cleanup still deletes a marked file that
// has no other handle on this machine: the FileNode's last handle is then
// another file's, and the flag will come with that one.
func (f *FS) deletesLocked(fl *file, last bool) bool {
	if fl.deleteOnClose {
		f.marked[fl.id] = true
	}
	if !f.marked[fl.id] {
		return false
	}
	return !f.forgetMarkLocked(fl.id) || last
}

// forgetMarkLocked drops the mark on id if this machine has no handle to it
// any more, with f.mu held, and reports whether it still has one. A view that
// stays doesn't count: if the server refused the delete, the file can be
// opened again meanwhile, and closing it then mustn't delete it.
func (f *FS) forgetMarkLocked(id uint64) (open bool) {
	if !f.marked[id] {
		return false
	}
	for _, fl := range f.files {
		if fl.id == id && !fl.cleaned {
			return true
		}
	}
	delete(f.marked, id)
	return false
}
