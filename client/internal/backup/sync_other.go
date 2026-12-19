//go:build !linux

package backup

// syncEach is whether each chunk is synced as it's written.
const syncEach = true

// syncAll has nothing to do, as each chunk is synced as it's written.
func syncAll(string) error { return nil }

// syncDir has nothing to do: Windows has no way to sync a folder's names.
func syncDir(string) error { return nil }
