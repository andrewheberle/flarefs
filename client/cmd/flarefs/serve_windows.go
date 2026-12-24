package main

import (
	"cmp"
	"context"
	"log/slog"

	"github.com/andrewheberle/flarefs/client/internal/buildinfo"
	"github.com/andrewheberle/flarefs/client/internal/logattr"
	"github.com/andrewheberle/flarefs/client/internal/volume"
	"github.com/andrewheberle/flarefs/client/internal/winfsp"
)

// serve mounts the Volume with WinFsp at a drive letter, as
// \\flarefs\<volume>, and unmounts it when ctx ends.
func serve(ctx context.Context, cfg mountConfig, fsys *volume.Volume, logger *slog.Logger, obs opObserver) error {
	// Calls outlive ctx, so a save in flight at Ctrl-C finishes before the
	// unmount.
	m, err := winfsp.New(context.WithoutCancel(ctx), cfg.mountpoint, fsys, winfsp.Options{
		Volume:          cfg.volume,
		UNCName:         cfg.uncName,
		Logger:          logger,
		Observer:        obs,
		FileInfoTimeout: cfg.fileInfoTimeout,
	})
	if err != nil {
		return err
	}
	logger.Info("mounted", append([]any{logattr.Local("mountpoint", cfg.mountpoint), slog.String("share", `\\flarefs\`+cfg.uncName),
		slog.String("version", buildinfo.Get().Version),
		slog.Duration("file_info_timeout", cmp.Or(cfg.fileInfoTimeout, winfsp.DefaultFileInfoTimeout))},
		cfg.deviceAttrs()...)...)
	obs.WatchReplacedFiles(func() uint64 { return m.Stats().ReplacedRefusals })
	obs.WatchOlderViews(func() uint64 { return m.Stats().OlderViewRefusals })
	fsys.SetObserver(m.Observer())
	<-ctx.Done()
	fsys.SetObserver(nil)
	m.Unmount()
	logger.Info("unmounted", logattr.Local("mountpoint", cfg.mountpoint))
	return nil
}
