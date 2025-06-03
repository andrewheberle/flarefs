package nimbus

import (
	"errors"
	"io"
	gopath "path"

	"github.com/andrewheberle/flarefs/pkg/chunked"
	"github.com/andrewheberle/flarefs/pkg/locker"
	"github.com/winfsp/cgofuse/fuse"
)

func (self *FS) Open(path string, flags int) (errc int, fh uint64) {
	logger := self.logger.With("op", "Open", "path", path, "handles", self.fha.Count())
	filename := gopath.Base(path)
	dirname := gopath.Dir(path)
	manager, err := self.registry.Get(dirname)
	if err != nil {
		logger.Debug("parent directory not found", "error", err)
		return FuseErrNotFound, FuseNoHandle
	}

	for _, child := range manager.Children() {
		if filename == child.Name() && !child.IsDir {
			// file exists
			var fh uint64
			var err error

			switch mode := flags & fuse.O_ACCMODE; mode {
			case fuse.O_RDONLY:
				logger = logger.With("lock", locker.LockModeRead)
				fh, err = self.fha.Allocate(path, locker.LockModeRead, chunked.NewFile(child, self.store))
			case fuse.O_WRONLY:
				logger = logger.With("lock", locker.LockModeWrite)
				f, err := chunked.NewFile(child, self.store).Writable()
				if err != nil {
					logger.Debug("could not create writable file", "error", err)
					return -fuse.EIO, FuseNoHandle
				}
				fh, err = self.fha.Allocate(path, locker.LockModeWrite, f)
			case fuse.O_RDWR:
				logger = logger.With("lock", locker.LockModeReadWrite)
				f, err := chunked.NewFile(child, self.store).Writable()
				if err != nil {
					logger.Debug("could not create writable file", "error", err)
					return -fuse.EIO, FuseNoHandle
				}
				fh, err = self.fha.Allocate(path, locker.LockModeReadWrite, f)
			default:
				logger.Debug("invalid open mode", "mode", mode)
				return -fuse.ENOSYS, FuseNoHandle
			}

			if err != nil {
				logger.Debug("could not allocate file handle", "error", err)
				return -fuse.EIO, FuseNoHandle
			}

			logger.Debug("file opened", "fh", fh)
			return 0, fh
		}
	}

	logger.Debug("file not found")
	return FuseErrNotFound, FuseNoHandle
}

func (self *FS) Read(path string, buff []byte, off int64, fh uint64) (n int) {
	logger := self.logger.With("op", "Read", "path", path, "fh", fh, "off", off)

	// check that file handle is valid and is for this file
	handle := self.fha.Get(fh)
	if handle == nil || handle.Path != path {
		logger.Debug("file handle not found or invalid")
		return 0
	}

	n, err := handle.File.ReadAt(buff, off)
	if err != nil && !errors.Is(err, io.EOF) {
		logger.Debug("a problem occurred", "error", err, "n", n)
		return n
	}

	logger.Debug("completed ok", "n", n)
	return n
}

func (self *FS) Write(path string, buff []byte, off int64, fh uint64) (n int) {
	logger := self.logger.With("op", "Write", "path", path, "fh", fh, "off", off)

	// check that file handle is valid and is for this file
	handle := self.fha.Get(fh)
	if handle == nil || handle.Path != path {
		logger.Debug("file handle not found or invalid")
		return 0
	}

	n, err := handle.File.WriteAt(buff, off)
	if err != nil {
		logger.Debug("a problem occurred", "error", err, "n", n)
		return n
	}

	logger.Debug("completed ok", "n", n)
	return n
}

func (self *FS) Create(path string, flags int, mode uint32) (errc int, fh uint64) {
	logger := self.logger.With("op", "Create", "path", path)
	logger.Debug("not implemented")
	return -fuse.ENOSYS, FuseNoHandle
}

func (self *FS) Truncate(path string, size int64, fh uint64) int {
	logger := self.logger.With("op", "Truncate", "path", path)
	logger.Debug("not implemented")
	return -fuse.ENOSYS
}

func (self *FS) Release(path string, fh uint64) (errc int) {
	logger := self.logger.With("op", "Release", "path", path, "fh", fh)

	if self.fha.Release(fh) {
		logger.Debug("released ok")

		return FuseOK
	}

	logger.Debug("bad or invalid file handle")
	return FuseErrBadFileHandle
}
