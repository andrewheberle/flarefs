package main

import (
	"cmp"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"

	"github.com/andrewheberle/flarefs/client/internal/logfile"
)

// launcherClass is the class the client registers as with the WinFsp
// Launcher, the flarefs in \\flarefs\<volume-id> (ADR 0032).
const launcherClass = "flarefs"

// launch is a mount the WinFsp Launcher started: its CommandLine passes the
// remote name, \flarefs\<instance>, where the Volume ID would go.
type launch struct {
	// volume is the Volume ID, the instance name in lower case, or "" if
	// the remote name isn't one.
	volume string
	// instance is the instance name as the user typed it, which the mount
	// serves as its UNC name, so WinFsp's network provider finds it.
	instance string
}

// parseRemoteName reads arg as the remote name the WinFsp Launcher passes as
// %1, \flarefs\<volume-id>. It returns nil if arg isn't a remote name at all,
// and a launch with an error if it is one that names no Volume.
func parseRemoteName(arg string) (*launch, error) {
	if !strings.HasPrefix(arg, `\`) {
		return nil, nil
	}
	l := &launch{}
	class, instance, ok := strings.Cut(strings.TrimPrefix(arg, `\`), `\`)
	if !ok || !strings.EqualFold(class, launcherClass) {
		return l, fmt.Errorf(`remote name %q must be \flarefs\<volume-id>`, arg)
	}
	// Volume IDs are lower case, but Windows matches UNC names in any case,
	// so \\flarefs\Home maps the Volume home.
	if !volumeID.MatchString(strings.ToLower(instance)) {
		return l, fmt.Errorf("the Volume in the remote name %q must be 1-63 letters, digits or dashes, starting with a letter or digit", arg)
	}
	l.volume, l.instance = strings.ToLower(instance), instance
	return l, nil
}

// fromLauncher returns args with a remote name in the Volume ID's place
// replaced by the Volume ID, and the launch it names, or nil if args don't
// come from the WinFsp Launcher.
func fromLauncher(args []string) ([]string, *launch, error) {
	if len(args) < 2 {
		return args, nil, nil
	}
	i := len(args) - 2
	l, err := parseRemoteName(args[i])
	if l == nil || err != nil {
		return args, l, err
	}
	if args[i+1] == "" {
		// "net use \\flarefs\<volume-id>" with no drive letter.
		return args, l, fmt.Errorf(`no drive letter: map the Volume to one, such as with "net use X: \\flarefs\%s"`, l.instance)
	}
	args = append([]string(nil), args...)
	args[i] = l.volume
	return args, l, nil
}

// apply makes cfg serve the Volume as the WinFsp Launcher asked: under the
// instance name, so the network provider finds the mount, and logging to
// logs\<volume>.log under the cache folder unless a log file is given, as
// the Launcher discards standard error. uncFlag is --unc-name as given.
func (l *launch) apply(cfg *mountConfig, uncFlag string) error {
	if uncFlag != "" && !strings.EqualFold(uncFlag, l.instance) {
		return fmt.Errorf(`--unc-name %q: the WinFsp Launcher mounts the Volume as \\flarefs\%s, which it can't change`, uncFlag, l.instance)
	}
	cfg.uncName = l.instance
	if cfg.logFile == "" {
		cfg.logFile = defaultLogFile(cfg.cacheDir, cfg.volume)
		if err := os.MkdirAll(filepath.Dir(cfg.logFile), 0o700); err != nil {
			return fmt.Errorf("making the log folder: %w", err)
		}
	}
	return nil
}

// defaultLogFile is where a mount the WinFsp Launcher started logs, unless
// it's given a log file: logs\<volume>.log under the cache folder.
func defaultLogFile(cacheDir, volume string) string {
	return filepath.Join(cacheDir, "logs", cmp.Or(volume, "flarefs")+".log")
}

// logFailure appends err to the log file of a mount the WinFsp Launcher
// started that failed before its log was open, since the Launcher discards
// standard error. It does its best: with no folder to log to, the error goes
// only to standard error.
func (l *launch) logFailure(err error, flags mountFlags, env environment) {
	path := flags.logFile
	if path == "" {
		dir, dirErr := resolveCacheDir(flags.cacheDir, env)
		if dirErr != nil {
			return
		}
		path = defaultLogFile(dir, l.volume)
		if os.MkdirAll(filepath.Dir(path), 0o700) != nil {
			return
		}
	}
	f, openErr := logfile.Open(path, logfile.DefaultMaxSize)
	if openErr != nil {
		return
	}
	defer func() { _ = f.Close() }()
	slog.New(slog.NewTextHandler(f, nil)).Error("mount failed", slog.String("volume", l.volume), slog.Any("err", err))
}
