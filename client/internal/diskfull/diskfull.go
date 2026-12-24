// Package diskfull tells when an error is this machine's own disk being
// full, rather than the Volume, which is vfs.ErrNoSpace or a refusal.
package diskfull

import "errors"

// Is reports whether err is the local disk being full, or the user being
// over their quota on it.
func Is(err error) bool {
	for _, code := range codes {
		if errors.Is(err, code) {
			return true
		}
	}
	return false
}
