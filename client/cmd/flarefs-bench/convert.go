package main

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"io"
	"maps"
	"os"
	"slices"
	"strings"

	"github.com/andrewheberle/flarefs/client/internal/scenario"
)

// runConvert turns a Process Monitor CSV export into a scenario file.
func runConvert(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("flarefs-bench convert", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() {
		_, _ = fmt.Fprint(stderr, `Usage: flarefs-bench convert -name NAME -root FOLDER -doc DOCUMENT [flags] CAPTURE.csv

Turns a Process Monitor CSV export of Office working in FOLDER into a
scenario, with neutral names in place of the real ones. Look up
.mark-<action> in FOLDER before each action, so the capture divides into
actions. Review the scenario before committing it, and never commit the
capture (internal/scenario/scenarios/README.md).

`)
		fs.PrintDefaults()
	}
	opt := scenario.ConvertOptions{}
	var out string
	fs.StringVar(&opt.Name, "name", "", "the scenario's name (required)")
	fs.StringVar(&opt.Root, "root", "", `the captured folder as Process Monitor shows it, such as \\flarefs\VOLUME\Docs (required)`)
	fs.StringVar(&opt.Document, "doc", "", "the document's name in the folder, which becomes doc with its extension (required)")
	fs.StringVar(&opt.Process, "process", "", "keep only this process's rows, such as WINWORD.EXE")
	fs.StringVar(&opt.Office, "office", "", "the Office version captured, for the scenario's header")
	fs.IntVar(&opt.Repeat, "repeat", 10, "the scenario's repeat count")
	fs.IntVar(&opt.Warmup, "warmup", 1, "the scenario's warmup count")
	fs.StringVar(&out, "o", "", "the scenario file to write, in place of standard output")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return errors.New("convert takes one capture file")
	}
	in, err := os.Open(fs.Arg(0))
	if err != nil {
		return fmt.Errorf("opening the capture: %w", err)
	}
	defer func() { _ = in.Close() }()
	var buf bytes.Buffer
	rep, err := scenario.Convert(in, &buf, opt)
	if err != nil {
		return err
	}
	if out == "" {
		if _, err := stdout.Write(buf.Bytes()); err != nil {
			return err
		}
	} else if err := os.WriteFile(out, buf.Bytes(), 0o644); err != nil {
		return fmt.Errorf("writing the scenario: %w", err)
	}
	var left []string
	for _, k := range slices.Sorted(maps.Keys(rep.Dropped)) {
		left = append(left, fmt.Sprintf("%s %d", k, rep.Dropped[k]))
	}
	_, _ = fmt.Fprintf(stderr, "flarefs-bench: %d operations, %d of them guesses to review. Rows left out: %s\n", rep.Ops, rep.Guesses, strings.Join(left, ", "))
	return nil
}
