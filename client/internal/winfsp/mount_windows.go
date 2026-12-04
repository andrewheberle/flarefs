//go:build windows

package winfsp

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"
	"reflect"
	"runtime"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"

	"github.com/winfsp/go-winfsp"
	"golang.org/x/sys/windows"

	"github.com/andrewheberle/flarefs/client/internal/probe"
	"github.com/andrewheberle/flarefs/client/internal/vfs"
)

// Options configures a mount.
type Options struct {
	// Volume is the mount's label.
	Volume string
	// UNCName is the <name> in \\flarefs\<name>; Volume if empty. Two
	// mounts on one machine can't share one.
	UNCName string
	Logger  *slog.Logger
}

// Mount is a mounted Volume.
type Mount struct {
	fs *winfsp.FileSystem
	b  *binding
}

// mounted is the binding the SetDelete callback answers for. go-winfsp
// keeps its file system lookup to itself, so the process mounts one Volume.
var mounted atomic.Pointer[binding]

// errMounted refuses a second mount in one process.
var errMounted = errors.New("a Volume is already mounted by this process")

// New mounts fsys at mountpoint, a drive letter such as X:. Calls are made
// with ctx, which should outlive the mount.
func New(ctx context.Context, mountpoint string, fsys vfs.Classic, opts Options) (*Mount, error) {
	if opts.Logger == nil {
		opts.Logger = slog.New(slog.DiscardHandler)
	}
	if opts.UNCName == "" {
		opts.UNCName = opts.Volume
	}
	sd, err := securityDescriptor()
	if err != nil {
		return nil, err
	}
	b := &binding{core: NewFS(ctx, fsys, opts.Logger), log: opts.Logger, sd: sd, label: opts.Volume,
		dirs: map[uintptr]*winfsp.DirBuffer{}}
	if !mounted.CompareAndSwap(nil, b) {
		return nil, errMounted
	}
	fs, err := winfsp.Mount(b, mountpoint,
		winfsp.CaseSensitive(false),
		winfsp.CasePreserveNames(true),
		winfsp.FileSystemName("FlareFS"),
		winfsp.VolumePrefix(`\flarefs\`+opts.UNCName),
	)
	if err != nil {
		mounted.Store(nil)
		return nil, fmt.Errorf("mounting with WinFsp at %s: %w", mountpoint, err)
	}
	m := &Mount{fs: fs, b: b}
	// The DLL is loaded once Mount returns. Without the Share mode every
	// open would be checked wrongly, so it's no mount.
	if b.opContext, err = operationContextProc(); err != nil {
		m.Unmount()
		return nil, err
	}
	if err := installSetDelete(fs); err != nil {
		opts.Logger.Warn("an application clearing a file's delete-on-close won't be seen; the file is deleted at its last close",
			slog.Any("err", err))
	}
	return m, nil
}

// Unmount stops serving the mount, and lets another be made.
func (m *Mount) Unmount() {
	m.fs.Unmount()
	mounted.CompareAndSwap(m.b, nil)
}

// securityDescriptor is the one every file and folder has: owned by the
// mounting user, with full access for everyone. The server decides who
// can do what; Windows' checks would only get in the way.
func securityDescriptor() (*windows.SECURITY_DESCRIPTOR, error) {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return nil, fmt.Errorf("finding the mounting user: %w", err)
	}
	sid := user.User.Sid.String()
	sd, err := windows.SecurityDescriptorFromString(fmt.Sprintf("O:%sG:%sD:P(A;;FA;;;%s)(A;;FA;;;WD)", sid, sid, sid))
	if err != nil {
		return nil, fmt.Errorf("making the security descriptor: %w", err)
	}
	return sd, nil
}

// createRequest is the start of WinFsp's FSP_FSCTL_TRANSACT_REQ for a
// create, up to the Share mode: go-winfsp's Open and Create don't pass it.
type createRequest struct {
	Version, Size      uint16
	Kind               uint32
	Hint               uint64
	CreateOptions      uint32
	FileAttributes     uint32
	SecurityDescriptor [2]uint16
	// The padding C puts before AllocationSize, written out so 32-bit
	// builds lay it out the same.
	_              uint32
	AllocationSize uint64
	AccessToken    uint64
	DesiredAccess  uint32
	GrantedAccess  uint32
	ShareAccess    uint32
}

// operationContext is WinFsp's FSP_FILE_SYSTEM_OPERATION_CONTEXT.
type operationContext struct {
	Request  *createRequest
	Response uintptr
}

// createKind is FspFsctlTransactCreateKind.
const createKind = 1

// operationContextProc finds FspFileSystemGetOperationContext, which gives
// the request a callback is answering.
func operationContextProc() (*windows.LazyProc, error) {
	dir, err := winfsp.BinPath()
	if err != nil {
		return nil, fmt.Errorf("finding WinFsp: %w", err)
	}
	names := map[string]string{"amd64": "winfsp-x64.dll", "arm64": "winfsp-a64.dll", "386": "winfsp-x86.dll"}
	name, ok := names[runtime.GOARCH]
	if !ok {
		return nil, fmt.Errorf("WinFsp doesn't run on %s", runtime.GOARCH)
	}
	proc := windows.NewLazyDLL(filepath.Join(dir, name)).NewProc("FspFileSystemGetOperationContext")
	if err := proc.Find(); err != nil {
		return nil, fmt.Errorf("finding WinFsp's operation context: %w", err)
	}
	return proc, nil
}

// errNoShare is an open whose Share mode can't be read.
var errNoShare = windows.STATUS_INTERNAL_ERROR

// share returns the Share mode of the create being answered.
func (b *binding) share() (uint32, error) {
	r, _, _ := b.opContext.Call()
	// r points to WinFsp's operation context, in C memory; converting
	// through a pointer keeps vet's unsafeptr check satisfied.
	oc := *(**operationContext)(unsafe.Pointer(&r))
	if oc == nil || oc.Request == nil || oc.Request.Kind != createKind {
		b.log.Error("no create request to read the Share mode from")
		return 0, errNoShare
	}
	return oc.Request.ShareAccess, nil
}

// installSetDelete puts the SetDelete callback in the table WinFsp calls.
// go-winfsp offers only CanDelete, which WinFsp calls to mark a file but
// not to clear the mark; WinFsp prefers SetDelete when it's there.
func installSetDelete(fs *winfsp.FileSystem) error {
	fsp, err := fileSystemOf(fs)
	if err != nil {
		return err
	}
	if fsp == nil || fsp.Interface == nil {
		return errors.New("go-winfsp's file system isn't mounted")
	}
	atomic.StoreUintptr(&fsp.Interface.SetDelete, setDeleteCallback)
	return nil
}

// fileSystemOf finds the FSP_FILE_SYSTEM inside go-winfsp's FileSystem,
// which go-winfsp doesn't export, checking its type so that a go-winfsp
// that moves it is caught rather than misread.
func fileSystemOf(fs *winfsp.FileSystem) (*winfsp.FSP_FILE_SYSTEM, error) {
	v := reflect.ValueOf(fs).Elem().FieldByName("fileSystem")
	if !v.IsValid() || v.Type() != reflect.TypeFor[*winfsp.FSP_FILE_SYSTEM]() {
		return nil, errors.New("go-winfsp's FileSystem has no fileSystem field of type *FSP_FILE_SYSTEM")
	}
	return (*winfsp.FSP_FILE_SYSTEM)(v.UnsafePointer()), nil
}

// setDeleteCallback is WinFsp's SetDelete(FileSystem, FileContext,
// FileName, DeleteFile).
var setDeleteCallback = syscall.NewCallbackCDecl(func(_, fileContext, _, deleteFile uintptr) uintptr {
	b := mounted.Load()
	if b == nil {
		return uintptr(windows.STATUS_DEVICE_OFF_LINE)
	}
	// DeleteFile is a BOOLEAN: only its low byte is set.
	return uintptr(Status(b.core.SetDelete(fileContext, uint8(deleteFile) != 0)))
})

// binding implements go-winfsp's behaviours over an FS.
type binding struct {
	core      *FS
	log       *slog.Logger
	sd        *windows.SECURITY_DESCRIPTOR
	label     string
	opContext *windows.LazyProc

	dmu  sync.Mutex
	dirs map[uintptr]*winfsp.DirBuffer
}

// ntErr returns err as the NTSTATUS go-winfsp answers with.
func ntErr(err error) error {
	if err == nil {
		return nil
	}
	return windows.NTStatus(Status(err))
}

// fill copies info into WinFsp's file info, which may be nil.
func fill(dst *winfsp.FSP_FSCTL_FILE_INFO, info Info) {
	if dst == nil {
		return
	}
	*dst = winfsp.FSP_FSCTL_FILE_INFO{
		FileAttributes: info.Attributes,
		AllocationSize: info.AllocationSize,
		FileSize:       info.FileSize,
		CreationTime:   info.CreationTime,
		LastAccessTime: info.LastAccessTime,
		LastWriteTime:  info.LastWriteTime,
		ChangeTime:     info.ChangeTime,
		IndexNumber:    info.IndexNumber,
	}
}

func (b *binding) Open(_ *winfsp.FileSystemRef, name string, createOptions, grantedAccess uint32, info *winfsp.FSP_FSCTL_FILE_INFO) (uintptr, error) {
	defer probe.Since("winfsp Open", time.Now())
	share, err := b.share()
	if err != nil {
		return 0, err
	}
	fc, i, err := b.core.Open(name, createOptions, grantedAccess, share)
	fill(info, i)
	return fc, ntErr(err)
}

func (b *binding) Create(_ *winfsp.FileSystemRef, name string, createOptions, grantedAccess, attributes uint32,
	_ *windows.SECURITY_DESCRIPTOR, _ uint64, info *winfsp.FSP_FSCTL_FILE_INFO) (uintptr, error) {
	defer probe.Since("winfsp Create", time.Now())
	share, err := b.share()
	if err != nil {
		return 0, err
	}
	fc, i, err := b.core.Create(name, createOptions, grantedAccess, attributes, share)
	fill(info, i)
	return fc, ntErr(err)
}

func (b *binding) Close(_ *winfsp.FileSystemRef, fc uintptr) {
	defer probe.Since("winfsp Close", time.Now())
	b.core.Close(fc)
	b.dmu.Lock()
	buf := b.dirs[fc]
	delete(b.dirs, fc)
	b.dmu.Unlock()
	if buf != nil {
		buf.Delete()
	}
}

func (b *binding) Overwrite(_ *winfsp.FileSystemRef, fc uintptr, attributes uint32, replace bool, _ uint64, info *winfsp.FSP_FSCTL_FILE_INFO) error {
	defer probe.Since("winfsp Overwrite", time.Now())
	i, err := b.core.Overwrite(fc, attributes, replace)
	fill(info, i)
	return ntErr(err)
}

func (b *binding) Cleanup(_ *winfsp.FileSystemRef, fc uintptr, name string, flags uint32) {
	defer probe.Since("winfsp Cleanup", time.Now())
	b.core.Cleanup(fc, name, flags)
}

func (b *binding) Read(_ *winfsp.FileSystemRef, fc uintptr, buf []byte, off uint64) (int, error) {
	defer probe.Since("winfsp Read", time.Now())
	n, err := b.core.Read(fc, buf, off)
	return n, ntErr(err)
}

func (b *binding) Write(_ *winfsp.FileSystemRef, fc uintptr, buf []byte, off uint64, toEnd, constrained bool, info *winfsp.FSP_FSCTL_FILE_INFO) (int, error) {
	defer probe.Since("winfsp Write", time.Now())
	n, i, err := b.core.Write(fc, buf, off, toEnd, constrained)
	fill(info, i)
	return n, ntErr(err)
}

func (b *binding) Flush(_ *winfsp.FileSystemRef, fc uintptr, info *winfsp.FSP_FSCTL_FILE_INFO) error {
	defer probe.Since("winfsp Flush", time.Now())
	i, err := b.core.Flush(fc)
	if fc != 0 {
		fill(info, i)
	}
	return ntErr(err)
}

func (b *binding) GetFileInfo(_ *winfsp.FileSystemRef, fc uintptr, info *winfsp.FSP_FSCTL_FILE_INFO) error {
	defer probe.Since("winfsp GetFileInfo", time.Now())
	i, err := b.core.GetFileInfo(fc)
	fill(info, i)
	return ntErr(err)
}

func (b *binding) SetBasicInfo(_ *winfsp.FileSystemRef, fc uintptr, flags winfsp.SetBasicInfoFlags, attributes uint32,
	created, _, written, changed uint64, info *winfsp.FSP_FSCTL_FILE_INFO) error {
	defer probe.Since("winfsp SetBasicInfo", time.Now())
	var attrs *uint32
	if flags&winfsp.SetBasicInfoAttributes != 0 {
		attrs = &attributes
	}
	i, err := b.core.SetBasicInfo(fc, attrs, created, written, changed)
	fill(info, i)
	return ntErr(err)
}

func (b *binding) SetFileSize(_ *winfsp.FileSystemRef, fc uintptr, size uint64, allocation bool, info *winfsp.FSP_FSCTL_FILE_INFO) error {
	defer probe.Since("winfsp SetFileSize", time.Now())
	i, err := b.core.SetFileSize(fc, size, allocation)
	fill(info, i)
	return ntErr(err)
}

// CanDelete is WinFsp's fallback when SetDelete couldn't be installed.
func (b *binding) CanDelete(_ *winfsp.FileSystemRef, fc uintptr, _ string) error {
	defer probe.Since("winfsp CanDelete", time.Now())
	return ntErr(b.core.SetDelete(fc, true))
}

func (b *binding) Rename(_ *winfsp.FileSystemRef, fc uintptr, _, target string, replace bool) error {
	defer probe.Since("winfsp Rename", time.Now())
	return ntErr(b.core.Rename(fc, target, replace))
}

func (b *binding) GetSecurityByName(_ *winfsp.FileSystemRef, name string, _ winfsp.GetSecurityByNameFlags) (uint32, *windows.SECURITY_DESCRIPTOR, error) {
	defer probe.Since("winfsp GetSecurityByName", time.Now())
	attrs, err := b.core.SecurityByName(name)
	return attrs, b.sd, ntErr(err)
}

func (b *binding) GetSecurity(_ *winfsp.FileSystemRef, fc uintptr) (*windows.SECURITY_DESCRIPTOR, error) {
	defer probe.Since("winfsp GetSecurity", time.Now())
	if _, err := b.core.GetFileInfo(fc); err != nil {
		return nil, ntErr(err)
	}
	return b.sd, nil
}

// SetSecurity accepts a change and ignores it: every file keeps the one
// descriptor. Refusing breaks applications, Office among them, that copy a
// document's security onto the file they save (spike S3).
func (b *binding) SetSecurity(_ *winfsp.FileSystemRef, fc uintptr, _ windows.SECURITY_INFORMATION, _ *windows.SECURITY_DESCRIPTOR) error {
	defer probe.Since("winfsp SetSecurity", time.Now())
	_, err := b.core.GetFileInfo(fc)
	return ntErr(err)
}

func (b *binding) GetVolumeInfo(_ *winfsp.FileSystemRef, info *winfsp.FSP_FSCTL_VOLUME_INFO) error {
	defer probe.Since("winfsp GetVolumeInfo", time.Now())
	// The Volume has no fixed size: report plenty of room.
	info.TotalSize = 1 << 50
	info.FreeSize = 1 << 49
	label, err := windows.UTF16FromString(b.label)
	if err != nil {
		return ntErr(err)
	}
	label = label[:len(label)-1]
	n := copy(info.VolumeLabel[:], label)
	info.VolumeLabelLength = uint16(n * 2)
	return nil
}

func (b *binding) GetOrNewDirBuffer(_ *winfsp.FileSystemRef, fc uintptr) (*winfsp.DirBuffer, error) {
	b.dmu.Lock()
	defer b.dmu.Unlock()
	buf, ok := b.dirs[fc]
	if !ok {
		buf = &winfsp.DirBuffer{}
		b.dirs[fc] = buf
	}
	return buf, nil
}

func (b *binding) ReadDirectory(_ *winfsp.FileSystemRef, fc uintptr, _ string, add func(string, *winfsp.FSP_FSCTL_FILE_INFO) (bool, error)) error {
	defer probe.Since("winfsp ReadDirectory", time.Now())
	entries, err := b.core.ReadDir(fc)
	if err != nil {
		return ntErr(err)
	}
	for _, e := range entries {
		var info winfsp.FSP_FSCTL_FILE_INFO
		fill(&info, e.Info)
		more, err := add(e.Name, &info)
		if err != nil {
			return ntErr(err)
		}
		if !more {
			break
		}
	}
	return nil
}
