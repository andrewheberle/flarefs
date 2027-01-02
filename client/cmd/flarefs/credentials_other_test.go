//go:build !windows

package main

import "testing"

// realStore returns a store of the kind the client uses, with nothing in it
// and of the test's own. What the test stores for key goes with it.
func realStore(t *testing.T, _ string) credentialStore {
	t.Helper()
	return openCredentials(t.TempDir())
}
