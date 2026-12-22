// Package filelock locks a file for one process at a time, to keep a folder
// to the process that uses it.
package filelock

import "errors"

// ErrLocked is another open of the file holding its lock, in this process
// or another.
var ErrLocked = errors.New("the file is locked")
