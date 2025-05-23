package flarefs

import "github.com/winfsp/cgofuse/fuse"

func (fs *FlareFS) Getattr(path string, stat *fuse.Stat_t, fh uint64) int {
	return 0
}
