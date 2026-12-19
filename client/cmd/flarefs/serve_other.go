//go:build !linux && !windows

package main

import (
	"context"
	"log/slog"

	"github.com/andrewheberle/flarefs/client/internal/volume"
)

// serve can't mount anything here: only Linux and Windows are supported.
func serve(context.Context, mountConfig, *volume.Volume, *slog.Logger, opObserver) error {
	return errNotImplemented
}
