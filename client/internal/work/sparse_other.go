//go:build !windows

package work

import "os"

// setSparse does nothing: the file systems Linux uses keep the ranges of a
// file never written as holes.
func setSparse(*os.File) error { return nil }
