package main

import (
	"fmt"
	"strings"
)

// setupChange is a change to the scenario suite's test setup that moved
// its times, for the charts to mark (#542).
type setupChange struct {
	// PR is the pull request whose run is marked: the one that made the
	// change, or the next one with a recorded run when that has none. The
	// first line of its commit on main ends with the number, as in
	// "(#521)", which is how its run is found.
	PR int
	// Label says what changed. The explanation it's part of is one line
	// under the panels, so keep it short.
	Label string
}

// setupChanges are the changes the charts mark. Add one in the pull request
// that makes the change, when it moves the times with no change to FlareFS,
// so that a mark always means "this step isn't FlareFS". Leave out a real
// speed-up, a change to the setup that has no visible effect, and one that
// changes FlareFS as well. A change whose commit has no recorded run isn't
// marked: list the pull request of the next recorded run in its place, and
// name the one that made the change in the label.
var setupChanges = []setupChange{
	{PR: 521, Label: "proxy's upload cost cut to match new measurements"},
}

// madeBy reports whether a commit with this message is the change's.
func (c setupChange) madeBy(message string) bool {
	subject, _, _ := strings.Cut(message, "\n")
	return strings.HasSuffix(strings.TrimSpace(subject), fmt.Sprintf("(#%d)", c.PR))
}

// explanation is what the chart says about the change marked n.
func (c setupChange) explanation(n int) string {
	return fmt.Sprintf("%d: test setup changed, not FlareFS: %s (#%d)", n, c.Label, c.PR)
}
