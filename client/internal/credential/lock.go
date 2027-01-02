package credential

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
	"time"
)

// lockRetry is how often a lock another process holds is tried again.
const lockRetry = 50 * time.Millisecond

// waitToRetry waits [lockRetry], or returns an error once ctx ends.
func waitToRetry(ctx context.Context) error {
	t := time.NewTimer(lockRetry)
	defer t.Stop()
	select {
	case <-t.C:
		return nil
	case <-ctx.Done():
		return fmt.Errorf("waiting for another process's use of the credentials: %w", ctx.Err())
	}
}

// serverLockPath is the path of the lock file for server's credential,
// beside lockPath, the store's: a Renew holds it while it renews, and a
// Remove while it revokes, so they take turns on one sign-in without holding
// up others' (#528, #1047).
func serverLockPath(lockPath, server string) string {
	sum := sha256.Sum256([]byte(server))
	return strings.TrimSuffix(lockPath, ".lock") + "." + hex.EncodeToString(sum[:8]) + ".lock"
}
