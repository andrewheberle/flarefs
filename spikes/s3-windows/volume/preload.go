package volume

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

// Preload copies a folder on the server's disk into the Volume, keeping
// names, attributes and timestamps as far as the host OS allows. It returns
// the number of files and folders added.
func (v *Volume) Preload(dir string) (files, folders int, err error) {
	v.mu.Lock()
	defer v.mu.Unlock()

	nodes := map[string]*node{".": v.root}
	err = filepath.WalkDir(dir, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		if rel == "." {
			return nil
		}
		parent, ok := nodes[filepath.Dir(rel)]
		if !ok {
			return fmt.Errorf("preload: no parent for %s", rel)
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		meta := hostMeta(d.Name(), info)

		var data []byte
		if !d.IsDir() {
			if !info.Mode().IsRegular() {
				return nil // skip symlinks, devices and the like
			}
			if data, err = os.ReadFile(path); err != nil {
				return err
			}
		}
		n, err := v.add(parent, d.Name(), d.IsDir(), meta, data)
		if err != nil {
			return fmt.Errorf("preload %s: %w", rel, err)
		}
		if d.IsDir() {
			nodes[rel] = n
			folders++
		} else {
			files++
		}
		return nil
	})
	return files, folders, err
}
