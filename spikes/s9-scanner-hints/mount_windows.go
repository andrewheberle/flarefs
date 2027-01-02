package main

import (
	"errors"
	"fmt"
	"path/filepath"
	"sync"
	"time"
	"unsafe"

	"github.com/winfsp/go-winfsp"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

const defaultAt = "X:"

// The attributes the spike tries, by the --attr flag's values.
var hints = map[string]uint32{
	"none":    0,
	"recall":  windows.FILE_ATTRIBUTE_RECALL_ON_DATA_ACCESS,
	"offline": windows.FILE_ATTRIBUTE_OFFLINE,
}

// settable is what a program can set on a file, as FlareFS's server keeps
// (SETTABLE_ATTRIBUTES): readonly, hidden, system and archive.
const settable = windows.FILE_ATTRIBUTE_READONLY | windows.FILE_ATTRIBUTE_HIDDEN | windows.FILE_ATTRIBUTE_SYSTEM | windows.FILE_ATTRIBUTE_ARCHIVE

func systemInfo() string {
	v := windows.RtlGetVersion()
	info := fmt.Sprintf("Windows %d.%d.%d", v.MajorVersion, v.MinorVersion, v.BuildNumber)
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, `SOFTWARE\Microsoft\Windows NT\CurrentVersion`, registry.QUERY_VALUE)
	if err != nil {
		return info
	}
	defer k.Close()
	if name, _, err := k.GetStringValue("EditionID"); err == nil {
		info += " " + name
	}
	return info
}

type windowsMount struct{ fs *winfsp.FileSystem }

func (m windowsMount) unmount() { m.fs.Unmount() }

