//go:build windows

package volume

import (
	"io/fs"
	"syscall"
	"time"
)

// hostMeta reads real Windows attributes and timestamps when the server runs
// on Windows.
func hostMeta(name string, info fs.FileInfo) Meta {
	if d, ok := info.Sys().(*syscall.Win32FileAttributeData); ok {
		written := time.Unix(0, d.LastWriteTime.Nanoseconds())
		return Meta{
			Attributes: d.FileAttributes,
			Created:    time.Unix(0, d.CreationTime.Nanoseconds()),
			Accessed:   time.Unix(0, d.LastAccessTime.Nanoseconds()),
			Written:    written,
			Changed:    written,
		}
	}
	return fallbackMeta(name, info)
}
