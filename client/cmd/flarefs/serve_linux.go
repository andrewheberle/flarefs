package main

import (
	"context"
	"log/slog"
	"os"

	"github.com/andrewheberle/flarefs/client/internal/buildinfo"
	"github.com/andrewheberle/flarefs/client/internal/gofuse"
	"github.com/andrewheberle/flarefs/client/internal/logattr"
	"github.com/andrewheberle/flarefs/client/internal/volume"
)

// serve mounts the Volume with go-fuse, and unmounts it when ctx ends.
func serve(ctx context.Context, cfg mountConfig, fsys *volume.Volume, logger *slog.Logger, obs opObserver) error {
	m, err := gofuse.New(cfg.mountpoint, fsys, gofuse.Options{
		UID:      uint32(os.Getuid()),
		GID:      uint32(os.Getgid()),
		FsName:   "flarefs:" + cfg.volume,
		Logger:   logger,
		Observer: obs,
	})
	if err != nil {
		return err
	}
	fsys.SetInvalidator(m.Invalidator())
	logger.Info("mounted", append([]any{logattr.Local("mountpoint", cfg.mountpoint), slog.String("version", buildinfo.Get().Version)},
		cfg.deviceAttrs()...)...)

	unmounted := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			if err := m.Unmount(); err != nil {
				logger.Warn("can't unmount while files are in use: close them, or run fusermount -u",
					logattr.Local("mountpoint", cfg.mountpoint), slog.Any("err", err))
			}
		case <-unmounted:
		}
	}()
	m.Wait()
	close(unmounted)
	logger.Info("unmounted", logattr.Local("mountpoint", cfg.mountpoint))
	return nil
}
