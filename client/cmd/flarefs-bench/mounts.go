package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/andrewheberle/flarefs/client/internal/scenario"
)

// mounts runs a scenario on running mounts, one per Session, in the
// scenario's folder inside the working folder.
type mounts struct {
	cfg *config
	// own are the mounts, if flarefs-bench started them.
	own     *ownMounts
	metrics *metricsReader
	sc      *scenario.Scenario
	stderr  io.Writer
}

// metricsReader reads each Session's mount's metrics, and warns once for
// each whose client is too old to say what's in progress. It lasts for the
// whole run, as a restart can bring back a different client.
type metricsReader struct {
	client *http.Client
	urls   map[string]string
	stderr io.Writer
	warned map[string]bool
}

// scrape returns the counts of session's mount, and what it has in
// progress, which is nothing if it doesn't say.
func (r *metricsReader) scrape(ctx context.Context, session string) (scenario.Counts, scenario.InFlight, error) {
	c, f, err := scenario.Scrape(ctx, r.client, r.urls[session])
	if err != nil {
		return nil, scenario.InFlight{}, err
	}
	if f != nil {
		return c, *f, nil
	}
	if !r.warned[session] {
		r.warned[session] = true
		_, _ = fmt.Fprintf(r.stderr, "flarefs-bench: warning: the mount of Session %s is of an older client, whose metrics don't say what's in progress, so its counts may miss late replies\n", session)
	}
	return c, scenario.InFlight{}, nil
}

// restartWithin is how long the mounts have to answer again after the
// restart command returns.
const restartWithin = time.Minute

func (m *mounts) Dir(session string) string {
	return filepath.Join(m.cfg.mounts[session], m.cfg.folder, m.sc.Name)
}

func (m *mounts) Counts(ctx context.Context, session string) (scenario.Counts, scenario.InFlight, error) {
	return m.metrics.scrape(ctx, session)
}

// Restart restarts flarefs-bench's own mounts, or runs the restart command,
// then waits until each Session's mount shows the scenario's folder and
// serves metrics again. Looking the folder up also caches the listings above
// it before the run is counted, as the integration harness does after a
// remount, so a desktop's file services looking in the root of the new mount
// don't change the counts.
func (m *mounts) Restart(ctx context.Context, keep bool) error {
	switch {
	case m.own != nil:
		if err := m.own.restart(ctx, keep); err != nil {
			return err
		}
	case keep:
		return errors.New("a restart that keeps the cache needs a restart command that does, which -restart isn't")
	default:
		cmd := shellCommand(ctx, m.cfg.restart)
		cmd.Stdout, cmd.Stderr = m.stderr, m.stderr
		if err := cmd.Run(); err != nil {
			return fmt.Errorf("running the restart command: %w", err)
		}
	}
	deadline := time.Now().Add(restartWithin)
	for _, s := range m.sc.Sessions {
		for {
			_, statErr := os.Stat(m.Dir(s))
			_, _, scrapeErr := m.Counts(ctx, s)
			if statErr == nil && scrapeErr == nil {
				break
			}
			if time.Now().After(deadline) {
				return fmt.Errorf("the mount of Session %s didn't answer within %v of the restart: %w", s, restartWithin, errors.Join(statErr, scrapeErr))
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(250 * time.Millisecond):
			}
		}
	}
	return nil
}
