package nimbus

import (
	"errors"

	"github.com/andrewheberle/flarefs/pkg/locker"
	"github.com/andrewheberle/flarefs/pkg/nimbus/registry"
	"github.com/winfsp/cgofuse/fuse"
)

func (self *FS) Opendir(path string) (errc int, fh uint64) {
	logger := self.logger.With("op", "Opendir", "path", path, "handles", self.fha.Count())

	// handle root
	if path == "/" {
		fh, err := self.fha.Allocate(path, locker.LockModeDir, nil)
		if err != nil {
			logger.Debug("file handle not allocated", "err", err)
			return FuseErrNotFound, FuseNoHandle
		}

		logger.Debug("opened ok", "fh", fh)
		return FuseOK, fh
	}

	_, err := self.registry.Get(path)
	if err != nil {
		logger.Debug("path not found", "fh", fh)
		return FuseErrNotFound, FuseNoHandle
	}

	fh, err = self.fha.Allocate(path, locker.LockModeDir, nil)
	if err != nil {
		logger.Debug("file handle not allocated", "err", err)
		return FuseErrNotFound, FuseNoHandle
	}

	logger.Debug("opened ok", "fh", fh)
	return FuseOK, fh
}

func (self *FS) Readdir(path string, fill func(name string, stat *fuse.Stat_t, off int64) bool, off int64, fh uint64) (errc int) {
	logger := self.logger.With("op", "Readdir", "path", path, "off", off, "fh", fh)

	manager, err := self.registry.Get(path)
	if err != nil {
		logger.Debug("path not found")
		return FuseErrNotFound
	}

	// check that file handle is valid and is for this file
	handle := self.fha.Get(fh)
	if handle == nil || handle.Path != path {
		logger.Debug("file handle not found or invalid")
		return FuseErrBadFileHandle
	}

	if off == 0 {
		off++
		fill(".", nil, off)
	}
	if off == 1 {
		off++
		fill("..", nil, off)
	}

	for n, child := range manager.Children()[off-2:] {
		stat := child.Stat_t()

		if !fill(child.Name(), &stat, int64(n+1)) {
			logger.Debug("buffer full", "name", child.Name(), "stat", stat, "dir", child.IsDir())
			break
		}
		logger.Debug("child item", "name", child.Name(), "stat", stat, "dir", child.IsDir())
	}

	return FuseOK
}

func (self *FS) Releasedir(path string, fh uint64) (errc int) {
	logger := self.logger.With("op", "Releasedir", "path", path, "fh", fh)

	if self.fha.Release(fh) {
		logger.Debug("released ok")

		return FuseOK
	}

	logger.Debug("bad or invalid file handle")
	return FuseErrBadFileHandle
}

func (self *FS) Mkdir(path string, mode uint32) (errc int) {
	logger := self.logger.With("op", "Mkdir", "path", path)

	// create directory in registry
	if err := self.registry.Create(path); err != nil {
		logger.Debug("could not create path", "error", err)
		switch {
		case errors.Is(err, registry.ErrExists):
			return FuseErrExists
		case errors.Is(err, registry.ErrParentNotFound):
			return FuseErrNotFound
		case errors.Is(err, registry.ErrFileExists):
			return FuseErrNotDir
		default:
			return FuseErrIO
		}
	}

	return FuseOK
}
