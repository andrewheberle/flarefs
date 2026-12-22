//go:build integration && windows

package integration

import (
	"golang.org/x/sys/windows"
)

// viewFlushCommits is whether flushing a view commits the file once the
// open it was mapped through is closed. FlushViewOfFile only writes the
// view's pages, and sends the client no flush (#585).
const viewFlushCommits = false

// mapWriteAfterClose opens path to read and write, maps it, and closes
// the open, leaving the view. Then it writes data at the start of the
// view, flushes the view if flush is set, and unmaps it. It returns "ok",
// or the step that failed and why.
func mapWriteAfterClose(path string, data []byte, flush bool) string {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return err.Error()
	}
	h, err := windows.CreateFile(name, windows.GENERIC_READ|windows.GENERIC_WRITE,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		return "CreateFile: " + err.Error()
	}
	v, err := mapFile(h, true)
	if err != nil {
		_ = windows.CloseHandle(h)
		return err.Error()
	}
	defer v.close()
	if err := windows.CloseHandle(h); err != nil {
		return "CloseHandle: " + err.Error()
	}
	var n uintptr
	if err := windows.WriteProcessMemory(windows.CurrentProcess(), v.addr, &data[0], uintptr(len(data)), &n); err != nil {
		return "writing the view: " + err.Error()
	}
	if flush {
		if err := windows.FlushViewOfFile(v.addr, 0); err != nil {
			return "FlushViewOfFile: " + err.Error()
		}
	}
	return "ok"
}
