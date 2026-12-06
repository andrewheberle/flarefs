package scenario

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// On Linux each operation is mapped onto the nearest POSIX call, and Share
// modes are ignored. scenarios/README.md lists the mapping.
type handle struct {
	f      *os.File
	path   string
	access Bits
	// deleteOnClose is set by deleteonclose or by delete on, and unlinks
	// the file at close.
	deleteOnClose bool
}

func openHandle(p string, op Op) (*handle, Status) {
	var flag int
	switch {
	case op.Access&(Read|Write) == Read|Write:
		flag = os.O_RDWR
	case op.Access&Write != 0:
		flag = os.O_WRONLY
	case op.Access&Read != 0:
		flag = os.O_RDONLY
	default:
		// No data access: a Handle that can only be queried, as an open
		// for attributes only is on Windows.
		flag = unix.O_PATH
	}
	switch op.Disposition {
	case Create:
		flag |= os.O_CREATE | os.O_EXCL
	case OpenIf:
		flag |= os.O_CREATE
	case Overwrite:
		flag |= os.O_TRUNC
	case OverwriteIf, Supersede:
		flag |= os.O_CREATE | os.O_TRUNC
	}
	if flag&unix.O_PATH != 0 && flag&(os.O_CREATE|os.O_TRUNC) != 0 {
		// O_PATH ignores both.
		flag &^= unix.O_PATH
	}
	if op.Dir {
		flag |= unix.O_DIRECTORY
	}
	f, err := os.OpenFile(p, flag, 0o644)
	if err != nil {
		return nil, resultOf(err)
	}
	if op.File {
		if fi, err := f.Stat(); err == nil && fi.IsDir() {
			_ = f.Close()
			return nil, IsDir
		}
	}
	return &handle{f: f, access: op.Access}, OK
}

func (h *handle) close() Status {
	err := h.f.Close()
	if h.deleteOnClose {
		_ = os.Remove(h.path)
	}
	return resultOf(err)
}

func (h *handle) read(off, n int64) Status {
	_, err := h.f.ReadAt(make([]byte, n), off)
	if errors.Is(err, io.EOF) {
		err = nil // a short read
	}
	return resultOf(err)
}

func (h *handle) write(off int64, b []byte) Status {
	_, err := h.f.WriteAt(b, off)
	return resultOf(err)
}

func (h *handle) truncate(n int64) Status { return resultOf(h.f.Truncate(n)) }

// setBasic sets the times by path, as an O_PATH Handle can't.
func (h *handle) setBasic(t time.Time) Status { return resultOf(os.Chtimes(h.path, t, t)) }

func (h *handle) query() Status {
	_, err := h.f.Stat()
	return resultOf(err)
}

func (h *handle) flush() Status { return resultOf(h.f.Sync()) }

// rename renames by the Handle's path. Without replace it checks that the
// new name is free first, as FUSE refuses RENAME_NOREPLACE.
func (h *handle) rename(to string, replace bool) Status {
	if !replace {
		if _, err := os.Lstat(to); err == nil {
			return Exists
		}
	}
	if err := os.Rename(h.path, to); err != nil {
		return resultOf(err)
	}
	h.path = to
	return OK
}

// setDelete marks the file to be unlinked at close, as Linux has no
// delete pending.
func (h *handle) setDelete(on bool) Status {
	if h.access&Delete == 0 {
		return Denied
	}
	h.deleteOnClose = on
	return OK
}

// find lists p's folder and looks for p's name in it, as a search for one
// name does on Windows.
func find(p string) Status {
	entries, err := os.ReadDir(filepath.Dir(p))
	if err != nil {
		return resultOf(err)
	}
	for _, e := range entries {
		if e.Name() == filepath.Base(p) {
			return OK
		}
	}
	return NotFound
}

func platformResult(err error) Status {
	var errno syscall.Errno
	if !errors.As(err, &errno) {
		return ""
	}
	switch errno {
	case syscall.ENOENT:
		return NotFound
	case syscall.EEXIST:
		return Exists
	case syscall.EACCES, syscall.EPERM:
		return Denied
	case syscall.ENOTEMPTY:
		return NotEmpty
	case syscall.EISDIR:
		return IsDir
	case syscall.ENOTDIR:
		return NotDir
	}
	return ""
}
