package nimbus

import "github.com/winfsp/cgofuse/fuse"

func (fs *FS) Getattr(path string, stat *fuse.Stat_t, fh uint64) int {
	return 0
}
