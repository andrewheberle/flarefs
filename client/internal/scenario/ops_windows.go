package scenario

import (
	"errors"
	"path/filepath"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// On Windows each operation is the NT or Win32 call Office makes, so an
// open asks for exactly the disposition, access and Share mode recorded.
type handle struct {
	h windows.Handle
	// path and deleteOnClose are unused: Windows deletes the file itself.
	path          string
	deleteOnClose bool
}

var ntDisposition = map[Disposition]uint32{
	Open: windows.FILE_OPEN, Create: windows.FILE_CREATE, OpenIf: windows.FILE_OPEN_IF,
	Overwrite: windows.FILE_OVERWRITE, OverwriteIf: windows.FILE_OVERWRITE_IF, Supersede: windows.FILE_SUPERSEDE,
}

func openHandle(p string, op Op) (*handle, Status) {
	// Every open reads attributes and can wait, as Windows' own opens do.
	access := uint32(windows.FILE_READ_ATTRIBUTES | windows.SYNCHRONIZE)
	if op.Access&Read != 0 {
		access |= windows.FILE_GENERIC_READ
	}
	if op.Access&Write != 0 {
		access |= windows.FILE_GENERIC_WRITE
	}
	if op.Access&Delete != 0 {
		access |= windows.DELETE
	}
	if op.Access&WriteAttrs != 0 {
		access |= windows.FILE_WRITE_ATTRIBUTES
	}
	// The Share mode bits are FILE_SHARE_READ, _WRITE and _DELETE already.
	share := uint32(op.Share)
	options := uint32(windows.FILE_SYNCHRONOUS_IO_NONALERT)
	if op.Dir {
		options |= windows.FILE_DIRECTORY_FILE
	}
	if op.File {
		options |= windows.FILE_NON_DIRECTORY_FILE
	}
	if op.DeleteOnClose {
		options |= windows.FILE_DELETE_ON_CLOSE
	}
	abs, err := filepath.Abs(p)
	if err != nil {
		return nil, resultOf(err)
	}
	name, err := windows.NewNTUnicodeString(`\??\` + abs)
	if err != nil {
		return nil, resultOf(err)
	}
	oa := windows.OBJECT_ATTRIBUTES{ObjectName: name, Attributes: windows.OBJ_CASE_INSENSITIVE}
	oa.Length = uint32(unsafe.Sizeof(oa))
	var h windows.Handle
	var iosb windows.IO_STATUS_BLOCK
	err = windows.NtCreateFile(&h, access, &oa, &iosb, nil, windows.FILE_ATTRIBUTE_NORMAL, share,
		ntDisposition[op.Disposition], options, 0, 0)
	if err != nil {
		return nil, resultOf(err)
	}
	return &handle{h: h}, OK
}

func (h *handle) close() Status { return resultOf(windows.CloseHandle(h.h)) }

func (h *handle) read(off, n int64) Status {
	if _, err := windows.Seek(h.h, off, 0); err != nil {
		return resultOf(err)
	}
	var done uint32
	err := windows.ReadFile(h.h, make([]byte, n), &done, nil)
	if errors.Is(err, windows.ERROR_HANDLE_EOF) {
		err = nil // a short read
	}
	return resultOf(err)
}

func (h *handle) write(off int64, b []byte) Status {
	if _, err := windows.Seek(h.h, off, 0); err != nil {
		return resultOf(err)
	}
	var done uint32
	return resultOf(windows.WriteFile(h.h, b, &done, nil))
}

func (h *handle) truncate(n int64) Status {
	return resultOf(windows.SetFileInformationByHandle(h.h, windows.FileEndOfFileInfo, (*byte)(unsafe.Pointer(&n)), 8))
}

// fileBasicInfo is FILE_BASIC_INFO. A zero time or attribute is left as
// it is.
type fileBasicInfo struct {
	CreationTime, LastAccessTime, LastWriteTime, ChangeTime int64
	FileAttributes                                          uint32
	_                                                       uint32
}

// setBasic sets the last write time, as Office does before it renames a
// saved file into place.
func (h *handle) setBasic(t time.Time) Status {
	ft := windows.NsecToFiletime(t.UnixNano())
	info := fileBasicInfo{LastWriteTime: int64(ft.HighDateTime)<<32 | int64(ft.LowDateTime)}
	return resultOf(windows.SetFileInformationByHandle(h.h, windows.FileBasicInfo, (*byte)(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info))))
}

func (h *handle) query() Status {
	var info windows.ByHandleFileInformation
	return resultOf(windows.GetFileInformationByHandle(h.h, &info))
}

func (h *handle) flush() Status { return resultOf(windows.FlushFileBuffers(h.h)) }

// find searches p's folder for p's name with FindFirstFile, as Office
// does to look up one name.
func find(p string) Status {
	name, err := windows.UTF16PtrFromString(p)
	if err != nil {
		return resultOf(err)
	}
	var data windows.Win32finddata
	h, err := windows.FindFirstFile(name, &data)
	if err != nil {
		return resultOf(err)
	}
	return resultOf(windows.FindClose(h))
}

// rename does a classic rename (FileRenameInformation), as Office does.
func (h *handle) rename(to string, replace bool) Status {
	abs, err := filepath.Abs(to)
	if err != nil {
		return resultOf(err)
	}
	name, err := windows.UTF16FromString(`\??\` + abs)
	if err != nil {
		return resultOf(err)
	}
	name = name[:len(name)-1]
	// FILE_RENAME_INFORMATION: ReplaceIfExists, padded to the handle's
	// alignment, RootDirectory, FileNameLength, then the name.
	type header struct {
		ReplaceIfExists uint32
		RootDirectory   windows.Handle
		FileNameLength  uint32
	}
	nameOffset := unsafe.Offsetof(header{}.FileNameLength) + 4
	buf := make([]uint64, (int(nameOffset)+len(name)*2+7)/8)
	hdr := (*header)(unsafe.Pointer(&buf[0]))
	if replace {
		hdr.ReplaceIfExists = 1
	}
	hdr.FileNameLength = uint32(len(name) * 2)
	copy(unsafe.Slice((*uint16)(unsafe.Add(unsafe.Pointer(&buf[0]), nameOffset)), len(name)), name)
	var iosb windows.IO_STATUS_BLOCK
	return resultOf(windows.NtSetInformationFile(h.h, &iosb, (*byte)(unsafe.Pointer(&buf[0])),
		uint32(int(nameOffset)+len(name)*2), windows.FileRenameInformation))
}

// setDelete sets or clears the file's delete pending.
func (h *handle) setDelete(on bool) Status {
	var b byte
	if on {
		b = 1
	}
	var iosb windows.IO_STATUS_BLOCK
	return resultOf(windows.NtSetInformationFile(h.h, &iosb, &b, 1, windows.FileDispositionInformation))
}

var ntStatuses = map[windows.NTStatus]Status{
	windows.STATUS_OBJECT_NAME_NOT_FOUND: NotFound,
	windows.STATUS_OBJECT_PATH_NOT_FOUND: NotFound,
	windows.STATUS_OBJECT_NAME_COLLISION: Exists,
	windows.STATUS_SHARING_VIOLATION:     Sharing,
	windows.STATUS_DELETE_PENDING:        DeletePending,
	windows.STATUS_ACCESS_DENIED:         Denied,
	windows.STATUS_CANNOT_DELETE:         Denied,
	windows.STATUS_DIRECTORY_NOT_EMPTY:   NotEmpty,
	windows.STATUS_FILE_IS_A_DIRECTORY:   IsDir,
	windows.STATUS_NOT_A_DIRECTORY:       NotDir,
}

var win32Statuses = map[windows.Errno]Status{
	windows.ERROR_FILE_NOT_FOUND:          NotFound,
	windows.ERROR_PATH_NOT_FOUND:          NotFound,
	windows.ERROR_FILE_EXISTS:             Exists,
	windows.ERROR_ALREADY_EXISTS:          Exists,
	windows.ERROR_SHARING_VIOLATION:       Sharing,
	windows.ERROR_DELETE_PENDING:          DeletePending,
	windows.ERROR_ACCESS_DENIED:           Denied,
	windows.ERROR_DIR_NOT_EMPTY:           NotEmpty,
	windows.ERROR_DIRECTORY:               NotDir,
	windows.ERROR_DIRECTORY_NOT_SUPPORTED: IsDir,
}

func platformResult(err error) Status {
	var st windows.NTStatus
	if errors.As(err, &st) {
		return ntStatuses[st]
	}
	var errno windows.Errno
	if errors.As(err, &errno) {
		return win32Statuses[errno]
	}
	return ""
}
