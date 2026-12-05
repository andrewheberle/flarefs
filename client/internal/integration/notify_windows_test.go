//go:build integration && windows

package integration

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// TestChangesRaiseNotifications changes files through one mount, and
// checks that a ReadDirectoryChangesW watch on the folder through the
// other mount hears of each change, as Explorer would (#90). The folder
// is opened by its stored name, which WinFsp would otherwise upper-case
// so that no notification matched it, and in another case.
func TestChangesRaiseNotifications(t *testing.T) {
	tests := []struct {
		name   string
		folder string // the name the watch opens the folder by
	}{
		{"as stored", "Watched"},
		{"in another case", "WATCHED"},
	}
	for i, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, s := shareSetUp(t)
			dir := fmt.Sprintf("Watched-%d", i)
			watchAs := fmt.Sprintf("%s-%d", tt.folder, i)
			// A file in the folder, so both mounts have it.
			makeFiles(t, s, []string{dir + `\marker.txt`})
			w := watchFolder(t, filepath.Join(s.b, watchAs))

			a := func(name string) string { return filepath.Join(s.a, dir, name) }
			if err := os.WriteFile(a("new.txt"), []byte("content"), 0o644); err != nil {
				t.Fatal(err)
			}
			w.wait(t, change{windows.FILE_ACTION_ADDED, "new.txt"}, change{windows.FILE_ACTION_MODIFIED, "new.txt"})
			if err := os.Rename(a("new.txt"), a("renamed.txt")); err != nil {
				t.Fatal(err)
			}
			w.wait(t, change{windows.FILE_ACTION_REMOVED, "new.txt"}, change{windows.FILE_ACTION_ADDED, "renamed.txt"})
			if err := os.Remove(a("renamed.txt")); err != nil {
				t.Fatal(err)
			}
			w.wait(t, change{windows.FILE_ACTION_REMOVED, "renamed.txt"})
			requireConnected(t, s)
		})
	}
}

// change is one entry of a FILE_NOTIFY_INFORMATION list.
type change struct {
	action uint32
	name   string
}

func (c change) String() string {
	names := map[uint32]string{
		windows.FILE_ACTION_ADDED:    "added",
		windows.FILE_ACTION_REMOVED:  "removed",
		windows.FILE_ACTION_MODIFIED: "modified",
	}
	if n, ok := names[c.action]; ok {
		return n + " " + c.name
	}
	return fmt.Sprintf("action %d %s", c.action, c.name)
}

// folderWatch is an overlapped ReadDirectoryChangesW watch on a folder.
type folderWatch struct {
	handle     windows.Handle
	overlapped windows.Overlapped
	// buf is uint32s, as FILE_NOTIFY_INFORMATION needs 4-byte alignment.
	buf  []uint32
	seen []change
}

// watchFolder starts watching dir for names and writes, until the test
// ends.
func watchFolder(t *testing.T, dir string) *folderWatch {
	t.Helper()
	name, err := windows.UTF16PtrFromString(dir)
	if err != nil {
		t.Fatal(err)
	}
	h, err := windows.CreateFile(name, windows.FILE_LIST_DIRECTORY,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OVERLAPPED, 0)
	if err != nil {
		t.Fatalf("opening %s to watch: %v", dir, err)
	}
	event, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		_ = windows.CloseHandle(h)
		t.Fatal(err)
	}
	w := &folderWatch{handle: h, buf: make([]uint32, 1024)}
	w.overlapped.HEvent = event
	t.Cleanup(func() {
		// The read must finish before its buffer can go.
		_ = windows.CancelIoEx(w.handle, &w.overlapped)
		var n uint32
		_ = windows.GetOverlappedResult(w.handle, &w.overlapped, &n, true)
		_ = windows.CloseHandle(w.handle)
		_ = windows.CloseHandle(event)
	})
	w.read(t)
	return w
}

func (w *folderWatch) read(t *testing.T) {
	t.Helper()
	const filter = windows.FILE_NOTIFY_CHANGE_FILE_NAME | windows.FILE_NOTIFY_CHANGE_DIR_NAME |
		windows.FILE_NOTIFY_CHANGE_SIZE | windows.FILE_NOTIFY_CHANGE_LAST_WRITE
	err := windows.ReadDirectoryChanges(w.handle, (*byte)(unsafe.Pointer(&w.buf[0])), uint32(4*len(w.buf)),
		false, filter, nil, &w.overlapped, 0)
	if err != nil && !errors.Is(err, windows.ERROR_IO_PENDING) {
		t.Fatalf("ReadDirectoryChanges: %v", err)
	}
}

// wait waits up to 15 s for the watch to have heard of every change in
// want, in any order and among others.
func (w *folderWatch) wait(t *testing.T, want ...change) {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for {
		missing := slices.DeleteFunc(slices.Clone(want), func(c change) bool { return slices.Contains(w.seen, c) })
		if len(missing) == 0 {
			return
		}
		left := time.Until(deadline)
		if left <= 0 {
			t.Fatalf("no notification of %v; heard %v", missing, w.seen)
		}
		event, err := windows.WaitForSingleObject(w.overlapped.HEvent, uint32(left/time.Millisecond))
		if err != nil {
			t.Fatalf("WaitForSingleObject: %v", err)
		}
		if event == uint32(windows.WAIT_TIMEOUT) {
			continue
		}
		var n uint32
		if err := windows.GetOverlappedResult(w.handle, &w.overlapped, &n, false); err != nil {
			t.Fatalf("GetOverlappedResult: %v", err)
		}
		if err := windows.ResetEvent(w.overlapped.HEvent); err != nil {
			t.Fatal(err)
		}
		b := unsafe.Slice((*byte)(unsafe.Pointer(&w.buf[0])), 4*len(w.buf))[:n]
		for off := 0; off < len(b); {
			info := (*windows.FileNotifyInformation)(unsafe.Pointer(&b[off]))
			name := unsafe.Slice(&info.FileName, info.FileNameLength/2)
			w.seen = append(w.seen, change{info.Action, windows.UTF16ToString(name)})
			if info.NextEntryOffset == 0 {
				break
			}
			off += int(info.NextEntryOffset)
		}
		w.read(t)
	}
}
