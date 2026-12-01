// Command s3-mark marks the start of a named user action in a running
// s3-client's trace (#15), for example before opening a document:
//
//	s3-mark X: "open report.docx"
//
// It looks up a reserved name on the mounted drive, which the client
// records as a MARK row and reports as not found, so the mark lands in the
// right Session's trace exactly before the action. Summarise the trace with
// s3-summary.
package main

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"

	"github.com/andrewheberle/flarefs/spikes/s3-windows/api"
)

func main() {
	if len(os.Args) != 3 || os.Args[2] == "" {
		fmt.Fprintln(os.Stderr, `usage: s3-mark <drive> <action>, for example: s3-mark X: "open report.docx"`)
		os.Exit(2)
	}
	drive := strings.TrimRight(os.Args[1], `\/`)
	action := os.Args[2]
	_, err := os.Stat(drive + api.MarkPath(action))
	switch {
	case errors.Is(err, fs.ErrNotExist):
		fmt.Printf("marked %q on %s\n", action, drive)
	case err == nil:
		fmt.Fprintf(os.Stderr, "%s doesn't look like a spike mount: the reserved mark name exists\n", drive)
		os.Exit(1)
	default:
		fmt.Fprintf(os.Stderr, "marking %q on %s: %v\n", action, drive, err)
		os.Exit(1)
	}
}
