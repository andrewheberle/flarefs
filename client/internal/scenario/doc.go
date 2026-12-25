// Package scenario replays recorded file system calls that stand for user
// actions, such as an Office save, against a folder, and reports for each
// action how long it took and, on a mount, how many server calls and chunk
// transfers it made (#162).
//
// A scenario is a text file, modelled on dbench's loadfile: a header, a
// setup section, and named actions, each a list of operations with the
// result a local file system gives them. An action can run some of them in
// the background, to time the others while they overlap (#389). The format
// is described in scenarios/README.md, and the scenarios themselves are
// embedded, so the integration harness and the developer command run the
// same ones.
//
// Counts come from the mount's metrics endpoint, scraped before and after
// each action. A budget, committed beside each scenario, holds the counts
// each action is expected to make, per platform, so a change in them shows
// as a diff.
package scenario
