package api

import (
	"fmt"
	"net/url"
	"strings"
	"time"
)

// MarkFolder is the reserved folder under which looking up a name marks the
// start of a user action in the mounted client's trace (#15). It never
// exists: the client records the mark and reports the name as not found.
const MarkFolder = `\.flarefs-mark`

// MarkPath is the path, relative to the mount's root, that marks action. A
// nonce makes each mark distinct, so a lookup Windows repeats is recorded
// once. The action is query-escaped, so any text is a valid file name.
func MarkPath(action string) string {
	return fmt.Sprintf(`%s\%x_%s`, MarkFolder, time.Now().UnixNano(), url.QueryEscape(action))
}

// ParseMarkPath reports whether path is under MarkFolder and, if it names a
// mark, returns its nonce and action.
func ParseMarkPath(path string) (reserved bool, nonce, action string) {
	path = strings.ReplaceAll(path, "/", `\`)
	if !strings.HasPrefix(strings.ToLower(path), strings.ToLower(MarkFolder)) {
		return false, "", ""
	}
	rest := path[len(MarkFolder):]
	if rest != "" && rest[0] != '\\' {
		return false, "", "" // a different name that starts the same way
	}
	rest = strings.TrimPrefix(rest, `\`)
	nonce, escaped, ok := strings.Cut(rest, "_")
	if !ok || nonce == "" || strings.Contains(escaped, `\`) {
		return true, "", ""
	}
	action, err := url.QueryUnescape(escaped)
	if err != nil {
		return true, "", ""
	}
	return true, nonce, action
}
