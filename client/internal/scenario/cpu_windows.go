package scenario

import (
	"strings"

	"golang.org/x/sys/windows/registry"
)

// CPU names the machine's processor, as Windows records it in the
// registry, or returns "" if it can't.
func CPU() string {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, `HARDWARE\DESCRIPTION\System\CentralProcessor\0`, registry.QUERY_VALUE)
	if err != nil {
		return ""
	}
	defer func() { _ = k.Close() }()
	name, _, err := k.GetStringValue("ProcessorNameString")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(name)
}
