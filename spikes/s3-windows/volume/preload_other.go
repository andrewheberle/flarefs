//go:build !windows

package volume

import "io/fs"

// hostMeta approximates Windows metadata on hosts without it: see
// fallbackMeta.
func hostMeta(name string, info fs.FileInfo) Meta {
	return fallbackMeta(name, info)
}
