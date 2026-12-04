package main

import (
	"context"
	"log/slog"
	"strings"

	"github.com/andrewheberle/flarefs/client/internal/probe"

	"github.com/andrewheberle/flarefs/client/internal/volume"
	"github.com/andrewheberle/flarefs/client/internal/winfsp"
)

// serve mounts the Volume with WinFsp at a drive letter, as
// \\flarefs\<volume>, and unmounts it when ctx ends.
func serve(ctx context.Context, cfg mountConfig, fsys *volume.FS, logger *slog.Logger) error {
	// Calls outlive ctx, so a save in flight at Ctrl-C finishes before the
	// unmount.
	m, err := winfsp.New(context.WithoutCancel(ctx), cfg.mountpoint, fsys, winfsp.Options{
		Volume:  cfg.volume,
		UNCName: cfg.uncName,
		Logger:  logger,
	})
	if err != nil {
		return err
	}
	logger.Info("mounted", slog.String("mountpoint", cfg.mountpoint), slog.String("share", `\\flarefs\`+cfg.uncName))
	<-ctx.Done()
	m.Unmount()
	for _, line := range strings.Split(strings.TrimSpace(probe.Summary()), "\n") {
		logger.Info(line)
	}
	logger.Info("unmounted", slog.String("mountpoint", cfg.mountpoint))
	return nil
}
