// Package buildinfo describes the running build: its version, the commit
// it was built from and when. A release build sets them at link time
// (client/.goreleaser.yaml); other builds take what Go recorded.
package buildinfo

import (
	"fmt"
	"runtime"
	"runtime/debug"
	"strings"
)

// Set with -X at link time, by a release build.
var (
	version string
	commit  string
	date    string
)

// Info describes a build.
type Info struct {
	// Version is the release, such as 0.1.0, or the module version Go
	// recorded, such as (devel).
	Version string
	// Commit is the full commit hash, with "-dirty" if the tree had
	// changes, or empty if unknown.
	Commit string
	// Date is when the commit was made, in RFC 3339, or empty if unknown.
	Date      string
	GoVersion string
	// Platform is the OS and architecture, such as linux/amd64.
	Platform string
}

// Get returns the running build's Info.
func Get() Info {
	return get(debug.ReadBuildInfo, version, commit, date)
}

// get fills in Info from the values set at link time, falling back to
// what Go recorded for each one that wasn't.
func get(read func() (*debug.BuildInfo, bool), version, commit, date string) Info {
	i := Info{
		Version:   strings.TrimPrefix(version, "v"),
		Commit:    commit,
		Date:      date,
		GoVersion: runtime.Version(),
		Platform:  runtime.GOOS + "/" + runtime.GOARCH,
	}
	bi, ok := read()
	if !ok {
		if i.Version == "" {
			i.Version = "unknown"
		}
		return i
	}
	if i.Version == "" {
		i.Version = bi.Main.Version
	}
	var revision, time string
	var modified bool
	for _, s := range bi.Settings {
		switch s.Key {
		case "vcs.revision":
			revision = s.Value
		case "vcs.time":
			time = s.Value
		case "vcs.modified":
			modified = s.Value == "true"
		}
	}
	if i.Commit == "" && revision != "" {
		i.Commit = revision
		if modified {
			i.Commit += "-dirty"
		}
	}
	if i.Date == "" {
		i.Date = time
	}
	if i.Version == "" {
		i.Version = "unknown"
	}
	return i
}

// String describes the build on one line, such as "flarefs 0.1.0 (commit
// 1234567, 2026-12-06T01:02:03Z, go1.27.4, linux/amd64)".
func (i Info) String() string {
	parts := make([]string, 0, 4)
	if i.Commit != "" {
		c, dirty := strings.CutSuffix(i.Commit, "-dirty")
		if len(c) > 7 {
			c = c[:7]
		}
		if dirty {
			c += "-dirty"
		}
		parts = append(parts, "commit "+c)
	}
	if i.Date != "" {
		parts = append(parts, i.Date)
	}
	parts = append(parts, i.GoVersion, i.Platform)
	return fmt.Sprintf("flarefs %s (%s)", i.Version, strings.Join(parts, ", "))
}
