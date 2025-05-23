package flarefs

import "github.com/winfsp/cgofuse/fuse"

const (
	FILE_ATTR_OFFLINE        = 0x00001000
	FILE_ATTR_RECALL_ON_OPEN = 0x00040000
	FILE_ATTR_REPARSE_POINT  = 0x00000400
)

func (fs *FlareFS) Getattr(path string, stat *fuse.Stat_t, fh uint64) int {
	stat.Blocks = FILE_ATTR_OFFLINE | FILE_ATTR_RECALL_ON_OPEN | FILE_ATTR_REPARSE_POINT

	return 0
}
