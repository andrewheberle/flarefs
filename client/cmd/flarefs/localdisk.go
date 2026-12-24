package main

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/andrewheberle/flarefs/client/internal/diskfull"
	"github.com/andrewheberle/flarefs/client/internal/logattr"
)

// localDiskFullMessage is the warning docs/using.md tells users to look for.
const localDiskFullMessage = "this machine's disk is full, or over a quota, not the Volume: free some space on the disk that holds the cache folder"

// localDiskWarningInterval is the least time between a mount's warnings, as
// programs retry a write that failed.
const localDiskWarningInterval = 10 * time.Minute

// localDiskObserver warns when a file system operation fails because this
// machine's disk is full, which programs report just as they do a full
// Volume (#681).
type localDiskObserver struct {
	opObserver
	cacheDir string
	log      *slog.Logger

	mu     sync.Mutex
	warned time.Time
}

// warnLocalDiskFull returns obs, also warning logger of a full local disk.
// cacheDir is the mount's cache folder.
func warnLocalDiskFull(obs opObserver, cacheDir string, logger *slog.Logger) opObserver {
	return &localDiskObserver{opObserver: obs, cacheDir: cacheDir, log: logger}
}

// ObserveOp implements opObserver.
func (o *localDiskObserver) ObserveOp(ctx context.Context, op string, d time.Duration, err error) {
	o.opObserver.ObserveOp(ctx, op, d, err)
	if diskfull.Is(err) && o.due() {
		// The error may name a file in the cache folder.
		o.log.WarnContext(ctx, localDiskFullMessage, logattr.Local("cache_dir", o.cacheDir), logattr.Local("err", err))
	}
}

// due reports whether it's time for a warning, and if so counts it as given.
func (o *localDiskObserver) due() bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	now := time.Now()
	if !o.warned.IsZero() && now.Sub(o.warned) < localDiskWarningInterval {
		return false
	}
	o.warned = now
	return true
}
