package nimbus

import (
	gopath "path"
	"time"

	"github.com/andrewheberle/flarefs/pkg/locker"
	"github.com/winfsp/cgofuse/fuse"
)

func (self *FS) Opendir(path string) (errc int, fh uint64) {
	logger := self.logger.With("op", "Opendir", "path", path, "handles", self.fha.Count())

	_, err := self.registry.Get(path)
	if err != nil {
		logger.Debug("path not found", "fh", fh)
		return FuseErrNotFound, FuseNoHandle
	}

	if fh, err := self.fha.Allocate(path, locker.LockModeDir, nil); err != nil {
		logger.Debug("file handle not allocated", "err", err)
		return FuseErrNotFound, FuseNoHandle
	} else {
		logger.Debug("opened ok", "fh", fh)
		return FuseOK, fh
	}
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

	fill(".", nil, 0)
	fill("..", nil, 0)

	for _, child := range manager.Children() {
		logger.Debug("child object", "name", child.Name(), "stat", child.Stat_t(), "dir", child.IsDir)
		fill(child.Name(), child.Stat_t(), 0)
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

	_, err := self.registry.Get(path)
	if err == nil {
		logger.Debug("path already exists")
		return -fuse.EALREADY
	}

	parentpath := gopath.Dir(path)
	parent, err := self.registry.Get(parentpath)
	if err != nil {
		logger.Debug("parent path not found", "parentpath", parentpath)
		return FuseErrNotFound
	}

	// create directory in registry
	if err := self.registry.Create(path, parent.Parent()); err != nil {
		logger.Debug("could not create path", "error", err)
		return -fuse.EIO
	}

	// update metdata of parent
	updated := append(parent.Children(), &Metadata{
		atime: time.Now(),
		ctime: time.Now(),
		mtime: time.Now(),
		name:  gopath.Base(path),
		IsDir: true,
	})
	parent.Update(updated)

	return FuseOK
}
