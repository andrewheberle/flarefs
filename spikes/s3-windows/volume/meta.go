package volume

import (
	"io/fs"
	"strings"

	"github.com/andrewheberle/flarefs/spikes/s3-windows/api"
)

// fallbackMeta approximates Windows metadata from portable file info: every
// timestamp is the modification time, files get the archive attribute, and
// names starting with "." or "~$" (Office's owner files) are hidden.
func fallbackMeta(name string, info fs.FileInfo) Meta {
	attrs := api.AttrArchive
	if info.IsDir() {
		attrs = api.AttrDirectory
	}
	if strings.HasPrefix(name, ".") || strings.HasPrefix(name, "~$") {
		attrs |= api.AttrHidden
	}
	t := info.ModTime()
	return Meta{Attributes: attrs, Created: t, Accessed: t, Written: t, Changed: t}
}
