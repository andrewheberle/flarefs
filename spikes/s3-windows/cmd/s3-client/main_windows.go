//go:build windows

// Command s3-client mounts the spike server's Volume on Windows using
// WinFsp's native API (via go-winfsp, no cgo).
package main

import (
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	winfsp "github.com/winfsp/go-winfsp"

	"github.com/andrewheberle/flarefs/spikes/s3-windows/api"
	"github.com/andrewheberle/flarefs/spikes/s3-windows/trace"
)

func main() {
	server := flag.String("server", "http://localhost:8080", "spike server URL")
	mount := flag.String("mount", "X:", "drive letter to mount on, such as X:")
	prefix := flag.String("prefix", `\flarefs\spike`, `network volume prefix, \server\share form`)
	localDisk := flag.Bool("local-disk", false, "mount as a local disk instead of a network drive")
	ntfsName := flag.Bool("ntfs", false, `report the filesystem name as "NTFS" instead of "FlareFS"`)
	latency := flag.Duration("latency", 0, "fixed delay added to every server call, such as 60ms")
	sessionName := flag.String("session", "", "Session name (default: <machine>-<drive letter>)")
	tracePath := flag.String("trace", "", "trace CSV path (default: trace-<session>-<time>.csv)")
	debug := flag.Bool("debug", false, "enable WinFsp debug logging")
	stopFile := flag.String("stop-file", "", "unmount and exit when this file appears (for scripted runs)")
	recoveryDir := flag.String("recovery-dir", "", `where content that couldn't be committed is saved (default: recovery\<session> beside the trace)`)
	flag.Parse()

	if err := run(*server, *mount, *prefix, *localDisk, *ntfsName, *latency, *sessionName, *tracePath, *debug, *stopFile, *recoveryDir); err != nil {
		log.Fatal(err)
	}
}

// waitForStop blocks until Ctrl+C, a termination signal, or the stop file
// appearing.
func waitForStop(stopFile string) {
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
	if stopFile == "" {
		<-stop
		return
	}
	tick := time.NewTicker(250 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-stop:
			return
		case <-tick.C:
			if _, err := os.Stat(stopFile); err == nil {
				log.Printf("stop file %s found", stopFile)
				return
			}
		}
	}
}

func run(server, mount, prefix string, localDisk, ntfsName bool, latency time.Duration, sessionName, tracePath string, debug bool, stopFile, recoveryDir string) error {
	machine, err := os.Hostname()
	if err != nil {
		return err
	}
	if sessionName == "" {
		sessionName = machine + "-" + strings.TrimSuffix(mount, ":")
	}
	if tracePath == "" {
		tracePath = fmt.Sprintf("trace-%s-%s.csv", sessionName, time.Now().Format("20060102-150405"))
	}
	if recoveryDir == "" {
		recoveryDir = filepath.Join(filepath.Dir(tracePath), "recovery", sessionName)
	}

	tracer, err := trace.New(tracePath, machine, sessionName)
	if err != nil {
		return fmt.Errorf("trace: %w", err)
	}
	defer tracer.Close()

	client := api.NewClient(server, latency)
	client.SetSession(sessionName)

	startup := tracer.Begin("RegisterSession", sessionName)
	err = client.RegisterSession(startup, sessionName)
	startup.End(statusString(toStatus(err)))
	if err != nil {
		return fmt.Errorf("registering session %q with %s: %w", sessionName, server, err)
	}
	defer func() {
		op := tracer.Begin("DropSession", sessionName)
		err := client.DropSession(op, sessionName)
		op.End(statusString(toStatus(err)))
		if err != nil {
			log.Printf("dropping session: %v", err)
		}
	}()

	vol, err := client.Volume(nil)
	if err != nil {
		return fmt.Errorf("reading volume info: %w", err)
	}

	fs, err := newSpikeFS(client, tracer, vol, recoveryDir)
	if err != nil {
		return err
	}

	fsName := "FlareFS"
	if ntfsName {
		fsName = "NTFS"
	}
	opts := []winfsp.Option{
		winfsp.CaseSensitive(false),
		winfsp.CasePreserveNames(true),
		winfsp.FileSystemName(fsName),
		winfsp.Debug(debug),
	}
	if !localDisk {
		opts = append(opts, winfsp.VolumePrefix(prefix))
	}

	mounted, err := winfsp.Mount(fs, mount, opts...)
	if err != nil {
		return fmt.Errorf("mounting on %s: %w", mount, err)
	}
	mode := "network drive " + prefix
	if localDisk {
		mode = "local disk"
	}
	log.Printf("mounted Volume %q on %s as %s (session %s, latency %s, trace %s)",
		vol.Label, mount, mode, sessionName, latency, tracePath)
	if stopFile != "" {
		log.Printf("press Ctrl+C, or create %s, to unmount", stopFile)
	} else {
		log.Printf("press Ctrl+C to unmount")
	}
	waitForStop(stopFile)

	log.Printf("unmounting")
	mounted.Unmount()
	return nil
}
