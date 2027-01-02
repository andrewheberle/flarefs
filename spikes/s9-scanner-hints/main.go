// Command s9 mounts files it keeps in memory as FlareFS's client mounts a
// Volume, and logs which program opens each file and how much of it is
// read. See README.md.
package main

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "s9:", err)
		os.Exit(1)
	}
}

const usage = `s9 mount [--at X:] [--attr none|recall|offline] [--log s9.log]
s9 report LOG
s9 probe ...`

func run(args []string) error {
	if len(args) == 0 {
		return errors.New("usage:\n" + usage)
	}
	switch args[0] {
	case "mount":
		return mountCmd(args[1:])
	case "report":
		if len(args) != 2 {
			return errors.New("usage: s9 report LOG")
		}
		f, err := os.Open(args[1])
		if err != nil {
			return err
		}
		defer f.Close()
		rows, err := summarize(f)
		if err != nil {
			return err
		}
		printRows(os.Stdout, rows)
		return nil
	case "probe":
		return probe(args[1:])
	}
	return errors.New("usage:\n" + usage)
}

// mounted is a running mount.
type mounted interface{ unmount() }

// options are the mount command's flags.
type options struct {
	at, attr, unc, fsType string
}

func mountCmd(args []string) error {
	var o options
	fl := flag.NewFlagSet("mount", flag.ContinueOnError)
	fl.StringVar(&o.at, "at", defaultAt, "where to mount")
	fl.StringVar(&o.attr, "attr", "none", "the attribute on files (Windows): none, recall or offline")
	fl.StringVar(&o.unc, "unc", "s9", `the name in \\flarefs\<name> (Windows)`)
	fl.StringVar(&o.fsType, "type", "flarefs", "the type after fuse. (Linux)")
	logPath := fl.String("log", "s9.log", "the log to write")
	if err := fl.Parse(args); err != nil {
		return err
	}
	if fl.NArg() > 0 {
		return fmt.Errorf("unexpected argument %q", fl.Arg(0))
	}
	if o.attr != "none" && o.attr != "recall" && o.attr != "offline" {
		return errors.New("--attr must be none, recall or offline")
	}
	f, err := os.Create(*logPath)
	if err != nil {
		return err
	}
	defer f.Close()

	t := newTree()
	if err := fill(t); err != nil {
		return fmt.Errorf("making the files: %w", err)
	}
	stop := make(chan struct{})
	r := newRecorder(f, t)
	r.onStop = func() { close(stop) }
	r.note("start", "attribute "+o.attr+", "+systemInfo())
	m, err := mount(o, t, r)
	if err != nil {
		return err
	}
	fmt.Printf("Mounted at %s with attribute %s, logging to %s.\nPress Ctrl+C to stop.\n", o.at, o.attr, *logPath)
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt, syscall.SIGTERM)
	select {
	case <-sig:
	case <-stop:
	}
	r.finish()
	m.unmount()
	if err := f.Sync(); err != nil {
		return err
	}
	fmt.Println("Stopped. The log is complete.")
	return nil
}
