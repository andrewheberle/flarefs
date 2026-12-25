//go:build !windows

package scenario

import "os"

// CPU names the machine's processor, from /proc/cpuinfo, or returns "" if
// it can't.
func CPU() string {
	f, err := os.Open("/proc/cpuinfo")
	if err != nil {
		return ""
	}
	defer func() { _ = f.Close() }()
	return cpuInfoModel(f)
}
