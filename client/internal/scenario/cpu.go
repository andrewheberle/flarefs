package scenario

import (
	"bufio"
	"io"
	"strings"
)

// cpuInfoModel returns the first processor's model name in r, Linux's
// /proc/cpuinfo, or "" if it has none, as on some ARM machines.
func cpuInfoModel(r io.Reader) string {
	sc := bufio.NewScanner(r)
	for sc.Scan() {
		key, value, ok := strings.Cut(sc.Text(), ":")
		if ok && strings.TrimSpace(key) == "model name" {
			return strings.TrimSpace(value)
		}
	}
	return ""
}
