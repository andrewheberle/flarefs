//go:build windows

package winfsp

import (
	"cmp"
	"context"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/winfsp/go-winfsp"
	"golang.org/x/sys/windows"

	"github.com/andrewheberle/flarefs/client/internal/tracing"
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
	// Observer, if set, is told how long each callback took.
	Observer Observer
	// FileInfoTimeout is how long WinFsp's kernel driver may cache a
	// file's or folder's metadata, folder listings and security: 0 for
	// DefaultFileInfoTimeout, and at most MaxFileInfoTimeout.
	FileInfoTimeout time.Duration
}

// DefaultFileInfoTimeout is how long WinFsp may cache metadata by default:
// the second the Linux client lets the kernel cache names and attributes.
// The change notifications sent for other Sessions' changes drop what's
// cached sooner.
const DefaultFileInfoTimeout = time.Second

// MaxFileInfoTimeout is the longest FileInfoTimeout. The timeout must stay
// finite, as WinFsp caches file data, which the client doesn't support,
// when it's infinite.
const MaxFileInfoTimeout = 24 * time.Hour

// promptWait is how long a prompt for a file's Close waits for a rename in
// progress. The next prompt makes up for one that's given up on.
const promptWait = 500 * time.Millisecond

// Mount is a mounted Volume.
type Mount struct {
	fs       *winfsp.FileSystem
	b        *binding
	notifier *Notifier
}

