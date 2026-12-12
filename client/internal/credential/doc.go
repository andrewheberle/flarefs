// Package credential keeps the credential `flarefs login` stores for each
// server, for every mount to read without prompting (ADR 0031).
//
// On Windows it's a generic credential in Credential Manager, of this user on
// this machine. Elsewhere it's a file of mode 600 under the user's config
// folder. Each is keyed by the server's URL, as [Key] gives it.
package credential

import (
	"errors"
	"net/url"
	"strings"
)

// ErrNotFound is returned when no credential is stored for a server.
var ErrNotFound = errors.New("no credential stored")

// ErrChanged is returned by a Replace that found another credential stored
// than the one it was to replace.
var ErrChanged = errors.New("the stored credential has changed")

// Key is the name a credential for server is stored under: its scheme and
// host, with the host in lower case, as host names aren't case-sensitive.
func Key(server *url.URL) string {
	return server.Scheme + "://" + strings.ToLower(server.Host)
}
