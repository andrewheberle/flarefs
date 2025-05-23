package flarefs

import "github.com/winfsp/cgofuse/fuse"

type FlareFS struct {
	fuse.FileSystemBase
}

func (fs *FlareFS) Mkdir(path string, mode uint32) (errc int) {
	return 0
}
