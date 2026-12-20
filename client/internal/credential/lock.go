package credential

import (
	"context"
	"fmt"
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