// mount mounts as FlareFS's client does (client/internal/winfsp): the same
// options, a drive letter of the user's own, a UNC name, and a descriptor
// that lets in only the user, SYSTEM and Administrators.
func mount(o options, t *tree, r *recorder) (mounted, error) {
	hint, ok := hints[o.attr]
	if !ok {
		return nil, fmt.Errorf("unknown attribute %q", o.attr)
	}
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return nil, fmt.Errorf("finding the user: %w", err)
	}
	sid := user.User.Sid.String()
	sd, err := windows.SecurityDescriptorFromString(fmt.Sprintf("O:%sG:%sD:P(A;;FA;;;%s)(A;;FA;;;SY)(A;;FA;;;BA)", sid, sid, sid))
	if err != nil {
		return nil, fmt.Errorf("making the security descriptor: %w", err)
	}
	b := &binding{t: t, r: r, hint: hint, sd: sd, files: map[uintptr]*openFile{}}
	fs, err := winfsp.Mount(b, o.at,
		winfsp.CaseSensitive(false),
		winfsp.CasePreserveNames(true),
		winfsp.FileSystemName("FlareFS"),
		winfsp.VolumePrefix(`\flarefs\`+o.unc),
		winfsp.FileInfoTimeout(time.Second),
	)
	if err != nil {
		return nil, fmt.Errorf("mounting with WinFsp at %s (is WinFsp installed, and the letter free?): %w", o.at, err)
	}
	return windowsMount{fs}, nil
}

// program returns the name of the program making the call, without its
// folder. WinFsp knows it only for an open, a create and a rename.
func program() string {
	pid := winfsp.FileSystemOperationProcessId()
	if pid == 0 {
		return "(unknown)"
	}
	if pid == 4 {
		return "System"
	}
	// The snapshot names every process, protected ones included.
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return "(unknown)"
	}
	defer windows.CloseHandle(snap)
	var e windows.ProcessEntry32
	e.Size = uint32(unsafe.Sizeof(e))
	for err := windows.Process32First(snap, &e); err == nil; err = windows.Process32Next(snap, &e) {
		if e.ProcessID == pid {
			return filepath.Base(windows.UTF16ToString(e.ExeFile[:]))
		}
	}
	return "(gone)"
}

type openFile struct {
	n   *node
	h   *handle
	dir winfsp.DirBuffer
}

type binding struct {
	t    *tree
	r    *recorder
	hint uint32
	sd   *windows.SECURITY_DESCRIPTOR

	mu    sync.Mutex
	files map[uintptr]*openFile
	last  uintptr
}

func status(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, errNotFound):
		return windows.STATUS_OBJECT_NAME_NOT_FOUND
	case errors.Is(err, errNoParent):
		return windows.STATUS_OBJECT_PATH_NOT_FOUND
	case errors.Is(err, errExists):
		return windows.STATUS_OBJECT_NAME_COLLISION
	case errors.Is(err, errNotEmpty):
		return windows.STATUS_DIRECTORY_NOT_EMPTY
	}
	return windows.STATUS_ACCESS_DENIED
}

func (b *binding) attributes(n *node) uint32 {
	if n.dir {
		return n.attrs&^windows.FILE_ATTRIBUTE_ARCHIVE | windows.FILE_ATTRIBUTE_DIRECTORY
	}
	if a := n.attrs | b.hint; a != 0 {
		return a
	}
	return windows.FILE_ATTRIBUTE_NORMAL
}

func (b *binding) info(n *node, out *winfsp.FSP_FSCTL_FILE_INFO) {
	if out == nil {
		return
	}
	b.t.mu.Lock()
	defer b.t.mu.Unlock()
	ticks := func(t time.Time) uint64 {
		ft := windows.NsecToFiletime(t.UnixNano())
		return uint64(ft.HighDateTime)<<32 | uint64(ft.LowDateTime)
	}
	size := uint64(len(n.data))
	*out = winfsp.FSP_FSCTL_FILE_INFO{
		FileAttributes: b.attributes(n),
		FileSize:       size,
		AllocationSize: (size + 4095) / 4096 * 4096,
		CreationTime:   ticks(n.created),
		LastAccessTime: ticks(n.written),
		LastWriteTime:  ticks(n.written),
		ChangeTime:     ticks(n.written),
		IndexNumber:    n.id,
	}
}

func (b *binding) file(fc uintptr) *openFile {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.files[fc]
}

func (b *binding) opened(n *node, access uint32, info *winfsp.FSP_FSCTL_FILE_INFO) uintptr {
	const data = windows.FILE_READ_DATA | windows.FILE_WRITE_DATA | windows.FILE_APPEND_DATA | windows.FILE_EXECUTE
	f := &openFile{n: n, h: b.r.open(program(), n, access&data != 0)}
	b.info(n, info)
	b.mu.Lock()
	defer b.mu.Unlock()
	b.last++
	b.files[b.last] = f
	return b.last
}

func (b *binding) GetSecurityByName(_ *winfsp.FileSystemRef, name string, _ winfsp.GetSecurityByNameFlags) (uint32, *windows.SECURITY_DESCRIPTOR, error) {
	if m := markIn(name); m != "" {
		b.r.mark(m)
		return 0, nil, windows.STATUS_OBJECT_NAME_NOT_FOUND
	}
	n, err := b.t.find(name)
	if err != nil {
		return 0, nil, status(err)
	}
	b.t.mu.Lock()
	defer b.t.mu.Unlock()
	return b.attributes(n), b.sd, nil
}

func (b *binding) Open(_ *winfsp.FileSystemRef, name string, _, access uint32, info *winfsp.FSP_FSCTL_FILE_INFO) (uintptr, error) {
	n, err := b.t.find(name)
	if err != nil {
		return 0, status(err)
	}
	return b.opened(n, access, info), nil
}

func (b *binding) Create(_ *winfsp.FileSystemRef, name string, options, access, attributes uint32,
	_ *windows.SECURITY_DESCRIPTOR, _ uint64, info *winfsp.FSP_FSCTL_FILE_INFO) (uintptr, error) {
	n, err := b.t.create(name, options&windows.FILE_DIRECTORY_FILE != 0)
	if err != nil {
		return 0, status(err)
	}
	b.t.mu.Lock()
	n.attrs = attributes & settable
	b.t.mu.Unlock()
	return b.opened(n, access, info), nil
}

func (b *binding) Overwrite(_ *winfsp.FileSystemRef, fc uintptr, attributes uint32, replace bool, _ uint64, info *winfsp.FSP_FSCTL_FILE_INFO) error {
	f := b.file(fc)
	b.t.resize(f.n, 0)
	b.t.mu.Lock()
	if replace {
		f.n.attrs = 0
	}
	f.n.attrs |= attributes & settable
	b.t.mu.Unlock()
	f.h.wrote()
	b.info(f.n, info)
	return nil
}

func (b *binding) Cleanup(_ *winfsp.FileSystemRef, fc uintptr, _ string, flags uint32) {
	const cleanupDelete = 1
	if flags&cleanupDelete != 0 {
		// A folder that has filled since stays, as on NTFS.
		_ = b.t.remove(b.file(fc).n)
	}
}

func (b *binding) Close(_ *winfsp.FileSystemRef, fc uintptr) {
	b.mu.Lock()
	f := b.files[fc]
	delete(b.files, fc)
	b.mu.Unlock()
	if f != nil {
		f.h.close()
		f.dir.Delete()
	}
}

func (b *binding) Read(_ *winfsp.FileSystemRef, fc uintptr, buf []byte, off uint64) (int, error) {
	f := b.file(fc)
	n := b.t.read(f.n, buf, off)
	if n == 0 && len(buf) > 0 {
		return 0, windows.STATUS_END_OF_FILE
	}
	f.h.read(off, n)
	return n, nil
}

func (b *binding) Write(_ *winfsp.FileSystemRef, fc uintptr, buf []byte, off uint64, toEnd, constrained bool, info *winfsp.FSP_FSCTL_FILE_INFO) (int, error) {
	f := b.file(fc)
	b.t.mu.Lock()
	size := uint64(len(f.n.data))
	b.t.mu.Unlock()
	if toEnd {
		off = size
	}
	done := len(buf)
	if constrained {
		buf = buf[:min(uint64(len(buf)), size-min(size, off))]
	}
	if len(buf) > 0 {
		b.t.write(f.n, buf, off)
		f.h.wrote()
	}
	b.info(f.n, info)
	return done, nil
}

func (b *binding) Flush(_ *winfsp.FileSystemRef, fc uintptr, info *winfsp.FSP_FSCTL_FILE_INFO) error {
	if f := b.file(fc); f != nil {
		b.info(f.n, info)
	}
	return nil
}

func (b *binding) GetFileInfo(_ *winfsp.FileSystemRef, fc uintptr, info *winfsp.FSP_FSCTL_FILE_INFO) error {
	b.info(b.file(fc).n, info)
	return nil
}

func (b *binding) SetBasicInfo(_ *winfsp.FileSystemRef, fc uintptr, flags winfsp.SetBasicInfoFlags, attributes uint32,
	created, _, written, _ uint64, info *winfsp.FSP_FSCTL_FILE_INFO) error {
	f := b.file(fc)
	at := func(ticks uint64) time.Time {
		ft := windows.Filetime{LowDateTime: uint32(ticks), HighDateTime: uint32(ticks >> 32)}
		return time.Unix(0, ft.Nanoseconds())
	}
	b.t.mu.Lock()
	if flags&winfsp.SetBasicInfoAttributes != 0 {
		f.n.attrs = attributes & settable
	}
	if flags&winfsp.SetBasicInfoCreationTime != 0 {
		f.n.created = at(created)
	}
	if flags&winfsp.SetBasicInfoLastWriteTime != 0 {
		f.n.written = at(written)
	}
	b.t.mu.Unlock()
	b.info(f.n, info)
	return nil
}

func (b *binding) SetFileSize(_ *winfsp.FileSystemRef, fc uintptr, size uint64, allocation bool, info *winfsp.FSP_FSCTL_FILE_INFO) error {
	f := b.file(fc)
	b.t.mu.Lock()
	now := uint64(len(f.n.data))
	b.t.mu.Unlock()
	if !allocation || size < now {
		b.t.resize(f.n, size)
		f.h.wrote()
	}
	b.info(f.n, info)
	return nil
}

func (b *binding) SetDelete(_ *winfsp.FileSystemRef, fc uintptr, _ string, del bool) error {
	f := b.file(fc)
	if f.n == b.t.root {
		return windows.STATUS_ACCESS_DENIED
	}
	if del && len(b.t.list(f.n)) > 0 {
		return windows.STATUS_DIRECTORY_NOT_EMPTY
	}
	return nil
}

func (b *binding) Rename(_ *winfsp.FileSystemRef, fc uintptr, _, target string, replace bool) error {
	return status(b.t.rename(b.file(fc).n, target, replace))
}

func (b *binding) GetSecurity(*winfsp.FileSystemRef, uintptr) (*windows.SECURITY_DESCRIPTOR, error) {
	return b.sd, nil
}

// SetSecurity accepts and ignores a change, as the client does: Office
// fails to save if it's refused.
func (b *binding) SetSecurity(*winfsp.FileSystemRef, uintptr, windows.SECURITY_INFORMATION, *windows.SECURITY_DESCRIPTOR) error {
	return nil
}

func (b *binding) GetVolumeInfo(_ *winfsp.FileSystemRef, info *winfsp.FSP_FSCTL_VOLUME_INFO) error {
	info.TotalSize = 1 << 40
	info.FreeSize = 1 << 39
	label, err := windows.UTF16FromString("s9")
	if err != nil {
		return err
	}
	info.VolumeLabelLength = uint16(copy(info.VolumeLabel[:], label[:len(label)-1]) * 2)
	return nil
}

func (b *binding) GetOrNewDirBuffer(_ *winfsp.FileSystemRef, fc uintptr) (*winfsp.DirBuffer, error) {
	return &b.file(fc).dir, nil
}

func (b *binding) ReadDirectory(_ *winfsp.FileSystemRef, fc uintptr, _ string, add func(string, *winfsp.FSP_FSCTL_FILE_INFO) (bool, error)) error {
	f := b.file(fc)
	f.h.listed()
	put := func(name string, n *node) (bool, error) {
		var info winfsp.FSP_FSCTL_FILE_INFO
		b.info(n, &info)
		return add(name, &info)
	}
	if f.n != b.t.root {
		if more, err := put(".", f.n); err != nil || !more {
			return err
		}
		if more, err := put("..", f.n.parent); err != nil || !more {
			return err
		}
	}
	for _, c := range b.t.list(f.n) {
		if more, err := put(c.name, c); err != nil || !more {
			return err
		}
	}
	return nil
}