// New mounts fsys at mountpoint, a drive letter such as X:. Calls are made
// with ctx, which should outlive the mount.
func New(ctx context.Context, mountpoint string, fsys vfs.Classic, opts Options) (*Mount, error) {
	if opts.Logger == nil {
		opts.Logger = slog.New(slog.DiscardHandler)
	}
	if opts.UNCName == "" {
		opts.UNCName = opts.Volume
	}
	if opts.FileInfoTimeout < 0 || opts.FileInfoTimeout > MaxFileInfoTimeout {
		return nil, fmt.Errorf("file info timeout %v must be between 0 and %v", opts.FileInfoTimeout, MaxFileInfoTimeout)
	}
	sd, err := securityDescriptor()
	if err != nil {
		return nil, err
	}
	b := &binding{core: NewFS(ctx, fsys, opts.Logger, opts.Observer), log: opts.Logger, sd: sd, label: opts.Volume,
		dirs: map[uintptr]*winfsp.DirBuffer{}}
	fs, err := winfsp.Mount(b, mountpoint,
		winfsp.CaseSensitive(false),
		winfsp.CasePreserveNames(true),
		winfsp.FileSystemName("FlareFS"),
		winfsp.VolumePrefix(`\flarefs\`+opts.UNCName),
		winfsp.FileInfoTimeout(cmp.Or(opts.FileInfoTimeout, DefaultFileInfoTimeout)),
	)
	if err != nil {
		return nil, fmt.Errorf("mounting with WinFsp at %s: %w", mountpoint, err)
	}
	m := &Mount{fs: fs, b: b}
	b.core.promptWith(func(ns []Notification) error { return m.notifyWithin(ns, promptWait) })
	m.notifier = NewNotifier(ctx, fsys, m.notify, opts.Logger)
	return m, nil
}

// Observer is told of the changes other Sessions make, and reports them
// to Windows. It doesn't block.
func (m *Mount) Observer() vfs.ChangeObserver { return m.notifier }

// Stats returns the mount's counts.
func (m *Mount) Stats() Stats { return m.b.core.Stats() }

// notify reports changes to Windows: watchers of their folders are told,
// and WinFsp drops what it cached of them. While a rename is in progress,
// WinFsp retries for up to 5 s.
func (m *Mount) notify(ns []Notification) error { return m.notifyWithin(ns, 5*time.Second) }

// notifyWithin is notify, retrying for up to wait.
func (m *Mount) notifyWithin(ns []Notification, wait time.Duration) error {
	if err := m.fs.NotifyBegin(wait); err != nil {
		return fmt.Errorf("beginning change notifications: %w", err)
	}
	infos := make([]winfsp.NotifyInfo, len(ns))
	for i, n := range ns {
		infos[i] = winfsp.NotifyInfo{FileName: n.Path, Filter: n.Filter, Action: n.Action}
	}
	err := m.fs.Notify(infos...)
	if endErr := m.fs.NotifyEnd(); err == nil && endErr != nil {
		err = endErr
	}
	if err != nil {
		return fmt.Errorf("sending change notifications: %w", err)
	}
	for _, n := range ns {
		m.b.log.Debug("sent a change notification", tracing.LogName("path", n.Path),
			slog.Uint64("action", uint64(n.Action)), slog.Uint64("filter", uint64(n.Filter)))
	}
	return nil
}

// Unmount stops serving the mount, and lets another be made. Files a view
// was written through are saved first, if nothing maps them any more.
func (m *Mount) Unmount() {
	m.b.core.finishLingering()
	if m.notifier != nil {
		m.notifier.Close()
	}
	m.fs.Unmount()
}

// securityDescriptor is the one every file and folder has: owned by the
// mounting user, with full access for that user, SYSTEM and
// Administrators, and none for anyone else. The UNC path is machine-wide
// while a mount runs, so this is what keeps the machine's other accounts
// out of the files, which they would reach with the mounting user's
// Session (ADR 0032). Within that, the server decides who can do what.
func securityDescriptor() (*windows.SECURITY_DESCRIPTOR, error) {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return nil, fmt.Errorf("finding the mounting user: %w", err)
	}
	sid := user.User.Sid.String()
	sd, err := windows.SecurityDescriptorFromString(fmt.Sprintf("O:%sG:%sD:P(A;;FA;;;%s)(A;;FA;;;SY)(A;;FA;;;BA)", sid, sid, sid))
	if err != nil {
		return nil, fmt.Errorf("making the security descriptor: %w", err)
	}
	return sd, nil
}

// errNoShare is an open whose Share mode can't be read.
var errNoShare = windows.STATUS_INTERNAL_ERROR

// share returns the Share mode of the create or open being answered.
func (b *binding) share(ref *winfsp.FileSystemRef) (uint32, error) {
	req, ok := ref.CreateRequest()
	if !ok {
		b.log.Error("no create request to read the Share mode from")
		return 0, errNoShare
	}
	return req.ShareAccess, nil
}

// binding implements go-winfsp's behaviours over an FS.
type binding struct {
	core  *FS
	log   *slog.Logger
	sd    *windows.SECURITY_DESCRIPTOR
	label string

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

func (b *binding) Open(ref *winfsp.FileSystemRef, name string, createOptions, grantedAccess uint32, info *winfsp.FSP_FSCTL_FILE_INFO) (uintptr, error) {
	share, err := b.share(ref)
	if err != nil {
		return 0, err
	}
	fc, i, err := b.core.Open(name, createOptions, grantedAccess, share)
	fill(info, i)
	if err == nil {
		b.normalize(fc, name, info)
	}
	return fc, ntErr(err)
}

// normalize reports the open file's path with its names as stored, when
// it matches name in all but case, so WinFsp keeps that case rather than
// upper-casing it, and change notifications match it.
func (b *binding) normalize(fc uintptr, name string, info *winfsp.FSP_FSCTL_FILE_INFO) {
	stored, ok := b.core.NormalizedName(fc, name)
	if !ok || info == nil {
		return
	}
	if !winfsp.GetOpenFileInfo(info).SetNormalizedName(stored) {
		b.log.Debug("the normalized name doesn't fit WinFsp's buffer", tracing.LogName("name", stored))
	}
}

func (b *binding) Create(ref *winfsp.FileSystemRef, name string, createOptions, grantedAccess, attributes uint32,
	_ *windows.SECURITY_DESCRIPTOR, allocationSize uint64, info *winfsp.FSP_FSCTL_FILE_INFO) (uintptr, error) {
	share, err := b.share(ref)
	if err != nil {
		return 0, err
	}
	fc, i, err := b.core.Create(name, createOptions, grantedAccess, attributes, share, allocationSize)
	fill(info, i)
	if err == nil {
		b.normalize(fc, name, info)
	}
	return fc, ntErr(err)
}

func (b *binding) Close(_ *winfsp.FileSystemRef, fc uintptr) {
	b.core.Close(fc)
	b.dmu.Lock()
	buf := b.dirs[fc]
	delete(b.dirs, fc)
	b.dmu.Unlock()
	if buf != nil {
		buf.Delete()
	}
}

func (b *binding) Overwrite(_ *winfsp.FileSystemRef, fc uintptr, attributes uint32, replace bool, allocationSize uint64, info *winfsp.FSP_FSCTL_FILE_INFO) error {
	i, err := b.core.Overwrite(fc, attributes, replace, allocationSize)
	fill(info, i)
	return ntErr(err)
}

func (b *binding) Cleanup(_ *winfsp.FileSystemRef, fc uintptr, name string, flags uint32) {
	b.core.Cleanup(fc, name, flags)
}

func (b *binding) Read(_ *winfsp.FileSystemRef, fc uintptr, buf []byte, off uint64) (int, error) {
	n, err := b.core.Read(fc, buf, off)
	return n, ntErr(err)
}

func (b *binding) Write(_ *winfsp.FileSystemRef, fc uintptr, buf []byte, off uint64, toEnd, constrained bool, info *winfsp.FSP_FSCTL_FILE_INFO) (int, error) {
	n, i, err := b.core.Write(fc, buf, off, toEnd, constrained)
	fill(info, i)
	return n, ntErr(err)
}

func (b *binding) Flush(_ *winfsp.FileSystemRef, fc uintptr, info *winfsp.FSP_FSCTL_FILE_INFO) error {
	i, err := b.core.Flush(fc)
	if fc != 0 {
		fill(info, i)
	}
	return ntErr(err)
}

func (b *binding) GetFileInfo(_ *winfsp.FileSystemRef, fc uintptr, info *winfsp.FSP_FSCTL_FILE_INFO) error {
	i, err := b.core.GetFileInfo(fc)
	fill(info, i)
	return ntErr(err)
}

func (b *binding) SetBasicInfo(_ *winfsp.FileSystemRef, fc uintptr, flags winfsp.SetBasicInfoFlags, attributes uint32,
	created, _, written, changed uint64, info *winfsp.FSP_FSCTL_FILE_INFO) error {
	var attrs *uint32
	if flags&winfsp.SetBasicInfoAttributes != 0 {
		attrs = &attributes
	}
	i, err := b.core.SetBasicInfo(fc, attrs, created, written, changed)
	fill(info, i)
	return ntErr(err)
}

func (b *binding) SetFileSize(_ *winfsp.FileSystemRef, fc uintptr, size uint64, allocation bool, info *winfsp.FSP_FSCTL_FILE_INFO) error {
	i, err := b.core.SetFileSize(fc, size, allocation)
	fill(info, i)
	return ntErr(err)
}

// SetDelete implements winfsp.BehaviourSetDelete. WinFsp reports clearing
// a file's delete flag as well as setting it, and the server keeps the flag
// as Delete pending for every Session.
func (b *binding) SetDelete(_ *winfsp.FileSystemRef, fc uintptr, _ string, deleteFile bool) error {
	return ntErr(b.core.SetDelete(fc, deleteFile))
}

func (b *binding) Rename(_ *winfsp.FileSystemRef, fc uintptr, _, target string, replace bool) error {
	return ntErr(b.core.Rename(fc, target, replace))
}

func (b *binding) GetSecurityByName(_ *winfsp.FileSystemRef, name string, _ winfsp.GetSecurityByNameFlags) (uint32, *windows.SECURITY_DESCRIPTOR, error) {
	attrs, err := b.core.SecurityByName(name)
	return attrs, b.sd, ntErr(err)
}

func (b *binding) GetSecurity(_ *winfsp.FileSystemRef, fc uintptr) (*windows.SECURITY_DESCRIPTOR, error) {
	if _, err := b.core.GetFileInfo(fc); err != nil {
		return nil, ntErr(err)
	}
	return b.sd, nil
}

// SetSecurity accepts a change and ignores it: every file keeps the one
// descriptor. Refusing breaks applications, Office among them, that copy a
// document's security onto the file they save (spike S3).
func (b *binding) SetSecurity(_ *winfsp.FileSystemRef, fc uintptr, _ windows.SECURITY_INFORMATION, _ *windows.SECURITY_DESCRIPTOR) error {
	_, err := b.core.GetFileInfo(fc)
	return ntErr(err)
}

func (b *binding) GetVolumeInfo(_ *winfsp.FileSystemRef, info *winfsp.FSP_FSCTL_VOLUME_INFO) error {
	space := b.core.Space()
	info.TotalSize = space.Total
	info.FreeSize = space.Free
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
