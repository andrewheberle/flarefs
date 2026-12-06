package buildinfo

import (
	"runtime"
	"runtime/debug"
	"testing"
)

func TestGet(t *testing.T) {
	recorded := func() (*debug.BuildInfo, bool) {
		return &debug.BuildInfo{
			Main: debug.Module{Version: "(devel)"},
			Settings: []debug.BuildSetting{
				{Key: "vcs.revision", Value: "0123456789abcdef0123456789abcdef01234567"},
				{Key: "vcs.time", Value: "2026-12-05T01:02:03Z"},
				{Key: "vcs.modified", Value: "true"},
			},
		}, true
	}
	none := func() (*debug.BuildInfo, bool) { return nil, false }
	tests := []struct {
		name                  string
		read                  func() (*debug.BuildInfo, bool)
		version, commit, date string
		want                  Info
	}{
		{
			name:    "set at link time",
			read:    recorded,
			version: "v0.1.0", commit: "fedcba9876543210fedcba9876543210fedcba98", date: "2026-12-06T04:05:06Z",
			want: Info{Version: "0.1.0", Commit: "fedcba9876543210fedcba9876543210fedcba98", Date: "2026-12-06T04:05:06Z"},
		},
		{
			name: "recorded by Go",
			read: recorded,
			want: Info{Version: "(devel)", Commit: "0123456789abcdef0123456789abcdef01234567-dirty", Date: "2026-12-05T01:02:03Z"},
		},
		{
			name: "nothing known",
			read: none,
			want: Info{Version: "unknown"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.want.GoVersion = runtime.Version()
			tt.want.Platform = runtime.GOOS + "/" + runtime.GOARCH
			if got := get(tt.read, tt.version, tt.commit, tt.date); got != tt.want {
				t.Errorf("get() = %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestInfoString(t *testing.T) {
	tests := []struct {
		name string
		info Info
		want string
	}{
		{
			name: "release",
			info: Info{Version: "0.1.0", Commit: "fedcba9876543210", Date: "2026-12-06T04:05:06Z", GoVersion: "go1.27.4", Platform: "linux/amd64"},
			want: "flarefs 0.1.0 (commit fedcba9, 2026-12-06T04:05:06Z, go1.27.4, linux/amd64)",
		},
		{
			name: "dirty tree",
			info: Info{Version: "(devel)", Commit: "0123456789abcdef-dirty", GoVersion: "go1.27.4", Platform: "windows/arm64"},
			want: "flarefs (devel) (commit 0123456-dirty, go1.27.4, windows/arm64)",
		},
		{
			name: "nothing known",
			info: Info{Version: "unknown", GoVersion: "go1.27.4", Platform: "linux/arm64"},
			want: "flarefs unknown (go1.27.4, linux/arm64)",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.info.String(); got != tt.want {
				t.Errorf("String() = %q, want %q", got, tt.want)
			}
		})
	}
}
