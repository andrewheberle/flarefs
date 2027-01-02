//go:build !windows

package main

import "os"

// fakeMount puts a link to content in place of the folder at point, until
// unmount.
func fakeMount(content, point string) (unmount func(), err error) {
	if err := os.Remove(point); err != nil {
		return nil, err
	}
	if err := os.Symlink(content, point); err != nil {
		return nil, err
	}
	return func() {
		_ = os.Remove(point)
		_ = os.Mkdir(point, 0o700)
	}, nil
}
