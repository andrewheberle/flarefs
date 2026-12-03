//go:build !linux

package main

import (
	"context"
	"log/slog"

	"github.com/andrewheberle/flarefs/client/internal/meta"
)

// serve can't mount anything here yet: the Windows adapter is #86.
func serve(context.Context, mountConfig, *meta.Cache, *slog.Logger) error {
	return errNotImplemented
}
