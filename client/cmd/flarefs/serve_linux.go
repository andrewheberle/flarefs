package main

import (
	"context"
	"log/slog"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/andrewheberle/flarefs/client/internal/buildinfo"
	"github.com/andrewheberle/flarefs/client/internal/gofuse"
	"github.com/andrewheberle/flarefs/client/internal/logattr"
	"github.com/andrewheberle/flarefs/client/internal/volume"
	"golang.org/x/sys/unix"
)

// serve mounts the Volume with go-fuse, and unmounts it when ctx ends, or once
// its files are closed.
func serve(ctx context.Context, cfg mountConfig, fsys *volume.Volume, logger *slog.Logger, obs opObserver) error {
	m, err := gofuse.New(cfg.mountpoint, fsys, gofuse.Options{
		UID:      uint32(os.Getuid()),
		GID:      uint32(os.Getgid()),
		FsName:   "flarefs:" + cfg.volume,
		Logger:   logger,
		Observer: obs,
	})
	if err != nil {
		return err
	}
	fsys.SetInvalidator(m.Invalidator())
	logger.Info("mounted", append([]any{logattr.Local("mountpoint", cfg.mountpoint), slog.String("version", buildinfo.Get().Version)},
		cfg.deviceAttrs()...)...)

	ours := mountCheck(cfg.mountpoint)
	unmounted := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			unmountOnceUnused(m.Unmount, ours, unmounted, logger, cfg.mountpoint)
		case <-unmounted:
		}
	}()
	m.Wait()
	close(unmounted)
	logger.Info("unmounted", logattr.Local("mountpoint", cfg.mountpoint))
	return nil
}

// unmountRetryInterval is how long after a failed unmount the next is tried.
const unmountRetryInterval = 2 * time.Second

// unmountOnceUnused unmounts the Volume with unmount, trying again while files
// on it are in use, until the mount has ended, which closes unmounted. It
// leaves the folder alone while ours says it doesn't have the mount.
func unmountOnceUnused(unmount func() error, ours func() bool, unmounted <-chan struct{}, logger *slog.Logger, mountpoint string) {
	for warned := false; ; {
		if ours() {
			err := unmount()
			if err == nil {
				return
			}
			if !warned {
				warned = true
				// fusermount's error text holds the folder's path.
				logger.Warn("can't unmount while files are in use: will unmount once they're closed",
					logattr.Local("mountpoint", mountpoint), logattr.Local("err", err))
			}
		}
		select {
		case <-unmounted:
			return
		case <-time.After(unmountRetryInterval):
		}
	}
}

// mountCheck returns a function that reports whether the mount now on
// mountpoint is still the one there. One detached with fusermount3 -u -z goes
// on until its files are closed, and the folder may have another mount by
// then, which isn't this one's to unmount.
func mountCheck(mountpoint string) (ours func() bool) {
	was, known := mountID(mountpoint)
	return func() bool {
		now, ok := mountID(mountpoint)
		return !known || !ok || now == was
	}
}

// mountID returns the kernel's ID of the mount on path, without a call to its
// file system. ok is false if there's no telling, such as for a path that
// can't be looked at.
func mountID(path string) (id uint64, ok bool) {
	var st unix.Statx_t
	err := unix.Statx(unix.AT_FDCWD, path, unix.AT_STATX_DONT_SYNC|unix.AT_NO_AUTOMOUNT, unix.STATX_MNT_ID, &st)
	if err == nil && st.Mask&unix.STATX_MNT_ID != 0 {
		return st.Mnt_id, true
	}
	return mountIDFromProc(path)
}

// mountIDFromProc is mountID for a kernel whose statx doesn't give the ID, as
// before Linux 5.8. /proc gives the same one for an open file.
func mountIDFromProc(path string) (id uint64, ok bool) {
	// O_PATH opens the path alone, without the file system being asked.
	fd, err := unix.Open(path, unix.O_PATH|unix.O_CLOEXEC, 0)
	if err != nil {
		return 0, false
	}
	// Closed before an unmount, which it would hold up.
	defer func() { _ = unix.Close(fd) }()
	info, err := os.ReadFile("/proc/self/fdinfo/" + strconv.Itoa(fd))
	if err != nil {
		return 0, false
	}
	for line := range strings.Lines(string(info)) {
		if value, found := strings.CutPrefix(line, "mnt_id:"); found {
			id, err := strconv.ParseUint(strings.TrimSpace(value), 10, 64)
			return id, err == nil
		}
	}
	return 0, false
}
