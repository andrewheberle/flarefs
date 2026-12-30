//go:build !windows

package main

import (
	"fmt"
	"os"
)

// keyFileFix is the command that takes everyone's access to a key file away.
const keyFileFix = "chmod o= <file>"

// everyoneCanRead reports whether accounts that are neither file's owner nor
// in its group can read it. Access for the group is a setup of its own, as
// with Kubernetes and systemd.
func everyoneCanRead(file string) (bool, error) {
	fi, err := os.Stat(file)
	if err != nil {
		return false, fmt.Errorf("reading the file's mode: %w", err)
	}
	return fi.Mode().Perm()&0o004 != 0, nil
}
