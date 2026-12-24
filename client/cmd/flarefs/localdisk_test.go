package main

import (
	"bytes"
	"context"
	"encoding/pem"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	flarefsv1 "github.com/andrewheberle/flarefs/client/internal/gen/flarefs/v1"
	"github.com/andrewheberle/flarefs/client/internal/logattr"
	"github.com/andrewheberle/flarefs/client/internal/metrics"
	"github.com/andrewheberle/flarefs/client/internal/otlptest"
	"github.com/andrewheberle/flarefs/client/internal/session"
	"github.com/andrewheberle/flarefs/client/internal/vfs"
	"github.com/andrewheberle/flarefs/client/internal/volume"
	"google.golang.org/protobuf/proto"
)

// errLocalDiskFull is a failed write to a Working copy in dir, on a disk
// that's full, as the client returns it.
func errLocalDiskFull(dir string) error {
	errno := syscall.ENOSPC
	if runtime.GOOS == "windows" {
		errno = 112 // ERROR_DISK_FULL
	}
	return fmt.Errorf("writing Working copy 7: %w", &fs.PathError{Op: "write", Path: filepath.Join(dir, "7"), Err: errno})
}

// localDiskWarnings counts the warnings about the local disk in log.
func localDiskWarnings(log string) int {
	return strings.Count(log, `level=WARN msg="`+localDiskFullMessage+`"`)
}

// recordingOps keeps the errors it's told of, by operation.
type recordingOps struct {
	opObserver
	errs map[string]error
}

func (r *recordingOps) ObserveOp(_ context.Context, op string, _ time.Duration, err error) {
	r.errs[op] = err
}

func TestLocalDiskWarning(t *testing.T) {
	const dir = "/home/u/.cache/flarefs"
	full := errLocalDiskFull(dir)
	mount := func() (opObserver, *bytes.Buffer) {
		var log bytes.Buffer
		return warnLocalDiskFull(metrics.New(), dir, slog.New(slog.NewTextHandler(&log, nil))), &log
	}
	want := func(t *testing.T, log *bytes.Buffer, n int) {
		t.Helper()
		if got := localDiskWarnings(log.String()); got != n {
			t.Errorf("%d warnings, want %d:\n%s", got, n, log)
		}
	}

	t.Run("once for many failures, and again after 10 minutes", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			obs, log := mount()
			for range 599 {
				obs.ObserveOp(t.Context(), "write", time.Millisecond, full)
				time.Sleep(time.Second)
			}
			want(t, log, 1)
			time.Sleep(time.Second)
			obs.ObserveOp(t.Context(), "write", time.Millisecond, full)
			obs.ObserveOp(t.Context(), "flush", time.Millisecond, full)
			want(t, log, 2)
		})
	})
	t.Run("once for failures at the same time", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			obs, log := mount()
			for range 20 {
				go obs.ObserveOp(t.Context(), "write", time.Millisecond, full)
			}
			synctest.Wait()
			want(t, log, 1)
		})
	})
	t.Run("not again while nothing fails", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			obs, log := mount()
			obs.ObserveOp(t.Context(), "write", time.Millisecond, full)
			time.Sleep(time.Hour)
			obs.ObserveOp(t.Context(), "write", time.Millisecond, nil)
			want(t, log, 1)
		})
	})
	t.Run("passing every operation on", func(t *testing.T) {
		next := &recordingOps{errs: map[string]error{}}
		obs := warnLocalDiskFull(next, dir, slog.New(slog.DiscardHandler))
		for op, err := range map[string]error{"read": nil, "write": full, "flush": full} {
			obs.ObserveOp(t.Context(), op, time.Millisecond, err)
			if got, ok := next.errs[op]; !ok || got != err {
				t.Errorf("%s was passed on %v with %v, want true with %v", op, ok, got, err)
			}
		}
	})
	t.Run("separately for each mount", func(t *testing.T) {
		first, firstLog := mount()
		second, secondLog := mount()
		first.ObserveOp(t.Context(), "write", time.Millisecond, full)
		second.ObserveOp(t.Context(), "write", time.Millisecond, full)
		want(t, firstLog, 1)
		want(t, secondLog, 1)
	})
	t.Run("not for other errors", func(t *testing.T) {
		obs, log := mount()
		for _, err := range []error{
			nil,
			fmt.Errorf("writing: %w", vfs.ErrNoSpace),
			fmt.Errorf("committing: %w", &session.RefusalError{Code: flarefsv1.Code_CODE_NO_SPACE}),
			errors.New("disk full"),
		} {
			obs.ObserveOp(t.Context(), "write", time.Millisecond, err)
		}
		want(t, log, 0)
	})
}

// TestRunMountWarnsOfAFullLocalDisk checks that a mount warns through its
// own log, naming the cache folder there and not in the push the Device
// settings started.
func TestRunMountWarnsOfAFullLocalDisk(t *testing.T) {
	logsEnv(t)
	remote := otlptest.NewTLS(t)
	cert := filepath.Join(t.TempDir(), "ca.pem")
	if err := os.WriteFile(cert, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: remote.Server.Certificate().Raw}), 0o600); err != nil {
		t.Fatal(err)
	}
	var stderr bytes.Buffer
	env := fakeEnv(true, &stderr)
	env.getenv = func(k string) string {
		if k == "OTEL_EXPORTER_OTLP_CERTIFICATE" {
			return cert
		}
		return os.Getenv(k)
	}
	env.newDialer = func(mountConfig) session.Dialer {
		return &helloDialer{settings: telemetrySettings(&flarefsv1.TelemetrySettings{
			Logs:     proto.Bool(true),
			Endpoint: proto.String(remote.Server.URL),
		})}
	}
	dir := t.TempDir()
	env.serve = func(ctx context.Context, _ mountConfig, _ *volume.Volume, _ *slog.Logger, obs opObserver) error {
		obs.ObserveOp(ctx, "write", time.Millisecond, errLocalDiskFull(dir))
		return errNotImplemented
	}
	args := []string{"mount", "https://flarefs.example.com", "home", "/mnt", "--cache-dir", dir}
	if err := run(t.Context(), args, env); !errors.Is(err, errNotImplemented) {
		t.Fatalf("err = %v, want %v", err, errNotImplemented)
	}

	if got := localDiskWarnings(stderr.String()); got != 1 {
		t.Errorf("%d warnings in the local log, want 1:\n%s", got, stderr.String())
	}
	records := remote.LogRecords()
	i := slices.IndexFunc(remote.Messages(), func(m string) bool { return m == localDiskFullMessage })
	if i < 0 {
		t.Fatalf("the push sent %q, want the warning", remote.Messages())
	}
	attrs := otlptest.Attributes(records[i].GetAttributes())
	for _, key := range []string{"cache_dir", "err"} {
		if attrs[key] != logattr.Redacted {
			t.Errorf("the push sent %s %q, want %s", key, attrs[key], logattr.Redacted)
		}
	}
	for l := range strings.Lines(stderr.String()) {
		if strings.Contains(l, localDiskFullMessage) && !strings.Contains(l, "cache_dir=") {
			t.Errorf("the local log doesn't name the cache folder: %s", l)
		}
	}
}
