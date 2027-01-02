package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	kernel32   = windows.NewLazySystemDLL("kernel32.dll")
	copyFileEx = kernel32.NewProc("CopyFileExW")
)

// probe does one thing to files, as a program would, and no more, so that
// the log shows what something else did because of it.
func probe(args []string) error {
	usage := errors.New("usage: s9 probe attrs|open|read PATH..., or s9 probe copy FROM TO")
	if len(args) < 2 {
		return usage
	}
	switch paths := args[1:]; args[0] {
	case "attrs":
		for _, p := range paths {
			if err := printAttributes(p); err != nil {
				return err
			}
		}
	case "open":
		// Opens for reading, as a real program does, but reads nothing.
		for _, p := range paths {
			f, err := os.Open(p)
			fmt.Printf("open %s: %v\n", filepath.Base(p), cause(err))
			if err == nil {
				f.Close()
			}
		}
	case "read":
		for _, p := range paths {
			f, err := os.Open(p)
			if err == nil {
				_, err = io.Copy(io.Discard, f)
				f.Close()
			}
			fmt.Printf("read %s: %v\n", filepath.Base(p), cause(err))
		}
	case "copy":
		if len(paths) != 2 {
			return usage
		}
		from, err := windows.UTF16PtrFromString(paths[0])
		if err != nil {
			return err
		}
		to, err := windows.UTF16PtrFromString(paths[1])
		if err != nil {
			return err
		}
		ok, _, err := copyFileEx.Call(uintptr(unsafe.Pointer(from)), uintptr(unsafe.Pointer(to)), 0, 0, 0, 0)
		if ok == 0 {
			return fmt.Errorf("CopyFileEx: %w", err)
		}
	default:
		return usage
	}
	return nil
}

func cause(err error) string {
	if err == nil {
		return "ok"
	}
	var pe *os.PathError
	if errors.As(err, &pe) {
		err = pe.Err
	}
	return err.Error()
}

// printAttributes prints the file's attributes, as a query by name, a query
// of an open file, and its folder's listing give them.
func printAttributes(path string) error {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	byName, err := windows.GetFileAttributes(p)
	if err != nil {
		return fmt.Errorf("GetFileAttributes: %w", err)
	}
	h, err := windows.CreateFile(p, windows.FILE_READ_ATTRIBUTES, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return fmt.Errorf("CreateFile: %w", err)
	}
	defer windows.CloseHandle(h)
	var open windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(h, &open); err != nil {
		return fmt.Errorf("GetFileInformationByHandle: %w", err)
	}
	// The whole folder, as a pattern with one name could be answered
	// differently.
	all, err := windows.UTF16PtrFromString(filepath.Join(filepath.Dir(path), "*"))
	if err != nil {
		return err
	}
	var d windows.Win32finddata
	find, err := windows.FindFirstFile(all, &d)
	if err != nil {
		return fmt.Errorf("FindFirstFile: %w", err)
	}
	defer windows.FindClose(find)
	for !strings.EqualFold(windows.UTF16ToString(d.FileName[:]), filepath.Base(path)) {
		if err := windows.FindNextFile(find, &d); err != nil {
			return fmt.Errorf("FindNextFile: %w", err)
		}
	}
	fmt.Printf("%s | %s | %s\n", attrNames(byName), attrNames(open.FileAttributes), attrNames(d.FileAttributes))
	return nil
}

func attrNames(a uint32) string {
	var out []string
	for _, n := range []struct {
		bit  uint32
		name string
	}{
		{windows.FILE_ATTRIBUTE_OFFLINE, "OFFLINE"},
		{windows.FILE_ATTRIBUTE_RECALL_ON_DATA_ACCESS, "RECALL_ON_DATA_ACCESS"},
		{windows.FILE_ATTRIBUTE_ARCHIVE, "ARCHIVE"},
		{windows.FILE_ATTRIBUTE_NORMAL, "NORMAL"},
	} {
		if a&n.bit != 0 {
			out = append(out, n.name)
			a &^= n.bit
		}
	}
	if a != 0 {
		out = append(out, fmt.Sprintf("%#x", a))
	}
	return strings.Join(out, "+")
}
