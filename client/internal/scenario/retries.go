package scenario

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
)

// retried is the counter of chunk requests a mount tried again.
var retried = counters{
	"flarefs_chunk_transfer_retries_total": func(l map[string]string) string { return l["direction"] },
}

// RetryCheck adds up the chunk requests a scenario's mounts tried again.
// Budgets count only the transfers that finished, so a stall mended by a
// retry would otherwise pass as a slow run (#589). Its zero value is ready
// to use.
type RetryCheck struct {
	// bySession holds the counts of each Session's mounts, by direction.
	bySession map[string]Counts
	// logged holds what each Session's mounts logged of their retries.
	logged map[string][]string
}

// Add adds the retries counted by session's mount, from url, its /metrics
// endpoint. If there are any, it calls logged for the lines the mount logged
// of them, which Err quotes. Call it once for each mount, before it's
// unmounted.
func (c *RetryCheck) Add(ctx context.Context, client *http.Client, session, url string, logged func() []string) error {
	all, err := scrape(ctx, client, url, retried)
	if err != nil {
		return err
	}
	n := all[0]
	// The mount serves the series from its start. Without it, the check
	// would pass whatever happened.
	if len(n) == 0 {
		return errors.New("the mount's metrics don't count retried chunk transfers")
	}
	if c.bySession == nil {
		c.bySession = map[string]Counts{}
	}
	if c.bySession[session] == nil {
		c.bySession[session] = Counts{}
	}
	var again bool
	for direction, v := range n {
		c.bySession[session][direction] += v
		again = again || v > 0
	}
	if !again {
		return nil
	}
	lines := logged()
	if len(lines) == 0 {
		lines = []string{"its log doesn't say why"}
	}
	if c.logged == nil {
		c.logged = map[string][]string{}
	}
	c.logged[session] = append(c.logged[session], lines...)
	return nil
}

// Err returns an error naming the Sessions whose mounts tried a chunk
// request again, with what they logged of it, or nil if none did.
func (c *RetryCheck) Err() error {
	var found []string
	for _, session := range slices.Sorted(maps.Keys(c.bySession)) {
		n := c.bySession[session]
		for _, direction := range slices.Sorted(maps.Keys(n)) {
			if n[direction] > 0 {
				found = append(found, fmt.Sprintf("session %s tried %d %s requests again", session, n[direction], direction))
			}
		}
	}
	if len(found) == 0 {
		return nil
	}
	var lines strings.Builder
	for _, session := range slices.Sorted(maps.Keys(c.logged)) {
		for _, line := range c.logged[session] {
			fmt.Fprintf(&lines, "\n  session %s: %s", session, line)
		}
	}
	return fmt.Errorf("a chunk transfer stalled or failed: %s%s", strings.Join(found, "; "), lines.String())
}
