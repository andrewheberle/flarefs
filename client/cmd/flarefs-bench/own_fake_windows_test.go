package main

import "golang.org/x/sys/windows"

// fakeMount makes the drive letter point stand for content, as subst does,
// until unmount.
func fakeMount(content, point string) (unmount func(), err error) {
	name, err := windows.UTF16PtrFromString(point)
	if err != nil {
		return nil, err
	}
	target, err := windows.UTF16PtrFromString(content)
	if err != nil {
		return nil, err
	}
	if err := windows.DefineDosDevice(0, name, target); err != nil {
		return nil, err
	}
	return func() { _ = windows.DefineDosDevice(windows.DDD_REMOVE_DEFINITION, name, nil) }, nil
}
