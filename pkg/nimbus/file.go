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
	filename := gopath.Base(path)
	dirname := gopath.Dir(path)
	manager, err := self.registry.Get(dirname)
	if err != nil {
		return FuseErrNotFound, FuseNoHandle
	}

	file, found := manager.Has(filename)
	if !found {
		return FuseErrNotFound, FuseNoHandle
	}

	if file.IsDir() {
		return FuseErrIsDir, FuseNoHandle
	}

	switch mode := flags & FuseOpenAccessMode; mode {
	case fuse.O_RDONLY:
		fh, err = self.fha.Allocate(path, locker.LockModeRead, chunked.NewFile(file, self.store))
	case fuse.O_WRONLY:
		f, err := chunked.NewFile(file, self.store).Writable()
		if err != nil {
			return FuseErrIO, FuseNoHandle
		}
		fh, err = self.fha.Allocate(path, locker.LockModeWrite, f)
	case fuse.O_RDWR:
		f, err := chunked.NewFile(file, self.store).Writable()
		if err != nil {
			return FuseErrIO, FuseNoHandle
		}
		fh, err = self.fha.Allocate(path, locker.LockModeReadWrite, f)
	default:
		return FuseErrNotImplemented, FuseNoHandle
	}

	if err != nil {
		return FuseErrIO, FuseNoHandle
	}

	return 0, fh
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

	parentpath := gopath.Dir(path)
	parent, err := self.registry.Get(parentpath)
	if err != nil {
		logger.Debug("parent path not found")
		return FuseErrNotFound, FuseNoHandle
	}

	filepath := gopath.Base(path)
	file, found := parent.Has(filepath)
	if found {
		if (flags & fuse.O_EXCL) != 0 {
			logger.Debug("file already exists and O_EXCL was set")

			return FuseErrExists, FuseNoHandle
		}
	}

	f, err := chunked.NewFile(file, self.store).Writable()
	if err != nil {
		logger.Debug("could not allocate writable file", "error", err)

		return FuseErrIO, FuseNoHandle
	}

	fh, err = self.fha.Allocate(path, locker.LockModeReadWrite, f)
	if err != nil {
		logger.Debug("could not allocate file handle", "error", err)

		return FuseErrResourceUnavailable, FuseNoHandle
	}

	logger.Debug("file created", "fh", fh)
	return FuseOK, fh
}

func (self *FS) Truncate(path string, size int64, fh uint64) int {
	logger := self.logger.With("op", "Truncate", "path", path)
	logger.Debug("not implemented")
	return FuseErrNotImplemented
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
